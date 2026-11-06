package embed

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TargetView là một hàng của bảng model embedding trên trang quản trị.
type TargetView struct {
	CredentialID  string `json:"credential_id"`
	Label         string `json:"label"`
	Kind          string `json:"kind"`
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	Upstream      string `json:"upstream"`
	Dialect       string `json:"dialect"`
	DetectedBy    string `json:"detected_by"`
	State         string `json:"state"`
	StateAt       int64  `json:"state_at"`
	HTTPStatus    int    `json:"http_status"`
	Detail        string `json:"detail"`
	Dims          int    `json:"dims"`
	UsageReported bool   `json:"usage_reported"`
	Enabled       bool   `json:"enabled"`
	// Cooling là mốc (ms) credential hết nghỉ, 0 khi không nghỉ.
	Cooling int64 `json:"cooling"`
	// Protocols là kết quả gọi thử từng giao thức, theo thứ tự ưu tiên.
	Protocols []ProtocolView `json:"protocols"`
}

// ProtocolView là kết quả gọi thử một giao thức trên một cặp.
type ProtocolView struct {
	Protocol   string `json:"protocol"`
	State      string `json:"state"`
	HTTPStatus int    `json:"http_status"`
	Detail     string `json:"detail"`
	Dims       int    `json:"dims"`
}

// Overview là toàn bộ tab Embeddings của trang API bổ sung.
type Overview struct {
	Scan      ScanReport   `json:"scan"`
	Targets   []TargetView `json:"targets"`
	Marks     []string     `json:"marks"`
	Providers []Provider   `json:"providers"`
	Syncing   bool         `json:"syncing"`
}

// Overview đọc bảng model embedding kèm lần quét gần nhất.
func (s *Service) Overview() (Overview, error) {
	out := Overview{Syncing: s.syncing.Load(), Targets: []TargetView{}, Marks: []string{}}
	s.mu.Lock()
	out.Scan = s.last
	s.mu.Unlock()
	protocols, err := s.protocolViews()
	if err != nil {
		return out, err
	}
	rows, err := s.DB.SQL().Query(`
		SELECT t.credential_id, COALESCE(u.label, ''), t.provider,
		       t.model, t.upstream, t.dialect, t.detected_by, t.state, t.state_at,
		       t.http_status, t.detail, t.dims, t.usage_reported, t.enabled
		  FROM embed_targets t
		  LEFT JOIN upstream_accounts u ON u.id = t.credential_id
		 ORDER BY t.model, t.credential_id`)
	if err != nil {
		return out, fmt.Errorf("đọc model embedding: %w", err)
	}
	defer func() { _ = rows.Close() }()
	now := store.Now()
	for rows.Next() {
		var v TargetView
		var usage, enabled int
		if err := rows.Scan(&v.CredentialID, &v.Label, &v.Provider, &v.Model, &v.Upstream,
			&v.Dialect, &v.DetectedBy, &v.State, &v.StateAt, &v.HTTPStatus, &v.Detail, &v.Dims,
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
	marks, err := s.marks()
	if err != nil {
		return out, err
	}
	for m := range marks {
		out.Marks = append(out.Marks, m)
	}
	providers, err := s.Providers()
	if err != nil {
		return out, err
	}
	out.Providers = providers
	return out, nil
}

// protocolViews đọc mọi kết quả gọi thử theo giao thức, khoá theo credential
// và model.
func (s *Service) protocolViews() (map[[2]string][]ProtocolView, error) {
	rows, err := s.DB.SQL().Query(`
		SELECT p.credential_id, p.model, p.protocol, p.state, p.http_status, p.detail, p.dims, t.dialect
		  FROM embed_protocols p
		  JOIN embed_targets t ON t.credential_id = p.credential_id AND t.model = p.model`)
	if err != nil {
		return nil, fmt.Errorf("đọc giao thức của model embedding: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[[2]string][]ProtocolView{}
	dialects := map[[2]string]string{}
	for rows.Next() {
		var k [2]string
		var v ProtocolView
		var dialect string
		if err := rows.Scan(&k[0], &k[1], &v.Protocol, &v.State, &v.HTTPStatus, &v.Detail, &v.Dims, &dialect); err != nil {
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

// kindOf đọc loại khối từ định danh credential: máy chủ đặt định danh là
// "<loại>:<12 ký tự băm>[-n]", nên loại là mọi thứ trước dấu hai chấm cuối.
// Đọc từ định danh chứ không từ danh mục, vì danh mục có thể chưa quét.
func kindOf(id string) string {
	if i := strings.LastIndexByte(id, ':'); i > 0 {
		return id[:i]
	}
	return ""
}

// SetEnabled bật hoặc tắt một cặp credential và model.
func (s *Service) SetEnabled(credentialID, model string, on bool) error {
	v := 0
	if on {
		v = 1
	}
	res, err := s.DB.SQL().Exec(`UPDATE embed_targets SET enabled = ? WHERE credential_id = ? AND model = ?`,
		v, credentialID, model)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("không có model %s trên credential %s", model, credentialID)
	}
	return nil
}

// Mark đánh dấu (hoặc bỏ đánh dấu) một tên model là embedding. Tên lưu ở dạng
// chuẩn hoá của bảng giá. Người gọi chạy SyncNow sau đó để quét lại và gọi
// thử những cặp vừa thêm.
func (s *Service) Mark(model string, on bool) error {
	name := pricing.Canonical(model)
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("thiếu tên model")
	}
	var err error
	if on {
		_, err = s.DB.SQL().Exec(`
			INSERT INTO embed_marks (model, marked_at) VALUES (?, ?)
			ON CONFLICT(model) DO NOTHING`, name, store.Now())
	} else {
		_, err = s.DB.SQL().Exec(`DELETE FROM embed_marks WHERE model = ?`, name)
	}
	return err
}

// Reprobe đặt một cặp (hoặc mọi cặp của một model khi credentialID rỗng) về
// chưa gọi thử, và bỏ thời gian nghỉ của credential. Người gọi chạy SyncNow
// sau đó. Dùng sau khi người vận hành sửa khoá hay hạn mức bên nhà cung cấp.
func (s *Service) Reprobe(credentialID, model string) error {
	var res sql.Result
	var err error
	if credentialID == "" {
		res, err = s.DB.SQL().Exec(`
			UPDATE embed_targets SET state = ?, state_at = 0
			 WHERE model = ? AND dialect <> ''`, StatePending, model)
	} else {
		res, err = s.DB.SQL().Exec(`
			UPDATE embed_targets SET state = ?, state_at = 0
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
