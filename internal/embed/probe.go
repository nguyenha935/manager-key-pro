package embed

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func (s *Service) Sync(ctx context.Context) {
	if !s.syncMu.TryLock() {
		return
	}
	defer s.syncMu.Unlock()
	s.runSync(ctx)
}

func (s *Service) SyncNow(ctx context.Context) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	s.runSync(ctx)
}

func (s *Service) runSync(ctx context.Context) {
	s.syncing.Store(true)
	defer s.syncing.Store(false)
	if _, err := s.Scan(); err != nil {
		if err != errNoConfig {
			logf("quét config.yaml: %v", err)
		}
		return
	}
	due, err := s.dueProbes(store.Now())
	if err != nil {
		logf("tìm model cần gọi thử: %v", err)
		return
	}
	for _, t := range due {
		if ctx.Err() != nil {
			return
		}
		_ = s.Probe(ctx, t.CredentialID, t.Model)
	}
}

// dueProbes là các model tới lượt gọi thử: đang chờ, hoặc hỏng vì KHOÁ (hết tiền,
// bị thu hồi). Khoá sống lại ở phía nhà cung cấp mà không ai báo cho plugin, nên
// chỉ có thử lại mới biết. Hỏng vì chính model thì chờ người vận hành.
func (s *Service) dueProbes(now int64) ([]target, error) {
	rows, err := s.DB.SQL().Query(`
		SELECT unit_id, model FROM extra_targets t
		 WHERE kind = ? AND dialect <> '' AND enabled = 1 AND state_at <= ?
		   AND (state = ? OR (state = ? AND (http_status IN (401, 402, 403) OR NOT EXISTS (
		        SELECT 1 FROM extra_protocols p
		         WHERE p.kind = t.kind AND p.unit_id = t.unit_id AND p.model = t.model))))
		 ORDER BY state_at, unit_id, model LIMIT ?`,
		extraprov.KindEmbed, now-probeRetry.Milliseconds(), StatePending, StateFailed, probePerSync)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.CredentialID, &t.Model); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

type protocolResult struct {
	protocol string
	res      callResult
	verdict  verdict
}

func credFromUnitMember(u extraprov.ScanUnit, m extraprov.ResolvedMember) catalog.ConfigCredential {
	// Khoá có địa chỉ gọi riêng (OwnScanUnit điền) thì gọi địa chỉ ấy.
	base := m.BaseURL
	if base == "" {
		base = u.BaseURL
	}
	return catalog.ConfigCredential{
		ID: m.ID, Provider: m.Provider, Kind: u.Kind,
		BaseURL: base, ProxyURL: m.ProxyURL, Prefix: u.Prefix,
		Headers: m.Headers, Priority: u.Priority, Models: u.Models,
		Excluded: u.Excluded, APIKey: m.APIKey,
	}
}

// Probe gọi thử một đơn vị (cụm/đơn lẻ/nguồn riêng) ở mọi giao thức của dialect.
// Với cụm >=2 khoá, ProbeMembers bỏ qua disabled_members, dừng ngay khi 200 hoặc
// 400/404/405/422, và failover tối đa 3 khoá khi gặp 0/401/402/403/429/5xx (5B).
func (s *Service) Probe(ctx context.Context, unitOrMemberID, model string) error {
	units, host, errU := s.scanUnits()
	if errU != nil {
		return errU
	}
	var unit *extraprov.ScanUnit
	for i := range units {
		if units[i].UnitID == unitOrMemberID || units[i].ContainsMember(unitOrMemberID) {
			unit = &units[i]
			break
		}
	}
	if unit == nil {
		return fmt.Errorf("không còn credential %s", unitOrMemberID)
	}
	tr, errT := s.targetRow(unit.UnitID, model)
	if errT != nil {
		return errT
	}
	active := extraprov.ActiveMembers(*unit, tr.DisabledMembers)
	if len(active) == 0 {
		return fmt.Errorf("mọi khoá thành viên của %s đang bị tắt", unit.UnitID)
	}
	t := target{
		CredentialID: tr.UnitID, Model: tr.Model, Upstream: tr.Upstream,
		Provider: tr.Provider, Dialect: tr.Dialect, DetectedBy: tr.DetectedBy,
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req := embedRequest{
		raw:   map[string]json.RawMessage{"input": json.RawMessage(`"ping"`)},
		model: t.Model, items: []item{{{text: "ping"}}}, count: 1,
	}
	var tried []protocolResult
	for _, p := range protocolsAt(t.Dialect, credFromUnitMember(*unit, active[0])) {
		var chosen callResult
		var chosenVerdict verdict
		gotAny := false
		extraprov.ProbeMembers(*unit, tr.DisabledMembers, func(m extraprov.ResolvedMember) (int, bool) {
			c := credFromUnitMember(*unit, m)
			res := s.invoke(ctx, c, host.ProxyURL, t, p, req)
			v := classify(res)
			chosen = res
			chosenVerdict = v
			gotAny = true
			return res.status, v == verdictOK
		})
		if gotAny {
			tried = append(tried, protocolResult{protocol: p, res: chosen, verdict: chosenVerdict})
		}
	}
	s.recordProbe(t, tried)
	return nil
}

func (s *Service) targetRow(unitID, model string) (extraprov.TargetRow, error) {
	rows, err := extraprov.ListTargets(s.DB, extraprov.KindEmbed)
	if err != nil {
		return extraprov.TargetRow{}, err
	}
	for _, r := range rows {
		if r.UnitID == unitID && r.Model == model {
			return r, nil
		}
	}
	return extraprov.TargetRow{}, fmt.Errorf("không có model %s trên credential %s", model, unitID)
}

func (s *Service) recordProbe(t target, tried []protocolResult) {
	if len(tried) == 0 {
		return
	}
	now := store.Now()
	var best *protocolResult
	transient := false
	var why []string
	protos := make([]extraprov.ProtocolRow, 0, len(tried))
	for i := range tried {
		r := &tried[i]
		state := StateFailed
		switch r.verdict {
		case verdictOK:
			state = StateOK
			if best == nil {
				best = r
			}
		case verdictTransient:
			state, transient = StatePending, true
		}
		if r.verdict != verdictOK {
			why = append(why, r.protocol+": "+describe(r.res))
		}
		protos = append(protos, extraprov.ProtocolRow{
			Kind: extraprov.KindEmbed, UnitID: t.CredentialID, Model: t.Model,
			Protocol: r.protocol, State: state, HTTPStatus: r.res.status,
			Detail: clip(r.res.message), Dims: r.res.dims, StateAt: now,
		})
	}
	detail := clip(tried[0].res.message)
	if len(tried) > 1 {
		detail = clip(strings.Join(why, " · "))
	}
	err := s.DB.Tx(func(tx *sql.Tx) error {
		ok, errEx := extraprov.TargetExistsTx(tx, extraprov.KindEmbed, t.CredentialID, t.Model)
		if errEx != nil || !ok {
			return errEx
		}
		if _, err := tx.Exec(`DELETE FROM extra_protocols WHERE kind = ? AND unit_id = ? AND model = ?`,
			extraprov.KindEmbed, t.CredentialID, t.Model); err != nil {
			return err
		}
		for _, p := range protos {
			if _, err := tx.Exec(`
				INSERT INTO extra_protocols (kind, unit_id, model, protocol, state, http_status, detail, dims, state_at)
				VALUES (?,?,?,?,?,?,?,?,?)`,
				p.Kind, p.UnitID, p.Model, p.Protocol, p.State, p.HTTPStatus, p.Detail, p.Dims, p.StateAt); err != nil {
				return err
			}
		}
		switch {
		case best != nil:
			usage := 0
			if best.res.usage {
				usage = 1
			}
			_, err := tx.Exec(`
				UPDATE extra_targets
				   SET state = ?, state_at = ?, http_status = ?, detail = '', dims = ?, usage_reported = ?
				 WHERE kind = ? AND unit_id = ? AND model = ?`,
				StateOK, now, http.StatusOK, best.res.dims, usage, extraprov.KindEmbed, t.CredentialID, t.Model)
			return err
		case transient:
			_, err := tx.Exec(`
				UPDATE extra_targets SET state_at = ?, http_status = ?, detail = ?
				 WHERE kind = ? AND unit_id = ? AND model = ? AND state = ?`,
				now, tried[0].res.status, detail, extraprov.KindEmbed, t.CredentialID, t.Model, StatePending)
			return err
		default:
			_, err := tx.Exec(`
				UPDATE extra_targets SET state = ?, state_at = ?, http_status = ?, detail = ?
				 WHERE kind = ? AND unit_id = ? AND model = ?`,
				StateFailed, now, failedStatus(tried), detail, extraprov.KindEmbed, t.CredentialID, t.Model)
			return err
		}
	})
	if err != nil {
		logf("ghi kết quả gọi thử %s trên %s: %v", t.Model, t.CredentialID, err)
	}
}

// failedStatus là mã ghi cho một model mà mọi giao thức đều hỏng: mã của KHOÁ nếu có giao
// thức nào hỏng vì khoá, để dueProbes biết mà thử lại. Mã của giao thức đầu tiên có khi chỉ
// là 404 của một đường máy chủ ấy không có.
func failedStatus(tried []protocolResult) int {
	for _, r := range tried {
		if r.verdict == verdictCredential {
			return r.res.status
		}
	}
	return tried[0].res.status
}

func describe(r callResult) string {
	if r.status == 0 {
		return r.message
	}
	return fmt.Sprintf("HTTP %d %s", r.status, r.message)
}

func (s *Service) record(t target, protocol string, req embedRequest, res callResult, v verdict) {
	// Lỗi của KHOÁ (401, 402, 403) không nói gì về model: khoá nghỉ mười phút (xem
	// serve) rồi được thử lại. Ghi model thành hỏng ở đây là một lượt gọi tắt model
	// với mọi khách cho tới khi có người bấm "Gọi thử lại"; khách gửi một địa chỉ tệp
	// mà nhà cung cấp trả 403 cũng làm được việc ấy.
	if v == verdictClient || v == verdictCredential {
		return
	}
	now := store.Now()
	dims := res.dims
	if req.dims > 0 {
		dims = 0
	}
	err := s.DB.Tx(func(tx *sql.Tx) error {
		ok, errEx := extraprov.TargetExistsTx(tx, extraprov.KindEmbed, t.CredentialID, t.Model)
		if errEx != nil || !ok {
			return errEx
		}
		var err error
		switch v {
		case verdictOK:
			usage := 0
			if res.usage {
				usage = 1
			}
			if _, err = tx.Exec(`
				INSERT INTO extra_protocols (kind, unit_id, model, protocol, state, http_status, detail, dims, state_at)
				VALUES (?,?,?,?,?,?,'',?,?)
				ON CONFLICT(kind, unit_id, model, protocol) DO UPDATE SET
					state = excluded.state, http_status = excluded.http_status, detail = '',
					dims = CASE WHEN excluded.dims > 0 THEN excluded.dims ELSE extra_protocols.dims END,
					state_at = excluded.state_at`,
				extraprov.KindEmbed, t.CredentialID, t.Model, protocol, StateOK, http.StatusOK, dims, now); err != nil {
				return err
			}
			_, err = tx.Exec(`
				UPDATE extra_targets
				   SET state = ?, state_at = ?, http_status = ?, detail = '',
				       dims = CASE WHEN ? > 0 THEN ? ELSE dims END, usage_reported = ?
				 WHERE kind = ? AND unit_id = ? AND model = ?`,
				StateOK, now, http.StatusOK, dims, dims, usage, extraprov.KindEmbed, t.CredentialID, t.Model)
		case verdictModel:
			if _, err = tx.Exec(`
				INSERT INTO extra_protocols (kind, unit_id, model, protocol, state, http_status, detail, dims, state_at)
				VALUES (?,?,?,?,?,?,?,0,?)
				ON CONFLICT(kind, unit_id, model, protocol) DO UPDATE SET
					state = excluded.state, http_status = excluded.http_status,
					detail = excluded.detail, state_at = excluded.state_at`,
				extraprov.KindEmbed, t.CredentialID, t.Model, protocol, StateFailed, res.status, clip(res.message), now); err != nil {
				return err
			}
			_, err = tx.Exec(`
				UPDATE extra_targets SET state = ?, state_at = ?, http_status = ?, detail = ?
				 WHERE kind = ? AND unit_id = ? AND model = ?`,
				StateFailed, now, res.status, clip(res.message), extraprov.KindEmbed, t.CredentialID, t.Model)
		case verdictTransient:
			_, err = tx.Exec(`
				UPDATE extra_targets SET state_at = ?, http_status = ?, detail = ?
				 WHERE kind = ? AND unit_id = ? AND model = ? AND state = ?`,
				now, res.status, clip(res.message), extraprov.KindEmbed, t.CredentialID, t.Model, StatePending)
		}
		return err
	})
	if err != nil {
		logf("ghi kết quả gọi %s trên %s: %v", t.Model, t.CredentialID, err)
	}
}

func (s *Service) recordProtocolAttemptFailed(t target, protocol string, res callResult) {
	now := store.Now()
	if err := s.DB.Tx(func(tx *sql.Tx) error {
		ok, errEx := extraprov.TargetExistsTx(tx, extraprov.KindEmbed, t.CredentialID, t.Model)
		if errEx != nil || !ok {
			return errEx
		}
		_, err := tx.Exec(`
			INSERT INTO extra_protocols (kind, unit_id, model, protocol, state, http_status, detail, dims, state_at)
			VALUES (?,?,?,?,?,?,?,0,?)
			ON CONFLICT(kind, unit_id, model, protocol) DO UPDATE SET
				state = excluded.state, http_status = excluded.http_status,
				detail = excluded.detail, state_at = excluded.state_at`,
			extraprov.KindEmbed, t.CredentialID, t.Model, protocol, StateFailed, res.status, clip(res.message), now)
		return err
	}); err != nil {
		logf("ghi kết quả thử giao thức %s của %s trên %s: %v", protocol, t.Model, t.CredentialID, err)
	}
}

func (s *Service) okProtocols() (map[[2]string][]string, error) {
	rows, err := s.DB.SQL().Query(`
		SELECT p.unit_id, p.model, p.protocol, t.dialect
		  FROM extra_protocols p
		  JOIN extra_targets t ON t.kind = p.kind AND t.unit_id = p.unit_id AND t.model = p.model
		 WHERE p.kind = ? AND p.state = ?`, extraprov.KindEmbed, StateOK)
	if err != nil {
		return nil, fmt.Errorf("đọc giao thức của model embedding: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[[2]string][]string{}
	order := map[[2]string]string{}
	for rows.Next() {
		var unitID, model, protocol, dialect string
		if err := rows.Scan(&unitID, &model, &protocol, &dialect); err != nil {
			return nil, err
		}
		k := [2]string{unitID, model}
		out[k] = append(out[k], protocol)
		order[k] = dialect
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for k, list := range out {
		var sorted []string
		for _, p := range protocolsOf(order[k]) {
			if slices.Contains(list, p) {
				sorted = append(sorted, p)
			}
		}
		out[k] = sorted
	}
	return out, nil
}

func clip(s string) string {
	const limit = 500
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
