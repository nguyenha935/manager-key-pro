package pricing

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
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
	IsPublisher          bool     `json:"is_publisher"`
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
// nên khối của một nhà phát hành sinh ra các hàng mang cờ nhà phát hành.
func parseModelsDev(raw []byte) ([]BaseRow, error) {
	var doc map[string]struct {
		Models map[string]struct {
			Cost *struct {
				Input      *float64 `json:"input"`
				Output     *float64 `json:"output"`
				CacheRead  *float64 `json:"cache_read"`
				CacheWrite *float64 `json:"cache_write"`
			} `json:"cost"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("đọc danh mục models.dev: %w", err)
	}
	out := make([]BaseRow, 0, 512)
	for provider, block := range doc {
		publisher := publishers[strings.ToLower(provider)]
		for name, model := range block.Models {
			if model.Cost == nil {
				continue
			}
			bare, _ := normalizeName(name)
			out = append(out, BaseRow{
				Source: "models.dev", Model: bare,
				InputPerMtok: model.Cost.Input, OutputPerMtok: model.Cost.Output,
				CachedPerMtok: model.Cost.CacheRead, CacheCreationPerMtok: model.Cost.CacheWrite,
				IsPublisher: publisher,
			})
		}
	}
	return dedupeRows(out), nil
}

// parseLiteLLM đọc bảng giá cộng đồng của LiteLLM. Số ở đó là đô cho MỘT
// token, nên phải nhân lên một triệu. Khoá có thể mang tiền tố nhà cung cấp,
// và normalizeName cắt tiền tố đó đi.
func parseLiteLLM(raw []byte) ([]BaseRow, error) {
	var doc map[string]struct {
		InputCostPerToken      *float64 `json:"input_cost_per_token"`
		OutputCostPerToken     *float64 `json:"output_cost_per_token"`
		CacheReadInputCost     *float64 `json:"cache_read_input_token_cost"`
		CacheCreationInputCost *float64 `json:"cache_creation_input_token_cost"`
	}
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
	for name, entry := range doc {
		if entry.InputCostPerToken == nil && entry.OutputCostPerToken == nil {
			continue
		}
		bare, publisher := normalizeName(name)
		out = append(out, BaseRow{
			Source: "litellm", Model: bare,
			InputPerMtok: scale(entry.InputCostPerToken), OutputPerMtok: scale(entry.OutputCostPerToken),
			CachedPerMtok: scale(entry.CacheReadInputCost), CacheCreationPerMtok: scale(entry.CacheCreationInputCost),
			IsPublisher: publisher,
		})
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
}

// publisherAlias quy các đoạn không gian tên chỉ cùng một nhà phát hành dưới
// cách viết khác, hoặc dưới một thoả thuận đặt máy khác, về đúng tên đó.
var publisherAlias = map[string]string{
	"gemini": "google", "google_ai_studio": "google", "vertex_ai": "google",
	"google": "google", "anthropic": "anthropic", "openai": "openai",
	"deepseek": "deepseek", "xai": "xai", "meta": "meta", "mistral": "mistral",
	"qwen": "qwen", "moonshot": "moonshot", "zhipu": "zhipu", "cohere": "cohere",
	"ai21": "ai21", "perplexity": "perplexity", "nvidia": "nvidia",
	"microsoft": "microsoft",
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
	return name, publishers[provider]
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
	if row.InputPerMtok == nil || row.OutputPerMtok == nil {
		return false
	}
	for _, p := range []*float64{row.InputPerMtok, row.OutputPerMtok, row.CachedPerMtok, row.CacheCreationPerMtok} {
		if p != nil && (math.IsNaN(*p) || math.IsInf(*p, 0) || *p < 0) {
			return false
		}
	}
	return *row.InputPerMtok > 0 || *row.OutputPerMtok > 0
}

// dedupeRows gộp các hàng trùng tên TRONG CÙNG MỘT NGUỒN và sắp theo tên model
// để kết quả đồng bộ ổn định giữa các lần chạy.
//
// Thứ tự ưu tiên: hàng ĐỦ HAI CHIỀU trước, rồi hàng của NHÀ PHÁT HÀNH, rồi
// gặp trước thắng.
//
// Vế "nhà phát hành" là bản sửa chứ không phải trang trí. models.dev xếp giá
// theo khối nhà cung cấp, nên cùng một tên xuất hiện ở khối "anthropic" (giá
// niêm yết) và ở khối nhà bán lại sau khi normalizeName gỡ tiền tố. Chỉ có vế
// "gặp trước thắng" thì cờ nhà phát hành rơi vào hàng nào là chuyện may rủi,
// vì Go duyệt map theo thứ tự NGẪU NHIÊN. Đo trên bảng giá thật của bản trước:
// trong 462 hàng models.dev thuộc các họ do chính nhà phát hành làm ra, chỉ 9
// hàng còn cờ. Mất cờ không phải chuyện nhãn, vì phép chọn hàng lúc tra giá
// chọn theo đúng cờ đó.
func dedupeRows(rows []BaseRow) []BaseRow {
	// betterRow: hàng mới có thay được hàng đang giữ không?
	betterRow := func(candidate, existing BaseRow) bool {
		if rowComplete(candidate) != rowComplete(existing) {
			// Hàng đủ luôn thắng, kể cả khi hàng đang giữ là của nhà phát
			// hành: phép tra giá bỏ hàng thiếu, nên giữ nó lại là tự biến
			// model thành chưa có giá ở nguồn này.
			return rowComplete(candidate)
		}
		return candidate.IsPublisher && !existing.IsPublisher
	}
	byName := make(map[string]BaseRow, len(rows))
	order := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.Model == "" {
			continue
		}
		existing, seen := byName[row.Model]
		if !seen || betterRow(row, existing) {
			byName[row.Model] = row
			if !seen {
				order = append(order, row.Model)
			}
		}
	}
	sort.Strings(order)
	out := make([]BaseRow, 0, len(order))
	for _, name := range order {
		out = append(out, byName[name])
	}
	return out
}
