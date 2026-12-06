package embed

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

// OwnProvider là tên nhà cung cấp của mọi nguồn riêng, như "gemini" hay
// "claude" với credential của CPA. Key được thu hẹp về nó bằng đúng danh sách
// nhà cung cấp cho phép, và hệ số giá theo nhà cung cấp áp lên nó.
const OwnProvider = "mkp-embed"

// ErrInvalid là lỗi do người nhập, không phải do hệ.
var ErrInvalid = errors.New("dữ liệu không hợp lệ")

// Provider là một nguồn riêng như trang quản trị thấy: KHÔNG có khoá, chỉ bốn
// ký tự cuối để nhận ra nó.
type Provider struct {
	ID        string                `json:"id"`
	Name      string                `json:"name"`
	Dialect   string                `json:"dialect"`
	BaseURL   string                `json:"base_url"`
	ProxyURL  string                `json:"proxy_url"`
	KeyLast4  string                `json:"key_last4"`
	HasKey    bool                  `json:"has_key"`
	Models    []catalog.ConfigModel `json:"models"`
	Priority  int                   `json:"priority"`
	Disabled  bool                  `json:"disabled"`
	CreatedAt int64                 `json:"created_at"`
	UpdatedAt int64                 `json:"updated_at"`
	// Error khác rỗng khi khoá không giải được bằng khoá mã hoá hiện tại.
	Error string `json:"error,omitempty"`
}

// ProviderInput là thứ người vận hành gửi lên. ID rỗng là thêm mới. APIKey
// rỗng khi sửa là GIỮ khoá cũ, trừ khi ClearKey: trang không bao giờ nhận lại
// khoá, nên nó không gửi lại được khoá cũ.
type ProviderInput struct {
	ID       string                `json:"id"`
	Name     string                `json:"name"`
	Dialect  string                `json:"dialect"`
	BaseURL  string                `json:"base_url"`
	ProxyURL string                `json:"proxy_url"`
	APIKey   string                `json:"api_key"`
	ClearKey bool                  `json:"clear_key"`
	Models   []catalog.ConfigModel `json:"models"`
	Priority int                   `json:"priority"`
	Disabled bool                  `json:"disabled"`
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// normalize kiểm và chuẩn hoá một lần nhập.
func (in *ProviderInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Dialect = strings.TrimSpace(in.Dialect)
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	in.ProxyURL = strings.TrimSpace(in.ProxyURL)
	in.APIKey = strings.TrimSpace(in.APIKey)
	if in.Name == "" || len([]rune(in.Name)) > 60 {
		return invalid("tên gọi phải có, tối đa 60 ký tự")
	}
	switch in.Dialect {
	case DialectOpenAI:
		if in.BaseURL == "" {
			return invalid("giao thức OpenAI cần base URL, ví dụ https://api.openai.com/v1")
		}
	case DialectGemini:
	default:
		return invalid("giao thức phải là %q hoặc %q", DialectOpenAI, DialectGemini)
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
	seen := map[string]bool{}
	models := make([]catalog.ConfigModel, 0, len(in.Models))
	for _, m := range in.Models {
		m.Name = strings.TrimPrefix(strings.TrimSpace(m.Name), "models/")
		m.Alias = strings.TrimSpace(m.Alias)
		if m.Name == "" {
			if m.Alias != "" {
				return invalid("bí danh %q chưa có tên model đi kèm", m.Alias)
			}
			continue
		}
		// So không phân biệt chữ hoa, như phía phục vụ (OwnServes).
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

func newProviderID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return OwnProvider + ":" + hex.EncodeToString(b)
}

// SaveProvider thêm hoặc sửa một nguồn riêng, rồi ghi nó vào danh mục
// credential. Khoá mã hoá bằng encryption_key của plugin; không có khoá ấy thì
// từ chối lưu khoá, vì lưu bản rõ là bỏ cả lớp mã hoá.
func (s *Service) SaveProvider(in ProviderInput) (Provider, error) {
	if err := in.normalize(); err != nil {
		return Provider{}, err
	}
	modelsJSON, _ := json.Marshal(in.Models)
	now := store.Now()
	var cipher, nonce []byte
	last4 := ""
	if in.APIKey != "" {
		if len(s.Secret) != 32 {
			return Provider{}, fmt.Errorf("khoá mã hoá của plugin không dùng được, không lưu được khoá nhà cung cấp")
		}
		var err error
		if cipher, nonce, err = crypto.EncryptKey(in.APIKey, s.Secret); err != nil {
			return Provider{}, fmt.Errorf("mã hoá khoá: %w", err)
		}
		last4 = crypto.Last4(in.APIKey)
	}
	if in.ID == "" {
		in.ID = newProviderID()
		if _, err := s.DB.SQL().Exec(`
			INSERT INTO embed_providers (id, name, dialect, base_url, key_cipher, key_nonce, key_last4,
				proxy_url, models, priority, disabled, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			in.ID, in.Name, in.Dialect, in.BaseURL, cipher, nonce, last4, in.ProxyURL,
			string(modelsJSON), in.Priority, boolInt(in.Disabled), now, now); err != nil {
			return Provider{}, fmt.Errorf("thêm nguồn: %w", err)
		}
	} else {
		keyCols := ""
		args := []any{in.Name, in.Dialect, in.BaseURL, in.ProxyURL, string(modelsJSON), in.Priority,
			boolInt(in.Disabled), now}
		switch {
		case in.APIKey != "":
			keyCols = ", key_cipher = ?, key_nonce = ?, key_last4 = ?"
			args = append(args, cipher, nonce, last4)
		case in.ClearKey:
			keyCols = ", key_cipher = NULL, key_nonce = NULL, key_last4 = ''"
		}
		args = append(args, in.ID)
		res, err := s.DB.SQL().Exec(`
			UPDATE embed_providers SET name = ?, dialect = ?, base_url = ?, proxy_url = ?, models = ?,
				priority = ?, disabled = ?, updated_at = ?`+keyCols+` WHERE id = ?`, args...)
		if err != nil {
			return Provider{}, fmt.Errorf("sửa nguồn: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return Provider{}, invalid("không có nguồn %s", in.ID)
		}
	}
	s.forgetOwn()
	p, err := s.provider(in.ID)
	if err != nil {
		return Provider{}, err
	}
	if err := catalog.UpsertOwn(s.DB, catalog.OwnAccount{
		ID: p.ID, Provider: OwnProvider, Kind: OwnProvider, Label: ownLabel(p),
		BaseURL: p.BaseURL, Disabled: p.Disabled,
	}); err != nil {
		return p, err
	}
	return p, nil
}

// DeleteProvider xoá một nguồn riêng. Khoá đã mã hoá đi theo hàng; hàng danh
// mục thì ở lại dưới trạng thái 'gone' để nhật ký cũ vẫn gọi được tên nó.
func (s *Service) DeleteProvider(id string) error {
	res, err := s.DB.SQL().Exec(`DELETE FROM embed_providers WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("xoá nguồn: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return invalid("không có nguồn %s", id)
	}
	s.forgetOwn()
	return catalog.RemoveOwn(s.DB, id)
}

// ownLabel là nhãn credential trong danh mục và nhật ký: tên người vận hành
// đặt, kèm bốn ký tự cuối của khoá khi có.
func ownLabel(p Provider) string {
	if p.KeyLast4 == "" {
		return p.Name
	}
	return p.Name + " …" + p.KeyLast4
}

const providerCols = `id, name, dialect, base_url, key_cipher, key_nonce, key_last4, proxy_url,
	models, priority, disabled, created_at, updated_at`

type providerRow struct {
	Provider
	cipher, nonce []byte
}

func scanProvider(sc interface{ Scan(...any) error }) (providerRow, error) {
	var r providerRow
	var models string
	var disabled int
	if err := sc.Scan(&r.ID, &r.Name, &r.Dialect, &r.BaseURL, &r.cipher, &r.nonce, &r.KeyLast4,
		&r.ProxyURL, &models, &r.Priority, &disabled, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return r, err
	}
	r.Disabled = disabled == 1
	r.HasKey = len(r.cipher) > 0
	if err := json.Unmarshal([]byte(models), &r.Models); err != nil {
		r.Error = "danh sách model hỏng: " + err.Error()
	}
	return r, nil
}

func (s *Service) provider(id string) (Provider, error) {
	r, err := scanProvider(s.DB.SQL().QueryRow(`SELECT `+providerCols+` FROM embed_providers WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Provider{}, invalid("không có nguồn %s", id)
	}
	return r.Provider, err
}

func (s *Service) providerRows() ([]providerRow, error) {
	rows, err := s.DB.SQL().Query(`SELECT ` + providerCols + ` FROM embed_providers ORDER BY name, id`)
	if err != nil {
		return nil, fmt.Errorf("đọc nguồn riêng: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []providerRow
	for rows.Next() {
		r, err := scanProvider(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Providers trả mọi nguồn riêng, không kèm khoá. Nguồn có khoá mà khoá mã hoá
// hiện tại không giải được thì mang Error, để trang nói lý do nó không chạy.
func (s *Service) Providers() ([]Provider, error) {
	rows, err := s.providerRows()
	if err != nil {
		return nil, err
	}
	out := make([]Provider, 0, len(rows))
	for _, r := range rows {
		if r.HasKey && r.Error == "" {
			if _, errKey := crypto.DecryptKey(r.cipher, r.nonce, s.Secret); errKey != nil {
				r.Error = "khoá mã hoá của plugin không giải được khoá của nguồn này"
			}
		}
		out = append(out, r.Provider)
	}
	return out, nil
}

// ownSources đọc mọi nguồn riêng đang bật, đã giải khoá, ở dạng credential mà
// đường gọi dùng. Kết quả giữ trong bộ nhớ tới lần lưu hay xoá kế tiếp: đường
// request không giải mã ở mỗi lượt gọi.
func (s *Service) ownSources() ([]source, error) {
	s.mu.Lock()
	if s.ownOK {
		out := s.own
		s.mu.Unlock()
		return out, nil
	}
	s.mu.Unlock()
	rows, err := s.providerRows()
	if err != nil {
		return nil, err
	}
	var out []source
	for _, r := range rows {
		if r.Disabled || r.Error != "" {
			continue
		}
		key := ""
		if r.HasKey {
			var errKey error
			if key, errKey = crypto.DecryptKey(r.cipher, r.nonce, s.Secret); errKey != nil {
				continue
			}
		}
		out = append(out, source{
			ConfigCredential: catalog.ConfigCredential{
				ID: r.ID, Provider: OwnProvider, Kind: OwnProvider,
				BaseURL: r.BaseURL, ProxyURL: r.ProxyURL, Priority: r.Priority,
				Models: r.Models, APIKey: key,
			},
			Dialect: r.Dialect, Own: true,
		})
	}
	s.mu.Lock()
	s.own, s.ownOK = out, true
	s.mu.Unlock()
	return out, nil
}

// OwnServes nói có nguồn riêng đang bật nào khai model này không, so tên không
// phân biệt chữ hoa như danh sách model của máy chủ. Cổng nhận hỏi nó, vì
// model của nguồn riêng không bao giờ có trong /v1/models của CPA: thiếu phép
// hỏi này thì khách gọi voyage-4 của nguồn Voyage bị trả model_not_served
// (đo ngày 2026-11-23 trên bản sao dữ liệu thật).
func (s *Service) OwnServes(model string) bool {
	name := strings.ToLower(strings.TrimSpace(model))
	if name == "" || s == nil || s.DB == nil {
		return false
	}
	inTargets := map[[2]string]bool{}
	okOwn := map[[2]string]bool{}
	if trows, err := s.DB.SQL().Query(`
		SELECT credential_id, model, enabled, state
		  FROM embed_targets
		 WHERE credential_id LIKE 'mkp-embed:%'`); err == nil {
		for trows.Next() {
			var credID, m, st string
			var en int
			if trows.Scan(&credID, &m, &en, &st) != nil {
				continue
			}
			k := [2]string{credID, strings.ToLower(m)}
			inTargets[k] = true
			if en == 1 && (st == StateOK || st == StatePending) {
				okOwn[k] = true
			}
		}
		_ = trows.Close()
	}
	own, err := s.ownSources()
	if err != nil {
		return false
	}
	for _, c := range own {
		for _, m := range c.Models {
			exposed := strings.ToLower(m.Exposed())
			if exposed != name {
				continue
			}
			k := [2]string{c.ID, exposed}
			if inTargets[k] {
				if okOwn[k] {
					return true
				}
				continue
			}
			return true
		}
	}
	return false
}

// Serves trả lời (cóPhụcVụ, cóBằngChứng) cho cổng nhận của đường /v1/embeddings.
// Cặp đã có hàng trong embed_targets phải tôn trọng enabled=1 và state IN ('ok','pending');
// nguồn riêng vừa lưu chưa kịp quét được dự phòng tiền-quét khi chưa có hàng trong bảng.
func (s *Service) Serves(model string) (bool, bool) {
	name := strings.ToLower(strings.TrimSpace(model))
	if name == "" || s == nil || s.DB == nil {
		return true, false
	}
	list, _, errSrc := s.sources()
	if errSrc != nil {
		return true, false
	}
	byID := make(map[string]source, len(list))
	for _, c := range list {
		if !c.Disabled {
			byID[c.ID] = c
		}
	}
	rows, err := s.DB.SQL().Query(`
		SELECT credential_id, model, enabled, state
		  FROM embed_targets
		 WHERE dialect <> ''`)
	if err != nil {
		return true, false
	}
	inTargets := map[[2]string]bool{}
	seenAny := 0
	matched := false
	for rows.Next() {
		var credID, m, st string
		var en int
		if rows.Scan(&credID, &m, &en, &st) != nil {
			continue
		}
		inTargets[[2]string{credID, strings.ToLower(m)}] = true
		c, ok := byID[credID]
		if !ok {
			continue
		}
		seenAny++
		if en != 1 || (st != StateOK && st != StatePending) {
			continue
		}
		if strings.EqualFold(m, name) || (c.Prefix != "" && strings.EqualFold(strings.TrimSpace(c.Prefix)+"/"+m, name)) {
			matched = true
		}
	}
	_ = rows.Close()
	if matched {
		return true, true
	}
	for _, c := range list {
		if !c.Own || c.Disabled {
			continue
		}
		for _, m := range c.Models {
			exposed := strings.ToLower(m.Exposed())
			if exposed != name {
				continue
			}
			if !inTargets[[2]string{c.ID, exposed}] {
				return true, true
			}
		}
	}
	if seenAny == 0 && len(inTargets) == 0 {
		// Chưa quét xong lần đầu và cũng không có nguồn riêng nào khai model này.
		own, _ := s.ownSources()
		if len(own) == 0 {
			return true, false
		}
	}
	return false, true
}

func (s *Service) forgetOwn() {
	s.mu.Lock()
	s.own, s.ownOK = nil, false
	s.mu.Unlock()
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
