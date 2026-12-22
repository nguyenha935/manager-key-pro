package extraprov

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/scrub"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// voyageRerankRe khớp chính xác họ model rerank của Voyage AI (rerank-1,
// rerank-2, rerank-2-lite, rerank-2.5, rerank-2.5-lite, rerank-lite-1...)
// và loại sạch các model Cohere (rerank-english-v3.0, rerank-v3.5...).
var voyageRerankRe = regexp.MustCompile("^rerank-(?:lite-)?\\d+(?:\\.\\d+)?(?:-lite)?$")

// FetchModels hỏi danh sách model từ endpoint /models (hoặc /v1beta/models của
// Gemini) bằng khoá người vận hành nhập hoặc của nguồn đã lưu; nếu nhà cung
// cấp không có endpoint liệt kê (như Voyage AI) thì tự rơi về CatalogHint từ
// bảng giá nội bộ.
func FetchModels(
	ctx context.Context,
	db *store.DB,
	secret []byte,
	host catalog.HostCredentials,
	clientFn func(proxy string) *http.Client,
	req FetchModelsRequest,
) (FetchModelsResult, error) {
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	dialect := strings.ToLower(strings.TrimSpace(req.Dialect))
	baseURL := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	proxyURL := strings.TrimSpace(req.ProxyURL)
	apiKey := strings.TrimSpace(req.APIKey)
	headers := CleanHeaders(req.Headers)
	borrowRefs := NormalizeStrings(req.BorrowRefs)
	if len(borrowRefs) == 0 && strings.TrimSpace(req.KeyFrom) != "" {
		if r := LegacyKeyFromToRef(db, req.KeyFrom); r != "" {
			borrowRefs = []string{r}
		}
	}

	src := Source{ID: "mkp-fetch:tmp", Kind: kind, Provider: "mkp-fetch-tmp", BorrowRefs: borrowRefs, ProxyURL: proxyURL}
	if srcID := strings.TrimSpace(req.SourceID); srcID != "" && db != nil {
		if saved, err := GetSourceByID(db, srcID); err == nil {
			if kind == "" {
				kind = saved.Kind
			}
			if dialect == "" {
				dialect = saved.Dialect
			}
			if baseURL == "" {
				baseURL = saved.BaseURL
			}
			if proxyURL == "" {
				proxyURL = saved.ProxyURL
			}
			if len(headers) == 0 {
				headers = CleanHeaders(saved.Headers)
			}
			if len(borrowRefs) == 0 {
				src = saved
			} else {
				src.ID = saved.ID
			}
		}
	}
	src.Kind = kind
	var members []ResolvedMember
	if apiKey == "" || baseURL == "" || IsAccountTemplate(baseURL) {
		members, _ = ResolveSourceMembers(db, secret, host, src)
	}
	if apiKey == "" {
		for _, m := range members {
			if m.APIKey != "" {
				apiKey = m.APIKey
				if proxyURL == "" {
					proxyURL = m.ProxyURL
				}
				// Khoá riêng gắn với tài khoản hay máy chủ của nó: hỏi đúng địa chỉ của
				// khoá. Khoá mượn đi nhánh BorrowedEndpoint bên dưới (khuôn, kiểu gửi
				// khoá và luật một nhóm).
				ownAddr := baseURL == "" && m.Group == "" && m.BorrowedFrom == "" && m.BaseURL != ""
				if ownAddr || IsAccountTemplate(baseURL) {
					at := src
					at.BaseURL = baseURL
					if b := MemberEndpoint(at, m).BaseURL; b != "" {
						baseURL = strings.TrimRight(b, "/")
					}
				}
				break
			}
		}
	}
	if IsAccountTemplate(baseURL) {
		return FetchModelsResult{Models: []FetchedModel{}, Source: "endpoint",
			Detail: "Khoá dùng để lấy danh sách chưa có Account ID: điền Account ID cho khoá rồi lấy lại."}, nil
	}
	// Để trống địa chỉ mà mượn khoá: hỏi đúng nhà của khoá mượn, theo khuôn
	// của khoá mượn (cùng luật với lúc lưu và lúc gọi).
	// Khuôn và kiểu gửi khoá: của khoá mượn khi địa chỉ lấy từ khoá mượn, không
	// thì của nhà nhận ra được từ địa chỉ, mặc định Bearer.
	var ep Endpoint
	if baseURL == "" {
		bep, ok, errB := BorrowedEndpoint(members, kind)
		if errB != nil {
			return FetchModelsResult{Models: []FetchedModel{}, Source: "endpoint", Detail: errB.Error()}, nil
		}
		if ok {
			ep = bep
			baseURL = strings.TrimRight(ep.BaseURL, "/")
			if d := ep.Dialect(kind); d != "" {
				dialect = d
			}
		}
	}
	if ep.Profile.ID == "" {
		ep = endpointFor(baseURL, "")
	}
	gemini := ep.Profile.ID == ProfileGemini || dialect == "gemini" || kind == KindLive
	auth := ep.Auth()
	if gemini {
		auth = AuthGoogle
	}
	if proxyURL == "" {
		proxyURL = host.ProxyURL
	}

	if baseURL == "" && (dialect == "gemini" || kind == KindLive) {
		baseURL = GeminiBaseURL
	}

	profile := ep.Profile.ID
	if gemini {
		profile = ProfileGemini
	}
	prof, _ := ProfileByID(profile)

	var fetchErr string
	if baseURL != "" && !prof.NoList {
		cli := &http.Client{Timeout: 15 * time.Second}
		if clientFn != nil {
			cli = clientFn(proxyURL)
		}
		rCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		models, errFetch := fetchModelsFromEndpoint(rCtx, cli, kind, profile, baseURL, apiKey, auth, headers)
		if errFetch == nil && len(models) > 0 {
			return FetchModelsResult{Models: models, Source: "endpoint"}, nil
		}
		if errFetch != nil {
			fetchErr = scrub.ScrubError(errFetch.Error())
			var le *listError
			if errors.As(errFetch, &le) && le.refused() {
				who := prof.Label
				if who == "" {
					who = "Nhà cung cấp"
				}
				fetchErr = who + " từ chối khoá (" + fetchErr + "): kiểm lại khoá" +
					map[bool]string{true: " và Account ID", false: ""}[len(prof.BaseTemplates) > 0]
			}
		}
	}

	// Nhà có danh sách có sẵn (không có đường liệt kê, hoặc đường ấy không trả
	// được gì): dùng danh sách ấy và nói rõ nguồn.
	if list := prof.Builtin[kind]; len(list) > 0 {
		detail := prof.ListNote
		if detail == "" {
			detail = "Danh sách có sẵn của " + prof.Label
			if fetchErr != "" {
				detail = fetchErr + ". Danh sách dưới đây là danh sách có sẵn của " + prof.Label + ", chưa được nhà cung cấp xác nhận."
			}
		}
		out := make([]FetchedModel, 0, len(list))
		for _, m := range list {
			out = append(out, FetchedModel{ID: m, Name: m, FromCatalogHint: true})
		}
		return FetchModelsResult{Models: out, Source: "builtin", Detail: detail}, nil
	}
	if prof.NoList {
		return FetchModelsResult{Models: []FetchedModel{}, Source: "none", Detail: prof.ListNote}, nil
	}

	hints := CatalogHint(db, kind, dialect, baseURL)
	if len(hints) > 0 {
		detail := "Nhà cung cấp không công bố danh sách model; đang gợi ý từ bảng giá nội bộ."
		if fetchErr != "" {
			detail = "Gợi ý từ bảng giá nội bộ (endpoint /models: " + fetchErr + ")"
		}
		return FetchModelsResult{Models: hints, Source: "catalog_hint", Detail: detail}, nil
	}
	if fetchErr != "" {
		return FetchModelsResult{Models: []FetchedModel{}, Source: "endpoint", Detail: fetchErr}, nil
	}
	return FetchModelsResult{Models: []FetchedModel{}, Source: "catalog_hint", Detail: "Không tìm thấy model phù hợp"}, nil
}

// listURLs trả các địa chỉ danh sách thử theo thứ tự, theo hồ sơ của nhà:
// Gemini hỏi /v1beta/models cỡ trang lớn nhất (mặc định chỉ 50, và model Live,
// gemini-embedding-2, gemini-decision-1 đều nằm ở trang 2 — đo 2026-12-07);
// Cohere lọc theo loại API ngay trên đường (?endpoint=); còn lại /models.
func listURLs(kind, profile, baseURL string) []string {
	v1 := strings.HasSuffix(baseURL, "/v1")
	switch profile {
	case ProfileGemini:
		if strings.HasSuffix(baseURL, "/v1beta") || v1 {
			return []string{baseURL + "/models?pageSize=1000"}
		}
		return []string{baseURL + "/v1beta/models?pageSize=1000"}
	case ProfileCohere:
		ep := map[string]string{KindRerank: "rerank", KindEmbed: "embed"}[kind]
		// Danh sách của Cohere chỉ ở /v1/models, kể cả khi nguồn gọi đường
		// tương thích /compatibility/v1.
		root := strings.TrimSuffix(baseURL, "/compatibility/v1")
		if !strings.HasSuffix(root, "/v1") {
			root += "/v1"
		}
		if ep != "" {
			return []string{root + "/models?endpoint=" + ep + "&page_size=1000"}
		}
		return []string{root + "/models?page_size=1000"}
	}
	urls := []string{baseURL + "/models"}
	if !v1 {
		urls = append(urls, baseURL+"/v1/models")
	}
	return urls
}

// NextPageURL là địa chỉ trang sau của một danh sách model, theo hai khuôn phân
// trang đã tra: Google (nextPageToken → pageToken) và Cohere (next_page_token →
// page_token). Rỗng khi hết trang.
func NextPageURL(endpoint string, body []byte) string {
	var top struct {
		Google string `json:"nextPageToken"`
		Cohere string `json:"next_page_token"`
	}
	if json.Unmarshal(body, &top) != nil {
		return ""
	}
	key, tok := "pageToken", strings.TrimSpace(top.Google)
	if tok == "" {
		key, tok = "page_token", strings.TrimSpace(top.Cohere)
	}
	if tok == "" {
		return ""
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	q := u.Query()
	q.Set(key, tok)
	u.RawQuery = q.Encode()
	return u.String()
}

// MaxModelPages là trần số trang đọc của một danh sách model.
const MaxModelPages = 20

// MergeModelPages gộp mảng models (hoặc data) của nhiều trang thành một thân
// cùng khuôn, để bộ đọc danh sách đọc một lần.
func MergeModelPages(pages [][]byte) []byte {
	if len(pages) == 1 {
		return pages[0]
	}
	key := ""
	var all []json.RawMessage
	for _, pg := range pages {
		var top map[string]json.RawMessage
		if json.Unmarshal(pg, &top) != nil {
			continue
		}
		for _, k := range []string{"models", "data"} {
			var items []json.RawMessage
			if json.Unmarshal(top[k], &items) == nil && items != nil {
				if key == "" {
					key = k
				}
				all = append(all, items...)
				break
			}
		}
	}
	if key == "" {
		return pages[0]
	}
	out, _ := json.Marshal(map[string][]json.RawMessage{key: all})
	return out
}

func fetchModelsFromEndpoint(ctx context.Context, cli *http.Client, kind, profile, baseURL, apiKey, auth string, headers map[string]string) ([]FetchedModel, error) {
	if profile == ProfileCloudflare {
		return fetchCloudflareModels(ctx, cli, kind, baseURL, apiKey, headers)
	}
	gemini := profile == ProfileGemini
	var lastErr error
	for _, targetURL := range listURLs(kind, profile, baseURL) {
		var pages [][]byte
		next := targetURL
		for i := 0; next != "" && i < MaxModelPages; i++ {
			body, err := getList(ctx, cli, next, apiKey, auth, headers)
			if err != nil {
				lastErr = err
				break
			}
			pages = append(pages, body)
			next = NextPageURL(next, body)
		}
		if len(pages) == 0 {
			continue
		}
		models := filterForProfile(profile, kind, parseModelsPayload(MergeModelPages(pages), kind, gemini))
		if len(models) > 0 {
			return models, nil
		}
		lastErr = noModelsError("phản hồi không có model nào dùng được cho loại API này")
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("không gọi được endpoint /models")
	}
	return nil, lastErr
}

func getList(ctx context.Context, cli *http.Client, target, apiKey, auth string, headers map[string]string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if apiKey != "" {
		switch auth {
		case AuthGoogle:
			req.Header.Del("Authorization")
			req.Header.Set("x-goog-api-key", apiKey)
		case AuthXAPI:
			req.Header.Set("x-api-key", apiKey)
		default:
			if req.Header.Get("Authorization") == "" {
				req.Header.Set("Authorization", "Bearer "+apiKey)
			}
		}
	}
	resp, err := cli.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &listError{status: resp.StatusCode, message: providerMessage(body)}
	}
	return body, nil
}

// noModelsError là danh sách trả về được (nhà cung cấp nhận khoá) nhưng không
// có model nào của loại API đang hỏi.
type noModelsError string

func (e noModelsError) Error() string { return string(e) }

// listError là câu trả lời không thành công của đường liệt kê model, giữ lời
// của chính nhà cung cấp (đã gỡ đường link) để trang nói được lý do.
type listError struct {
	status  int
	message string
}

func (e *listError) Error() string {
	if e.message == "" {
		return fmt.Sprintf("HTTP %d", e.status)
	}
	return fmt.Sprintf("HTTP %d: %s", e.status, e.message)
}

// refused nói nhà cung cấp từ chối khoá (hay Account ID): Cloudflare trả 400
// "Authentication failed", nhà khác trả 401/403.
func (e *listError) refused() bool {
	return MemberStatus(e.status, e.message) == http.StatusUnauthorized || e.status == http.StatusForbidden ||
		(e.status == http.StatusBadRequest && strings.Contains(strings.ToLower(e.message), "auth"))
}

// providerMessage đọc lời lỗi theo các khuôn đã gặp: {"errors":[{"message"}]}
// (Cloudflare), {"error":{"message"}} (OpenAI, Google), {"message"}, {"detail"}.
func providerMessage(body []byte) string {
	var doc struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
		Detail  string          `json:"detail"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return ""
	}
	msg := ""
	switch {
	case len(doc.Errors) > 0:
		msg = doc.Errors[0].Message
	case len(doc.Error) > 0:
		var e struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(doc.Error, &e) == nil && e.Message != "" {
			msg = e.Message
		} else {
			_ = json.Unmarshal(doc.Error, &msg)
		}
	case doc.Message != "":
		msg = doc.Message
	default:
		msg = doc.Detail
	}
	msg = scrub.ScrubError(strings.TrimSpace(msg))
	if len(msg) > 200 {
		msg = msg[:200]
	}
	return msg
}

// cloudflarePageSize và cách lật trang theo đúng wrangler (CLI chính chủ,
// cloudflare/workers-sdk packages/wrangler/src/ai/utils.ts): per_page=50, tăng
// page tới khi một trang trả ít hơn 50 mục.
const cloudflarePageSize = 50

// CloudflareAPIRoot trả gốc ".../accounts/{id}/ai" của một địa chỉ Workers AI
// (gốc Decision ".../ai" hay gốc Embeddings ".../ai/v1"); rỗng khi không phải.
func CloudflareAPIRoot(baseURL string) string {
	b := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	b = strings.TrimSuffix(b, "/v1")
	if !strings.HasSuffix(b, "/ai") {
		return ""
	}
	return b
}

// fetchCloudflareModels đọc GET {gốc}/models/search như wrangler: phong bì
// {success, result:[...]}, mỗi model có name (tên gọi, ví dụ
// "@cf/baai/bge-m3"; id là UUID) và task.name (ví dụ "Text Embeddings").
// Embeddings lọc theo task "Text Embeddings"; Rerank theo task "Text
// Classification" (task Cloudflare gán cho bge-reranker-base) VÀ tên có
// "rerank", vì task ấy còn chứa model phân loại cảm xúc; Decision lọc model
// Clef và Jev
// (không công cụ chính chủ nào nói task của chúng).
func fetchCloudflareModels(ctx context.Context, cli *http.Client, kind, baseURL, apiKey string, headers map[string]string) ([]FetchedModel, error) {
	root := CloudflareAPIRoot(baseURL)
	if root == "" {
		return nil, fmt.Errorf("địa chỉ Cloudflare phải có dạng .../accounts/<Account ID>/ai")
	}
	q := url.Values{"per_page": {strconv.Itoa(cloudflarePageSize)}}
	switch kind {
	case KindEmbed:
		q.Set("task", "Text Embeddings")
	case KindRerank:
		q.Set("task", "Text Classification")
	}
	var out []FetchedModel
	seen := map[string]bool{}
	for page := 1; page <= MaxModelPages; page++ {
		q.Set("page", strconv.Itoa(page))
		body, err := getList(ctx, cli, root+"/models/search?"+q.Encode(), apiKey, AuthBearer, headers)
		if err != nil {
			if page == 1 {
				return nil, err
			}
			break
		}
		var doc struct {
			Success bool `json:"success"`
			Result  []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Task        *struct {
					Name string `json:"name"`
				} `json:"task"`
			} `json:"result"`
		}
		if err := json.Unmarshal(body, &doc); err != nil || !doc.Success {
			return nil, fmt.Errorf("Cloudflare không trả danh sách model")
		}
		for _, m := range doc.Result {
			name := strings.TrimSpace(m.Name)
			task := ""
			if m.Task != nil {
				task = m.Task.Name
			}
			ok := false
			switch kind {
			case KindEmbed:
				ok = strings.EqualFold(task, "Text Embeddings")
			case KindRerank:
				ok = strings.EqualFold(task, "Text Classification") && strings.Contains(strings.ToLower(name), "rerank")
			case KindSystemOne:
				low := strings.ToLower(name)
				ok = strings.Contains(low, "/clef") || strings.HasPrefix(low, "typesafe/")
			}
			if !ok || name == "" || seen[name] {
				continue
			}
			seen[name] = true
			out = append(out, FetchedModel{ID: name, Name: name, DisplayName: strings.TrimSpace(m.Description)})
		}
		if len(doc.Result) < cloudflarePageSize {
			break
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) == 0 {
		return nil, noModelsError("Cloudflare không liệt kê model nào cho loại API này")
	}
	return out, nil
}

// filterForProfile lọc danh sách của nhà không khai loại API trên từng model
// bằng quy ước tên đã đo hay đã tra:
//   - Jina (GET api.jina.ai/v1/models, đo 2026-12-07): mọi model trong một
//     danh sách, id mang tiền tố "jina-ai/" còn API rerank/embeddings nhận tên
//     trần; reranker là jina-reranker-*, jina-colbert-*.
//   - OpenAI (tài liệu chính chủ): /v1/models không có trường khả năng;
//     embeddings là text-embedding-*, decisions chỉ nhận gpt-6-luna.
func filterForProfile(profile, kind string, in []FetchedModel) []FetchedModel {
	var keep func(id string) bool
	strip := ""
	switch profile {
	case ProfileJina:
		strip = "jina-ai/"
		rerank := func(id string) bool {
			return strings.Contains(id, "reranker") || strings.Contains(id, "colbert")
		}
		switch kind {
		case KindRerank:
			keep = rerank
		case KindEmbed:
			keep = func(id string) bool {
				return !rerank(id) && (strings.Contains(id, "embedding") || strings.Contains(id, "clip"))
			}
		}
	case ProfileOpenAI:
		switch kind {
		case KindEmbed:
			keep = func(id string) bool { return strings.HasPrefix(id, "text-embedding-") }
		case KindSystemOne:
			keep = func(id string) bool { return strings.HasPrefix(id, "gpt-6-luna") }
		}
	}
	if keep == nil && strip == "" {
		return in
	}
	out := in[:0]
	for _, m := range in {
		id := strings.TrimPrefix(m.ID, strip)
		if keep != nil && !keep(strings.ToLower(id)) {
			continue
		}
		m.ID, m.Name = id, id
		out = append(out, m)
	}
	return out
}

// geminiMethods là phương thức Gemini của từng loại API; model không có phương
// thức nào trong đó thì không dùng được cho loại ấy.
var geminiMethods = map[string][]string{
	KindLive:      {"bidiGenerateContent"},
	KindEmbed:     {"embedContent", "batchEmbedContents"},
	KindSystemOne: {"createDecision"},
}

// cohereEndpoint là giá trị endpoints[] của Cohere cho từng loại API.
var cohereEndpoint = map[string]string{KindRerank: "rerank", KindEmbed: "embed"}

func parseModelsPayload(body []byte, kind string, gemini bool) []FetchedModel {
	var doc struct {
		Data []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
		Models []struct {
			ID                         string   `json:"id"`
			Name                       string   `json:"name"`
			DisplayName                string   `json:"displayName"`
			SupportedGenerationMethods []string `json:"supportedGenerationMethods"`
			Endpoints                  []string `json:"endpoints"`
		} `json:"models"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []FetchedModel
	add := func(id, display string) {
		id = strings.TrimSpace(id)
		id = strings.TrimPrefix(id, "models/")
		if id == "" {
			return
		}
		k := strings.ToLower(id)
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, FetchedModel{ID: id, Name: id, DisplayName: strings.TrimSpace(display)})
	}

	for _, d := range doc.Data {
		add(firstNonEmpty(d.ID, d.Name), "")
	}
	// Danh sách có khai phương thức thì model không khai phương thức nào là
	// model không gọi được bằng đường nào ở đây (genie-4 của Google, đo
	// 2026-12-07); danh sách không khai gì (cổng trung gian) thì giữ hết.
	anyMethods := false
	for _, m := range doc.Models {
		anyMethods = anyMethods || len(m.SupportedGenerationMethods) > 0
	}
	for _, m := range doc.Models {
		if gemini && anyMethods {
			ok := false
			for _, want := range geminiMethods[kind] {
				ok = ok || hasMethod(m.SupportedGenerationMethods, want)
			}
			if !ok {
				continue
			}
		}
		if want := cohereEndpoint[kind]; want != "" && m.Endpoints != nil && !hasMethod(m.Endpoints, want) {
			continue
		}
		add(firstNonEmpty(m.Name, m.ID), m.DisplayName)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func hasMethod(methods []string, want string) bool {
	for _, m := range methods {
		if strings.EqualFold(strings.TrimSpace(m), want) {
			return true
		}
	}
	return false
}

// CatalogHint gợi ý model từ model_modes và pricing_base khi nhà cung cấp
// không có endpoint /models (vd Voyage AI).
func CatalogHint(db *store.DB, kind, dialect, baseURL string) []FetchedModel {
	if db == nil {
		return nil
	}
	hostHint := ""
	if u, err := url.Parse(strings.TrimSpace(baseURL)); err == nil {
		hostHint = strings.ToLower(u.Hostname())
	}
	dialect = strings.ToLower(strings.TrimSpace(dialect))

	wantMode := ""
	switch kind {
	case KindEmbed:
		wantMode = "embedding"
	case KindRerank:
		wantMode = "rerank"
	}

	var candidates []string
	seen := map[string]bool{}
	addCand := func(m string) {
		m = strings.TrimSpace(m)
		if m == "" {
			return
		}
		k := strings.ToLower(m)
		if seen[k] {
			return
		}
		seen[k] = true
		candidates = append(candidates, m)
	}

	if kind == KindSystemOne {
		// Bảng mode của LiteLLM gọi model quyết định là "decisions" hoặc
		// "evaluation" (đo trên dữ liệu thật 2026-12-07: 11 và 42 model).
		rows, err := db.SQL().Query(`SELECT DISTINCT model FROM model_modes WHERE lower(mode) IN ('decisions', 'evaluation') ORDER BY model`)
		if err == nil {
			for rows.Next() {
				var m string
				if rows.Scan(&m) == nil {
					addCand(m)
				}
			}
			_ = rows.Close()
		}
	}
	if wantMode != "" {
		rows, err := db.SQL().Query(`SELECT DISTINCT model FROM model_modes WHERE lower(mode) = ? ORDER BY model`, wantMode)
		if err == nil {
			for rows.Next() {
				var m string
				if rows.Scan(&m) == nil {
					addCand(m)
				}
			}
			_ = rows.Close()
		}
	}
	if kind == KindLive || (len(candidates) == 0 && kind != KindSystemOne) {
		rows, err := db.SQL().Query(`SELECT DISTINCT model FROM pricing_base ORDER BY model`)
		if err == nil {
			for rows.Next() {
				var m string
				if rows.Scan(&m) == nil {
					addCand(m)
				}
			}
			_ = rows.Close()
		}
	}

	isVoyage := dialect == "voyage" || strings.Contains(hostHint, "voyageai")
	isCohere := dialect == "cohere" || strings.Contains(hostHint, "cohere")
	isGemini := dialect == "gemini" || strings.Contains(hostHint, "googleapis")
	isOpenAI := strings.Contains(hostHint, "openai.com")
	hostProfile := ""
	if p, ok := ProfileForBase(baseURL); ok {
		hostProfile = p.ID
	}

	var out []FetchedModel
	for _, m := range candidates {
		low := strings.ToLower(m)
		base := low
		if i := strings.LastIndexByte(low, '/'); i >= 0 {
			base = low[i+1:]
		}
		match := false
		switch {
		case kind == KindRerank && isVoyage:
			match = voyageRerankRe.MatchString(base) || strings.HasPrefix(base, "voyage-rerank-")
		case kind == KindRerank && isCohere:
			match = strings.HasPrefix(low, "cohere/") || strings.HasPrefix(base, "rerank-english") ||
				strings.HasPrefix(base, "rerank-multilingual") || strings.HasPrefix(base, "rerank-v3") ||
				strings.HasPrefix(base, "rerank-v4")
		case kind == KindEmbed && isVoyage:
			match = strings.HasPrefix(base, "voyage-") && !strings.Contains(base, "rerank")
		case kind == KindEmbed && isGemini:
			match = strings.Contains(base, "gemini-embedding") || strings.HasPrefix(base, "text-embedding-004") || strings.HasPrefix(base, "embedding-001")
		case kind == KindEmbed && isOpenAI:
			match = strings.HasPrefix(base, "text-embedding-")
		case kind == KindLive:
			match = strings.Contains(base, "live") || strings.Contains(base, "native-audio")
		case kind == KindSystemOne:
			switch {
			case isGemini:
				match = strings.HasPrefix(base, "gemini-")
			case hostProfile == ProfileTypeSafe:
				match = strings.HasPrefix(base, "jev")
			case hostProfile == ProfileOpenAI:
				match = strings.HasPrefix(base, "gpt-")
			case hostProfile == ProfileScaleDown:
				match = strings.Contains(low, "scaledown") || strings.HasPrefix(base, "classify")
			default:
				match = true
			}
		default:
			match = wantMode != ""
		}
		if match {
			out = append(out, FetchedModel{
				ID:              base,
				Name:            base,
				Mode:            wantMode,
				FromCatalogHint: true,
			})
		}
	}
	dedup := make([]FetchedModel, 0, len(out))
	dSeen := map[string]bool{}
	for _, fm := range out {
		k := strings.ToLower(fm.ID)
		if dSeen[k] {
			continue
		}
		dSeen[k] = true
		dedup = append(dedup, fm)
	}
	sort.Slice(dedup, func(i, j int) bool { return dedup[i].ID < dedup[j].ID })
	return dedup
}
