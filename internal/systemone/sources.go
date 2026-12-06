package systemone

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ErrInvalid là lỗi do người nhập, không phải do hệ.
var ErrInvalid = errors.New("dữ liệu không hợp lệ")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Source là một nguồn như trang quản trị thấy: KHÔNG có khoá, chỉ bốn ký tự
// cuối của khoá riêng, hoặc tên credential CPA mà nguồn mượn khoá.
type Source struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	BaseURL string `json:"base_url"`
	// KeyFrom là định danh credential CPA mà nguồn dùng khoá; rỗng khi nguồn
	// có khoá riêng.
	KeyFrom      string                `json:"key_from"`
	KeyFromLabel string                `json:"key_from_label"`
	KeyLast4     string                `json:"key_last4"`
	HasKey       bool                  `json:"has_key"`
	ProxyURL     string                `json:"proxy_url"`
	Models       []catalog.ConfigModel `json:"models"`
	Priority     int                   `json:"priority"`
	Disabled     bool                  `json:"disabled"`
	Probe        Probe                 `json:"probe"`
	// Route là các đường đã dò cho địa chỉ gốc hiện tại; rỗng khi chưa dò.
	Route     Route `json:"route"`
	Cooling   int64 `json:"cooling"`
	CreatedAt int64 `json:"created_at"`
	UpdatedAt int64 `json:"updated_at"`
	// Error khác rỗng khi nguồn không gọi được: khoá riêng không giải được,
	// hoặc credential CPA mà nó mượn khoá không còn trong config.yaml.
	Error string `json:"error,omitempty"`
}

// Probe là kết quả lần gọi thử gần nhất của một nguồn.
type Probe struct {
	State      string `json:"state"`
	At         int64  `json:"at"`
	Model      string `json:"model"`
	HTTPStatus int    `json:"http_status"`
	Detail     string `json:"detail"`
	// Attempts là từng đường đã thử ở lần gọi thử vừa xong; không lưu.
	Attempts []Attempt `json:"attempts,omitempty"`
}

// Trạng thái gọi thử.
const (
	ProbeOK     = "ok"
	ProbeFailed = "failed"
)

// SourceInput là thứ người vận hành gửi lên. ID rỗng là thêm mới. APIKey rỗng
// khi sửa là GIỮ khoá riêng cũ, trừ khi ClearKey hoặc KeyFrom khác rỗng: trang
// không bao giờ nhận lại khoá, nên nó không gửi lại được khoá cũ.
type SourceInput struct {
	ID       string                `json:"id"`
	Name     string                `json:"name"`
	BaseURL  string                `json:"base_url"`
	KeyFrom  string                `json:"key_from"`
	APIKey   string                `json:"api_key"`
	ClearKey bool                  `json:"clear_key"`
	ProxyURL string                `json:"proxy_url"`
	Models   []catalog.ConfigModel `json:"models"`
	Priority int                   `json:"priority"`
	Disabled bool                  `json:"disabled"`
}

func (in *SourceInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	in.KeyFrom = strings.TrimSpace(in.KeyFrom)
	in.APIKey = strings.TrimSpace(in.APIKey)
	in.ProxyURL = strings.TrimSpace(in.ProxyURL)
	if in.Name == "" || len([]rune(in.Name)) > 60 {
		return invalid("tên gọi phải có, tối đa 60 ký tự")
	}
	if in.BaseURL == "" {
		in.BaseURL = DefaultBaseURL
	}
	for _, raw := range []string{in.BaseURL, in.ProxyURL} {
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Host == "" || u.Scheme == "" {
			return invalid("địa chỉ %q không đọc được", raw)
		}
	}
	if in.KeyFrom != "" && in.APIKey != "" {
		return invalid("chọn MỘT nguồn khoá: credential của CPA hoặc khoá riêng")
	}
	seen := map[string]bool{}
	models := make([]catalog.ConfigModel, 0, len(in.Models))
	for _, m := range in.Models {
		m.Name, m.Alias = strings.TrimSpace(m.Name), strings.TrimSpace(m.Alias)
		if m.Name == "" {
			if m.Alias != "" {
				return invalid("bí danh %q chưa có tên model đi kèm", m.Alias)
			}
			continue
		}
		k := strings.ToLower(m.Exposed())
		if seen[k] {
			return invalid("tên khách gọi %q trùng", m.Exposed())
		}
		seen[k] = true
		models = append(models, m)
	}
	if len(models) == 0 {
		return invalid("cần ít nhất một model")
	}
	in.Models = models
	return nil
}

func newSourceID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return OwnProvider + ":" + hex.EncodeToString(b)
}

const sourceCols = `id, name, base_url, key_from, key_cipher, key_nonce, key_last4, proxy_url,
	models, priority, disabled, probe_state, probe_at, probe_model, probe_status, probe_detail,
	created_at, updated_at`

type sourceRow struct {
	Source
	cipher, nonce []byte
}

func scanSource(sc interface{ Scan(...any) error }) (sourceRow, error) {
	var r sourceRow
	var models string
	var disabled int
	if err := sc.Scan(&r.ID, &r.Name, &r.BaseURL, &r.KeyFrom, &r.cipher, &r.nonce, &r.KeyLast4,
		&r.ProxyURL, &models, &r.Priority, &disabled, &r.Probe.State, &r.Probe.At, &r.Probe.Model,
		&r.Probe.HTTPStatus, &r.Probe.Detail, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return r, err
	}
	r.Disabled = disabled == 1
	r.HasKey = len(r.cipher) > 0
	if err := json.Unmarshal([]byte(models), &r.Models); err != nil {
		r.Error = "danh sách model hỏng: " + err.Error()
	}
	return r, nil
}

func (s *Service) sourceRows() ([]sourceRow, error) {
	rows, err := s.DB.SQL().Query(`SELECT ` + sourceCols + ` FROM systemone_sources ORDER BY priority DESC, name, id`)
	if err != nil {
		return nil, fmt.Errorf("đọc nguồn System One: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []sourceRow
	for rows.Next() {
		r, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) sourceRow(id string) (sourceRow, error) {
	r, err := scanSource(s.DB.SQL().QueryRow(`SELECT `+sourceCols+` FROM systemone_sources WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, invalid("không có nguồn %s", id)
	}
	return r, err
}

// SaveSource thêm hoặc sửa một nguồn, rồi ghi nó vào danh mục credential để
// nhật ký, bộ chọn và lớp gói gọi được tên nó.
func (s *Service) SaveSource(in SourceInput) (Source, error) {
	if err := in.normalize(); err != nil {
		return Source{}, err
	}
	if in.KeyFrom != "" {
		host, err := s.hostCredentials()
		if err != nil {
			return Source{}, fmt.Errorf("đọc config.yaml của CPA để tìm credential %s: %w", in.KeyFrom, err)
		}
		if _, ok := findCredential(host, in.KeyFrom); !ok {
			return Source{}, invalid("config.yaml của CPA không có credential %s", in.KeyFrom)
		}
	}
	var cipher, nonce []byte
	last4 := ""
	if in.APIKey != "" {
		if len(s.Secret) != 32 {
			return Source{}, fmt.Errorf("khoá mã hoá của plugin không dùng được, không lưu được khoá riêng")
		}
		var err error
		if cipher, nonce, err = crypto.EncryptKey(in.APIKey, s.Secret); err != nil {
			return Source{}, fmt.Errorf("mã hoá khoá: %w", err)
		}
		last4 = crypto.Last4(in.APIKey)
	}
	modelsJSON, _ := json.Marshal(in.Models)
	now := store.Now()
	if in.ID == "" {
		in.ID = newSourceID()
		if _, err := s.DB.SQL().Exec(`
			INSERT INTO systemone_sources (id, name, base_url, key_from, key_cipher, key_nonce, key_last4,
				proxy_url, models, priority, disabled, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			in.ID, in.Name, in.BaseURL, in.KeyFrom, cipher, nonce, last4, in.ProxyURL,
			string(modelsJSON), in.Priority, boolInt(in.Disabled), now, now); err != nil {
			return Source{}, fmt.Errorf("thêm nguồn: %w", err)
		}
	} else {
		keyCols := ""
		args := []any{in.Name, in.BaseURL, in.KeyFrom, in.ProxyURL, string(modelsJSON), in.Priority,
			boolInt(in.Disabled), now}
		switch {
		case in.APIKey != "":
			keyCols = ", key_cipher = ?, key_nonce = ?, key_last4 = ?"
			args = append(args, cipher, nonce, last4)
		case in.ClearKey || in.KeyFrom != "":
			// Mượn khoá của CPA thì khoá riêng cũ không còn được dùng: xoá nó,
			// đừng để một bản mã không ai cần nằm lại trong tệp dữ liệu.
			keyCols = ", key_cipher = NULL, key_nonce = NULL, key_last4 = ''"
		}
		args = append(args, in.ID)
		res, err := s.DB.SQL().Exec(`
			UPDATE systemone_sources SET name = ?, base_url = ?, key_from = ?, proxy_url = ?, models = ?,
				priority = ?, disabled = ?, updated_at = ?`+keyCols+` WHERE id = ?`, args...)
		if err != nil {
			return Source{}, fmt.Errorf("sửa nguồn: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return Source{}, invalid("không có nguồn %s", in.ID)
		}
		// Đổi địa chỉ gốc không cần xoá đường đã dò: route() chỉ nhận đường
		// dò trên đúng địa chỉ gốc hiện tại.
		s.unrest(in.ID)
	}
	r, err := s.sourceRow(in.ID)
	if err != nil {
		return Source{}, err
	}
	if !r.HasKey && r.KeyFrom == "" {
		// Nguồn không khoá vẫn lưu được (máy chủ nội bộ), nhưng phải nói ra.
		logf("nguồn %s không có khoá nào", r.ID)
	}
	if err := catalog.UpsertOwn(s.DB, catalog.OwnAccount{
		ID: r.ID, Provider: OwnProvider, Kind: OwnProvider, Label: sourceLabel(r.Source),
		BaseURL: r.BaseURL, Disabled: r.Disabled,
	}); err != nil {
		return r.Source, err
	}
	return r.Source, nil
}

// DeleteSource xoá một nguồn. Khoá riêng đi theo hàng; hàng danh mục thì ở lại
// dưới trạng thái 'gone' để nhật ký cũ vẫn gọi được tên nó.
func (s *Service) DeleteSource(id string) error {
	res, err := s.DB.SQL().Exec(`DELETE FROM systemone_sources WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("xoá nguồn: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return invalid("không có nguồn %s", id)
	}
	s.unrest(id)
	s.forgetRoute(id)
	return catalog.RemoveOwn(s.DB, id)
}

// sourceLabel là nhãn credential trong danh mục và nhật ký.
func sourceLabel(src Source) string {
	if src.KeyLast4 == "" {
		return src.Name
	}
	return src.Name + " …" + src.KeyLast4
}

// findCredential tìm một credential của CPA theo định danh.
func findCredential(host catalog.HostCredentials, id string) (catalog.ConfigCredential, bool) {
	for _, c := range host.Credentials {
		if c.ID == id {
			return c, true
		}
	}
	return catalog.ConfigCredential{}, false
}

// upstream là một nguồn đã sẵn sàng gọi: khoá đã giải, đường đã biết hoặc
// danh sách đường để dò.
type upstream struct {
	ID   string
	Base string
	// Route là đường đã dò cho địa chỉ gốc hiện tại, nil khi chưa dò; đường
	// chưa chốt thì lượt gọi dò lại theo Candidates.
	Route      *Route
	Candidates []callCandidate
	APIKey     string
	ProxyURL   string
	Headers    map[string]string
	Models     []catalog.ConfigModel
	Priority   int
}

// upstreamOf dựng một nguồn để gọi, hoặc trả lý do nó không gọi được.
//
// Nguồn mượn khoá của CPA lấy cả proxy và tiêu đề của khối ấy, TRỪ tiêu đề có
// giá trị bắt đầu bằng "$": đó là biến thế chỗ do chính CPA điền lúc gọi (khối
// OpenCode trên máy này khai x-opencode-session: "$CPA-SESSION-ID"), và gửi
// nguyên văn là gửi một chuỗi vô nghĩa.
func (s *Service) upstreamOf(r sourceRow, host catalog.HostCredentials, hostErr error) (upstream, string) {
	if r.Error != "" {
		return upstream{}, r.Error
	}
	u := upstream{
		ID: r.ID, Base: normBase(r.BaseURL), Candidates: callCandidates(r.BaseURL),
		ProxyURL: r.ProxyURL, Models: r.Models, Priority: r.Priority,
	}
	if rt, ok := s.route(r.ID, r.BaseURL); ok {
		u.Route = &rt
	}
	switch {
	case r.KeyFrom != "":
		if hostErr != nil {
			return upstream{}, "không đọc được config.yaml của CPA: " + hostErr.Error()
		}
		c, ok := findCredential(host, r.KeyFrom)
		if !ok {
			return upstream{}, "config.yaml của CPA không còn credential " + r.KeyFrom
		}
		if c.Disabled {
			return upstream{}, "credential " + r.KeyFrom + " đang tắt trong config.yaml của CPA"
		}
		u.APIKey = c.APIKey
		if u.ProxyURL == "" {
			u.ProxyURL = c.ProxyURL
		}
		if u.ProxyURL == "" {
			u.ProxyURL = host.ProxyURL
		}
		for k, v := range c.Headers {
			if strings.HasPrefix(strings.TrimSpace(v), "$") {
				continue
			}
			if u.Headers == nil {
				u.Headers = map[string]string{}
			}
			u.Headers[k] = v
		}
	case r.HasKey:
		key, err := crypto.DecryptKey(r.cipher, r.nonce, s.Secret)
		if err != nil {
			return upstream{}, "khoá mã hoá của plugin không giải được khoá của nguồn này"
		}
		u.APIKey = key
	}
	return u, ""
}

// upstreams trả mọi nguồn đang bật gọi được.
func (s *Service) upstreams() ([]upstream, error) {
	rows, err := s.sourceRows()
	if err != nil {
		return nil, err
	}
	host, hostErr := s.hostCredentials()
	var out []upstream
	for _, r := range rows {
		if r.Disabled {
			continue
		}
		if u, why := s.upstreamOf(r, host, hostErr); why == "" {
			out = append(out, u)
		}
	}
	return out, nil
}

// Sources trả mọi nguồn cho trang quản trị, không kèm khoá. Nguồn không gọi
// được mang Error để trang nói lý do.
func (s *Service) Sources() ([]Source, error) {
	rows, err := s.sourceRows()
	if err != nil {
		return nil, err
	}
	host, hostErr := s.hostCredentials()
	labels := s.accountLabels()
	now := store.Now()
	out := make([]Source, 0, len(rows))
	for _, r := range rows {
		_, why := s.upstreamOf(r, host, hostErr)
		r.Error = why
		if r.KeyFrom != "" {
			r.KeyFromLabel = labels[r.KeyFrom]
		}
		if rt, ok := s.route(r.ID, r.BaseURL); ok {
			r.Route = rt
		}
		if busy, until := s.cooling(r.ID, now); busy {
			r.Cooling = until
		}
		out = append(out, r.Source)
	}
	return out, nil
}

// Serves nói có nguồn đang bật nào khai model này không, so tên không phân
// biệt chữ hoa như danh sách model của máy chủ. Cổng nhận hỏi nó, vì model của
// nguồn plugin tự giữ không bao giờ có trong /v1/models của CPA.
//
// Đọc thẳng bảng, không giải khoá: cổng nhận hỏi ở MỌI request và chỉ cần biết
// tên.
// ServesLookup trả lời (cóPhụcVụ, cóBằngChứng) cho cổng nhận của /v1/systemone.
func (s *Service) ServesLookup(model string) (bool, bool) {
	if strings.TrimSpace(model) == "" || s == nil || s.DB == nil {
		return true, false
	}
	return s.Serves(model), true
}

func (s *Service) Serves(model string) bool {
	name := strings.ToLower(strings.TrimSpace(model))
	if name == "" || s == nil || s.DB == nil {
		return false
	}
	rows, err := s.DB.SQL().Query(`SELECT models FROM systemone_sources WHERE disabled = 0`)
	if err != nil {
		return false
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			continue
		}
		var models []catalog.ConfigModel
		if json.Unmarshal([]byte(raw), &models) != nil {
			continue
		}
		for _, m := range models {
			if strings.ToLower(m.Exposed()) == name {
				return true
			}
		}
	}
	return false
}

// accountLabels đọc nhãn của mọi credential trong danh mục, để trang nói được
// "khoá của khối OpenCode" thay vì một chuỗi băm.
func (s *Service) accountLabels() map[string]string {
	out := map[string]string{}
	rows, err := s.DB.SQL().Query(`SELECT id, COALESCE(label, '') FROM upstream_accounts`)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, label string
		if rows.Scan(&id, &label) == nil {
			out[id] = label
		}
	}
	return out
}

func (s *Service) recordProbe(id string, p Probe) {
	if _, err := s.DB.SQL().Exec(`
		UPDATE systemone_sources
		   SET probe_state = ?, probe_at = ?, probe_model = ?, probe_status = ?, probe_detail = ?
		 WHERE id = ?`, p.State, p.At, p.Model, p.HTTPStatus, truncate(p.Detail, 300), id); err != nil {
		logf("ghi kết quả gọi thử %s: %v", id, err)
	}
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
