package pricing

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/hostcfg"
	"github.com/nguyenha935/manager-key-pro/internal/hostpath"
	"github.com/nguyenha935/manager-key-pro/internal/upstreamhttp"
)

// Nguồn giá CHÍNH NHÀ CUNG CẤP.
//
// Ba danh mục công khai (models.dev, litellm, openrouter) niêm yết giá của nhà
// phát hành và của vài nhà bán lại lớn. Chúng không biết gì về những endpoint
// trong config.yaml của máy chủ này — và chính những endpoint đó mới là nơi
// tiền được trả. Nhiều endpoint trả giá của họ ngay trong /v1/models, từng
// model, tính bằng đô cho mỗi triệu token. Đây là nguồn đúng nhất có thể có
// cho một model đi qua endpoint đó, nên nó đứng TRÊN mọi danh mục công khai và
// chỉ dưới giá người vận hành tự đặt.
//
// Không có gì được đoán: endpoint không trả pricing thì không có hàng nào, và
// model đó vẫn "chưa có giá" cho tới khi có nguồn khác hoặc admin đặt tay.

// ProviderSourcePrefix đánh dấu hàng giá đến từ chính endpoint.
const ProviderSourcePrefix = "provider:"

// configPath là config.yaml của máy chủ, hỏi lại ở mỗi lần dùng nên đổi
// đường dẫn trong trang quản trị có hiệu lực ngay. Biến để test thay được.
var configPath = hostpath.Path

// providerEndpoint là một endpoint có khoá, đủ để hỏi /v1/models.
type providerEndpoint struct {
	Host   string
	Base   string
	APIKey string
}

// hostPricingConfig chỉ đọc đúng những trường cần để hỏi giá, theo tên khoá của
// khuôn cũ mà hostcfg.Read đưa mọi tệp về; thiếu khoá thì bỏ qua khối đó chứ
// không đoán.
type hostPricingConfig struct {
	GeminiKey    []pricingKeyBlock `yaml:"gemini-api-key"`
	ClaudeKey    []pricingKeyBlock `yaml:"claude-api-key"`
	CodexKey     []pricingKeyBlock `yaml:"codex-api-key"`
	XAIKey       []pricingKeyBlock `yaml:"xai-api-key"`
	OpenAICompat []pricingCompat   `yaml:"openai-compatibility"`
}

type pricingKeyBlock struct {
	APIKey  string `yaml:"api-key"`
	BaseURL string `yaml:"base-url"`
}

type pricingCompat struct {
	BaseURL       string            `yaml:"base-url"`
	APIKey        string            `yaml:"api-key"`
	APIKeyEntries []pricingKeyBlock `yaml:"api-key-entries"`
}

// providerEndpoints đọc config.yaml và trả một endpoint cho mỗi địa chỉ gốc có
// khoá. Nhiều khoá cùng một địa chỉ thì hỏi một lần: giá thuộc về endpoint,
// không thuộc về khoá.
func providerEndpoints(path string) ([]providerEndpoint, error) {
	if path == "" {
		return nil, nil
	}
	var cfg hostPricingConfig
	if errRead := hostcfg.Read(path, &cfg); errRead != nil {
		return nil, fmt.Errorf("đọc cấu hình máy chủ: %w", errRead)
	}
	byHost := map[string]providerEndpoint{}
	add := func(base, key string) {
		base, key = strings.TrimSpace(base), strings.TrimSpace(key)
		if base == "" || key == "" {
			return
		}
		u, errURL := url.Parse(base)
		if errURL != nil || u.Host == "" {
			return
		}
		if _, seen := byHost[u.Host]; seen {
			return
		}
		// Nhiều endpoint khai địa chỉ gốc đã có sẵn "/v1"; ghép thêm "/v1/models"
		// vào đó ra "/v1/v1/models" và 404. Cắt đuôi ấy đi trước.
		root := strings.TrimRight(base, "/")
		root = strings.TrimSuffix(root, "/v1")
		byHost[u.Host] = providerEndpoint{Host: u.Host, Base: root, APIKey: key}
	}
	for _, group := range [][]pricingKeyBlock{cfg.GeminiKey, cfg.ClaudeKey, cfg.CodexKey, cfg.XAIKey} {
		for _, b := range group {
			add(b.BaseURL, b.APIKey)
		}
	}
	for _, c := range cfg.OpenAICompat {
		key := c.APIKey
		if key == "" && len(c.APIKeyEntries) > 0 {
			key = c.APIKeyEntries[0].APIKey
		}
		add(c.BaseURL, key)
	}
	out := make([]providerEndpoint, 0, len(byHost))
	for _, e := range byHost {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Host < out[j].Host })
	return out, nil
}

// providerSources dựng một nguồn cho mỗi endpoint. Khoá chỉ sống trong hàm tải
// và không bao giờ đi vào mã nguồn, báo cáo hay nhật ký.
func providerSources(path string) ([]Source, error) {
	endpoints, err := providerEndpoints(path)
	if err != nil {
		return nil, err
	}
	out := make([]Source, 0, len(endpoints))
	for _, e := range endpoints {
		e := e
		out = append(out, Source{
			ID:    ProviderSourcePrefix + e.Host,
			URL:   e.Base + "/v1/models",
			Fetch: func(ctx context.Context) ([]byte, error) { return authGet(ctx, e.Base+"/v1/models", e.APIKey) },
			Parse: parseProviderModels,
		})
	}
	return out, nil
}

// authGet tải một địa chỉ với khoá của endpoint. Lỗi trả về chỉ mang địa chỉ
// và mã trạng thái — không bao giờ mang khoá.
func authGet(ctx context.Context, address, apiKey string) ([]byte, error) {
	req, errReq := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if errReq != nil {
		return nil, fmt.Errorf("dựng yêu cầu %s: %w", address, errReq)
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("x-api-key", apiKey)
	// Bộ gọi chung đi theo mọi lệnh chuyển hướng vì nó tải bảng giá công khai; ở đây
	// request mang khoá.
	client := *httpClient
	client.CheckRedirect = upstreamhttp.SameOrigin
	resp, errDo := client.Do(req)
	if errDo != nil {
		return nil, fmt.Errorf("gọi %s: %w", address, errDo)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s trả %d", address, resp.StatusCode)
	}
	body, errRead := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if errRead != nil {
		return nil, fmt.Errorf("đọc thân trả lời %s: %w", address, errRead)
	}
	return body, nil
}

// parseProviderModels đọc /v1/models của một endpoint và giữ những model có
// khai giá.
//
// Hai cách khai gặp trên thực tế: khối "pricing" theo đô cho mỗi triệu token
// (input, output, cache_read, cache_write, unit=per_1m_tokens) như một số nhà;
// và khối "pricing" theo đô cho MỖI token dạng chuỗi (prompt, completion) như
// OpenRouter và các endpoint mô phỏng nó. Model không có khối giá thì bị bỏ
// qua — không có giá thì không có hàng, không đoán.
func parseProviderModels(raw []byte) ([]BaseRow, error) {
	var doc struct {
		Data []struct {
			ID      string          `json:"id"`
			Pricing json.RawMessage `json:"pricing"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("đọc /v1/models: %w", err)
	}
	out := make([]BaseRow, 0, len(doc.Data))
	for _, m := range doc.Data {
		if m.ID == "" || len(m.Pricing) == 0 || string(m.Pricing) == "null" {
			continue
		}
		row, ok := providerPricingRow(m.ID, m.Pricing)
		if ok {
			out = append(out, row)
		}
	}
	return out, nil
}

func providerPricingRow(id string, raw json.RawMessage) (BaseRow, bool) {
	var perMillion struct {
		Input      *float64 `json:"input"`
		Output     *float64 `json:"output"`
		CacheRead  *float64 `json:"cache_read"`
		CacheWrite *float64 `json:"cache_write"`
		Unit       string   `json:"unit"`
		Currency   string   `json:"currency"`
	}
	if err := json.Unmarshal(raw, &perMillion); err == nil && perMillion.Input != nil && perMillion.Output != nil {
		if perMillion.Currency != "" && !strings.EqualFold(perMillion.Currency, "USD") {
			return BaseRow{}, false
		}
		scale := 1.0
		switch strings.ToLower(perMillion.Unit) {
		case "", "per_1m_tokens", "per_million_tokens", "per_1m":
		case "per_1k_tokens", "per_1k":
			scale = 1000
		case "per_token":
			scale = 1_000_000
		default:
			return BaseRow{}, false
		}
		mul := func(v *float64) *float64 {
			if v == nil {
				return nil
			}
			x := *v * scale
			return &x
		}
		// IsPublisher false: đọc được giá từ một endpoint chỉ nói đó là giá
		// ENDPOINT ẤY TÍNH, không nói đó là giá nhà phát hành công bố. Gán true
		// ở đây từng làm mọi router bán lại mang mức tin cậy cao nhất.
		return BaseRow{
			Model: id, IsPublisher: false,
			InputPerMtok: mul(perMillion.Input), OutputPerMtok: mul(perMillion.Output),
			CachedPerMtok: mul(perMillion.CacheRead), CacheCreationPerMtok: mul(perMillion.CacheWrite),
		}, true
	}
	// Dạng OpenRouter: đô cho mỗi token, viết thành chuỗi.
	var perToken struct {
		Prompt     string `json:"prompt"`
		Completion string `json:"completion"`
		CacheRead  string `json:"input_cache_read"`
		CacheWrite string `json:"input_cache_write"`
	}
	if err := json.Unmarshal(raw, &perToken); err != nil || perToken.Prompt == "" || perToken.Completion == "" {
		return BaseRow{}, false
	}
	toMillion := func(s string) *float64 {
		f, errParse := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if errParse != nil || f < 0 {
			return nil
		}
		x := f * 1_000_000
		return &x
	}
	in, out := toMillion(perToken.Prompt), toMillion(perToken.Completion)
	if in == nil || out == nil {
		return BaseRow{}, false
	}
	return BaseRow{
		Model: id, IsPublisher: false,
		InputPerMtok: in, OutputPerMtok: out,
		CachedPerMtok: toMillion(perToken.CacheRead), CacheCreationPerMtok: toMillion(perToken.CacheWrite),
	}, true
}

// isProviderSource cho biết một hàng giá có đến từ chính endpoint hay không.
func isProviderSource(source string) bool { return strings.HasPrefix(source, ProviderSourcePrefix) }
