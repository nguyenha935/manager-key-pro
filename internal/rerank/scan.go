package rerank

import (
	"database/sql"
	"fmt"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

type target struct {
	CredentialID string
	Model        string
	Upstream     string
	Provider     string
	Dialect      string
	DetectedBy   string
}

type KindCount struct {
	Kind        string `json:"kind"`
	Credentials int    `json:"credentials"`
	Disabled    int    `json:"disabled"`
	Models      int    `json:"models"`
	Rerank      int    `json:"rerank"`
}

type ScanReport struct {
	At      int64       `json:"at"`
	Path    string      `json:"path"`
	Targets int         `json:"targets"`
	Kinds   []KindCount `json:"kinds"`
	Error   string      `json:"error,omitempty"`
}

// Scan quét config.yaml và các nguồn rerank riêng, cập nhật bảng rerank_targets.
func (s *Service) Scan() (ScanReport, error) {
	report := ScanReport{At: store.Now(), Path: s.configPath()}
	list, _, err := s.sources()
	if err != nil {
		report.Error = err.Error()
		s.setLast(report)
		return report, err
	}
	marks, err := s.marks()
	if err != nil {
		report.Error = err.Error()
		s.setLast(report)
		return report, err
	}
	kinds := map[string]*KindCount{}
	var targets []target
	for _, c := range list {
		k, ok := kinds[c.Kind]
		if !ok {
			k = &KindCount{Kind: c.Kind}
			kinds[c.Kind] = k
		}
		k.Credentials++
		if c.Disabled {
			k.Disabled++
			continue
		}
		for _, m := range c.Models {
			exposed := m.Exposed()
			upstream := strings.TrimPrefix(strings.TrimSpace(m.Name), "models/")
			if upstream == "" {
				upstream = exposed
			}
			if exposed == "" || catalog.Excluded(c.Excluded, m) {
				continue
			}
			k.Models++
			why := DetectedByOwn
			if !c.Own {
				why = s.detect(upstream, exposed, marks)
			}
			if why == "" {
				continue
			}
			k.Rerank++
			targets = append(targets, target{
				CredentialID: c.ID, Model: exposed, Upstream: upstream,
				Provider: c.Provider, Dialect: c.Dialect, DetectedBy: why,
			})
		}
	}
	for _, k := range kinds {
		report.Kinds = append(report.Kinds, *k)
	}
	sort.Slice(report.Kinds, func(i, j int) bool { return report.Kinds[i].Kind < report.Kinds[j].Kind })
	report.Targets = len(targets)

	if errWrite := s.writeTargets(targets, report.At); errWrite != nil {
		report.Error = errWrite.Error()
		s.setLast(report)
		return report, errWrite
	}
	s.setLast(report)
	return report, nil
}

func (s *Service) detect(upstream, exposed string, marks map[string]bool) string {
	for _, name := range []string{upstream, exposed} {
		if ok, why := pricing.IsRerank(s.DB, name); ok {
			return why
		}
	}
	if marks[pricing.Canonical(exposed)] || marks[pricing.Canonical(upstream)] {
		return DetectedByOperator
	}
	return ""
}

func (s *Service) writeTargets(targets []target, at int64) error {
	return s.DB.Tx(func(tx *sql.Tx) error {
		for _, t := range targets {
			state := StatePending
			if t.Dialect == "" {
				state = StateUnsupported
			}
			if _, err := tx.Exec(`
				DELETE FROM rerank_protocols
				 WHERE credential_id = ? AND model = ? AND EXISTS (
				       SELECT 1 FROM rerank_targets
				        WHERE credential_id = ? AND model = ? AND (upstream <> ? OR dialect <> ?))`,
				t.CredentialID, t.Model, t.CredentialID, t.Model, t.Upstream, t.Dialect); err != nil {
				return fmt.Errorf("dọn kết quả gọi thử rerank của %s: %w", t.Model, err)
			}
			if _, err := tx.Exec(`
				INSERT INTO rerank_targets
					(credential_id, model, upstream, provider, dialect, detected_by, state, seen_at)
				VALUES (?,?,?,?,?,?,?,?)
				ON CONFLICT(credential_id, model) DO UPDATE SET
					provider    = excluded.provider,
					detected_by = excluded.detected_by,
					seen_at     = excluded.seen_at,
					state = CASE WHEN rerank_targets.upstream <> excluded.upstream
					              OR rerank_targets.dialect <> excluded.dialect
					             THEN excluded.state ELSE rerank_targets.state END,
					state_at = CASE WHEN rerank_targets.upstream <> excluded.upstream
					                 OR rerank_targets.dialect <> excluded.dialect
					                THEN 0 ELSE rerank_targets.state_at END,
					http_status = CASE WHEN rerank_targets.upstream <> excluded.upstream
					                    OR rerank_targets.dialect <> excluded.dialect
					                   THEN 0 ELSE rerank_targets.http_status END,
					detail = CASE WHEN rerank_targets.upstream <> excluded.upstream
					               OR rerank_targets.dialect <> excluded.dialect
					              THEN '' ELSE rerank_targets.detail END,
					upstream = excluded.upstream,
					dialect  = excluded.dialect`,
				t.CredentialID, t.Model, t.Upstream, t.Provider, t.Dialect, t.DetectedBy,
				state, at); err != nil {
				return fmt.Errorf("ghi model rerank %s: %w", t.Model, err)
			}
		}
		if _, err := tx.Exec(`DELETE FROM rerank_targets WHERE seen_at < ?`, at); err != nil {
			return fmt.Errorf("dọn model rerank cũ: %w", err)
		}
		if _, err := tx.Exec(`
			DELETE FROM rerank_protocols WHERE NOT EXISTS (
			       SELECT 1 FROM rerank_targets t
			        WHERE t.credential_id = rerank_protocols.credential_id AND t.model = rerank_protocols.model)`); err != nil {
			return fmt.Errorf("dọn giao thức rerank cũ: %w", err)
		}
		return nil
	})
}

func (s *Service) marks() (map[string]bool, error) {
	rows, err := s.DB.SQL().Query(`SELECT model FROM rerank_marks`)
	if err != nil {
		return nil, fmt.Errorf("đọc model rerank đã đánh dấu: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]bool{}
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out[m] = true
	}
	return out, rows.Err()
}

func (s *Service) setLast(r ScanReport) {
	s.mu.Lock()
	s.last = r
	s.mu.Unlock()
}
