package rerank

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func (s *Service) SyncLoop(ctx context.Context) {
	s.SyncNow(ctx)
	tk := time.NewTicker(syncInterval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			s.SyncNow(ctx)
		}
	}
}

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
		logf("tìm model rerank cần gọi thử: %v", err)
		return
	}
	for _, t := range due {
		if ctx.Err() != nil {
			return
		}
		_ = s.Probe(ctx, t.CredentialID, t.Model)
	}
}

func (s *Service) dueProbes(now int64) ([]target, error) {
	rows, err := s.DB.SQL().Query(`
		SELECT unit_id, model FROM extra_targets t
		 WHERE kind = ? AND dialect <> '' AND enabled = 1 AND state_at <= ?
		   AND (state = ? OR (state = ? AND (http_status IN (401, 402, 403) OR NOT EXISTS (
		        SELECT 1 FROM extra_protocols p
		         WHERE p.kind = t.kind AND p.unit_id = t.unit_id AND p.model = t.model))))
		 ORDER BY state_at, unit_id, model LIMIT ?`,
		extraprov.KindRerank, now-probeRetry.Milliseconds(), StatePending, StateFailed, probePerSync)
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
	if len(extraprov.ActiveMembers(*unit, tr.DisabledMembers)) == 0 {
		return fmt.Errorf("mọi khoá thành viên của %s đang bị tắt", unit.UnitID)
	}
	t := target{
		CredentialID: tr.UnitID, Model: tr.Model, Upstream: tr.Upstream,
		Provider: tr.Provider, Dialect: tr.Dialect, DetectedBy: tr.DetectedBy,
	}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req := rerankRequest{
		model: t.Model,
		query: "ping",
		docs:  []string{"pong"},
		topN:  1,
	}
	var tried []protocolResult
	for _, p := range protocolsOf(t.Dialect) {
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
			if chosenVerdict == verdictOK {
				break
			}
		}
	}
	s.recordProbe(t, tried)
	return nil
}

func (s *Service) targetRow(unitID, model string) (extraprov.TargetRow, error) {
	rows, err := extraprov.ListTargets(s.DB, extraprov.KindRerank)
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
		pState := StateFailed
		switch r.verdict {
		case verdictOK:
			pState = StateOK
			if best == nil {
				best = r
			}
		case verdictTransient:
			pState = StatePending
			transient = true
		}
		protos = append(protos, extraprov.ProtocolRow{
			Kind: extraprov.KindRerank, UnitID: t.CredentialID, Model: t.Model,
			Protocol: r.protocol, State: pState, HTTPStatus: r.res.status,
			Detail: r.res.message, Dims: 0, StateAt: now,
		})
		if pState != StateOK && r.res.message != "" {
			why = append(why, r.protocol+": "+r.res.message)
		}
	}
	state := StateFailed
	httpStatus := 0
	detail := strings.Join(why, "; ")
	usageRep := false
	if best != nil {
		state = StateOK
		httpStatus = best.res.status
		detail = ""
		usageRep = best.res.usage
	} else if transient {
		state = StatePending
		httpStatus = tried[0].res.status
	} else {
		httpStatus = failedStatus(tried)
	}
	if err := extraprov.UpdateTargetOutcome(s.DB, extraprov.KindRerank, t.CredentialID, t.Model,
		state, httpStatus, detail, 0, usageRep, now, protos); err != nil {
		logf("ghi kết quả gọi thử %s: %v", t.Model, err)
	}
}

func (s *Service) recordLive(t target, protocol string, res callResult, v verdict) {
	// Lỗi của KHOÁ không ghi model thành hỏng, cùng lý do với đường embeddings.
	if v != verdictOK && v != verdictModel {
		return
	}
	now := store.Now()
	_ = s.DB.Tx(func(tx *sql.Tx) error {
		ok, errEx := extraprov.TargetExistsTx(tx, extraprov.KindRerank, t.CredentialID, t.Model)
		if errEx != nil || !ok {
			return errEx
		}
		switch v {
		case verdictOK:
			u := 0
			if res.usage {
				u = 1
			}
			if _, err := tx.Exec(`
				UPDATE extra_targets
				   SET state = ?, state_at = ?, http_status = 200, detail = '', usage_reported = ?
				 WHERE kind = ? AND unit_id = ? AND model = ?`,
				StateOK, now, u, extraprov.KindRerank, t.CredentialID, t.Model); err != nil {
				return err
			}
			_, err := tx.Exec(`
				INSERT INTO extra_protocols (kind, unit_id, model, protocol, state, http_status, detail, dims, state_at)
				VALUES (?,?,?,?,?,200,'',0,?)
				ON CONFLICT(kind, unit_id, model, protocol) DO UPDATE SET
					state = excluded.state, http_status = 200, detail = '', state_at = excluded.state_at`,
				extraprov.KindRerank, t.CredentialID, t.Model, protocol, StateOK, now)
			return err
		case verdictModel:
			_, err := tx.Exec(`
				UPDATE extra_targets
				   SET state = ?, state_at = ?, http_status = ?, detail = ?
				 WHERE kind = ? AND unit_id = ? AND model = ?`,
				StateFailed, now, res.status, res.message, extraprov.KindRerank, t.CredentialID, t.Model)
			return err
		}
		return nil
	})
}

func (s *Service) okProtocols() (map[[2]string][]string, error) {
	rows, err := s.DB.SQL().Query(`
		SELECT p.unit_id, p.model, p.protocol, t.dialect
		  FROM extra_protocols p
		  JOIN extra_targets t ON t.kind = p.kind AND t.unit_id = p.unit_id AND t.model = p.model
		 WHERE p.kind = ? AND p.state = ?`, extraprov.KindRerank, StateOK)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[[2]string][]string{}
	dialects := map[[2]string]string{}
	for rows.Next() {
		var k [2]string
		var p, d string
		if err := rows.Scan(&k[0], &k[1], &p, &d); err != nil {
			return nil, err
		}
		out[k] = append(out[k], p)
		dialects[k] = d
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for k, list := range out {
		order := protocolsOf(dialects[k])
		slices.SortFunc(list, func(a, b string) int {
			return slices.Index(order, a) - slices.Index(order, b)
		})
	}
	return out, nil
}
