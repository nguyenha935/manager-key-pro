package extraprov

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ValidKind báo loại đường API bổ sung có nằm trong danh sách bốn đường chuẩn không.
func ValidKind(kind string) bool {
	switch kind {
	case KindEmbed, KindRerank, KindLive, KindSystemOne:
		return true
	default:
		return false
	}
}

// SourceProvider đổi mã nguồn "mkp-<kind>:<hex12>" thành tên nhà cung cấp chuẩn
// "mkp-<kind>-<hex12>" (Phương án 6B).
func SourceProvider(id string) string {
	if prov, ok := plans.ProviderFromOwnAuthID(id); ok {
		return prov
	}
	return strings.Replace(strings.TrimSpace(id), ":", "-", 1)
}

func randomHex(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// NewSourceID sinh mã nguồn mới "mkp-<kind>:<12 hex>".
func NewSourceID(kind string) (string, error) {
	h, err := randomHex(6)
	if err != nil {
		return "", fmt.Errorf("sinh mã nguồn: %w", err)
	}
	return "mkp-" + kind + ":" + h, nil
}

// NewSubKeyID sinh mã khoá phụ "<sourceID>:<6 hex>" (không chứa '#').
func NewSubKeyID(sourceID string) (string, error) {
	h, err := randomHex(3)
	if err != nil {
		return "", fmt.Errorf("sinh mã khoá phụ: %w", err)
	}
	return sourceID + ":" + h, nil
}

// VirtualBorrowID sinh mã định danh tất định "<sourceID>:bm-<6 hex>" cho khoá
// mượn khi nguồn riêng có từ hai khoá hiệu lực trở lên. Tiền tố ":bm-" tách
// biệt hoàn toàn khỏi NewSubKeyID ("<sourceID>:<6 hex>") để plans và usage nhận
// diện chính xác khoá mượn mà không ăn lan sang khoá riêng phụ cùng nguồn.
func VirtualBorrowID(sourceID, borrowedID string) string {
	sum := sha256.Sum256([]byte(sourceID + "\x00" + borrowedID))
	return sourceID + ":bm-" + hex.EncodeToString(sum[:3])
}

// Last4 lấy tối đa bốn ký tự cuối của khoá để nhận diện mà không lộ bí mật.
func Last4(key string) string {
	r := []rune(strings.TrimSpace(key))
	if len(r) == 0 {
		return ""
	}
	if len(r) <= 4 {
		return string(r)
	}
	return string(r[len(r)-4:])
}

// MaskKey che khoá theo đúng khuôn panel CPA (2 đầu + 6 sao + 2 cuối).
func MaskKey(key string) string {
	r := []rune(strings.TrimSpace(key))
	if len(r) == 0 {
		return ""
	}
	n := 2
	if len(r) < 4 {
		n = 1
	}
	return string(r[:n]) + strings.Repeat("*", 10-2*n) + string(r[len(r)-n:])
}

// CleanHeaders bỏ khoá rỗng, bỏ giá trị bắt đầu bằng ký tự đô-la (biến môi
// trường CPA chưa expand), và trả bản sao mới không chia sẻ map.
func CleanHeaders(in map[string]string) map[string]string {
	if len(in) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "" || v == "" || strings.HasPrefix(v, "$") {
			continue
		}
		out[k] = v
	}
	return out
}

// ValidateModels chuẩn hoá danh sách model và kiểm chặt lỗi nhập:
// bỏ hàng hoàn toàn trống, từ chối bí danh thiếu tên model, từ chối trùng tên khách gọi.
func ValidateModels(in []catalog.ConfigModel, stripModelsPrefix bool) ([]catalog.ConfigModel, error) {
	seen := map[string]bool{}
	out := make([]catalog.ConfigModel, 0, len(in))
	for _, m := range in {
		m.Name = strings.TrimSpace(m.Name)
		if stripModelsPrefix {
			m.Name = strings.TrimPrefix(m.Name, "models/")
		}
		m.Alias = strings.TrimSpace(m.Alias)
		if m.Name == "" {
			if m.Alias != "" {
				return nil, fmt.Errorf("%w: bí danh %q chưa có tên model đi kèm", ErrInvalid, m.Alias)
			}
			continue
		}
		k := strings.ToLower(m.Exposed())
		if seen[k] {
			return nil, fmt.Errorf("%w: tên khách gọi %q trùng", ErrInvalid, m.Exposed())
		}
		seen[k] = true
		out = append(out, m)
	}
	return out, nil
}

// NormalizeModels bỏ rỗng và bỏ trùng tên exposed (không phân biệt hoa thường).
func NormalizeModels(in []catalog.ConfigModel) []catalog.ConfigModel {
	if len(in) == 0 {
		return []catalog.ConfigModel{}
	}
	out := make([]catalog.ConfigModel, 0, len(in))
	seen := map[string]bool{}
	for _, m := range in {
		m.Name = strings.TrimSpace(m.Name)
		m.Alias = strings.TrimSpace(m.Alias)
		if m.Name == "" {
			continue
		}
		exp := strings.ToLower(m.Exposed())
		if exp == "" || seen[exp] {
			continue
		}
		seen[exp] = true
		out = append(out, m)
	}
	return out
}

// NormalizeStrings bỏ rỗng và bỏ trùng giữ nguyên thứ tự.
func NormalizeStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func validateHTTPURL(raw, field string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%w: %s phải là địa chỉ http(s) hợp lệ", ErrInvalid, field)
	}
	return strings.TrimRight(raw, "/"), nil
}

// validateKeyBase kiểm địa chỉ riêng của một khoá. Địa chỉ Workers AI quy về
// gốc ".../accounts/<id>/ai" (gốc của từng loại API dựng lúc gọi, xem ForKind)
// và phải có Account ID đủ 32 ký tự.
func validateKeyBase(raw string) (string, error) {
	base, err := validateHTTPURL(raw, "địa chỉ riêng của khoá")
	if err != nil || base == "" {
		return base, err
	}
	if p, ok := ProfileForBase(base); ok && len(p.BaseTemplates) > 0 {
		root := CloudflareAPIRoot(base)
		if root == "" || !accountBaseRe.MatchString(root) {
			return "", fmt.Errorf("%w: khoá %s phải có Account ID 32 ký tự (dạng %s)", ErrInvalid, p.Label, CloudflareAccountTemplate)
		}
		return root, nil
	}
	return base, nil
}

func validateProxyURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%w: proxy_url không hợp lệ", ErrInvalid)
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
		return raw, nil
	default:
		return "", fmt.Errorf("%w: proxy_url phải dùng http, https hoặc socks5", ErrInvalid)
	}
}

// LegacyKeyFromToRef quy đổi một chuỗi key_from kiểu cũ thành một borrow_ref chuẩn.
func LegacyKeyFromToRef(db *store.DB, keyFrom string) string {
	keyFrom = strings.TrimSpace(keyFrom)
	if keyFrom == "" {
		return ""
	}
	if prov, ok := plans.ProviderFromOwnAuthID(keyFrom); ok {
		if strings.Count(keyFrom, ":") == 1 {
			return prov
		}
		return prov + ":" + keyFrom
	}
	if _, _, ok := plans.OwnProviderSourceID(keyFrom); ok {
		return keyFrom
	}
	if db != nil {
		var prov string
		if err := db.SQL().QueryRow(`SELECT COALESCE(provider, '') FROM upstream_accounts WHERE id = ?`, keyFrom).Scan(&prov); err == nil && strings.TrimSpace(prov) != "" {
			return strings.TrimSpace(prov) + ":" + keyFrom
		}
	}
	if strings.HasPrefix(keyFrom, "openai-compatibility:") {
		rest := strings.TrimPrefix(keyFrom, "openai-compatibility:")
		name := rest
		if i := strings.IndexByte(rest, ':'); i >= 0 {
			name = rest[:i]
		}
		name = strings.ToLower(strings.TrimSpace(name))
		prov := "openai-compatibility"
		if name != "" && name != "openai-compatibility" {
			if strings.HasPrefix(name, "openai-compatible-") {
				prov = name
			} else {
				prov = "openai-compatible-" + name
			}
		}
		return prov + ":" + keyFrom
	}
	if strings.HasPrefix(keyFrom, "gemini-interactions:apikey:") {
		return "interactions:" + keyFrom
	}
	if i := strings.IndexByte(keyFrom, ':'); i > 0 {
		first := keyFrom[:i]
		if first == "gemini" || first == "claude" || first == "codex" || first == "xai" || first == "vertex" {
			if strings.HasPrefix(keyFrom[i+1:], "apikey:") {
				return first + ":" + keyFrom
			}
		}
	}
	return keyFrom
}

// borrowRefToLegacyKeyFrom dựng chuỗi key_from tương thích ngược cho UI cũ.
func borrowRefToLegacyKeyFrom(refs []string) string {
	if len(refs) == 0 {
		return ""
	}
	ref := strings.TrimSpace(refs[0])
	if _, srcID, ok := plans.OwnProviderSourceID(ref); ok {
		return srcID
	}
	_, credID := plans.SplitRef(ref)
	if credID != "" {
		return credID
	}
	return ref
}

// SaveSource thêm mới hoặc cập nhật một nguồn riêng và toàn bộ khoá riêng của nó
// trong một giao dịch, đồng thời đồng bộ danh mục upstream_accounts.
func SaveSource(db *store.DB, secret []byte, kind string, in SourceInput, opts SaveOptions) (Source, error) {
	if db == nil {
		return Source{}, fmt.Errorf("chưa có kết nối cơ sở dữ liệu")
	}
	if !ValidKind(kind) {
		return Source{}, fmt.Errorf("%w: loại đường lạ %q", ErrInvalid, kind)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Source{}, fmt.Errorf("%w: thiếu tên nguồn", ErrInvalid)
	}
	proxyURL, errProxy := validateProxyURL(in.ProxyURL)
	if errProxy != nil {
		return Source{}, errProxy
	}
	prefix := strings.Trim(strings.TrimSpace(in.Prefix), "/")
	if strings.ContainsAny(prefix, " \t\r\n") {
		return Source{}, fmt.Errorf("%w: prefix không được chứa khoảng trắng", ErrInvalid)
	}

	headers := CleanHeaders(in.Headers)
	models := NormalizeModels(in.Models)
	excluded := NormalizeStrings(in.Excluded)

	borrowRefs := NormalizeStrings(in.BorrowRefs)
	legacyKeyFrom := strings.TrimSpace(in.KeyFrom)
	if len(borrowRefs) == 0 && legacyKeyFrom != "" {
		if converted := LegacyKeyFromToRef(db, legacyKeyFrom); converted != "" {
			borrowRefs = []string{converted}
		}
	}

	id := strings.TrimSpace(in.ID)
	isNew := id == ""
	if isNew {
		var errID error
		id, errID = NewSourceID(kind)
		if errID != nil {
			return Source{}, errID
		}
	} else if !strings.HasPrefix(id, "mkp-"+kind+":") {
		return Source{}, fmt.Errorf("%w: mã nguồn %q không thuộc loại %s", ErrInvalid, id, kind)
	}
	prov := SourceProvider(id)

	// Chống tự mượn chính mình.
	for _, ref := range borrowRefs {
		rProv, rCred := plans.SplitRef(ref)
		if strings.EqualFold(rProv, prov) || strings.EqualFold(rCred, id) || strings.EqualFold(ref, id) {
			return Source{}, fmt.Errorf("%w: nguồn không thể mượn khoá của chính mình", ErrInvalid)
		}
	}

	// Khoá mượn mang theo địa chỉ và khuôn của chủ nó: mọi khoá mượn phải chung
	// một nhóm, và nhóm ấy phải phục vụ được loại API này.
	var borrowEP *Endpoint
	if len(borrowRefs) > 0 {
		host := catalog.HostCredentials{}
		if opts.Host != nil {
			host = *opts.Host
		}
		mems, _ := resolveSourceMembers(db, secret, host, Source{ID: id, Kind: kind, BorrowRefs: borrowRefs}, map[string]bool{id: true})
		ep, ok, errB := BorrowedEndpoint(mems, kind)
		if errB != nil {
			return Source{}, errB
		}
		if ok {
			if !ep.Supports(kind) {
				return Source{}, fmt.Errorf("%w: khoá mượn (%s, %s) không phục vụ loại API này", ErrInvalid, ep.Profile.Label, ep.BaseURL)
			}
			borrowEP = &ep
		}
	}

	// Nguồn đang sửa mà khoá mượn của nó lúc này không đọc được (nguồn cho mượn đang
	// tắt, config.yaml hỏng) thì vẫn là nguồn gọi theo khoá mượn: không đòi địa chỉ
	// riêng, và không gán cho nó địa chỉ mặc định.
	byBorrow := borrowEP != nil || (!isNew && len(borrowRefs) > 0)

	dialect := strings.ToLower(strings.TrimSpace(in.Dialect))
	baseURL := strings.TrimSpace(in.BaseURL)
	if baseURL == "" && borrowEP != nil {
		// Để trống địa chỉ là gọi theo khoá mượn: khuôn cũng theo khoá mượn.
		if borrowEP.BaseURL == "" {
			return Source{}, fmt.Errorf("%w: khoá mượn không có địa chỉ chung, hãy điền Base URL", ErrInvalid)
		}
		if d := borrowEP.Dialect(kind); d != "" {
			dialect = d
		}
	}
	if dialect == "" {
		dialect = opts.DefaultDialect
	}
	if len(opts.AllowedDialects) > 0 && !slices.Contains(opts.AllowedDialects, dialect) {
		return Source{}, fmt.Errorf("%w: giao thức %q không được hỗ trợ", ErrInvalid, dialect)
	}
	if baseURL == "" && !byBorrow {
		baseURL = opts.DefaultBaseURL
	}
	if opts.RequireBaseURL && baseURL == "" && !byBorrow {
		return Source{}, fmt.Errorf("%w: thiếu base_url", ErrInvalid)
	}
	var errURL error
	baseURL, errURL = validateHTTPURL(baseURL, "base_url")
	if errURL != nil {
		return Source{}, errURL
	}
	if err := checkAccountBase(kind, baseURL); err != nil {
		return Source{}, err
	}
	shownBase := baseURL
	if shownBase == "" && borrowEP != nil {
		shownBase = borrowEP.BaseURL
	}

	headersJSON, _ := json.Marshal(headers)
	modelsJSON, _ := json.Marshal(models)
	excludedJSON, _ := json.Marshal(excluded)
	borrowJSON, _ := json.Marshal(borrowRefs)
	now := store.Now()

	type preparedKey struct {
		id        string
		seq       int
		label     string
		keepOld   bool
		cipher    []byte
		nonce     []byte
		last4     string
		proxyURL  string
		baseURL   string
		disabled  int
		createdAt int64
		// plain là khoá rõ, chỉ để kiểm trước khi ghi; không bao giờ lưu.
		plain string
	}

	var removedKeyIDs []string
	var finalKeys []KeyView

	errTx := db.Tx(func(tx *sql.Tx) error {
		var createdAt int64 = now
		var oldBase string
		if !isNew {
			if err := tx.QueryRow(`SELECT created_at, base_url FROM extra_sources WHERE id = ? AND kind = ?`, id, kind).Scan(&createdAt, &oldBase); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return store.ErrNotFound
				}
				return fmt.Errorf("tìm nguồn %s: %w", id, err)
			}
		}

		type oldKey struct {
			id        string
			cipher    []byte
			nonce     []byte
			last4     string
			createdAt int64
		}
		oldMap := map[string]oldKey{}
		var oldIDs []string
		if !isNew {
			rows, err := tx.Query(`SELECT id, key_cipher, key_nonce, key_last4, created_at FROM extra_source_keys WHERE source_id = ?`, id)
			if err != nil {
				return fmt.Errorf("đọc khoá cũ của nguồn %s: %w", id, err)
			}
			for rows.Next() {
				var ok oldKey
				if err := rows.Scan(&ok.id, &ok.cipher, &ok.nonce, &ok.last4, &ok.createdAt); err != nil {
					_ = rows.Close()
					return err
				}
				oldMap[ok.id] = ok
				oldIDs = append(oldIDs, ok.id)
			}
			_ = rows.Close()
		}

		var toWrite []preparedKey
		replaceKeys := false

		if in.Keys != nil {
			replaceKeys = true
			usedIDs := map[string]bool{}
			for _, ki := range in.Keys {
				if kid := strings.TrimSpace(ki.ID); kid != "" {
					usedIDs[kid] = true
				}
			}
			for idx, ki := range in.Keys {
				kProxy, errKP := validateProxyURL(ki.ProxyURL)
				if errKP != nil {
					return errKP
				}
				kBase, errKB := validateKeyBase(ki.BaseURL)
				if errKB != nil {
					return errKB
				}
				kid := strings.TrimSpace(ki.ID)
				plain := strings.TrimSpace(ki.APIKey)
				if kid == "" {
					if idx == 0 && !usedIDs[id] {
						// Khoá mới nhận lại mã của khoá đầu đã gỡ. Công tắc cũ là của khoá
						// cũ, không theo sang khoá này.
						kid = id
						if err := forgetSwitchTx(tx, kind, id, id); err != nil {
							return err
						}
					} else {
						var errSub error
						kid, errSub = NewSubKeyID(id)
						if errSub != nil {
							return errSub
						}
					}
					usedIDs[kid] = true
				} else if kid != id && !strings.HasPrefix(kid, id+":") {
					return fmt.Errorf("%w: mã khoá %q không thuộc nguồn %s", ErrInvalid, kid, id)
				}
				pk := preparedKey{
					id:        kid,
					seq:       idx,
					label:     strings.TrimSpace(ki.Label),
					proxyURL:  kProxy,
					baseURL:   kBase,
					disabled:  boolToInt(ki.Disabled),
					createdAt: now,
				}
				if plain != "" {
					if len(secret) == 0 {
						return fmt.Errorf("%w: thiếu khoá mã hoá encryption_key", ErrInvalid)
					}
					c, n, errEnc := crypto.EncryptKey(plain, secret)
					if errEnc != nil {
						return fmt.Errorf("mã hoá khoá nguồn: %w", errEnc)
					}
					pk.cipher = c
					pk.nonce = n
					pk.last4 = Last4(plain)
					pk.plain = plain
					if prev, ok := oldMap[kid]; ok {
						pk.createdAt = prev.createdAt
					}
				} else {
					prev, ok := oldMap[kid]
					if !ok {
						return fmt.Errorf("%w: thiếu api_key cho khoá mới", ErrInvalid)
					}
					pk.keepOld = true
					pk.cipher = prev.cipher
					pk.nonce = prev.nonce
					pk.last4 = prev.last4
					pk.createdAt = prev.createdAt
					if len(secret) > 0 {
						pk.plain, _ = crypto.DecryptKey(prev.cipher, prev.nonce, secret)
					}
				}
				toWrite = append(toWrite, pk)
			}
		} else {
			plain := strings.TrimSpace(in.APIKey)
			switch {
			case plain != "":
				replaceKeys = true
				if len(secret) == 0 {
					return fmt.Errorf("%w: thiếu khoá mã hoá encryption_key", ErrInvalid)
				}
				c, n, errEnc := crypto.EncryptKey(plain, secret)
				if errEnc != nil {
					return fmt.Errorf("mã hoá khoá nguồn: %w", errEnc)
				}
				toWrite = []preparedKey{{
					id: id, seq: 0, cipher: c, nonce: n, last4: Last4(plain), createdAt: now, plain: plain,
				}}
			case in.ClearKey || (legacyKeyFrom != "" && len(in.BorrowRefs) == 0):
				replaceKeys = true
				toWrite = nil
			}
		}

		// Khoá Cloudflare đang bật mà API key chính là Account ID của nó thì
		// không gọi được gì. Ô API key để trống là GIỮ khoá cũ, nên khoá cũ cũng
		// được kiểm: 2026-12-08 một khoá như thế lưu lại nhiều lần mà không ai
		// biết, vì lần lưu nào cũng "thành công".
		for i, pk := range toWrite {
			acct := cloudflareAccountOf(firstNonEmpty(pk.baseURL, baseURL))
			if pk.disabled != 0 || acct == "" || !strings.EqualFold(strings.TrimSpace(pk.plain), acct) {
				continue
			}
			if pk.keepOld {
				return fmt.Errorf("%w: khoá thứ %d đang lưu Account ID ở ô API key, không phải API token Cloudflare: dán API token vào ô API key của khoá này", ErrInvalid, i+1)
			}
			return fmt.Errorf("%w: khoá thứ %d: ô API key đang là Account ID, không phải API token Cloudflare", ErrInvalid, i+1)
		}

		activeKeys := 0
		if replaceKeys {
			for _, pk := range toWrite {
				if pk.disabled == 0 {
					activeKeys++
				}
			}
		} else {
			_ = tx.QueryRow(`SELECT COUNT(*) FROM extra_source_keys WHERE source_id = ? AND disabled = 0`, id).Scan(&activeKeys)
		}
		if opts.RequireKey && activeKeys == 0 && len(borrowRefs) == 0 {
			return fmt.Errorf("%w: nguồn này cần ít nhất một khoá riêng đang bật hoặc một nguồn mượn khoá", ErrInvalid)
		}
		// Nguồn dùng khuôn {account_id}: Account ID nằm ở từng khoá, nên khoá riêng
		// đang bật nào thiếu nó thì không gọi được tài khoản nào.
		if IsAccountTemplate(baseURL) {
			if !replaceKeys {
				return fmt.Errorf("%w: nguồn theo Account ID của từng khoá phải gửi kèm danh sách khoá", ErrInvalid)
			}
			for i, pk := range toWrite {
				if pk.disabled == 0 && pk.baseURL == "" {
					return fmt.Errorf("%w: khoá thứ %d chưa có Account ID", ErrInvalid, i+1)
				}
			}
			if activeKeys == 0 && len(borrowRefs) == 0 {
				return fmt.Errorf("%w: cần ít nhất một khoá đang bật kèm Account ID, hoặc mượn khoá", ErrInvalid)
			}
		}

		if _, err := tx.Exec(`
			INSERT INTO extra_sources
				(id, kind, provider, name, dialect, base_url, proxy_url, prefix, headers, models, excluded, borrow_refs, priority, disabled, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(id) DO UPDATE SET
				provider    = excluded.provider,
				name        = excluded.name,
				dialect     = excluded.dialect,
				base_url    = excluded.base_url,
				proxy_url   = excluded.proxy_url,
				prefix      = excluded.prefix,
				headers     = excluded.headers,
				models      = excluded.models,
				excluded    = excluded.excluded,
				borrow_refs = excluded.borrow_refs,
				priority    = excluded.priority,
				disabled    = excluded.disabled,
				updated_at  = excluded.updated_at`,
			id, kind, prov, name, dialect, baseURL, proxyURL, prefix,
			string(headersJSON), string(modelsJSON), string(excludedJSON), string(borrowJSON),
			in.Priority, boolToInt(in.Disabled), createdAt, now); err != nil {
			return fmt.Errorf("lưu extra_sources %s: %w", id, err)
		}
		if !isNew {
			if err := retryTargetsTx(tx, kind, id, oldBase != baseURL); err != nil {
				return err
			}
		}

		if replaceKeys {
			keep := map[string]bool{}
			for _, pk := range toWrite {
				keep[pk.id] = true
			}
			for _, oid := range oldIDs {
				if !keep[oid] {
					if _, err := tx.Exec(`DELETE FROM extra_source_keys WHERE id = ? AND source_id = ?`, oid, id); err != nil {
						return err
					}
					if _, err := tx.Exec(`DELETE FROM extra_source_key_bases WHERE key_id = ?`, oid); err != nil {
						return err
					}
					// Công tắc mất theo khoá. Sót lại công tắc của khoá đầu là nguồn bỏ hết
					// khoá (Ollama, TEI nội bộ) bị chính nó chặn, vì hai bên chung một mã.
					if err := forgetSwitchTx(tx, kind, id, oid); err != nil {
						return err
					}
					if oid != id {
						removedKeyIDs = append(removedKeyIDs, oid)
					}
				}
			}
			for _, pk := range toWrite {
				if _, err := tx.Exec(`
					INSERT INTO extra_source_keys
						(id, source_id, seq, label, key_cipher, key_nonce, key_last4, proxy_url, disabled, created_at, updated_at)
					VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
					ON CONFLICT(id) DO UPDATE SET
						seq        = excluded.seq,
						label      = excluded.label,
						key_cipher = excluded.key_cipher,
						key_nonce  = excluded.key_nonce,
						key_last4  = excluded.key_last4,
						proxy_url  = excluded.proxy_url,
						disabled   = excluded.disabled,
						updated_at = excluded.updated_at`,
					pk.id, id, pk.seq, pk.label, pk.cipher, pk.nonce, pk.last4, pk.proxyURL, pk.disabled, pk.createdAt, now); err != nil {
					return fmt.Errorf("lưu khoá nguồn %s: %w", pk.id, err)
				}
				if err := saveKeyBase(tx, pk.id, pk.baseURL); err != nil {
					return err
				}
			}
		}

		rows, err := tx.Query(`
			SELECT k.id, k.seq, k.label, k.key_last4, k.proxy_url, COALESCE(b.base_url, ''), k.disabled, k.created_at, k.updated_at
			  FROM extra_source_keys k LEFT JOIN extra_source_key_bases b ON b.key_id = k.id
			 WHERE k.source_id = ? ORDER BY k.seq, k.created_at, k.id`, id)
		if err != nil {
			return err
		}
		for rows.Next() {
			var kv KeyView
			var dis int
			if err := rows.Scan(&kv.ID, &kv.Seq, &kv.Label, &kv.KeyLast4, &kv.ProxyURL, &kv.BaseURL, &dis, &kv.CreatedAt, &kv.UpdatedAt); err != nil {
				_ = rows.Close()
				return err
			}
			kv.Disabled = dis != 0
			finalKeys = append(finalKeys, kv)
		}
		_ = rows.Close()
		return nil
	})
	if errTx != nil {
		return Source{}, errTx
	}

	mainLabel := name
	if len(finalKeys) == 1 && finalKeys[0].KeyLast4 != "" {
		mainLabel = name + " …" + finalKeys[0].KeyLast4
	}
	// Mỗi khoá hiện địa chỉ nó thật sự gọi: khoá có địa chỉ riêng thì địa chỉ ấy.
	keyBase := func(kv KeyView) string {
		if kv.BaseURL != "" {
			return MemberEndpoint(Source{Kind: kind, BaseURL: baseURL, Dialect: dialect}, ResolvedMember{BaseURL: kv.BaseURL}).BaseURL
		}
		return shownBase
	}
	mainBase := shownBase
	for _, kv := range finalKeys {
		if kv.ID == id {
			mainBase = keyBase(kv)
		}
	}
	if err := catalog.UpsertOwn(db, catalog.OwnAccount{
		ID:       id,
		Provider: prov,
		Kind:     "mkp-" + kind,
		Label:    mainLabel,
		BaseURL:  mainBase,
		Disabled: in.Disabled,
	}); err != nil {
		return Source{}, err
	}
	for _, kv := range finalKeys {
		if kv.ID == id {
			continue
		}
		lbl := name
		if kv.Label != "" {
			lbl += " · " + kv.Label
		} else if kv.KeyLast4 != "" {
			lbl += " …" + kv.KeyLast4
		}
		if err := catalog.UpsertOwn(db, catalog.OwnAccount{
			ID:       kv.ID,
			Provider: prov,
			Kind:     "mkp-" + kind,
			Label:    lbl,
			BaseURL:  keyBase(kv),
			Disabled: in.Disabled || kv.Disabled,
		}); err != nil {
			return Source{}, err
		}
	}
	for _, oid := range removedKeyIDs {
		_ = catalog.RemoveOwn(db, oid)
	}

	return GetSource(db, kind, id)
}

// cloudflareAccountOf trả Account ID trong một địa chỉ Workers AI; rỗng khi
// địa chỉ không phải của Cloudflare hay còn là khuôn.
func cloudflareAccountOf(base string) string {
	m := accountBaseRe.FindStringSubmatch(CloudflareAPIRoot(base))
	if m == nil {
		return ""
	}
	return m[1]
}

// saveKeyBase ghi (hoặc xoá khi rỗng) địa chỉ riêng của một khoá.
func saveKeyBase(tx *sql.Tx, keyID, base string) error {
	if base == "" {
		_, err := tx.Exec(`DELETE FROM extra_source_key_bases WHERE key_id = ?`, keyID)
		return err
	}
	_, err := tx.Exec(`
		INSERT INTO extra_source_key_bases (key_id, base_url) VALUES (?, ?)
		ON CONFLICT(key_id) DO UPDATE SET base_url = excluded.base_url`, keyID, base)
	return err
}

// retryTargetsTx đưa model của nguồn vừa lưu về hàng chờ gọi thử. Người vận hành
// lưu nguồn là để thử lại: khoá hay địa chỉ vừa sửa thì kết quả "hỏng" cũ không còn
// nói về nguồn này nữa. Lần quét ngay sau khi lưu gọi thử chúng.
//
// Đổi địa chỉ thì cả kết quả "chạy được" cũng cũ: giao thức đã dò là của máy chủ
// trước.
func retryTargetsTx(tx *sql.Tx, kind, id string, baseChanged bool) error {
	const cũ = `kind = ? AND unit_id = ? AND dialect <> '' AND (state = ? OR ?)`
	if _, err := tx.Exec(`
		DELETE FROM extra_protocols WHERE kind = ? AND unit_id = ?
		   AND model IN (SELECT model FROM extra_targets WHERE `+cũ+`)`,
		kind, id, kind, id, StateFailed, baseChanged); err != nil {
		return fmt.Errorf("bỏ giao thức cũ của nguồn %s: %w", id, err)
	}
	if _, err := tx.Exec(`
		UPDATE extra_targets SET state = ?, state_at = 0, http_status = 0, detail = '' WHERE `+cũ,
		StatePending, kind, id, StateFailed, baseChanged); err != nil {
		return fmt.Errorf("gọi thử lại model của nguồn %s: %w", id, err)
	}
	return nil
}

// DeleteSource xoá nguồn khỏi extra_sources, extra_source_keys, extra_targets,
// extra_protocols và gỡ bit SourceOwn trên upstream_accounts (không xoá lịch sử).
func DeleteSource(db *store.DB, kind, id string) error {
	if db == nil {
		return fmt.Errorf("chưa có kết nối cơ sở dữ liệu")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return fmt.Errorf("%w: thiếu mã nguồn", ErrInvalid)
	}
	var subIDs []string
	errTx := db.Tx(func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id FROM extra_source_keys WHERE source_id = ?`, id)
		if err == nil {
			for rows.Next() {
				var kid string
				if rows.Scan(&kid) == nil {
					subIDs = append(subIDs, kid)
				}
			}
			_ = rows.Close()
		}
		res, err := tx.Exec(`DELETE FROM extra_sources WHERE id = ? AND kind = ?`, id, kind)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return store.ErrNotFound
		}
		if _, err := tx.Exec(`DELETE FROM extra_source_key_bases WHERE key_id IN
			(SELECT id FROM extra_source_keys WHERE source_id = ?)`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM extra_source_keys WHERE source_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM extra_targets WHERE kind = ? AND unit_id = ?`, kind, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM extra_protocols WHERE kind = ? AND unit_id = ?`, kind, id); err != nil {
			return err
		}
		return nil
	})
	if errTx != nil {
		return errTx
	}
	_ = catalog.RemoveOwn(db, id)
	for _, kid := range subIDs {
		if kid != id {
			_ = catalog.RemoveOwn(db, kid)
		}
	}
	_, _ = db.SQL().Exec(`
		UPDATE upstream_accounts
		   SET sources = sources & ~?,
		       status = CASE WHEN (sources & ~?) = 0 THEN ? ELSE status END
		 WHERE id LIKE ?`, catalog.SourceOwn, catalog.SourceOwn, catalog.StatusGone, id+":%")
	return nil
}

// RecordSourceProbe lưu kết quả dò gần nhất lên extra_sources.
func RecordSourceProbe(db *store.DB, kind, id string, p ProbeSummary) error {
	if db == nil {
		return nil
	}
	_, err := db.SQL().Exec(`
		UPDATE extra_sources
		   SET probe_state = ?, probe_at = ?, probe_model = ?, probe_status = ?, probe_detail = ?
		 WHERE id = ? AND kind = ?`,
		p.State, p.At, p.Model, p.Status, p.Detail, id, kind)
	return err
}

func scanSourceRow(row interface{ Scan(...any) error }) (Source, error) {
	var s Source
	var headersJSON, modelsJSON, excludedJSON, borrowJSON string
	var disabled int
	if err := row.Scan(
		&s.ID, &s.Kind, &s.Provider, &s.Name, &s.Dialect, &s.BaseURL, &s.ProxyURL, &s.Prefix,
		&headersJSON, &modelsJSON, &excludedJSON, &borrowJSON, &s.Priority, &disabled,
		&s.Probe.State, &s.Probe.At, &s.Probe.Model, &s.Probe.Status, &s.Probe.Detail,
		&s.CreatedAt, &s.UpdatedAt,
	); err != nil {
		return Source{}, err
	}
	s.Disabled = disabled != 0
	s.Headers = map[string]string{}
	_ = json.Unmarshal([]byte(headersJSON), &s.Headers)
	if s.Headers == nil {
		s.Headers = map[string]string{}
	}
	s.Models = []catalog.ConfigModel{}
	_ = json.Unmarshal([]byte(modelsJSON), &s.Models)
	if s.Models == nil {
		s.Models = []catalog.ConfigModel{}
	}
	s.Excluded = []string{}
	_ = json.Unmarshal([]byte(excludedJSON), &s.Excluded)
	if s.Excluded == nil {
		s.Excluded = []string{}
	}
	s.BorrowRefs = []string{}
	_ = json.Unmarshal([]byte(borrowJSON), &s.BorrowRefs)
	if s.BorrowRefs == nil {
		s.BorrowRefs = []string{}
	}
	s.Keys = []KeyView{}
	s.KeyFrom = borrowRefToLegacyKeyFrom(s.BorrowRefs)
	return s, nil
}

const sourceSelectCols = `
	id, kind, provider, name, dialect, base_url, proxy_url, prefix,
	headers, models, excluded, borrow_refs, priority, disabled,
	probe_state, probe_at, probe_model, probe_status, probe_detail,
	created_at, updated_at`

func attachSourceKeys(db *store.DB, srcs []Source) error {
	if len(srcs) == 0 {
		return nil
	}
	byID := make(map[string]int, len(srcs))
	for i := range srcs {
		byID[srcs[i].ID] = i
	}
	rows, err := db.SQL().Query(`
		SELECT k.id, k.source_id, k.seq, k.label, k.key_last4, k.proxy_url, COALESCE(b.base_url, ''), k.disabled, k.created_at, k.updated_at
		  FROM extra_source_keys k LEFT JOIN extra_source_key_bases b ON b.key_id = k.id
		 ORDER BY k.source_id, k.seq, k.created_at, k.id`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var kv KeyView
		var srcID string
		var dis int
		if err := rows.Scan(&kv.ID, &srcID, &kv.Seq, &kv.Label, &kv.KeyLast4, &kv.ProxyURL, &kv.BaseURL, &dis, &kv.CreatedAt, &kv.UpdatedAt); err != nil {
			return err
		}
		kv.Disabled = dis != 0
		idx, ok := byID[srcID]
		if !ok {
			continue
		}
		srcs[idx].Keys = append(srcs[idx].Keys, kv)
		srcs[idx].HasKey = true
		if !kv.Disabled {
			srcs[idx].KeyCount++
		}
		if srcs[idx].KeyLast4 == "" && kv.KeyLast4 != "" {
			srcs[idx].KeyLast4 = kv.KeyLast4
		}
	}
	return rows.Err()
}

// ListSources liệt kê tất cả nguồn riêng thuộc một đường (kind), sắp theo priority giảm dần.
func ListSources(db *store.DB, kind string) ([]Source, error) {
	if db == nil {
		return nil, nil
	}
	rows, err := db.SQL().Query(`SELECT `+sourceSelectCols+`
		FROM extra_sources WHERE kind = ?
		ORDER BY priority DESC, created_at ASC, id ASC`, kind)
	if err != nil {
		return nil, fmt.Errorf("liệt kê extra_sources(%s): %w", kind, err)
	}
	out := make([]Source, 0, 4)
	for rows.Next() {
		s, errScan := scanSourceRow(rows)
		if errScan != nil {
			_ = rows.Close()
			return nil, errScan
		}
		out = append(out, s)
	}
	if errRows := rows.Err(); errRows != nil {
		_ = rows.Close()
		return nil, errRows
	}
	_ = rows.Close()
	if err := attachSourceKeys(db, out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetSource đọc một nguồn riêng theo (kind, id).
func GetSource(db *store.DB, kind, id string) (Source, error) {
	if db == nil {
		return Source{}, store.ErrNotFound
	}
	row := db.SQL().QueryRow(`SELECT `+sourceSelectCols+` FROM extra_sources WHERE id = ? AND kind = ?`, id, kind)
	s, err := scanSourceRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Source{}, store.ErrNotFound
		}
		return Source{}, err
	}
	slice := []Source{s}
	if err := attachSourceKeys(db, slice); err != nil {
		return Source{}, err
	}
	return slice[0], nil
}

// GetSourceByID đọc nguồn riêng bất kể kind (dùng khi mượn khoá chéo đường,
// chẳng hạn Rerank mượn khoá từ Embed).
func GetSourceByID(db *store.DB, id string) (Source, error) {
	if db == nil {
		return Source{}, store.ErrNotFound
	}
	row := db.SQL().QueryRow(`SELECT `+sourceSelectCols+` FROM extra_sources WHERE id = ?`, id)
	s, err := scanSourceRow(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Source{}, store.ErrNotFound
		}
		return Source{}, err
	}
	slice := []Source{s}
	if err := attachSourceKeys(db, slice); err != nil {
		return Source{}, err
	}
	return slice[0], nil
}

// keyEndpoint là endpoint của một khoá trong nguồn target, dùng khi khoá ấy
// được mượn: khoá có địa chỉ riêng thì địa chỉ ấy.
func keyEndpoint(target Source, k decryptedKey) Endpoint {
	return MemberEndpoint(target, ResolvedMember{BaseURL: k.baseURL})
}

type decryptedKey struct {
	id       string
	label    string
	apiKey   string
	last4    string
	proxyURL string
	baseURL  string
}

func decryptOwnKeys(db *store.DB, secret []byte, sourceID string) ([]decryptedKey, string) {
	rows, err := db.SQL().Query(`
		SELECT k.id, k.label, k.key_cipher, k.key_nonce, k.key_last4, k.proxy_url, COALESCE(b.base_url, '')
		  FROM extra_source_keys k LEFT JOIN extra_source_key_bases b ON b.key_id = k.id
		 WHERE k.source_id = ? AND k.disabled = 0
		 ORDER BY k.seq, k.created_at, k.id`, sourceID)
	if err != nil {
		return nil, "không đọc được khoá nguồn"
	}
	type rawKey struct {
		id, label, last4, proxy, base string
		cipher, nonce                 []byte
	}
	var raw []rawKey
	for rows.Next() {
		var rk rawKey
		if rows.Scan(&rk.id, &rk.label, &rk.cipher, &rk.nonce, &rk.last4, &rk.proxy, &rk.base) == nil {
			raw = append(raw, rk)
		}
	}
	_ = rows.Close()
	if len(raw) == 0 {
		return nil, ""
	}
	if len(secret) == 0 {
		return nil, "thiếu khoá mã hoá encryption_key để giải mã khoá nguồn"
	}
	out := make([]decryptedKey, 0, len(raw))
	var firstErr string
	for _, rk := range raw {
		plain, errDec := crypto.DecryptKey(rk.cipher, rk.nonce, secret)
		if errDec != nil {
			if firstErr == "" {
				firstErr = "không giải được khoá nguồn bằng encryption_key hiện tại"
			}
			continue
		}
		out = append(out, decryptedKey{
			id: rk.id, label: rk.label, apiKey: plain, last4: rk.last4, proxyURL: rk.proxy, baseURL: rk.base,
		})
	}
	return out, firstErr
}

// ResolveSourceMembers giải toàn bộ khoá hiệu lực (khoá riêng đang bật + khoá
// mượn từ borrow_refs) cho một nguồn riêng. Nguồn nội bộ không có khoá và không
// có borrow_refs vẫn trả về 1 member không khoá để gọi được Ollama/TEI nội bộ.
func ResolveSourceMembers(db *store.DB, secret []byte, host catalog.HostCredentials, src Source) ([]ResolvedMember, string) {
	return resolveSourceMembers(db, secret, host, src, map[string]bool{src.ID: true})
}

func resolveSourceMembers(db *store.DB, secret []byte, host catalog.HostCredentials, src Source, visited map[string]bool) ([]ResolvedMember, string) {
	ownKeys, decErr := decryptOwnKeys(db, secret, src.ID)
	baseHeaders := CleanHeaders(src.Headers)
	baseProxy := firstNonEmpty(src.ProxyURL, host.ProxyURL)

	type borrowed struct {
		origID   string
		label    string
		apiKey   string
		proxyURL string
		headers  map[string]string
		fromRef  string
		ep       Endpoint
		group    string
	}
	var borrowedList []borrowed
	seenBorrow := map[string]bool{}
	addBorrow := func(b borrowed) {
		if strings.TrimSpace(b.apiKey) == "" || seenBorrow[b.origID] {
			return
		}
		seenBorrow[b.origID] = true
		borrowedList = append(borrowedList, b)
	}

	for _, ref := range src.BorrowRefs {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		if _, targetSrcID, ok := plans.OwnProviderSourceID(ref); ok {
			if visited[targetSrcID] {
				continue
			}
			target, errGet := GetSourceByID(db, targetSrcID)
			if errGet != nil || target.Disabled {
				continue
			}
			ks, _ := decryptOwnKeys(db, secret, target.ID)
			for _, k := range ks {
				addBorrow(borrowed{
					origID:   k.id,
					label:    firstNonEmpty(k.label, target.Name+" …"+k.last4),
					apiKey:   k.apiKey,
					proxyURL: firstNonEmpty(k.proxyURL, target.ProxyURL),
					fromRef:  ref,
					ep:       keyEndpoint(target, k),
					group:    "mkp:" + target.ID,
				})
			}
			continue
		}
		prov, credID := plans.SplitRef(ref)
		if _, targetSrcID, ok := plans.OwnProviderSourceID(prov); ok {
			if visited[targetSrcID] {
				continue
			}
			target, errGet := GetSourceByID(db, targetSrcID)
			if errGet != nil || target.Disabled {
				continue
			}
			ks, _ := decryptOwnKeys(db, secret, target.ID)
			for _, k := range ks {
				if credID == "" || strings.EqualFold(k.id, credID) {
					addBorrow(borrowed{
						origID:   k.id,
						label:    firstNonEmpty(k.label, target.Name+" …"+k.last4),
						apiKey:   k.apiKey,
						proxyURL: firstNonEmpty(k.proxyURL, target.ProxyURL),
						fromRef:  ref,
						ep:       keyEndpoint(target, k),
						group:    "mkp:" + target.ID,
					})
				}
			}
			continue
		}
		if strings.HasPrefix(ref, "mkp-") {
			if visited[ref] {
				continue
			}
			if target, errGet := GetSourceByID(db, ref); errGet == nil && !target.Disabled {
				ks, _ := decryptOwnKeys(db, secret, target.ID)
				for _, k := range ks {
					addBorrow(borrowed{
						origID:   k.id,
						label:    firstNonEmpty(k.label, target.Name+" …"+k.last4),
						apiKey:   k.apiKey,
						proxyURL: firstNonEmpty(k.proxyURL, target.ProxyURL),
						fromRef:  ref,
						ep:       keyEndpoint(target, k),
						group:    "mkp:" + target.ID,
					})
				}
			}
			continue
		}

		for _, c := range host.Credentials {
			if c.Disabled || strings.TrimSpace(c.APIKey) == "" {
				continue
			}
			matched := false
			if credID == "" {
				matched = strings.EqualFold(c.Provider, prov) || strings.EqualFold(c.ID, ref)
			} else {
				matched = (strings.EqualFold(c.Provider, prov) && strings.EqualFold(c.ID, credID)) || strings.EqualFold(c.ID, ref)
			}
			if matched {
				ep := CredentialEndpoint(c)
				addBorrow(borrowed{
					origID:   c.ID,
					label:    c.Provider + " · " + MaskKey(c.APIKey),
					apiKey:   c.APIKey,
					proxyURL: c.ProxyURL,
					headers:  CleanHeaders(c.Headers),
					fromRef:  ref,
					ep:       ep,
					group:    "cpa:" + strings.ToLower(c.Provider) + "|" + GroupBase(ep),
				})
			}
		}
	}

	total := len(ownKeys) + len(borrowedList)
	if total == 0 {
		if decErr != "" {
			return nil, decErr
		}
		if len(src.BorrowRefs) > 0 {
			return nil, "không tìm thấy khoá mượn hợp lệ trong cấu hình hiện tại"
		}
		if len(src.Keys) > 0 {
			return nil, "tất cả khoá riêng của nguồn đang bị tắt"
		}
		return []ResolvedMember{{
			ID:       src.ID,
			SourceID: src.ID,
			Provider: src.Provider,
			Label:    src.Name,
			ProxyURL: baseProxy,
			Headers:  cloneMap(baseHeaders),
		}}, ""
	}

	out := make([]ResolvedMember, 0, total)
	for _, k := range ownKeys {
		lbl := src.Name
		if k.label != "" {
			lbl += " · " + k.label
		} else if k.last4 != "" {
			lbl += " …" + k.last4
		}
		out = append(out, ResolvedMember{
			ID:       k.id,
			SourceID: src.ID,
			Provider: src.Provider,
			Label:    lbl,
			APIKey:   k.apiKey,
			ProxyURL: firstNonEmpty(k.proxyURL, baseProxy),
			Headers:  cloneMap(baseHeaders),
			BaseURL:  k.baseURL,
		})
	}
	for _, b := range borrowedList {
		mid := src.ID
		if len(ownKeys) > 0 || len(borrowedList) > 1 {
			mid = VirtualBorrowID(src.ID, b.origID)
		}
		hdrs := CleanHeaders(b.headers)
		for k, v := range baseHeaders {
			hdrs[k] = v
		}
		out = append(out, ResolvedMember{
			ID:           mid,
			SourceID:     src.ID,
			Provider:     src.Provider,
			Label:        b.label,
			APIKey:       b.apiKey,
			ProxyURL:     firstNonEmpty(src.ProxyURL, b.proxyURL, host.ProxyURL),
			Headers:      hdrs,
			BorrowedFrom: b.origID,
			Borrowed:     b.ep,
			Group:        b.group,
		})
	}
	return out, decErr
}

// EnrichSourceView bổ sung Error, KeyFromLabel, HasKey và KeyLast4 (nếu nguồn mượn
// khoá) để UI cũ và mới đều hiển thị chính xác mà không lộ khoá gốc.
func EnrichSourceView(db *store.DB, secret []byte, host catalog.HostCredentials, labels map[string]string, src *Source) {
	if src == nil {
		return
	}
	mems, errMsg := ResolveSourceMembers(db, secret, host, *src)
	if errMsg != "" {
		src.Error = errMsg
	}
	if _, _, errB := BorrowedEndpoint(mems, src.Kind); errB != nil && strings.TrimSpace(src.BaseURL) == "" {
		src.Error = errB.Error()
	}
	ep, fromBorrow := EffectiveEndpoint(*src, mems)
	src.EffectiveBaseURL = ep.BaseURL
	switch {
	case IsAccountTemplate(src.BaseURL):
		// Mỗi khoá gọi tài khoản của nó: không có một địa chỉ chung để hiện.
		src.BaseFrom = "key"
		src.EffectiveBaseURL = ""
	case strings.TrimSpace(src.BaseURL) != "":
		src.BaseFrom = "source"
	case fromBorrow:
		src.BaseFrom = "borrow"
	case ep.BaseURL != "":
		src.BaseFrom = "default"
	}
	if src.KeyFrom != "" {
		if lbl := labels[src.KeyFrom]; lbl != "" {
			src.KeyFromLabel = lbl
		} else if len(mems) > 0 && mems[0].BorrowedFrom != "" {
			src.KeyFromLabel = mems[0].Label
		}
	}
	if len(src.BorrowRefs) > 0 && len(mems) > 0 {
		for _, m := range mems {
			if strings.TrimSpace(m.APIKey) != "" {
				src.HasKey = true
				if src.KeyLast4 == "" {
					src.KeyLast4 = Last4(m.APIKey)
				}
				break
			}
		}
	}
}

// OwnScanUnit dựng một ScanUnit từ một Source và các thành viên đã giải của nó.
func OwnScanUnit(src Source, members []ResolvedMember) ScanUnit {
	ep, fromBorrow := EffectiveEndpoint(src, members)
	// Mỗi khoá mang địa chỉ GỌI của nó: khoá gắn với tài khoản hay máy chủ
	// riêng (Account ID của Cloudflare, tài nguyên Foundry) không gọi chung một
	// địa chỉ với cả nguồn.
	called := make([]ResolvedMember, len(members))
	for i, m := range members {
		m.BaseURL = MemberEndpoint(src, m).BaseURL
		called[i] = m
	}
	members = called
	if b := strings.TrimSpace(src.BaseURL); b == "" || IsAccountTemplate(b) {
		src.BaseURL = ep.BaseURL
		if IsAccountTemplate(src.BaseURL) {
			src.BaseURL = ""
			if len(members) > 0 {
				src.BaseURL = members[0].BaseURL
			}
		}
	}
	if fromBorrow {
		if d := ep.Dialect(src.Kind); d != "" {
			src.Dialect = d
		}
	}
	return ScanUnit{
		UnitID:    src.ID,
		IsCluster: len(members) >= 2,
		IsOwn:     true,
		Provider:  src.Provider,
		Kind:      "mkp-" + src.Kind,
		Dialect:   src.Dialect,
		BaseURL:   src.BaseURL,
		ProxyURL:  src.ProxyURL,
		Prefix:    src.Prefix,
		Headers:   CleanHeaders(src.Headers),
		Models:    src.Models,
		Excluded:  src.Excluded,
		Priority:  src.Priority,
		Members:   members,
	}
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func cloneMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
