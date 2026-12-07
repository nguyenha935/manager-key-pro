package rerank

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	errscrub "github.com/nguyenha935/manager-key-pro/internal/scrub"
)

func protocolsOf(dialect string) []string {
	switch dialect {
	case DialectVoyage:
		return []string{ProtocolVoyage, ProtocolCohere}
	case DialectTEI:
		return []string{ProtocolTEI, ProtocolCohere}
	case DialectCohere, DialectOpenAI:
		return []string{ProtocolCohere, ProtocolVoyage, ProtocolTEI}
	case DialectCloudflare:
		return []string{ProtocolCloudflare}
	default:
		return nil
	}
}

// endpointOf ghép địa chỉ đích rerank chống lỗi nối lặp /v1/v1/rerank và tự
// chuẩn hoá đường /compatibility/v1 của Cohere về gốc /v2/rerank.
func endpointOf(baseURL, dialect, protocol string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		return ""
	}
	low := strings.ToLower(base)

	if protocol == ProtocolCloudflare || dialect == DialectCloudflare {
		// Model nằm trên đường dẫn: bộ gọi nối thêm "/{model}". Gốc Embeddings
		// (".../ai/v1") cũng đưa về ".../ai".
		root := extraprov.CloudflareAPIRoot(base)
		if root == "" {
			return ""
		}
		return root + "/run"
	}

	if protocol == ProtocolTEI || dialect == DialectTEI {
		if strings.HasSuffix(low, "/rerank") {
			return base
		}
		return base + "/rerank"
	}

	isCohereHost := false
	if u, err := url.Parse(base); err == nil {
		h := strings.ToLower(u.Hostname())
		isCohereHost = h == "api.cohere.com" || h == "api.cohere.ai"
	}
	hadCompat := strings.HasSuffix(low, "/compatibility/v1")
	if hadCompat {
		base = strings.TrimRight(base[:len(base)-len("/compatibility/v1")], "/")
		low = strings.ToLower(base)
	}
	if dialect == DialectCohere || isCohereHost || hadCompat {
		if strings.HasSuffix(low, "/rerank") {
			return base
		}
		if strings.HasSuffix(low, "/v1") || strings.HasSuffix(low, "/v2") {
			return base + "/rerank"
		}
		return base + "/v2/rerank"
	}

	if strings.HasSuffix(low, "/rerank") {
		return base
	}
	if strings.HasSuffix(low, "/v1") || strings.HasSuffix(low, "/v2") {
		return base + "/rerank"
	}
	return base + "/v1/rerank"
}

type callResult struct {
	status      int
	items       []rankedItem
	tokens      int64
	searchUnits int64
	usage       bool
	message     string
	retryAfter  time.Duration
}

func (r callResult) ok() bool { return r.status == http.StatusOK && len(r.items) > 0 }

func (s *Service) invoke(ctx context.Context, c catalog.ConfigCredential, globalProxy string,
	t target, protocol string, req rerankRequest) callResult {
	endpoint := endpointOf(c.BaseURL, t.Dialect, protocol)
	if endpoint == "" {
		return callResult{message: "nguồn này chưa khai địa chỉ gốc"}
	}
	cli := s.client(c.ProxyURL, globalProxy)
	switch protocol {
	case ProtocolCohere:
		return callCohere(ctx, cli, endpoint, c, t.Upstream, req)
	case ProtocolVoyage:
		return callVoyage(ctx, cli, endpoint, c, t.Upstream, req)
	case ProtocolTEI:
		return callTEI(ctx, cli, endpoint, c, req)
	case ProtocolCloudflare:
		return callCloudflare(ctx, cli, endpoint+"/"+t.Upstream, c, req)
	default:
		return callResult{message: "giao thức rerank không được hỗ trợ"}
	}
}

func headersOf(c catalog.ConfigCredential) map[string]string {
	out := make(map[string]string, len(c.Headers)+1)
	for k, v := range c.Headers {
		out[k] = v
	}
	if c.APIKey != "" {
		out["Authorization"] = "Bearer " + c.APIKey
	}
	return out
}

func postJSON(ctx context.Context, client *http.Client, endpoint string, headers map[string]string,
	payload any) (int, http.Header, []byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, nil, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, nil, nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		httpReq.Header.Set(k, v)
	}
	resp, err := client.Do(httpReq)
	if err != nil {
		return 0, nil, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return resp.StatusCode, resp.Header, nil, err
	}
	if len(raw) > maxResponseBytes {
		return resp.StatusCode, resp.Header, nil, fmt.Errorf("phản hồi vượt %d MB", maxResponseBytes>>20)
	}
	return resp.StatusCode, resp.Header, raw, nil
}

func validateItems(items []rankedItem, docCount int) error {
	if len(items) == 0 {
		return fmt.Errorf("phản hồi không có kết quả xếp hạng nào")
	}
	for _, it := range items {
		if it.Index < 0 || it.Index >= docCount {
			return fmt.Errorf("nhà cung cấp trả chỉ số %d vượt ngoài %d tài liệu", it.Index, docCount)
		}
	}
	return nil
}

func callCohere(ctx context.Context, client *http.Client, endpoint string, c catalog.ConfigCredential,
	upModel string, req rerankRequest) callResult {
	payload := map[string]any{
		"model":            upModel,
		"query":            req.query,
		"documents":        req.docs,
		"return_documents": false,
	}
	if req.topN > 0 {
		payload["top_n"] = req.topN
	}
	if req.maxTokensPerDoc > 0 {
		payload["max_tokens_per_doc"] = req.maxTokensPerDoc
	}
	status, hdr, raw, err := postJSON(ctx, client, endpoint, headersOf(c), payload)
	if err != nil {
		return callResult{status: status, message: scrub(err.Error())}
	}
	if status != http.StatusOK {
		return callResult{status: status, message: errorMessage(raw, status), retryAfter: retryAfter(hdr)}
	}
	var doc struct {
		Results []struct {
			Index          int      `json:"index"`
			RelevanceScore *float64 `json:"relevance_score"`
			Score          *float64 `json:"score"`
		} `json:"results"`
		Usage *struct {
			TotalTokens  int64 `json:"total_tokens"`
			PromptTokens int64 `json:"prompt_tokens"`
			InputTokens  int64 `json:"input_tokens"`
			SearchUnits  int64 `json:"search_units"`
		} `json:"usage"`
		Meta *struct {
			BilledUnits *struct {
				SearchUnits int64 `json:"search_units"`
			} `json:"billed_units"`
			Tokens *struct {
				InputTokens int64 `json:"input_tokens"`
			} `json:"tokens"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return callResult{status: status, message: "phản hồi không phải JSON"}
	}
	items := make([]rankedItem, 0, len(doc.Results))
	for _, r := range doc.Results {
		sc := 0.0
		if r.RelevanceScore != nil {
			sc = *r.RelevanceScore
		} else if r.Score != nil {
			sc = *r.Score
		}
		items = append(items, rankedItem{Index: r.Index, Score: sc})
	}
	if err := validateItems(items, len(req.docs)); err != nil {
		return callResult{status: status, message: err.Error()}
	}
	res := callResult{status: status, items: items}
	if doc.Usage != nil {
		switch {
		case doc.Usage.PromptTokens > 0:
			res.tokens = doc.Usage.PromptTokens
		case doc.Usage.InputTokens > 0:
			res.tokens = doc.Usage.InputTokens
		case doc.Usage.TotalTokens > 0:
			res.tokens = doc.Usage.TotalTokens
		}
		if doc.Usage.SearchUnits > 0 {
			res.searchUnits = doc.Usage.SearchUnits
		}
	}
	if doc.Meta != nil {
		if doc.Meta.BilledUnits != nil && doc.Meta.BilledUnits.SearchUnits > 0 {
			res.searchUnits = doc.Meta.BilledUnits.SearchUnits
		}
		if res.tokens == 0 && doc.Meta.Tokens != nil && doc.Meta.Tokens.InputTokens > 0 {
			res.tokens = doc.Meta.Tokens.InputTokens
		}
	}
	res.usage = res.tokens > 0 || res.searchUnits > 0
	return res
}

func callVoyage(ctx context.Context, client *http.Client, endpoint string, c catalog.ConfigCredential,
	upModel string, req rerankRequest) callResult {
	payload := map[string]any{
		"model":            upModel,
		"query":            req.query,
		"documents":        req.docs,
		"return_documents": false,
	}
	if req.topN > 0 {
		payload["top_k"] = req.topN
	}
	if req.truncation != nil {
		payload["truncation"] = *req.truncation
	}
	status, hdr, raw, err := postJSON(ctx, client, endpoint, headersOf(c), payload)
	if err != nil {
		return callResult{status: status, message: scrub(err.Error())}
	}
	if status != http.StatusOK {
		return callResult{status: status, message: errorMessage(raw, status), retryAfter: retryAfter(hdr)}
	}
	var doc struct {
		Data []struct {
			Index          int     `json:"index"`
			RelevanceScore float64 `json:"relevance_score"`
		} `json:"data"`
		Usage *struct {
			TotalTokens int64 `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return callResult{status: status, message: "phản hồi không phải JSON"}
	}
	items := make([]rankedItem, 0, len(doc.Data))
	for _, r := range doc.Data {
		items = append(items, rankedItem{Index: r.Index, Score: r.RelevanceScore})
	}
	if err := validateItems(items, len(req.docs)); err != nil {
		return callResult{status: status, message: err.Error()}
	}
	res := callResult{status: status, items: items}
	if doc.Usage != nil && doc.Usage.TotalTokens > 0 {
		res.tokens = doc.Usage.TotalTokens
		res.usage = true
	}
	return res
}

func callTEI(ctx context.Context, client *http.Client, endpoint string, c catalog.ConfigCredential,
	req rerankRequest) callResult {
	payload := map[string]any{
		"query":       req.query,
		"texts":       req.docs,
		"raw_scores":  false,
		"return_text": false,
		"truncate":    true,
	}
	if req.truncation != nil {
		payload["truncate"] = *req.truncation
	}
	status, hdr, raw, err := postJSON(ctx, client, endpoint, headersOf(c), payload)
	if err != nil {
		return callResult{status: status, message: scrub(err.Error())}
	}
	if status != http.StatusOK {
		return callResult{status: status, message: errorMessage(raw, status), retryAfter: retryAfter(hdr)}
	}
	var list []struct {
		Index int     `json:"index"`
		Score float64 `json:"score"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return callResult{status: status, message: "phản hồi không phải mảng JSON của TEI"}
	}
	items := make([]rankedItem, 0, len(list))
	for _, r := range list {
		items = append(items, rankedItem{Index: r.Index, Score: r.Score})
	}
	if err := validateItems(items, len(req.docs)); err != nil {
		return callResult{status: status, message: err.Error()}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Score > items[j].Score })
	if req.topN > 0 && len(items) > req.topN {
		items = items[:req.topN]
	}
	return callResult{status: status, items: items}
}

// callCloudflare gọi reranker của Workers AI (@cf/baai/bge-reranker-base).
// Theo schema chính chủ (schema-input/output.json, tra 2026-12-07): thân là
// {query, contexts:[{text}], top_k}, kết quả {response:[{id, score}]} với id là
// chỉ số tài liệu; API REST bọc nó trong {result, success, errors}. Workers AI
// không khai số token, nên lượt này chốt theo ước lượng như TEI.
func callCloudflare(ctx context.Context, client *http.Client, endpoint string, c catalog.ConfigCredential,
	req rerankRequest) callResult {
	contexts := make([]map[string]string, 0, len(req.docs))
	for _, d := range req.docs {
		contexts = append(contexts, map[string]string{"text": d})
	}
	payload := map[string]any{"query": req.query, "contexts": contexts}
	if req.topN > 0 {
		payload["top_k"] = req.topN
	}
	status, hdr, raw, err := postJSON(ctx, client, endpoint, headersOf(c), payload)
	if err != nil {
		return callResult{status: status, message: scrub(err.Error())}
	}
	if status != http.StatusOK {
		return callResult{status: status, message: errorMessage(raw, status), retryAfter: retryAfter(hdr)}
	}
	type ranked struct {
		Response []struct {
			ID    int     `json:"id"`
			Score float64 `json:"score"`
		} `json:"response"`
	}
	var doc struct {
		ranked
		Result *ranked `json:"result"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return callResult{status: status, message: "phản hồi không phải JSON"}
	}
	list := doc.Response
	if doc.Result != nil {
		list = doc.Result.Response
	}
	items := make([]rankedItem, 0, len(list))
	for _, r := range list {
		items = append(items, rankedItem{Index: r.ID, Score: r.Score})
	}
	if err := validateItems(items, len(req.docs)); err != nil {
		return callResult{status: status, message: err.Error()}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Score > items[j].Score })
	if req.topN > 0 && len(items) > req.topN {
		items = items[:req.topN]
	}
	return callResult{status: status, items: items}
}

// scrub khử địa chỉ máy chủ, URL, IP nội bộ và khoá khỏi câu lỗi trước khi trả khách.
func scrub(s string) string {
	return errscrub.ScrubError(s)
}

func errorMessage(raw []byte, status int) string {
	var top struct {
		Error   any    `json:"error"`
		Message string `json:"message"`
		Detail  string `json:"detail"`
		// Errors là khuôn lỗi của API Cloudflare: {"success":false,"errors":[{"code","message"}]}.
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(raw, &top) == nil {
		for _, e := range top.Errors {
			if strings.TrimSpace(e.Message) != "" {
				return scrub(e.Message)
			}
		}
		switch e := top.Error.(type) {
		case string:
			if strings.TrimSpace(e) != "" {
				return scrub(e)
			}
		case map[string]any:
			if m, _ := e["message"].(string); strings.TrimSpace(m) != "" {
				return scrub(m)
			}
		}
		if strings.TrimSpace(top.Message) != "" {
			return scrub(top.Message)
		}
		if strings.TrimSpace(top.Detail) != "" {
			return scrub(top.Detail)
		}
	}
	if txt := strings.TrimSpace(string(raw)); txt != "" && len(txt) < 400 {
		return scrub(txt)
	}
	return fmt.Sprintf("nhà cung cấp trả mã %d", status)
}

func retryAfter(hdr http.Header) time.Duration {
	if hdr == nil {
		return 0
	}
	v := strings.TrimSpace(hdr.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if sec, err := strconv.Atoi(v); err == nil && sec > 0 {
		return time.Duration(sec) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}
