package rerank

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

const OwnProvider = "mkp-rerank"

var ErrInvalid = errors.New("dữ liệu không hợp lệ")

// Provider là một nguồn rerank riêng hiển thị trên trang quản trị (không lộ khoá).
type Provider struct {
	ID           string                `json:"id"`
	Name         string                `json:"name"`
	Dialect      string                `json:"dialect"`
	BaseURL      string                `json:"base_url"`
	KeyFrom      string                `json:"key_from"`
	KeyFromLabel string                `json:"key_from_label"`
	ProxyURL     string                `json:"proxy_url"`
	KeyLast4     string                `json:"key_last4"`
	HasKey       bool                  `json:"has_key"`
	Models       []catalog.ConfigModel `json:"models"`
	Priority     int                   `json:"priority"`
	Disabled     bool                  `json:"disabled"`
	CreatedAt    int64                 `json:"created_at"`
	UpdatedAt    int64                 `json:"updated_at"`
	Error        string                `json:"error,omitempty"`
}

// BorrowableKey là một khoá sẵn có (nguồn Embeddings hoặc credential CPA) mà
// nguồn rerank có thể mượn lại qua key_from thay vì nhập trùng.
type BorrowableKey struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Kind     string `json:"kind"`
	BaseURL  string `json:"base_url"`
	KeyLast4 string `json:"key_last4"`
}

// ProviderInput là dữ liệu người vận hành gửi để thêm hoặc sửa nguồn rerank riêng.
type ProviderInput struct {
	ID       string                `json:"id"`
	Name     string                `json:"name"`
	Dialect  string                `json:"dialect"`
	BaseURL  string                `json:"base_url"`
	KeyFrom  string                `json:"key_from"`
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

func (in *ProviderInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Dialect = strings.TrimSpace(in.Dialect)
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	in.KeyFrom = strings.TrimSpace(in.KeyFrom)
	in.ProxyURL = strings.TrimSpace(in.ProxyURL)
	in.APIKey = strings.TrimSpace(in.APIKey)
	if in.Name == "" || len([]rune(in.Name)) > 60 {
		return invalid("tên gọi phải có, tối đa 60 ký tự")
	}
	if in.Dialect == "" {
		in.Dialect = DialectOpenAI
	}
	switch in.Dialect {
	case DialectOpenAI, DialectCohere, DialectVoyage, DialectTEI:
	default:
		return invalid("giao thức phải là openai, cohere, voyage hoặc tei")
	}
	if in.BaseURL == "" {
		return invalid("cần địa chỉ gốc (base URL), ví dụ https://api.cohere.com hoặc https://api.jina.ai/v1")
	}
	for _, raw := range []string{in.BaseURL, in.ProxyURL} {
		if raw == "" {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return invalid("địa chỉ không hợp lệ: %s", raw)
		}
	}
	var clean []catalog.ConfigModel
	seen := map[string]bool{}
	for _, m := range in.Models {
		m.Name = strings.TrimSpace(m.Name)
		m.Alias = strings.TrimSpace(m.Alias)
		if m.Name == "" {
			continue
		}
		k := strings.ToLower(m.Exposed())
		if seen[k] {
			continue
		}
		seen[k] = true
		clean = append(clean, m)
	}
	if len(clean) == 0 {
		return invalid("cần khai ít nhất một model rerank")
	}
	in.Models = clean
	return nil
}

func newProviderID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return OwnProvider + ":" + hex.EncodeToString(b[:])
}

func ownLabel(p Provider) string {
	if p.KeyLast4 == "" {
		return p.Name
	}
	return p.Name + " …" + p.KeyLast4
}

func (s *Service) lookupEmbedKey(id string) (name, last4 string, cipher, nonce []byte, ok bool, err error) {
	err = s.DB.SQL().QueryRow(`
		SELECT name, key_last4, key_cipher, key_nonce
		  FROM embed_providers WHERE id = ?`, id).Scan(&name, &last4, &cipher, &nonce)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil, nil, false, nil
	}
	if err != nil {
		return "", "", nil, nil, false, err
	}
	return name, last4, cipher, nonce, true, nil
}

// SaveProvider thêm mới hoặc cập nhật một nguồn rerank riêng.
func (s *Service) SaveProvider(in ProviderInput) (Provider, error) {
	if err := in.normalize(); err != nil {
		return Provider{}, err
	}
	modelsJSON, err := json.Marshal(in.Models)
	if err != nil {
		return Provider{}, err
	}

	var cipher, nonce []byte
	last4 := ""
	if in.KeyFrom != "" {
		// Mượn khoá: luôn xoá bản mã cục bộ để không giữ bản sao dư thừa.
		if strings.HasPrefix(in.KeyFrom, "mkp-embed:") {
			_, eLast4, eCipher, _, ok, errLook := s.lookupEmbedKey(in.KeyFrom)
			if errLook != nil {
				return Provider{}, fmt.Errorf("kiểm nguồn Embeddings %s: %w", in.KeyFrom, errLook)
			}
			if !ok {
				return Provider{}, invalid("không thấy nguồn Embeddings %s để mượn khoá", in.KeyFrom)
			}
			if len(eCipher) == 0 {
				return Provider{}, invalid("nguồn Embeddings %s không có khoá để mượn", in.KeyFrom)
			}
			last4 = eLast4
		} else {
			host, errHost := s.credentials()
			if errHost == nil {
				found := false
				for _, c := range host.Credentials {
					if c.ID == in.KeyFrom {
						found = true
						last4 = crypto.Last4(c.APIKey)
						break
					}
				}
				if !found {
					return Provider{}, invalid("config.yaml không có credential %s để mượn khoá", in.KeyFrom)
				}
			}
		}
	} else if in.APIKey != "" {
		if len(s.Secret) != 32 {
			return Provider{}, fmt.Errorf("khoá mã hoá của plugin không dùng được, không lưu được khoá nhà cung cấp")
		}
		if cipher, nonce, err = crypto.EncryptKey(in.APIKey, s.Secret); err != nil {
			return Provider{}, fmt.Errorf("mã hoá khoá: %w", err)
		}
		last4 = crypto.Last4(in.APIKey)
	}

	now := store.Now()
	if in.ID == "" {
		in.ID = newProviderID()
		if _, err := s.DB.SQL().Exec(`
			INSERT INTO rerank_providers (id, name, dialect, base_url, key_from, key_cipher, key_nonce, key_last4,
				proxy_url, models, priority, disabled, created_at, updated_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			in.ID, in.Name, in.Dialect, in.BaseURL, in.KeyFrom, cipher, nonce, last4, in.ProxyURL,
			string(modelsJSON), in.Priority, boolInt(in.Disabled), now, now); err != nil {
			return Provider{}, fmt.Errorf("thêm nguồn rerank: %w", err)
		}
	} else {
		keyCols := ""
		args := []any{in.Name, in.Dialect, in.BaseURL, in.KeyFrom, in.ProxyURL, string(modelsJSON),
			in.Priority, boolInt(in.Disabled), now}
		switch {
		case in.KeyFrom != "":
			keyCols = ", key_cipher = NULL, key_nonce = NULL, key_last4 = ?"
			args = append(args, last4)
		case in.APIKey != "":
			keyCols = ", key_cipher = ?, key_nonce = ?, key_last4 = ?"
			args = append(args, cipher, nonce, last4)
		case in.ClearKey:
			keyCols = ", key_cipher = NULL, key_nonce = NULL, key_last4 = ''"
		}
		args = append(args, in.ID)
		res, err := s.DB.SQL().Exec(`
			UPDATE rerank_providers SET name = ?, dialect = ?, base_url = ?, key_from = ?, proxy_url = ?,
				models = ?, priority = ?, disabled = ?, updated_at = ?`+keyCols+` WHERE id = ?`, args...)
		if err != nil {
			return Provider{}, fmt.Errorf("sửa nguồn rerank: %w", err)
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

// DeleteProvider xoá một nguồn rerank riêng.
func (s *Service) DeleteProvider(id string) error {
	res, err := s.DB.SQL().Exec(`DELETE FROM rerank_providers WHERE id = ?`, id)
	if err != nil {
		return fmt.Errorf("xoá nguồn rerank: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return invalid("không có nguồn %s", id)
	}
	s.forgetOwn()
	return catalog.RemoveOwn(s.DB, id)
}

const providerCols = `id, name, dialect, base_url, key_from, key_cipher, key_nonce, key_last4, proxy_url,
	models, priority, disabled, created_at, updated_at`

type providerRow struct {
	Provider
	cipher, nonce []byte
}

func scanProvider(sc interface{ Scan(...any) error }) (providerRow, error) {
	var r providerRow
	var models string
	var disabled int
	if err := sc.Scan(&r.ID, &r.Name, &r.Dialect, &r.BaseURL, &r.KeyFrom, &r.cipher, &r.nonce, &r.KeyLast4,
		&r.ProxyURL, &models, &r.Priority, &disabled, &r.CreatedAt, &r.UpdatedAt); err != nil {
		return r, err
	}
	r.Disabled = disabled == 1
	r.HasKey = len(r.cipher) > 0 || r.KeyFrom != ""
	if err := json.Unmarshal([]byte(models), &r.Models); err != nil {
		r.Error = "danh sách model hỏng: " + err.Error()
	}
	return r, nil
}

func (s *Service) provider(id string) (Provider, error) {
	r, err := scanProvider(s.DB.SQL().QueryRow(`SELECT `+providerCols+` FROM rerank_providers WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Provider{}, invalid("không có nguồn %s", id)
	}
	return r.Provider, err
}

func (s *Service) providerRows() ([]providerRow, error) {
	rows, err := s.DB.SQL().Query(`SELECT ` + providerCols + ` FROM rerank_providers ORDER BY name, id`)
	if err != nil {
		return nil, fmt.Errorf("đọc nguồn rerank riêng: %w", err)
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

func (s *Service) resolveKey(r providerRow, hostCreds []catalog.ConfigCredential) (key, fromLabel, errMsg string) {
	if r.KeyFrom != "" {
		if strings.HasPrefix(r.KeyFrom, "mkp-embed:") {
			name, last4, c, n, ok, err := s.lookupEmbedKey(r.KeyFrom)
			if err != nil {
				return "", "", "không đọc được nguồn Embeddings mượn khoá"
			}
			if !ok {
				return "", "", "nguồn Embeddings mượn khoá không còn tồn tại"
			}
			fromLabel = name
			if last4 != "" {
				fromLabel += " …" + last4
			}
			if len(c) == 0 {
				return "", fromLabel, "nguồn Embeddings mượn khoá không có khoá"
			}
			plain, errDec := crypto.DecryptKey(c, n, s.Secret)
			if errDec != nil {
				return "", fromLabel, "khoá mã hoá không giải được khoá nguồn Embeddings đang mượn"
			}
			return plain, fromLabel, ""
		}
		labels := s.accountLabels()
		for _, hc := range hostCreds {
			if hc.ID == r.KeyFrom {
				lbl := labels[hc.ID]
				if lbl == "" {
					lbl = cpaLabel(hc)
				}
				return hc.APIKey, lbl, ""
			}
		}
		return "", "", "credential CPA mượn khoá không còn trong config.yaml"
	}
	if len(r.cipher) == 0 {
		return "", "", ""
	}
	plain, errDec := crypto.DecryptKey(r.cipher, r.nonce, s.Secret)
	if errDec != nil {
		return "", "", "khoá mã hoá của plugin không giải được khoá của nguồn này"
	}
	return plain, "", ""
}

// Providers trả danh sách mọi nguồn rerank riêng (không kèm bản rõ khoá).
func (s *Service) Providers() ([]Provider, error) {
	rows, err := s.providerRows()
	if err != nil {
		return nil, err
	}
	host, _ := s.credentials()
	out := make([]Provider, 0, len(rows))
	for _, r := range rows {
		if r.Error == "" {
			_, fromLbl, errMsg := s.resolveKey(r, host.Credentials)
			r.KeyFromLabel = fromLbl
			if errMsg != "" {
				r.Error = errMsg
			}
		}
		out = append(out, r.Provider)
	}
	return out, nil
}

// BorrowableKeys liệt kê các nguồn có sẵn khoá (Embeddings và CPA) để UI gợi ý mượn khoá.
func (s *Service) BorrowableKeys() []BorrowableKey {
	var out []BorrowableKey
	if rows, err := s.DB.SQL().Query(`
		SELECT id, name, base_url, key_last4
		  FROM embed_providers
		 WHERE disabled = 0 AND key_cipher IS NOT NULL AND length(key_cipher) > 0
		 ORDER BY name, id`); err == nil {
		for rows.Next() {
			var id, name, base, last4 string
			if rows.Scan(&id, &name, &base, &last4) == nil {
				lbl := name
				if last4 != "" {
					lbl += " …" + last4
				}
				out = append(out, BorrowableKey{ID: id, Label: lbl, Kind: "mkp-embed", BaseURL: base, KeyLast4: last4})
			}
		}
		_ = rows.Close()
	}
	if host, err := s.credentials(); err == nil {
		labels := s.accountLabels()
		for _, c := range host.Credentials {
			if c.Disabled || strings.TrimSpace(c.APIKey) == "" {
				continue
			}
			lbl := labels[c.ID]
			if lbl == "" {
				lbl = cpaLabel(c)
			}
			out = append(out, BorrowableKey{
				ID: c.ID, Label: lbl, Kind: c.Kind, BaseURL: c.BaseURL, KeyLast4: crypto.Last4(c.APIKey),
			})
		}
	}
	return out
}

func (s *Service) ownSources(hostCreds []catalog.ConfigCredential) ([]source, error) {
	rows, err := s.providerRows()
	if err != nil {
		return nil, err
	}
	var out []source
	for _, r := range rows {
		if r.Disabled || r.Error != "" {
			continue
		}
		key, _, errMsg := s.resolveKey(r, hostCreds)
		if errMsg != "" {
			continue
		}
		out = append(out, source{
			ConfigCredential: catalog.ConfigCredential{
				ID: r.ID, Provider: OwnProvider, Kind: OwnProvider,
				BaseURL: r.BaseURL, ProxyURL: r.ProxyURL, Priority: r.Priority,
				Models: r.Models, APIKey: key,
			},
			Dialect: r.Dialect,
			Own:     true,
		})
	}
	return out, nil
}

// OwnServes kiểm xem có nguồn rerank riêng đang bật nào phục vụ model này không.
// Nếu cặp đã có hàng trong rerank_targets thì bắt buộc tôn trọng enabled=1 và
// state IN ('ok','pending'); chỉ dùng dự phòng tiền-quét khi cặp chưa có hàng.
func (s *Service) OwnServes(model string) bool {
	name := strings.ToLower(strings.TrimSpace(model))
	if name == "" || s == nil || s.DB == nil {
		return false
	}
	inTargets := map[[2]string]bool{}
	okOwn := map[[2]string]bool{}
	if trows, err := s.DB.SQL().Query(`
		SELECT credential_id, model, enabled, state
		  FROM rerank_targets
		 WHERE credential_id LIKE 'mkp-rerank:%'`); err == nil {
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
	rows, err := s.providerRows()
	if err != nil {
		return false
	}
	for _, r := range rows {
		if r.Disabled || r.Error != "" {
			continue
		}
		for _, m := range r.Models {
			exposed := strings.ToLower(m.Exposed())
			if exposed != name {
				continue
			}
			k := [2]string{r.ID, exposed}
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

// Serves trả lời (cóPhụcVụ, cóBằngChứng) cho cổng nhận của đường /v1/rerank và /v2/rerank.
// Cặp đã có trong rerank_targets phải có enabled=1 và state IN ('ok','pending');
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
		  FROM rerank_targets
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
	// Dự phòng tiền-quét cho nguồn riêng đang bật mà cặp chưa có trong rerank_targets.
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
		if prs, _ := s.providerRows(); len(prs) == 0 {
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

func cpaLabel(c catalog.ConfigCredential) string {
	name := strings.TrimSpace(c.Provider)
	if name == "" {
		name = c.ID
	}
	if l4 := crypto.Last4(c.APIKey); l4 != "" {
		return name + " …" + l4
	}
	return name
}

func (s *Service) accountLabels() map[string]string {
	out := map[string]string{}
	if s == nil || s.DB == nil {
		return out
	}
	rows, err := s.DB.SQL().Query(`SELECT id, COALESCE(label, '') FROM upstream_accounts`)
	if err != nil {
		return out
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, lbl string
		if rows.Scan(&id, &lbl) == nil && lbl != "" {
			out[id] = lbl
		}
	}
	return out
}
