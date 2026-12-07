package extraprov

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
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
	if apiKey == "" || baseURL == "" {
		members, _ = ResolveSourceMembers(db, secret, host, src)
	}
	if apiKey == "" {
		for _, m := range members {
			if m.APIKey != "" {
				apiKey = m.APIKey
				if proxyURL == "" {
					proxyURL = m.ProxyURL
				}
				break
			}
		}
	}
	// Để trống địa chỉ mà mượn khoá: hỏi đúng nhà của khoá mượn, theo khuôn
	// của khoá mượn (cùng luật với lúc lưu và lúc gọi).
	// Khuôn và kiểu gửi khoá: của khoá mượn khi địa chỉ lấy từ khoá mượn, không
	// thì của nhà nhận ra được từ địa chỉ, mặc định Bearer.
	var ep Endpoint
	if baseURL == "" {
		bep, ok, errB := BorrowedEndpoint(members)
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
		baseURL = "https://generativelanguage.googleapis.com"
	}

	var fetchErr string
	if baseURL != "" {
		cli := &http.Client{Timeout: 15 * time.Second}
		if clientFn != nil {
			cli = clientFn(proxyURL)
		}
		rCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		models, errFetch := fetchModelsFromEndpoint(rCtx, cli, kind, gemini, baseURL, apiKey, auth, headers)
		if errFetch == nil && len(models) > 0 {
			return FetchModelsResult{Models: models, Source: "endpoint"}, nil
		}
		if errFetch != nil {
			fetchErr = scrub.ScrubError(errFetch.Error())
		}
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

func fetchModelsFromEndpoint(ctx context.Context, cli *http.Client, kind string, gemini bool, baseURL, apiKey, auth string, headers map[string]string) ([]FetchedModel, error) {
	var urls []string
	if gemini {
		if strings.HasSuffix(baseURL, "/v1beta") || strings.HasSuffix(baseURL, "/v1") {
			urls = []string{baseURL + "/models"}
		} else {
			urls = []string{baseURL + "/v1beta/models"}
		}
	} else {
		urls = []string{baseURL + "/models"}
		if !strings.HasSuffix(baseURL, "/v1") {
			urls = append(urls, baseURL+"/v1/models")
		}
	}

	var lastErr error
	for _, targetURL := range urls {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
		if err != nil {
			lastErr = err
			continue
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
			lastErr = err
			continue
		}
		body, errRead := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		_ = resp.Body.Close()
		if errRead != nil {
			lastErr = errRead
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			continue
		}
		models := parseModelsPayload(body, kind, gemini)
		if len(models) > 0 {
			return models, nil
		}
		lastErr = fmt.Errorf("phản hồi không có model nào")
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("không gọi được endpoint /models")
	}
	return nil, lastErr
}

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
	for _, m := range doc.Models {
		if gemini && len(m.SupportedGenerationMethods) > 0 {
			if kind == KindLive && !hasMethod(m.SupportedGenerationMethods, "bidiGenerateContent") {
				continue
			}
			if kind == KindEmbed && !hasMethod(m.SupportedGenerationMethods, "embedContent") && !hasMethod(m.SupportedGenerationMethods, "batchEmbedContents") {
				continue
			}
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
	if kind == KindLive || len(candidates) == 0 {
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
