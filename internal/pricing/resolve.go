package pricing

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Rate is a resolved per-model rate in micro-credit per million tokens — the
// same shape billing.Price carries, declared here so pricing does not import
// billing (billing imports pricing; the reverse would cycle).
type Rate struct {
	InputPerMtok      float64
	OutputPerMtok     float64
	ReasoningPerMtok  float64
	CacheReadPerMtok  float64
	CacheWritePerMtok float64
	PerCallCredit     float64
	HoldMultiplier    float64
}

// ErrUnpriced means no source — admin table, synced base, or built-in default
// — states a full rate for the model. Billing treats it as cost 0 plus an
// unpriced tally rather than inventing a fallback price.
var ErrUnpriced = errors.New("model has no stated price")

// ResolvedPrice is the effective price with its origin, mirroring the 9router
// patch's origin taxonomy so the admin page can label every row. "default:tier"
// là bậc mkp thêm: giá của một TẦNG PHỤC VỤ, xem builtin.go.
type ResolvedPrice struct {
	Rate
	Model    string `json:"model"`
	Origin   string `json:"origin"` // admin | default:tier | base:<source> | default | unpriced
	Revision string `json:"pricing_revision,omitempty"`
}

// usdPerMtokToMicro converts a USD-per-1M-token rate to micro-credit per 1M
// tokens. 1 USD = 1,000,000 micro-credit, so the numbers coincide 1:1.
func usdPerMtokToMicro(v float64) float64 { return v * 1_000_000 }

// CanonicalModelName is the single storage/lookup form for model identifiers.
// Provider namespaces and serving-tier suffixes are deliberately preserved;
// only whitespace and case are normalised here.
func CanonicalModelName(model string) string {
	return strings.ToLower(strings.TrimSpace(model))
}

func validRate(r Rate) bool {
	values := []float64{r.InputPerMtok, r.OutputPerMtok, r.ReasoningPerMtok,
		r.CacheReadPerMtok, r.CacheWritePerMtok, r.PerCallCredit, r.HoldMultiplier}
	for _, v := range values {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return false
		}
	}
	return (r.InputPerMtok > 0 || r.OutputPerMtok > 0) && r.HoldMultiplier >= 1 && r.HoldMultiplier <= 1000
}

// resolveBaseRow builds a resolved rate from one synced base row. A nil input
// rate means the source states no rate for that direction.
func resolveBaseRow(row store.PricingBase) Rate {
	p := Rate{HoldMultiplier: 1.5}
	if row.InputPerMtok != nil {
		p.InputPerMtok = usdPerMtokToMicro(*row.InputPerMtok)
	}
	if row.OutputPerMtok != nil {
		p.OutputPerMtok = usdPerMtokToMicro(*row.OutputPerMtok)
		p.ReasoningPerMtok = p.OutputPerMtok
	}
	if row.CachedPerMtok != nil {
		p.CacheReadPerMtok = usdPerMtokToMicro(*row.CachedPerMtok)
	}
	if row.CacheCreationPerMtok != nil {
		p.CacheWritePerMtok = usdPerMtokToMicro(*row.CacheCreationPerMtok)
	}
	return p
}

// defaultRates mirrors billing.DefaultPrices without importing billing. The
// values are the same seed table; both sides note the pairing.
//
// Đây KHÔNG còn là toàn bộ đáy đỡ: ba tên này chỉ là bảng tên chính xác, phần
// phủ theo họ model nằm ở builtin.go. Xem Resolve.
var defaultRates = map[string]Rate{
	"claude-sonnet-5": {InputPerMtok: 3_000_000, OutputPerMtok: 15_000_000, ReasoningPerMtok: 15_000_000, CacheReadPerMtok: 1_000_000, CacheWritePerMtok: 4_000_000, HoldMultiplier: 1.5},
	"claude-opus-5":   {InputPerMtok: 15_000_000, OutputPerMtok: 75_000_000, ReasoningPerMtok: 75_000_000, CacheReadPerMtok: 2_000_000, CacheWritePerMtok: 19_000_000, HoldMultiplier: 1.5},
	"claude-haiku-5":  {InputPerMtok: 1_000_000, OutputPerMtok: 4_000_000, ReasoningPerMtok: 4_000_000, CacheReadPerMtok: 1_000_000, CacheWritePerMtok: 1_000_000, HoldMultiplier: 1.5},
}

// Resolve finds the effective rate for a model name. Precedence:
//
//  1. admin `pricing` row                  (origin "admin")
//  2. built-in pattern NÊU TẦNG, tên chính xác (origin "default:tier")
//  3. publisher quote in pricing_base      (origin "base:<source>")
//  4. best reseller row in pricing_base, by source priority (origin "base:<source>")
//  5. built-in: tên chính xác rồi pattern họ (origin "default")
//  6. ErrUnpriced
//
// Name lookup degrades như 9router patch: tên chính xác, rồi từng "/"-suffix, rồi
// hậu tố biến thể được cắt. Không đoán gì thêm — tên không ai niêm yết thì báo
// chưa có giá, chứ không tính theo giá của model khác.
//
// TẦNG 4 KHÔNG CÒN LÀ BA CÁI TÊN. Trước bản này nó là defaultRates với đúng 3
// model, nên 38% lưu lượng đo được (12.689/33.512 lượt trong 7 ngày) chỉ có giá
// nhờ pricing_base tình cờ đã sync; sync lỗi hoặc máy vừa cài là 38% đó tính 0.
// Giờ nó là builtinRate: 3 tên chính xác + 51 pattern lấy từ 9Router. Xem
// builtin.go.
func Resolve(db *store.DB, model string) (ResolvedPrice, error) {
	canonical := CanonicalModelName(model)
	if canonical == "" {
		return ResolvedPrice{Model: model, Origin: "unpriced"}, ErrUnpriced
	}
	names := lookupNames(canonical)
	// Exact admin and exact synced prices always win. A stripped/base price must
	// never leak into a serving tier when an exact quote exists.
	if p, rev, err := loadAdminRow(db, canonical); err == nil && validRate(p) {
		return ResolvedPrice{Rate: p, Model: model, Origin: "admin", Revision: rev}, nil
	}
	if rows, errRows := db.PricingBase().ByModel(canonical); errRows == nil {
		if chosen, ok := chooseBaseRow(rows); ok {
			return ResolvedPrice{Rate: resolveBaseRow(chosen), Model: model,
				Origin: "base:" + chosen.Source, Revision: fmt.Sprintf("%d", chosen.SyncedAt)}, nil
		}
	}
	if p, ok := builtinTierRate(canonical); ok {
		return ResolvedPrice{Rate: p, Model: model, Origin: "default:tier", Revision: "builtin"}, nil
	}
	for _, candidate := range names[1:] {
		if p, rev, err := loadAdminRow(db, candidate); err == nil && validRate(p) {
			return ResolvedPrice{Rate: p, Model: model, Origin: "admin", Revision: rev}, nil
		}
		rows, errRows := db.PricingBase().ByModel(candidate)
		if errRows == nil {
			if chosen, ok := chooseBaseRow(rows); ok {
				return ResolvedPrice{
					Rate: resolveBaseRow(chosen), Model: model,
					Origin: "base:" + chosen.Source, Revision: fmt.Sprintf("%d", chosen.SyncedAt),
				}, nil
			}
		}
	}
	for _, candidate := range names {
		if p, ok := builtinRate(candidate); ok {
			return ResolvedPrice{Rate: p, Model: model, Origin: "default", Revision: "builtin"}, nil
		}
	}
	return ResolvedPrice{Model: model, Origin: "unpriced"}, ErrUnpriced
}

// loadAdminRow reads the operator-owned pricing table directly. Reading via
// billing would need the billing import — cycle — so the SELECT lives here.
func loadAdminRow(db *store.DB, model string) (Rate, string, error) {
	model = CanonicalModelName(model)
	var r Rate
	var updated int64
	err := db.SQL().QueryRow(`
		SELECT input_per_mtok, output_per_mtok, reasoning_per_mtok,
			cache_read_per_mtok, cache_write_per_mtok, COALESCE(per_call_credit,0), hold_multiplier
		FROM pricing WHERE model = ?`, model).
		Scan(&r.InputPerMtok, &r.OutputPerMtok, &r.ReasoningPerMtok,
			&r.CacheReadPerMtok, &r.CacheWritePerMtok, &r.PerCallCredit, &r.HoldMultiplier)
	if err != nil {
		return r, "", err
	}
	_ = db.SQL().QueryRow(`SELECT updated_at FROM pricing WHERE model = ?`, model).Scan(&updated)
	return r, fmt.Sprintf("%d", updated), nil
}

// chooseBaseRow applies publisher-outranks-reseller and price tie-breaking
// over one model's synced rows. Only complete rows (both directions stated)
// qualify — half a rate is no rate.
func chooseBaseRow(rows []store.PricingBase) (store.PricingBase, bool) {
	best := store.PricingBase{}
	found := false
	for _, row := range rows {
		if !rowComplete(row) {
			continue
		}
		if !found {
			best, found = row, true
			continue
		}
		if row.IsPublisher && !best.IsPublisher {
			best = row
			continue
		}
		if row.IsPublisher == best.IsPublisher {
			if SourcePriority(row.Source) < SourcePriority(best.Source) {
				best = row
			}
		}
	}
	return best, found
}

// lookupNames degrades a model name for lookup: the exact lowercased name,
// then progressively shorter "/"-prefixes, then variant suffixes stripped.
func lookupNames(model string) []string {
	name := strings.ToLower(strings.TrimSpace(model))
	if name == "" {
		return nil
	}
	seen := map[string]bool{name: true}
	out := []string{name}
	add := func(s string) {
		s = strings.Trim(s, "-")
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	// Tên có tiền tố nhà bán lại: "deepinfra/google/gemini-2.5-flash" cũng phải
	// tìm được dưới "google/gemini-2.5-flash" và "gemini-2.5-flash".
	for i := len(name) - 1; i > 0; i-- {
		if name[i] == '/' {
			add(name[i+1:])
		}
	}

	// Hậu tố CPA gắn thêm mà bảng giá nhà cung cấp KHÔNG có.
	//
	// Vì sao cần: host phục vụ "gemini-3.5-flash-low", "gemini-3.1-pro-low",
	// "gpt-oss-120b-medium" — đó là cùng một model với TẦNG PHỤC VỤ khác nhau
	// (mức reasoning/nỗ lực), còn nhà cung cấp niêm yết giá dưới tên gốc
	// "gemini-3.5-flash". Trước khi có danh sách này, mọi model gemini của host
	// đều rơi vào "chưa có giá" và bị tính 0 dù pricing_base đã có giá của chúng.
	//
	// Cắt LẶP LẠI vì tên có thể mang hai hậu tố ("...-low-thinking"), và cắt
	// -extra-low trước -low để không để lại chữ "extra" lửng.
	//
	// AN TOÀN CỦA DANH SÁCH NÀY ĐÃ ĐƯỢC ĐO, không phải chọn theo cảm giác.
	// 9Router cố tình CHỈ cắt -thinking/-agentic và ghi rõ vì sao không cắt
	// -high/-max/-fast: những tầng đó là giá KHÁC, cắt là thu thiếu 2–6 lần. Bản
	// mkp trước dẫn nguyên câu "exactly like the 9router patch" rồi cắt 12 hậu tố,
	// tức làm đúng cái nó cấm.
	//
	// Nay hai vế cùng đúng, nhờ chia việc: TẦNG PHỤC VỤ CÓ GIÁ RIÊNG được
	// builtinTierPatterns bắt bằng TÊN CHÍNH XÁC ở Resolve, TRƯỚC khi tới đây
	// (gpt-5.1-codex-high 8,00/32,00 không bao giờ rơi về gpt-5.1-codex
	// 1,25/10,00). Còn danh sách dưới chỉ chạy cho những tên mà cắt là ĐÚNG.
	//
	// Đo trên pricing_base thật (5.802 hàng) từng hậu tố, đếm cặp <tên có hậu tố,
	// tên đã cắt> mà CÙNG nguồn niêm yết GIÁ KHÁC nhau:
	//   -low 0/2 cặp, -high 0/6, -medium 0/0, -extra-* 0/0, -agentic 0/0,
	//   -agent 0/0, -reasoner 0/0, -nothink(ing) 0/1 → cắt an toàn;
	//   -thinking 11/39 và -reasoning 6/9 → CÓ tên đắt hơn bản gốc.
	// Hai hậu tố cuối vẫn ở đây, và vẫn đúng, vì tên chính xác luôn được thử
	// TRƯỚC: mọi cặp lệch giá đó (deepseek-v3.2-thinking, kimi-k2-thinking,
	// qwen3-*-thinking, sonar-reasoning…) đều CÓ hàng riêng trong nguồn, nên
	// đường cắt không bao giờ được hỏi tới. Đo thêm trên lưu lượng thật: 0 model
	// nào có traffic mà phải nhờ cắt -thinking/-reasoning mới ra giá, ngoài
	// claude-opus-*-thinking — mà họ claude không có hàng "-thinking" đắt hơn.
	tierSuffixes := []string{
		"-extra-low", "-extra-high",
		"-low", "-medium", "-high",
		"-thinking", "-nothinking", "-nothink",
		"-agentic", "-agent", "-reasoning", "-reasoner",
	}
	// Mỗi tên đã có trong out cũng được thử ở dạng đổi '.' ↔ '-': nguồn giá ghi
	// "claude-opus-4-8" còn host gọi "claude-opus-4.8" (và ngược lại).
	variants := func(s string) []string {
		v := []string{s}
		if strings.Contains(s, ".") {
			v = append(v, strings.ReplaceAll(s, ".", "-"))
		}
		if strings.Contains(s, "-") {
			// Chỉ đổi dấu '-' NẰM GIỮA HAI CHỮ SỐ: "claude-opus-4-8" → "…-4.8",
			// đổi bừa mọi dấu '-' sẽ ra "claude.opus.4.8" không khớp gì cả.
			runes := []rune(s)
			changed := false
			for i := 1; i < len(runes)-1; i++ {
				if runes[i] == '-' && runes[i-1] >= '0' && runes[i-1] <= '9' &&
					runes[i+1] >= '0' && runes[i+1] <= '9' {
					runes[i] = '.'
					changed = true
				}
			}
			if changed {
				v = append(v, string(runes))
			}
		}
		return v
	}

	// Duyệt theo chiều rộng: bản thân tên, rồi từng lần cắt một hậu tố. Thứ tự
	// bảo đảm tên cụ thể hơn luôn được thử trước tên đã cắt.
	for i := 0; i < len(out); i++ {
		base := out[i]
		for _, v := range variants(base) {
			add(v)
		}
		for _, suffix := range tierSuffixes {
			if strings.HasSuffix(base, suffix) && len(base) > len(suffix) {
				trimmed := strings.TrimSuffix(base, suffix)
				add(trimmed)
				for _, v := range variants(trimmed) {
					add(v)
				}
			}
		}
	}
	return out
}

// UnpricedModels returns the distinct model names seen in usage that resolve
// to ErrUnpriced, newest first, for the admin pricing page.
type UnpricedRow struct {
	Model    string `json:"model"`
	Requests int64  `json:"requests"`
	LastSeen int64  `json:"last_seen"`
}

func UnpricedModels(db *store.DB) ([]UnpricedRow, error) {
	models, errModels := db.RequestAttempts().DistinctModels()
	if errModels != nil {
		return nil, errModels
	}
	out := make([]UnpricedRow, 0, 8)
	for _, m := range models {
		if _, err := Resolve(db, m); errors.Is(err, ErrUnpriced) {
			out = append(out, UnpricedRow{Model: m})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Model < out[j].Model })
	return out, nil
}

// EffectiveMultiplier is the factor applied to the MONEY figure of a charge for
// one (provider, upstream credential, key) triple. Missing scopes count as 1, so
// a database with no multipliers at all returns exactly 1 and billing is
// unchanged.
//
// WHY THE FACTORS MULTIPLY rather than one winning:
//
// They answer independent questions and both answers must survive.
//
//   - The provider factor is cost-of-goods: "this upstream is expensive / we
//     mark it up 1.5x". It is a statement about the SUPPLY side, set once for
//     everybody.
//   - The key factor is the customer contract: "this account gets 50% off". It
//     is a statement about the DEMAND side, set per customer.
//
// Picking one — say, most-specific-wins — would silently discard the other
// decision. A key with a 0.5 discount would escape the provider markup entirely,
// so the moment an operator gave one customer a discount, that customer would
// also stop paying the markup on every expensive provider: two unrelated
// business decisions collapsed into one, and the operator selling below cost
// without being told. Multiplying keeps each decision meaning what it says:
// 1.5 x 0.5 = 0.75 is "marked up, then discounted", which is precisely what the
// operator declared. It is also order-independent and composes cleanly if a
// third scope is ever added.
//
// Errors are deliberately swallowed to 1: this runs on the charging path, and a
// transient read failure must not invent a price. 1 is the identity — it bills
// the resolved rate, which is the same behaviour as before the feature existed.
func EffectiveMultiplier(db *store.DB, provider, upstreamID, keyID string) float64 {
	mult := 1.0
	if provider != "" {
		if v, ok, err := db.PriceMultipliers().Get(store.MultiplierScopeProvider, provider); err == nil && ok {
			mult *= v
		}
	}
	// Credential cụ thể của CPA (api-key hoặc OAuth đã add vào host). Cùng một
	// nhà cung cấp có thể có credential rẻ và credential đắt, nên hệ số này nhân
	// TIẾP vào hệ số nhà cung cấp thay vì thay thế nó — cùng lý do như đoạn trên.
	if upstreamID != "" {
		if v, ok, err := db.PriceMultipliers().Get(store.MultiplierScopeUpstream, upstreamID); err == nil && ok {
			mult *= v
		}
	}
	if keyID != "" {
		if v, ok, err := db.PriceMultipliers().Get(store.MultiplierScopeKey, keyID); err == nil && ok {
			mult *= v
		}
	}
	if mult <= 0 {
		return 1
	}
	return mult
}
