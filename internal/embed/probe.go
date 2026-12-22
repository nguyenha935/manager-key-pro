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
	due, err := extraprov.DueProbes(s.DB, extraprov.KindEmbed, store.Now(), probeRetry, probePerSync)
	if err != nil {
		logf("%v", err)
		return
	}
	for _, t := range due {
		if ctx.Err() != nil {
			return
		}
		_ = s.Probe(ctx, t[0], t[1])
	}
}

type protocolResult struct {
	protocol string
	res      callResult
	verdict  verdict
}

// overall gộp kết quả một khoá qua nhiều giao thức, xem extraprov.Overall.
func overall(tried []protocolResult, probe bool) (protocolResult, verdict) {
	answers := make([]extraprov.Answer, len(tried))
	for i, t := range tried {
		answers[i] = extraprov.Answer{Status: t.res.status, Verdict: t.verdict}
	}
	i, v := extraprov.Overall(answers, probe)
	return tried[i], v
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

// Probe gọi thử một đơn vị (cụm/đơn lẻ/nguồn riêng): mỗi khoá đang bật được thử ở mọi
// giao thức của dialect, tới khi biết model chạy hay không, xem extraprov.ProbeKeys.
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
	calls, v := extraprov.ProbeKeys(ctx, active, func(m extraprov.ResolvedMember) ([]protocolResult, verdict) {
		c := credFromUnitMember(*unit, m)
		var calls []protocolResult
		for _, p := range protocolsAt(t.Dialect, c) {
			res := s.invoke(ctx, c, host.ProxyURL, t, p, req)
			calls = append(calls, protocolResult{protocol: p, res: res, verdict: classify(res)})
		}
		if len(calls) == 0 {
			return nil, verdictUnclear
		}
		_, v := overall(calls, true)
		return calls, v
	})
	s.recordProbe(t, calls, v, 0)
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

// recordProbe ghi kết quả một khoá qua các giao thức đã thử, kèm kết luận cho cả đơn vị.
// status khác 0 thay cho mã của câu trả lời, xem extraprov.Misses.Note.
func (s *Service) recordProbe(t target, tried []protocolResult, v verdict, status int) {
	if len(tried) == 0 {
		return
	}
	now := store.Now()
	var why []string
	protos := make([]extraprov.ProtocolRow, 0, len(tried))
	for _, r := range tried {
		state := StateFailed
		switch r.verdict {
		case verdictOK:
			state = StateOK
		case verdictTransient, verdictUnclear:
			state = StatePending
		}
		if r.verdict != verdictOK {
			why = append(why, r.protocol+": "+describe(r.res))
		}
		protos = append(protos, extraprov.ProtocolRow{
			Protocol: r.protocol, State: state, HTTPStatus: r.res.status,
			Detail: clip(r.res.message), Dims: r.res.dims, StateAt: now,
		})
	}
	best, _ := overall(tried, true)
	if status == 0 {
		status = best.res.status
	}
	detail := clip(tried[0].res.message)
	if len(tried) > 1 {
		detail = clip(strings.Join(why, " · "))
	}
	if v == verdictOK {
		detail = ""
	}
	if err := extraprov.RecordProbe(s.DB, extraprov.KindEmbed, t.CredentialID, t.Model, extraprov.ProbeResult{
		Verdict: v, HTTPStatus: status, Detail: detail, Dims: best.res.dims,
		UsageReported: best.res.usage, Protocols: protos,
	}, now); err != nil {
		logf("ghi kết quả gọi thử %s trên %s: %v", t.Model, t.CredentialID, err)
	}
}

func describe(r callResult) string {
	if r.status == 0 {
		return r.message
	}
	return fmt.Sprintf("HTTP %d %s", r.status, r.message)
}

func (s *Service) record(t target, protocol string, req embedRequest, res callResult, v verdict) {
	// Mọi kết quả khác hai loại này không nói gì về model: ghi nó thành hỏng ở đây là
	// một lượt gọi tắt model với mọi khách. "Không có model này" đi đường riêng, xem serve.
	if v != verdictOK && v != verdictTransient {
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
