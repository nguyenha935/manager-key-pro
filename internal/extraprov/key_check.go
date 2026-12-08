package extraprov

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/scrub"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Trạng thái của một khoá sau khi hỏi nhà cung cấp.
const (
	KeyOK      = "ok"      // nhà cung cấp nhận khoá
	KeyRefused = "refused" // nhà cung cấp từ chối khoá (hay Account ID)
	KeyError   = "error"   // không trả lời được vì lý do khác (mạng, đường, máy chủ)
	KeySkipped = "skipped" // nhà không có đường hỏi mà không tốn lượt gọi
)

// KeyCheck là kết quả hỏi nhà cung cấp bằng một khoá riêng của nguồn. Seq là
// số thứ tự hàng trên form (từ 1, tính cả khoá đang tắt).
type KeyCheck struct {
	Seq    int    `json:"seq"`
	ID     string `json:"id"`
	Label  string `json:"label"`
	Last4  string `json:"key_last4"`
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// KeyCheckResult là kết quả kiểm mọi khoá riêng đang bật của một nguồn.
type KeyCheckResult struct {
	SourceID string     `json:"source_id"`
	Keys     []KeyCheck `json:"keys"`
	Detail   string     `json:"detail,omitempty"`
}

// keyCheckWorkers giới hạn số khoá hỏi cùng lúc: một nguồn Cloudflare có thể
// có vài chục khoá, mỗi khoá một lượt liệt kê model.
const keyCheckWorkers = 4

// CheckOwnKeys hỏi nhà cung cấp bằng TỪNG khoá riêng đang bật của nguồn, qua
// đúng đường liệt kê model mà nút "Lấy danh sách model" dùng (không tốn lượt
// gọi model), mỗi khoá ở đúng địa chỉ của nó. Khoá mượn không được kiểm ở đây:
// chúng thuộc nguồn hay credential khác.
func CheckOwnKeys(
	ctx context.Context,
	db *store.DB,
	secret []byte,
	host catalog.HostCredentials,
	clientFn func(proxy string) *http.Client,
	kind, sourceID string,
) (KeyCheckResult, error) {
	src, err := GetSourceByID(db, strings.TrimSpace(sourceID))
	if err != nil {
		return KeyCheckResult{}, err
	}
	if src.Kind != kind {
		return KeyCheckResult{}, fmt.Errorf("%w: nguồn %s không thuộc loại %s", ErrInvalid, src.ID, kind)
	}
	out := KeyCheckResult{SourceID: src.ID, Keys: []KeyCheck{}}
	keys, decErr := decryptOwnKeys(db, secret, src.ID)
	out.Detail = decErr
	seq := map[string]int{}
	for i, kv := range src.Keys {
		seq[kv.ID] = i + 1
	}
	out.Keys = make([]KeyCheck, len(keys))
	sem := make(chan struct{}, keyCheckWorkers)
	var wg sync.WaitGroup
	for i, k := range keys {
		out.Keys[i] = KeyCheck{Seq: seq[k.id], ID: k.id, Label: k.label, Last4: k.last4}
		wg.Add(1)
		go func(c *KeyCheck, k decryptedKey) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			c.State, c.Detail = checkOneKey(ctx, src, k, host, clientFn)
		}(&out.Keys[i], k)
	}
	wg.Wait()
	return out, nil
}

// checkOneKey hỏi danh sách model bằng một khoá, theo cùng luật địa chỉ, khuôn
// và kiểu gửi khoá với lúc gọi thật (MemberEndpoint).
func checkOneKey(ctx context.Context, src Source, k decryptedKey, host catalog.HostCredentials, clientFn func(string) *http.Client) (string, string) {
	ep := MemberEndpoint(src, ResolvedMember{BaseURL: k.baseURL})
	base := strings.TrimRight(ep.BaseURL, "/")
	gemini := ep.Profile.ID == ProfileGemini || src.Dialect == "gemini" || src.Kind == KindLive
	auth, profile := ep.Auth(), ep.Profile.ID
	if gemini {
		auth, profile = AuthGoogle, ProfileGemini
		if base == "" {
			base = GeminiBaseURL
		}
	}
	prof, _ := ProfileByID(profile)
	switch {
	case base == "":
		return KeySkipped, "khoá chưa có địa chỉ để hỏi"
	case prof.NoList:
		return KeySkipped, prof.Label + " không có đường kiểm khoá mà không tốn lượt gọi"
	}
	cli := &http.Client{Timeout: 15 * time.Second}
	if clientFn != nil {
		cli = clientFn(firstNonEmpty(k.proxyURL, src.ProxyURL, host.ProxyURL))
	}
	rCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	_, err := fetchModelsFromEndpoint(rCtx, cli, src.Kind, profile, base, k.apiKey, auth, CleanHeaders(src.Headers))
	var le *listError
	var none noModelsError
	switch {
	case err == nil:
		return KeyOK, ""
	case errors.As(err, &none):
		// Nhà cung cấp trả danh sách (nhận khoá), chỉ là không có model nào của loại API này.
		return KeyOK, err.Error()
	case errors.As(err, &le) && le.refused():
		return KeyRefused, scrub.ScrubError(err.Error())
	case errors.As(err, &le) && le.status == http.StatusNotFound:
		// Voyage AI không có đường liệt kê model (đo 2026-12-08: 404): không phán
		// được khoá đúng hay sai theo cách này.
		return KeySkipped, "nhà cung cấp không có đường liệt kê model để kiểm khoá (HTTP 404)"
	default:
		return KeyError, scrub.ScrubError(err.Error())
	}
}
