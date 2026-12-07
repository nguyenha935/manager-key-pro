package rerank

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// SyncLoop chạy vòng quét và dò giao thức nền cho đường rerank.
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

// Sync chạy đồng bộ nếu chưa có lượt nào đang chạy (dùng cho làm tươi danh mục nền).
func (s *Service) Sync(ctx context.Context) {
	if !s.syncMu.TryLock() {
		return
	}
	defer s.syncMu.Unlock()
	s.runSync(ctx)
}

// SyncNow quét lại cấu hình và dò các cặp chưa có kết quả.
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
		SELECT credential_id, model FROM rerank_targets t
		 WHERE dialect <> '' AND enabled = 1 AND state_at <= ?
		   AND (state = ? OR (state = ? AND NOT EXISTS (
		        SELECT 1 FROM rerank_protocols p
		         WHERE p.credential_id = t.credential_id AND p.model = t.model)))
		 ORDER BY state_at, credential_id, model LIMIT ?`,
		now-probeRetry.Milliseconds(), StatePending, StateFailed, probePerSync)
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

// Probe gọi thử một cặp credential + model rerank theo thứ tự giao thức của dialect.
func (s *Service) Probe(ctx context.Context, credentialID, model string) error {
	t, err := s.target(credentialID, model)
	if err != nil {
		return err
	}
	c, global, ok := s.credential(credentialID)
	if !ok {
		return fmt.Errorf("không còn credential %s", credentialID)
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
		res := s.invoke(ctx, c.ConfigCredential, global, t, p, req)
		v := classify(res)
		tried = append(tried, protocolResult{protocol: p, res: res, verdict: v})
		if v == verdictOK {
			break
		}
	}
	s.recordProbe(t, tried)
	return nil
}

func (s *Service) target(credentialID, model string) (target, error) {
	t := target{CredentialID: credentialID, Model: model}
	err := s.DB.SQL().QueryRow(`
		SELECT upstream, provider, dialect, detected_by FROM rerank_targets
		 WHERE credential_id = ? AND model = ?`, credentialID, model).
		Scan(&t.Upstream, &t.Provider, &t.Dialect, &t.DetectedBy)
	if err != nil {
		return t, fmt.Errorf("không có model %s trên credential %s: %w", model, credentialID, err)
	}
	return t, nil
}

// rerankTargetExists kiểm hàng cha trong rerank_targets còn tồn tại trong cùng
// giao dịch hay không để tránh sinh hàng mồ côi ở rerank_protocols.
func rerankTargetExists(tx *sql.Tx, credentialID, model string) (bool, error) {
	var one int
	err := tx.QueryRow(`SELECT 1 FROM rerank_targets WHERE credential_id = ? AND model = ?`, credentialID, model).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	return err == nil, err
}

func (s *Service) recordProbe(t target, tried []protocolResult) {
	if len(tried) == 0 {
		return
	}
	now := store.Now()
	err := s.DB.Tx(func(tx *sql.Tx) error {
		if ok, err := rerankTargetExists(tx, t.CredentialID, t.Model); err != nil || !ok {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM rerank_protocols WHERE credential_id = ? AND model = ?`,
			t.CredentialID, t.Model); err != nil {
			return err
		}
		var best *protocolResult
		transient := false
		var why []string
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
			if _, err := tx.Exec(`
				INSERT INTO rerank_protocols (credential_id, model, protocol, state, http_status, detail, state_at)
				VALUES (?,?,?,?,?,?,?)`,
				t.CredentialID, t.Model, r.protocol, pState, r.res.status, r.res.message, now); err != nil {
				return err
			}
			if pState != StateOK && r.res.message != "" {
				why = append(why, r.protocol+": "+r.res.message)
			}
		}
		state := StateFailed
		httpStatus := 0
		detail := strings.Join(why, "; ")
		usageRep := 0
		if best != nil {
			state = StateOK
			httpStatus = best.res.status
			detail = ""
			if best.res.usage {
				usageRep = 1
			}
		} else if transient {
			state = StatePending
			httpStatus = tried[0].res.status
		} else if len(tried) > 0 {
			httpStatus = tried[0].res.status
		}
		_, err := tx.Exec(`
			UPDATE rerank_targets
			   SET state = ?, state_at = ?, http_status = ?, detail = ?, usage_reported = ?
			 WHERE credential_id = ? AND model = ?`,
			state, now, httpStatus, detail, usageRep, t.CredentialID, t.Model)
		return err
	})
	if err != nil {
		logf("ghi kết quả gọi thử %s: %v", t.Model, err)
	}
}

func (s *Service) recordLive(t target, protocol string, res callResult, v verdict) {
	if v != verdictOK && v != verdictCredential && v != verdictModel {
		return
	}
	now := store.Now()
	_ = s.DB.Tx(func(tx *sql.Tx) error {
		if ok, err := rerankTargetExists(tx, t.CredentialID, t.Model); err != nil || !ok {
			return err
		}
		switch v {
		case verdictOK:
			u := 0
			if res.usage {
				u = 1
			}
			if _, err := tx.Exec(`
				UPDATE rerank_targets
				   SET state = ?, state_at = ?, http_status = 200, detail = '', usage_reported = ?
				 WHERE credential_id = ? AND model = ?`,
				StateOK, now, u, t.CredentialID, t.Model); err != nil {
				return err
			}
			_, err := tx.Exec(`
				INSERT INTO rerank_protocols (credential_id, model, protocol, state, http_status, detail, state_at)
				VALUES (?,?,?,?,200,'',?)
				ON CONFLICT(credential_id, model, protocol) DO UPDATE SET
					state = excluded.state, http_status = 200, detail = '', state_at = excluded.state_at`,
				t.CredentialID, t.Model, protocol, StateOK, now)
			return err
		case verdictCredential, verdictModel:
			_, err := tx.Exec(`
				UPDATE rerank_targets
				   SET state = ?, state_at = ?, http_status = ?, detail = ?
				 WHERE credential_id = ? AND model = ?`,
				StateFailed, now, res.status, res.message, t.CredentialID, t.Model)
			return err
		}
		return nil
	})
}

func (s *Service) okProtocols() (map[[2]string][]string, error) {
	rows, err := s.DB.SQL().Query(`
		SELECT p.credential_id, p.model, p.protocol, t.dialect
		  FROM rerank_protocols p
		  JOIN rerank_targets t ON t.credential_id = p.credential_id AND t.model = p.model
		 WHERE p.state = ?`, StateOK)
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
