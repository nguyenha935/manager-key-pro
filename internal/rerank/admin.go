package rerank

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

type ProtocolView struct {
	Protocol   string `json:"protocol"`
	State      string `json:"state"`
	HTTPStatus int    `json:"http_status"`
	Detail     string `json:"detail"`
}

type TargetView struct {
	CredentialID  string         `json:"credential_id"`
	Label         string         `json:"label"`
	Kind          string         `json:"kind"`
	Provider      string         `json:"provider"`
	Model         string         `json:"model"`
	Upstream      string         `json:"upstream"`
	Dialect       string         `json:"dialect"`
	DetectedBy    string         `json:"detected_by"`
	State         string         `json:"state"`
	StateAt       int64          `json:"state_at"`
	HTTPStatus    int            `json:"http_status"`
	Detail        string         `json:"detail"`
	UsageReported bool           `json:"usage_reported"`
	Enabled       bool           `json:"enabled"`
	Cooling       int64          `json:"cooling"`
	Protocols     []ProtocolView `json:"protocols"`
}

type Overview struct {
	Syncing        bool            `json:"syncing"`
	Scan           ScanReport      `json:"scan"`
	Targets        []TargetView    `json:"targets"`
	Marks          []string        `json:"marks"`
	Providers      []Provider      `json:"providers"`
	BorrowableKeys []BorrowableKey `json:"borrowable_keys"`
}

func (s *Service) Overview() (Overview, error) {
	s.mu.Lock()
	scan := s.last
	s.mu.Unlock()
	out := Overview{
		Syncing:        s.syncing.Load(),
		Scan:           scan,
		Targets:        []TargetView{},
		Marks:          []string{},
		Providers:      []Provider{},
		BorrowableKeys: s.BorrowableKeys(),
	}
	protocols, err := s.protocolViews()
	if err != nil {
		return out, err
	}
	rows, err := s.DB.SQL().Query(`
		SELECT t.credential_id, COALESCE(a.label, ''), t.provider, t.model, t.upstream,
		       t.dialect, t.detected_by, t.state, t.state_at, t.http_status, t.detail,
		       t.usage_reported, t.enabled
		  FROM rerank_targets t
		  LEFT JOIN upstream_accounts a ON a.id = t.credential_id
		 ORDER BY t.model, t.credential_id`)
	if err != nil {
		return out, fmt.Errorf("đọc model rerank: %w", err)
	}
	defer func() { _ = rows.Close() }()
	now := store.Now()
	for rows.Next() {
		var v TargetView
		var usage, enabled int
		if err := rows.Scan(&v.CredentialID, &v.Label, &v.Provider, &v.Model, &v.Upstream,
			&v.Dialect, &v.DetectedBy, &v.State, &v.StateAt, &v.HTTPStatus, &v.Detail,
			&usage, &enabled); err != nil {
			return out, err
		}
		v.UsageReported, v.Enabled = usage == 1, enabled == 1
		v.Kind = kindOf(v.CredentialID)
		v.Protocols = protocols[[2]string{v.CredentialID, v.Model}]
		if v.Protocols == nil {
			v.Protocols = []ProtocolView{}
		}
		if busy, until := s.cooling(v.CredentialID, now); busy {
			v.Cooling = until
		}
		out.Targets = append(out.Targets, v)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	_ = rows.Close()

	marks, err := s.marks()
	if err != nil {
		return out, err
	}
	for m := range marks {
		out.Marks = append(out.Marks, m)
	}
	slices.Sort(out.Marks)

	providers, err := s.Providers()
	if err != nil {
		return out, err
	}
	out.Providers = providers
	return out, nil
}

func (s *Service) protocolViews() (map[[2]string][]ProtocolView, error) {
	rows, err := s.DB.SQL().Query(`
		SELECT p.credential_id, p.model, p.protocol, p.state, p.http_status, p.detail, t.dialect
		  FROM rerank_protocols p
		  JOIN rerank_targets t ON t.credential_id = p.credential_id AND t.model = p.model`)
	if err != nil {
		return nil, fmt.Errorf("đọc giao thức rerank: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[[2]string][]ProtocolView{}
	dialects := map[[2]string]string{}
	for rows.Next() {
		var k [2]string
		var v ProtocolView
		var dialect string
		if err := rows.Scan(&k[0], &k[1], &v.Protocol, &v.State, &v.HTTPStatus, &v.Detail, &dialect); err != nil {
			return nil, err
		}
		out[k] = append(out[k], v)
		dialects[k] = dialect
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for k, list := range out {
		order := protocolsOf(dialects[k])
		slices.SortFunc(list, func(a, b ProtocolView) int {
			return slices.Index(order, a.Protocol) - slices.Index(order, b.Protocol)
		})
	}
	return out, nil
}

func kindOf(id string) string {
	if i := strings.LastIndexByte(id, ':'); i > 0 {
		return id[:i]
	}
	return ""
}

func (s *Service) SetEnabled(credentialID, model string, on bool) error {
	res, err := s.DB.SQL().Exec(`UPDATE rerank_targets SET enabled = ? WHERE credential_id = ? AND model = ?`,
		boolInt(on), credentialID, model)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("không có model %s trên credential %s", model, credentialID)
	}
	return nil
}

func (s *Service) Mark(model string, on bool) error {
	name := pricing.Canonical(model)
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("thiếu tên model")
	}
	var err error
	if on {
		_, err = s.DB.SQL().Exec(`
			INSERT INTO rerank_marks (model, marked_at) VALUES (?, ?)
			ON CONFLICT(model) DO NOTHING`, name, store.Now())
	} else {
		_, err = s.DB.SQL().Exec(`DELETE FROM rerank_marks WHERE model = ?`, name)
	}
	return err
}

func (s *Service) Reprobe(credentialID, model string) error {
	var res sql.Result
	var err error
	if credentialID == "" {
		res, err = s.DB.SQL().Exec(`
			UPDATE rerank_targets SET state = ?, state_at = 0
			 WHERE model = ? AND dialect <> ''`, StatePending, model)
	} else {
		res, err = s.DB.SQL().Exec(`
			UPDATE rerank_targets SET state = ?, state_at = 0
			 WHERE credential_id = ? AND model = ? AND dialect <> ''`, StatePending, credentialID, model)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("không có model %s để gọi thử", model)
	}
	s.mu.Lock()
	if credentialID != "" {
		delete(s.cool, credentialID)
	}
	s.mu.Unlock()
	return nil
}
