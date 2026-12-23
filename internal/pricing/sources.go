package pricing

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// BaseRow là một hàng của bảng pricing_base: đơn giá đô cho mỗi triệu token,
// đúng như nguồn niêm yết.
//
// Bốn đơn giá là con trỏ vì "nguồn không nêu" khác hẳn "nguồn nêu số không".
// Gộp hai chuyện đó vào số 0 sẽ biến một model chưa ai báo giá đệm thành một
// model có giá đệm bằng không, tức miễn phí phần đệm.
type BaseRow struct {
	Source               string   `json:"source"`
	Model                string   `json:"model"`
	InputPerMtok         *float64 `json:"input_per_mtok"`
	OutputPerMtok        *float64 `json:"output_per_mtok"`
	CachedPerMtok        *float64 `json:"cached_per_mtok"`
	CacheCreationPerMtok *float64 `json:"cache_creation_per_mtok"`
	// PerCallCredit là đơn giá USD cho một lượt gọi (ví dụ input_cost_per_query
	// của Cohere Rerank trong LiteLLM). baseRow quy đổi sang micro-credit.
	PerCallCredit *float64 `json:"per_call_credit,omitempty"`
	// Tiers là các bậc giá của request dài, xếp theo ngưỡng tăng dần.
	Tiers       []BaseTier `json:"tiers,omitempty"`
	IsPublisher bool       `json:"is_publisher"`
	// Mode là loại model nguồn khai, hiện chỉ litellm khai ("embedding",
	// "chat"...). Nó không đụng tới giá; replaceSource chép nó sang bảng
	// model_modes để đường embeddings nhận ra model mà tên không nói gì.
	Mode string `json:"mode,omitempty"`
	// domestic: hàng của chính nhà phát hành nhưng ở cổng bán nội địa của họ. Chỉ
	// dùng khi cổng quốc tế không niêm yết model ấy, xem mergeRows.
	domestic bool
}

// BaseTier là bộ giá áp cho CẢ request khi tổng token vào lớn hơn Above. Hai ô
// cache nil nghĩa nguồn không nêu, như ở BaseRow.
type BaseTier struct {
	Above                int64    `json:"above"`
	InputPerMtok         *float64 `json:"input_per_mtok"`
	OutputPerMtok        *float64 `json:"output_per_mtok"`
	CachedPerMtok        *float64 `json:"cached_per_mtok"`
	CacheCreationPerMtok *float64 `json:"cache_creation_per_mtok"`
}

// withTiers gắn các bậc dùng được vào hàng và xếp theo ngưỡng. Ô bậc không nêu
// thì giữ giá của chính hàng. Bậc hỏng chỉ mất chính nó, không kéo theo hàng.
func (r BaseRow) withTiers(tiers []BaseTier) BaseRow {
	r.Tiers = nil
	own := func(v, row *float64) *float64 {
		if v == nil {
			return row
		}
		return v
	}
	seen := map[int64]bool{}
	for _, t := range tiers {
		t.InputPerMtok = own(t.InputPerMtok, r.InputPerMtok)
		t.OutputPerMtok = own(t.OutputPerMtok, r.OutputPerMtok)
		t.CachedPerMtok = own(t.CachedPerMtok, r.CachedPerMtok)
		t.CacheCreationPerMtok = own(t.CacheCreationPerMtok, r.CacheCreationPerMtok)
		if t.Above <= 0 || seen[t.Above] || !rowComplete(BaseRow{
			InputPerMtok: t.InputPerMtok, OutputPerMtok: t.OutputPerMtok,
			CachedPerMtok: t.CachedPerMtok, CacheCreationPerMtok: t.CacheCreationPerMtok}) {
			continue
		}
		seen[t.Above] = true
		r.Tiers = append(r.Tiers, t)
	}
	sort.Slice(r.Tiers, func(i, j int) bool { return r.Tiers[i].Above < r.Tiers[j].Above })
	return r
}

// at là hàng giá này áp cho một request có hơn above token vào.
func (r BaseRow) at(above int64) BaseRow {
	for _, t := range r.Tiers {
		if t.Above <= above {
			r.InputPerMtok, r.OutputPerMtok = t.InputPerMtok, t.OutputPerMtok
			r.CachedPerMtok, r.CacheCreationPerMtok = t.CachedPerMtok, t.CacheCreationPerMtok
		}
	}
	return r
}

// thresholds là mọi ngưỡng mà ít nhất một hàng đổi giá, tăng dần.
func thresholds(rows []BaseRow) []int64 {
	var out []int64
	for _, row := range rows {
		for _, t := range row.Tiers {
			out = append(out, t.Above)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Source là một nguồn giá công khai. Parse đổi tài liệu tải về thành các hàng
// đã chuẩn hoá về đô cho mỗi triệu token.
type Source struct {
	ID    string
	URL   string
	Parse func([]byte) ([]BaseRow, error)
	// Fetch thay cho phép tải mặc định khi nguồn cần xác thực. Rỗng thì tải
	// URL bằng đường thường.
	Fetch func(context.Context) ([]byte, error)
}

// sources là sổ đăng ký nguồn. Phép kiểm trỏ các mục này vào máy chủ giả.
var sources = []Source{
	{ID: "models.dev", URL: "https://models.dev/api.json", Parse: parseModelsDev},
	{ID: "litellm", URL: "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json", Parse: parseLiteLLM},
	{ID: "openrouter", URL: "https://openrouter.ai/api/v1/models", Parse: parseOpenRouter},
}

// parseModelsDev đọc danh mục models.dev, thứ xếp giá theo khối nhà cung cấp.
// Giá ở đây đã là đô cho mỗi triệu token, và tên khối cho biết ai niêm yết,
// nên khối của một nhà phát hành sinh ra các hàng mang cờ nhà phát hành cho
// model của chính họ.
//
// Khối gói thuê bao (coding plan, token plan) bị bỏ hẳn: số ở đó là giá quy đổi
// của một gói trả tháng, không phải giá niêm yết của token.
func parseModelsDev(raw []byte) ([]BaseRow, error) {
	var doc map[string]struct {
		Models map[string]struct {
			Cost *struct {
				Input      *float64 `json:"input"`
				Output     *float64 `json:"output"`
				CacheRead  *float64 `json:"cache_read"`
				CacheWrite *float64 `json:"cache_write"`
				// Để thô: một bậc khai sai kiểu không được làm hỏng cả danh mục.
				Tiers    json.RawMessage `json:"tiers"`
				Over200K json.RawMessage `json:"context_over_200k"`
			} `json:"cost"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("đọc danh mục models.dev: %w", err)
	}
	out := make([]BaseRow, 0, 512)
	for provider, block := range doc {
		provider = strings.ToLower(provider)
		if strings.Contains(provider, "-coding-plan") || strings.Contains(provider, "-token-plan") {
			continue
		}
		owner := provider
		if alias, known := publisherAlias[provider]; known {
			owner = alias
		}
		for name, model := range block.Models {
			if model.Cost == nil {
				continue
			}
			bare, _ := normalizeName(name)
			row := BaseRow{
				Source: "models.dev", Model: bare,
				InputPerMtok: model.Cost.Input, OutputPerMtok: model.Cost.Output,
				CachedPerMtok: model.Cost.CacheRead, CacheCreationPerMtok: model.Cost.CacheWrite,
				IsPublisher: publishes(owner, bare), domestic: domesticBlocks[provider],
			}
			row = row.withTiers(modelsDevTiers(model.Cost.Tiers))
			if len(row.Tiers) == 0 {
				// Khuôn cũ của models.dev, ngưỡng nằm trong tên khoá. Khi có cả hai
				// thì tiers mới mang ngưỡng thật.
				row = row.withTiers(modelsDevOver200K(model.Cost.Over200K))
			}
			out = append(out, row)
		}
	}
	return dedupeRows(out), nil
}

// modelsDevPrices là các ô giá trong một bậc của models.dev.
type modelsDevPrices struct {
	Input      *float64 `json:"input"`
	Output     *float64 `json:"output"`
	CacheRead  *float64 `json:"cache_read"`
	CacheWrite *float64 `json:"cache_write"`
}

func (p modelsDevPrices) above(tokens int64) BaseTier {
	return BaseTier{Above: tokens, InputPerMtok: p.Input, OutputPerMtok: p.Output,
		CachedPerMtok: p.CacheRead, CacheCreationPerMtok: p.CacheWrite}
}

// modelsDevTiers đọc mảng tiers, chỉ lấy bậc tính theo độ dài ngữ cảnh.
func modelsDevTiers(raw json.RawMessage) []BaseTier {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		return nil
	}
	var out []BaseTier
	for _, item := range items {
		var t struct {
			modelsDevPrices
			Tier struct {
				Type string `json:"type"`
				Size int64  `json:"size"`
			} `json:"tier"`
		}
		if json.Unmarshal(item, &t) == nil && t.Tier.Type == "context" {
			out = append(out, t.above(t.Tier.Size))
		}
	}
	return out
}

func modelsDevOver200K(raw json.RawMessage) []BaseTier {
	var p *modelsDevPrices
	if json.Unmarshal(raw, &p) != nil || p == nil {
		return nil
	}
	return []BaseTier{p.above(200_000)}
}

// liteLLMTierKey nhận khoá giá theo bậc của LiteLLM, ví dụ
// input_cost_per_token_above_200k_tokens. Ngưỡng nằm trong tên khoá và mỗi model
// một khác. Khoá có đuôi khác (_priority, _above_1hr) là giá của dịch vụ khác.
var liteLLMTierKey = regexp.MustCompile(
	`^(input_cost_per_token|output_cost_per_token|cache_read_input_token_cost|cache_creation_input_token_cost)_above_(\d+)k_tokens$`)

// liteLLMTiers gom các khoá theo bậc của một mục thành từng bậc, đô cho mỗi
// triệu token.
func liteLLMTiers(raw json.RawMessage) []BaseTier {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	byThreshold := map[int64]*BaseTier{}
	for key, value := range fields {
		m := liteLLMTierKey.FindStringSubmatch(key)
		if m == nil {
			continue
		}
		var perToken *float64
		thousands, errSize := strconv.ParseInt(m[2], 10, 32)
		if errSize != nil || json.Unmarshal(value, &perToken) != nil || perToken == nil {
			continue
		}
		perMtok := *perToken * 1_000_000
		tier := byThreshold[thousands]
		if tier == nil {
			tier = &BaseTier{Above: thousands * 1000}
			byThreshold[thousands] = tier
		}
		switch m[1] {
		case "input_cost_per_token":
			tier.InputPerMtok = &perMtok
		case "output_cost_per_token":
			tier.OutputPerMtok = &perMtok
		case "cache_read_input_token_cost":
			tier.CachedPerMtok = &perMtok
		case "cache_creation_input_token_cost":
			tier.CacheCreationPerMtok = &perMtok
		}
	}
	out := make([]BaseTier, 0, len(byThreshold))
	for _, tier := range byThreshold {
		out = append(out, *tier)
	}
	return out
}

// parseLiteLLM đọc bảng giá cộng đồng của LiteLLM. Số ở đó là đô cho MỘT
// token, nên phải nhân lên một triệu. Khoá có thể mang tiền tố nhà cung cấp,
// và normalizeName cắt tiền tố đó đi.
func parseLiteLLM(raw []byte) ([]BaseRow, error) {
	type prices struct {
		InputCostPerToken      *float64 `json:"input_cost_per_token"`
		OutputCostPerToken     *float64 `json:"output_cost_per_token"`
		CacheReadInputCost     *float64 `json:"cache_read_input_token_cost"`
		CacheCreationInputCost *float64 `json:"cache_creation_input_token_cost"`
		InputCostPerQuery      *float64 `json:"input_cost_per_query"`
		Mode                   string   `json:"mode"`
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("đọc bảng giá litellm: %w", err)
	}
	scale := func(v *float64) *float64 {
		if v == nil {
			return nil
		}
		scaled := *v * 1_000_000
		return &scaled
	}
	out := make([]BaseRow, 0, 1024)
	for name, rawEntry := range doc {
		var entry prices
		if err := json.Unmarshal(rawEntry, &entry); err != nil {
			return nil, fmt.Errorf("đọc mục %s của bảng giá litellm: %w", name, err)
		}
		if entry.InputCostPerToken == nil && entry.OutputCostPerToken == nil && entry.InputCostPerQuery == nil {
			continue
		}
		bare, publisher := normalizeName(name)
		out = append(out, BaseRow{
			Source: "litellm", Model: bare,
			InputPerMtok: scale(entry.InputCostPerToken), OutputPerMtok: scale(entry.OutputCostPerToken),
			CachedPerMtok: scale(entry.CacheReadInputCost), CacheCreationPerMtok: scale(entry.CacheCreationInputCost),
			PerCallCredit: entry.InputCostPerQuery,
			IsPublisher:   publisher, Mode: strings.ToLower(strings.TrimSpace(entry.Mode)),
		}.withTiers(liteLLMTiers(rawEntry)))
	}
	return dedupeRows(out), nil
}

// parseOpenRouter đọc danh sách model của OpenRouter. Giá tới dưới dạng CHUỖI
// đô cho một token. Mọi báo giá ở đây là giá của nhà bán lại vì chính
// OpenRouter đặt nó, nên không hàng nào mang cờ nhà phát hành, bất kể tiền tố
// trong mã model đọc ra tên ai.
func parseOpenRouter(raw []byte) ([]BaseRow, error) {
	var doc struct {
		Data []struct {
			ID      string `json:"id"`
			Pricing struct {
				Prompt          *string `json:"prompt"`
				Completion      *string `json:"completion"`
				InputCacheRead  *string `json:"input_cache_read"`
				InputCacheWrite *string `json:"input_cache_write"`
			} `json:"pricing"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("đọc danh sách model openrouter: %w", err)
	}
	parseUSD := func(v *string) *float64 {
		if v == nil || strings.TrimSpace(*v) == "" {
			return nil
		}
		f, errParse := strconv.ParseFloat(strings.TrimSpace(*v), 64)
		if errParse != nil {
			return nil
		}
		scaled := f * 1_000_000
		return &scaled
	}
	out := make([]BaseRow, 0, 512)
	for _, model := range doc.Data {
		if model.ID == "" {
			continue
		}
		bare, _ := normalizeName(model.ID)
		out = append(out, BaseRow{
			Source: "openrouter", Model: bare,
			InputPerMtok: parseUSD(model.Pricing.Prompt), OutputPerMtok: parseUSD(model.Pricing.Completion),
			CachedPerMtok: parseUSD(model.Pricing.InputCacheRead), CacheCreationPerMtok: parseUSD(model.Pricing.InputCacheWrite),
			IsPublisher: false,
		})
	}
	return dedupeRows(out), nil
}

// publishers là tập nhà cung cấp thứ nhất: giá do một trong số họ nêu là giá
// niêm yết, và nó thắng báo giá của mọi nhà bán lại cho cùng một tên model.
var publishers = map[string]bool{
	"anthropic": true, "openai": true, "google": true, "deepseek": true,
	"xai": true, "meta": true, "mistral": true, "qwen": true, "moonshot": true,
	"zhipu": true, "microsoft": true, "amazon": true, "cohere": true,
	"ai21": true, "perplexity": true, "nvidia": true,
}

// providerHeads là các tiền tố không gian tên mà danh mục nguồn gắn trước tên
// model; normalizeName cắt chúng đi để tra.
var providerHeads = map[string]bool{
	"anthropic": true, "openai": true, "openai_compatible": true, "google": true,
	"gemini": true, "vertex_ai": true, "openrouter": true, "deepseek": true,
	"xai": true, "grok": true, "mistral": true, "qwen": true, "moonshot": true,
	"zhipu": true, "meta": true, "together_ai": true, "groq": true,
	"fireworks_ai": true, "perplexity": true, "azure": true, "bedrock": true,
	"amazon": true, "cohere": true, "ai21": true, "microsoft": true,
	"nvidia": true, "cloudflare": true, "voyage": true, "codex": true,
	"anthropic_bedrock": true, "azure_ai": true,
	"zai": true, "z-ai": true, "moonshotai": true, "dashscope": true,
}

// publisherAlias quy các đoạn không gian tên và các mã khối của models.dev chỉ
// cùng một nhà phát hành dưới cách viết khác, hoặc dưới một thoả thuận đặt máy
// khác, về đúng tên đó. Mã khối của models.dev đọc ngày 2026-12-22.
var publisherAlias = map[string]string{
	"gemini": "google", "google_ai_studio": "google", "vertex_ai": "google",
	"google": "google", "anthropic": "anthropic", "openai": "openai",
	"deepseek": "deepseek", "xai": "xai", "meta": "meta", "mistral": "mistral",
	"qwen": "qwen", "moonshot": "moonshot", "zhipu": "zhipu", "cohere": "cohere",
	"ai21": "ai21", "perplexity": "perplexity", "nvidia": "nvidia",
	"microsoft": "microsoft",
	"zai":       "zhipu", "z-ai": "zhipu", "zhipuai": "zhipu",
	"moonshotai": "moonshot", "moonshotai-cn": "moonshot",
	"alibaba": "qwen", "alibaba-cn": "qwen", "dashscope": "qwen",
}

// domesticBlocks là các khối models.dev của cổng bán trong nước. Giá ở đó thấp
// hơn giá quốc tế: ngày 2026-12-22 glm-5.3-flash là 0,15 ở zai và 0,11952 ở zhipuai.
var domesticBlocks = map[string]bool{
	"zhipuai": true, "moonshotai-cn": true, "alibaba-cn": true,
}

// publishes cho biết owner có phải nhà phát hành của chính model này không.
//
// Chủ một khối hay một không gian tên có thể bán kèm model của hãng khác: khối
// alibaba có cả Kimi và GLM, vertex_ai có cả Claude. Giá của họ cho các model ấy
// là giá bán lại. Tên không nhận ra họ thì tin chủ khối.
func publishes(owner, name string) bool {
	if maker := familyProvider(name); maker != "" && maker != owner {
		return false
	}
	return publishers[owner]
}

// normalizeName hạ chữ thường, cắt các tiền tố không gian tên đã biết, và cho
// biết xuất xứ còn lại có phải một nhà phát hành không.
func normalizeName(name string) (string, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	// Không gian tên nhiều đoạn: "openrouter/anthropic/claude-..." nghĩa là
	// một nhà bán lại đăng lại model của nhà phát hành, và giá đó là giá của
	// nhà bán lại. Vì vậy xuất xứ bị bỏ ngay khi gặp đoạn của một nhà bán lại,
	// và một tên nhà phát hành đứng SAU đoạn ấy làm hỏng xuất xứ chứ không
	// nâng nó lên.
	head := ""
	reseller := false
	for {
		i := strings.Index(name, "/")
		if i < 0 {
			break
		}
		seg := name[:i]
		if !providerHeads[seg] {
			break
		}
		if alias, isPublisher := publisherAlias[seg]; isPublisher && !reseller {
			head = alias
		} else {
			reseller = true
		}
		name = name[i+1:]
	}
	if name == "" {
		return "", false
	}
	if reseller {
		return name, false
	}
	provider := head
	if provider == "" {
		provider = familyProvider(name)
	}
	return name, publishes(provider, name)
}

// familyProvider nhận ra tên trần của các họ model do chính nhà phát hành làm
// ra. KHÔNG đoán quá danh sách này: một tên lạ thì không có xuất xứ nào cả.
//
// Đây chỉ để gán CỜ NHÀ PHÁT HÀNH cho một hàng giá, không phải để suy ra giá:
// phép tra giá vẫn đòi đúng tên, và một model chưa ai niêm yết vẫn bị từ chối.
func familyProvider(name string) string {
	switch {
	case strings.HasPrefix(name, "claude"):
		return "anthropic"
	case strings.HasPrefix(name, "gpt"), strings.HasPrefix(name, "chatgpt"),
		strings.HasPrefix(name, "o1"), strings.HasPrefix(name, "o3"), strings.HasPrefix(name, "o4"):
		return "openai"
	case strings.HasPrefix(name, "gemini"), strings.HasPrefix(name, "gemma"),
		strings.HasPrefix(name, "imagen"), strings.HasPrefix(name, "veo"):
		return "google"
	case strings.HasPrefix(name, "deepseek"):
		return "deepseek"
	case strings.HasPrefix(name, "grok"):
		return "xai"
	case strings.HasPrefix(name, "llama"):
		return "meta"
	case strings.HasPrefix(name, "mistral"), strings.HasPrefix(name, "codestral"),
		strings.HasPrefix(name, "ministral"), strings.HasPrefix(name, "magistral"):
		return "mistral"
	case strings.HasPrefix(name, "qwen"):
		return "qwen"
	case strings.HasPrefix(name, "kimi"), strings.HasPrefix(name, "moonshot"):
		return "moonshot"
	case strings.HasPrefix(name, "glm"), strings.HasPrefix(name, "zhipu"):
		return "zhipu"
	case strings.HasPrefix(name, "minimax"):
		return "minimax"
	case strings.HasPrefix(name, "command"):
		return "cohere"
	case strings.HasPrefix(name, "sonar"):
		return "perplexity"
	case strings.HasPrefix(name, "jamba"):
		return "ai21"
	case strings.HasPrefix(name, "nova"):
		return "amazon"
	}
	return ""
}

// rowComplete đòi cả hai chiều đều được nêu. NỬA CÁI GIÁ KHÔNG PHẢI LÀ GIÁ:
// một hàng chỉ có giá vào sẽ tính token ra bằng không, tức bán phần đắt nhất
// của một lượt gọi với giá không đồng.
func rowComplete(row BaseRow) bool {
	for _, p := range []*float64{row.InputPerMtok, row.OutputPerMtok, row.CachedPerMtok, row.CacheCreationPerMtok, row.PerCallCredit} {
		if p != nil && (math.IsNaN(*p) || math.IsInf(*p, 0) || *p < 0) {
			return false
		}
	}
	if row.PerCallCredit != nil && *row.PerCallCredit > 0 {
		return true
	}
	if row.InputPerMtok == nil || row.OutputPerMtok == nil {
		return false
	}
	return *row.InputPerMtok > 0 || *row.OutputPerMtok > 0
}

// dedupeRows gộp các hàng trùng tên TRONG CÙNG MỘT NGUỒN và sắp theo tên model
// để kết quả đồng bộ ổn định giữa các lần chạy. Mỗi tên đi qua mergeRows.
func dedupeRows(rows []BaseRow) []BaseRow {
	byName := make(map[string][]BaseRow, len(rows))
	for _, row := range rows {
		if row.Model != "" {
			byName[row.Model] = append(byName[row.Model], row)
		}
	}
	order := make([]string, 0, len(byName))
	for name := range byName {
		order = append(order, name)
	}
	sort.Strings(order)
	out := make([]BaseRow, 0, len(order))
	for _, name := range order {
		out = append(out, mergeRows(byName[name]))
	}
	return out
}

// mergeRows chọn giá của MỘT tên từ mọi hàng mà một nguồn niêm yết cho nó.
//
// Chỉ xét hàng ĐỦ HAI CHIỀU khi có: phép tra giá bỏ hàng thiếu, nên để hàng
// thiếu thắng là tự biến model thành chưa có giá ở nguồn này. rowComplete cũng
// loại sẵn hàng niêm yết 0 cả hai chiều, tức các gói miễn phí của nhà cung cấp.
//
// Trong số đó, hàng của NHÀ PHÁT HÀNH thắng: đó là giá niêm yết, và cổng quốc tế
// của họ đứng trước cổng nội địa. Không có thì
// lấy TRUNG VỊ từng ô giá trên mọi nhà cung cấp (người vận hành chốt 2026-09-27).
//
// Bản trước giữ hàng gặp trước. models.dev xếp giá theo khối nhà cung cấp và Go
// duyệt map theo thứ tự NGẪU NHIÊN, nên mỗi lượt đồng bộ chọn giá của một nhà
// cung cấp bất kỳ. Đo ngày 2026-09-27: 714 tên models.dev có từ hai nhà cung cấp
// khác giá; giá vào của deepseek-v4.1-flash trên dòng chốt đổi 0,23184 → 0,375
// → 0,30 trong bốn giờ, từ 20 nhà cung cấp niêm yết từ 0 tới 0,5.
func mergeRows(rows []BaseRow) BaseRow {
	pool := make([]BaseRow, 0, len(rows))
	for _, row := range rows {
		if rowComplete(row) {
			pool = append(pool, row)
		}
	}
	if len(pool) == 0 {
		pool = rows
	}
	official, domestic := make([]BaseRow, 0, len(pool)), make([]BaseRow, 0, 1)
	for _, row := range pool {
		switch {
		case row.IsPublisher && row.domestic:
			domestic = append(domestic, row)
		case row.IsPublisher:
			official = append(official, row)
		}
	}
	if len(official) == 0 {
		official = domestic
	}
	if len(official) > 0 {
		pool = official
	}
	if len(pool) == 1 {
		one := pool[0]
		one.Mode = modeOf(rows)
		return one
	}
	cell := func(rows []BaseRow, get func(BaseRow) *float64) *float64 {
		values := make([]float64, 0, len(rows))
		for _, row := range rows {
			if v := get(row); v != nil {
				values = append(values, *v)
			}
		}
		if len(values) == 0 {
			return nil
		}
		sort.Float64s(values)
		mid := len(values) / 2
		median := values[mid]
		if len(values)%2 == 0 {
			median = (values[mid-1] + values[mid]) / 2
		}
		return &median
	}
	input := func(r BaseRow) *float64 { return r.InputPerMtok }
	output := func(r BaseRow) *float64 { return r.OutputPerMtok }
	cached := func(r BaseRow) *float64 { return r.CachedPerMtok }
	creation := func(r BaseRow) *float64 { return r.CacheCreationPerMtok }
	merged := BaseRow{
		Source: pool[0].Source, Model: pool[0].Model, IsPublisher: pool[0].IsPublisher,
		InputPerMtok: cell(pool, input), OutputPerMtok: cell(pool, output),
		CachedPerMtok: cell(pool, cached), CacheCreationPerMtok: cell(pool, creation),
		PerCallCredit: cell(pool, func(r BaseRow) *float64 { return r.PerCallCredit }),
		Mode:          modeOf(rows),
	}
	// Bậc cũng là trung vị: ở mỗi ngưỡng, MỌI hàng góp giá mà nó tính cho một
	// request dài như thế, kể cả hàng không có bậc. Gộp riêng các bậc với nhau là
	// để một nhà cung cấp có bậc quyết giá thay cho cả nhóm.
	var tiers []BaseTier
	for _, above := range thresholds(pool) {
		long := make([]BaseRow, len(pool))
		for i, row := range pool {
			long[i] = row.at(above)
		}
		tiers = append(tiers, BaseTier{Above: above,
			InputPerMtok: cell(long, input), OutputPerMtok: cell(long, output),
			CachedPerMtok: cell(long, cached), CacheCreationPerMtok: cell(long, creation)})
	}
	return merged.withTiers(tiers)
}

// modeOf lấy loại model của một tên từ MỌI hàng nguồn niêm yết cho nó, kể cả
// hàng bị loại khỏi phép chọn giá: loại model không phụ thuộc giá nào thắng.
func modeOf(rows []BaseRow) string {
	for _, row := range rows {
		if row.Mode != "" {
			return row.Mode
		}
	}
	return ""
}
