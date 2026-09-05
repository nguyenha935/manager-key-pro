// Package pricing keeps model prices in sync with public catalogs and
// resolves the effective price for billing. The design follows the 9router
// key-management patch: declarative sources, per-source failure isolation,
// half-stated rates treated as no rate (a half-stated price is worse than
// none), and publisher list prices outranking reseller quotes for the same
// model name.
package pricing

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Source is one declarative price feed. Parse turns the fetched document into
// normalized USD-per-1M-token rows. A source that yields zero rows is treated
// as a failure by the sync layer — never a silent catalog wipe.
type Source struct {
	ID       string
	Priority int // lower wins among rows of the same class (publisher/reseller)
	URL      string
	Parse    func([]byte) ([]store.PricingBase, error)
}

// sources is the registry. Tests point entries at httptest servers.
var sources = []Source{
	{
		ID: "models.dev", Priority: 10,
		URL:   "https://models.dev/api.json",
		Parse: parseModelsDev,
	},
	{
		ID: "litellm", Priority: 20,
		URL:   "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json",
		Parse: parseLiteLLM,
	},
	{
		ID: "openrouter", Priority: 30,
		URL:   "https://openrouter.ai/api/v1/models",
		Parse: parseOpenRouter,
	},
}

// SourcePriority resolves a row's source to its registry priority; unknown
// sources (hand-seeded rows) sort last.
func SourcePriority(id string) int {
	for _, src := range sources {
		if src.ID == id {
			return src.Priority
		}
	}
	return 1 << 30
}

// parseModelsDev reads models.dev's provider-blocked catalog. Costs arrive as
// USD per 1M tokens; the block key names the provider, so a block owned by a
// publisher yields publisher-flagged rows.
func parseModelsDev(raw []byte) ([]store.PricingBase, error) {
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
		return nil, fmt.Errorf("parse models.dev: %w", err)
	}
	out := make([]store.PricingBase, 0, 512)
	for provider, block := range doc {
		publisher := publishers[strings.ToLower(provider)]
		for name, model := range block.Models {
			if model.Cost == nil {
				continue
			}
			bare, _ := normalizeName(name)
			out = append(out, store.PricingBase{
				Source: "models.dev", Model: bare,
				InputPerMtok: model.Cost.Input, OutputPerMtok: model.Cost.Output,
				CachedPerMtok: model.Cost.CacheRead, CacheCreationPerMtok: model.Cost.CacheWrite,
				IsPublisher: publisher,
			})
		}
	}
	return dedupeRows(out), nil
}

// parseLiteLLM reads LiteLLM's community price map. Values arrive as USD per
// TOKEN, so they are scaled to per-1M here. Keys may carry provider prefixes
// ("anthropic/claude-…") that normalizeName strips for lookup.
func parseLiteLLM(raw []byte) ([]store.PricingBase, error) {
	var doc map[string]struct {
		InputCostPerToken      *float64 `json:"input_cost_per_token"`
		OutputCostPerToken     *float64 `json:"output_cost_per_token"`
		CacheReadInputCost     *float64 `json:"cache_read_input_token_cost"`
		CacheCreationInputCost *float64 `json:"cache_creation_input_token_cost"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse litellm: %w", err)
	}
	scale := func(v *float64) *float64 {
		if v == nil {
			return nil
		}
		scaled := *v * 1_000_000
		return &scaled
	}
	out := make([]store.PricingBase, 0, 1024)
	for name, entry := range doc {
		if entry.InputCostPerToken == nil && entry.OutputCostPerToken == nil {
			continue
		}
		bare, publisher := normalizeName(name)
		out = append(out, store.PricingBase{
			Source: "litellm", Model: bare,
			InputPerMtok: scale(entry.InputCostPerToken), OutputPerMtok: scale(entry.OutputCostPerToken),
			CachedPerMtok: scale(entry.CacheReadInputCost), CacheCreationPerMtok: scale(entry.CacheCreationInputCost),
			IsPublisher: publisher,
		})
	}
	return dedupeRows(out), nil
}

// parseOpenRouter reads OpenRouter's model list. Prices arrive as USD-per-token
// STRINGS. Every OpenRouter quote is a reseller price — OpenRouter sets it — so
// rows are never publisher-flagged, however the id prefix reads.
func parseOpenRouter(raw []byte) ([]store.PricingBase, error) {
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
		return nil, fmt.Errorf("parse openrouter: %w", err)
	}
	parseUSD := func(v *string) *float64 {
		if v == nil || strings.TrimSpace(*v) == "" {
			return nil
		}
		f, errParse := strconv.ParseFloat(*v, 64)
		if errParse != nil {
			return nil
		}
		scaled := f * 1_000_000
		return &scaled
	}
	out := make([]store.PricingBase, 0, 512)
	for _, model := range doc.Data {
		if model.ID == "" {
			continue
		}
		bare, _ := normalizeName(model.ID)
		out = append(out, store.PricingBase{
			Source: "openrouter", Model: bare,
			InputPerMtok: parseUSD(model.Pricing.Prompt), OutputPerMtok: parseUSD(model.Pricing.Completion),
			CachedPerMtok: parseUSD(model.Pricing.InputCacheRead), CacheCreationPerMtok: parseUSD(model.Pricing.InputCacheWrite),
			IsPublisher: false,
		})
	}
	return dedupeRows(out), nil
}

// publishers is the set of first-party providers: a price quoted by one of
// them is a list price and outranks any reseller's quote for the same name.
var publishers = map[string]bool{
	"anthropic": true, "openai": true, "google": true, "deepseek": true,
	"xai": true, "meta": true, "mistral": true, "qwen": true, "moonshot": true,
	"zhipu": true, "microsoft": true, "amazon": true, "cohere": true,
	"ai21": true, "perplexity": true, "nvidia": true,
}

// providerHeads are the namespace prefixes source catalogs put in front of
// model names; normalizeName strips them for lookup.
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

// publisherAlias maps namespace segments that mean a first-party publisher
// under another spelling (or hosting arrangement) onto the publisher name.
var publisherAlias = map[string]string{
	"gemini": "google", "google_ai_studio": "google", "vertex_ai": "google",
	"google": "google", "anthropic": "anthropic", "openai": "openai",
	"deepseek": "deepseek", "xai": "xai", "meta": "meta", "mistral": "mistral",
	"qwen": "qwen", "moonshot": "moonshot", "zhipu": "zhipu", "cohere": "cohere",
	"ai21": "ai21", "perplexity": "perplexity", "nvidia": "nvidia",
	"microsoft": "microsoft",
}

// normalizeName lowercases a catalog name, strips known provider namespace
// prefixes, and reports whether the attribution lands on a publisher.
func normalizeName(name string) (string, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	// Multi-segment namespaces: "openrouter/anthropic/claude-…" means a
	// reseller republishing a publisher's model — the price is the reseller's,
	// so attribution is dropped once a reseller head appears. A second
	// publisher head after a reseller head therefore poisons, not upgrades.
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
			// reseller namespace, or a publisher name republished under one
			reseller = true
		}
		name = name[i+1:]
	}
	if name == "" {
		return "", false
	}
	provider := head
	if provider == "" && !reseller {
		provider = familyProvider(name)
	}
	if reseller {
		return name, false
	}
	return name, publishers[provider]
}

// familyProvider recognizes bare model names of the major first-party
// families. No guess beyond these: an unrecognized name has no attribution.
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

// rowComplete: both directions stated. Half a rate is no rate.
func rowComplete(row store.PricingBase) bool {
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

// dedupeRows collapses same-name rows within one source and sorts by model for
// stable sync output.
//
// Thứ tự ưu tiên: hàng ĐỦ HAI CHIỀU trước, rồi hàng của NHÀ PHÁT HÀNH, rồi
// gặp-trước-thắng.
//
// Vế "nhà phát hành" là bản sửa, không phải trang trí. models.dev xếp giá theo
// khối provider, nên cùng một tên xuất hiện ở khối "anthropic" (giá niêm yết) và
// ở khối nhà bán lại sau khi normalizeName gỡ tiền tố. Bản trước chỉ có vế
// "gặp-trước-thắng", mà Go duyệt map theo thứ tự NGẪU NHIÊN — nên cờ publisher
// của một model rơi vào hàng nào là chuyện của may mắn từng lần chạy.
//
// Đo trên pricing_base thật: trong 462 hàng models.dev thuộc các họ do chính nhà
// phát hành làm ra (claude/gpt/gemini/deepseek/grok), chỉ 9 hàng còn cờ
// publisher — 453 hàng đã mất. Mất cờ không phải chuyện nhãn: chooseBaseRow chọn
// hàng theo đúng cờ đó, nên giá đang dùng có thể là báo giá của nhà bán lại thay
// vì giá niêm yết. Đây cũng là lý do TestParseModelsDev đỏ ngắt quãng (đo được 3
// lần đỏ trong 40 lần chạy) — cùng một lỗi, chỉ khác chỗ nhìn thấy.
//
// 9Router có sẵn luật này trong fetchSource: "a publisher entry replaces a
// non-publisher one for the same name; otherwise first-seen wins".
func dedupeRows(rows []store.PricingBase) []store.PricingBase {
	// betterRow: hàng mới có thay được hàng đang giữ không?
	betterRow := func(candidate, existing store.PricingBase) bool {
		if rowComplete(candidate) != rowComplete(existing) {
			// Nửa giá là không có giá: hàng đủ luôn thắng, kể cả khi hàng đang giữ
			// là của nhà phát hành — chooseBaseRow bỏ hàng thiếu, giữ nó lại là tự
			// biến model thành "chưa có giá" ở nguồn này.
			return rowComplete(candidate)
		}
		return candidate.IsPublisher && !existing.IsPublisher
	}
	byName := make(map[string]store.PricingBase, len(rows))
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
	out := make([]store.PricingBase, 0, len(order))
	for _, name := range order {
		row := byName[name]
		row.Model = name
		out = append(out, row)
	}
	return out
}
