package billing

import (
	"fmt"
	"log"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Price holds per-model pricing in micro-credit PER MILLION TOKENS. The DB's
// pricing table stores REAL columns, so the per-token fields are float64 to
// scan cleanly (int64 scan of REAL crashed: "1e+06" -> int64). PerCallCredit
// is an optional flat micro-credit charge per call (used for hold).
type Price struct {
	Model             string
	InputPerMtok      float64 `json:"input_per_mtok"`
	OutputPerMtok     float64 `json:"output_per_mtok"`
	ReasoningPerMtok  float64 `json:"reasoning_per_mtok"`
	CacheReadPerMtok  float64 `json:"cache_read_per_mtok"`
	CacheWritePerMtok float64 `json:"cache_write_per_mtok"`
	PerCallCredit     float64 `json:"per_call_credit"`
	HoldMultiplier    float64 `json:"hold_multiplier"`
}

// DefaultPrices returns sensible defaults in micro-credit per million tokens.
// 1 USD = 1,000,000 micro-credit.
func DefaultPrices() map[string]Price {
	return map[string]Price{
		"claude-sonnet-5": {Model: "claude-sonnet-5", InputPerMtok: 3_000_000, OutputPerMtok: 15_000_000, ReasoningPerMtok: 15_000_000, CacheReadPerMtok: 1_000_000, CacheWritePerMtok: 4_000_000, HoldMultiplier: 1.5},
		"claude-opus-5":   {Model: "claude-opus-5", InputPerMtok: 15_000_000, OutputPerMtok: 75_000_000, ReasoningPerMtok: 75_000_000, CacheReadPerMtok: 2_000_000, CacheWritePerMtok: 19_000_000, HoldMultiplier: 1.5},
		"claude-haiku-5":  {Model: "claude-haiku-5", InputPerMtok: 1_000_000, OutputPerMtok: 4_000_000, ReasoningPerMtok: 4_000_000, CacheReadPerMtok: 1_000_000, CacheWritePerMtok: 1_000_000, HoldMultiplier: 1.5},
	}
}

const priceColumns = `model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
	cache_read_per_mtok, cache_write_per_mtok, COALESCE(per_call_credit,0), hold_multiplier`

func scanPrice(row interface{ Scan(...any) error }) (Price, error) {
	var p Price
	err := row.Scan(&p.Model, &p.InputPerMtok, &p.OutputPerMtok, &p.ReasoningPerMtok,
		&p.CacheReadPerMtok, &p.CacheWritePerMtok, &p.PerCallCredit, &p.HoldMultiplier)
	return p, err
}

// LoadPrice looks up the price for a model from the pricing table, falling back
// to defaults. Returns micro-credit per million tokens (no pre-division).
func LoadPrice(db *store.DB, model string) (Price, error) {
	resolved, err := pricing.Resolve(db, model)
	if err != nil {
		return Price{Model: model}, err
	}
	return Price{Model: model, InputPerMtok: resolved.InputPerMtok,
		OutputPerMtok: resolved.OutputPerMtok, ReasoningPerMtok: resolved.ReasoningPerMtok,
		CacheReadPerMtok: resolved.CacheReadPerMtok, CacheWritePerMtok: resolved.CacheWritePerMtok,
		PerCallCredit: resolved.PerCallCredit, HoldMultiplier: resolved.HoldMultiplier}, nil
}

// ComputeCost calculates the micro-credit cost for a usage record. Prices are
// micro-credit per million tokens, so cost = tokens * rate / 1_000_000.
func ComputeCost(rec UsageRecord, price Price) int64 {
	return ComputeCostScaled(rec, price, 1)
}

// ComputeCostScaled is ComputeCost with a price multiplier applied to the MONEY
// figure only — see pricing.EffectiveMultiplier for what the factor means.
//
// The scaling happens BEFORE the final division, not after: multiplying the
// already-truncated int64 would compound the truncation error, and on small
// requests (a few hundred tokens) that error is a meaningful share of the
// charge. Token counts are never touched — a multiplier is a price, not a meter,
// so usage_records and every token-dimension quota still report exactly what the
// upstream reported.
//
// A non-positive multiplier is treated as 1 rather than making the call free;
// validation lives in the repo, and the charging path must never invent a
// discount from a bad value.
func ComputeCostScaled(rec UsageRecord, price Price, multiplier float64) int64 {
	if multiplier <= 0 {
		multiplier = 1
	}
	input := float64(rec.Detail.InputTokens)
	output := float64(rec.Detail.OutputTokens)
	reasoning := float64(rec.Detail.ReasoningTokens)
	cacheRead := float64(rec.Detail.CacheReadTokens)
	cacheWrite := float64(rec.Detail.CacheCreationTokens)

	micro := output*price.OutputPerMtok + reasoning*price.ReasoningPerMtok
	if rec.Semantics == string(SemanticsCacheSeparate) {
		// input là phần TƯƠI, cache nằm ngoài: ba khoản cộng lại.
		micro += input*price.InputPerMtok +
			cacheRead*price.CacheReadPerMtok +
			cacheWrite*price.CacheWritePerMtok
	} else {
		// input ĐÃ GỒM cache: cộng thêm giá cache là thu tiền hai lần cho cùng
		// một lượng token.
		micro += input * price.InputPerMtok
	}
	return int64(micro * multiplier / 1_000_000)
}

// cacheSeparateFromInput is retained only for backwards-compatible tests and
// migration tooling. Production cost calculation no longer calls it: without
// explicit CPA semantics, cache is treated as unclassified/subset.
//
// cacheSeparateFromInput nói phần cache có nằm NGOÀI input_tokens hay không.
//
// Bản trước quyết định bằng TÊN nhà cung cấp (`provider == "anthropic"` hoặc
// `"claude"` thì cộng thêm giá cache). Tên không phải bằng chứng, và đo trên DB
// thật 2026-08-30 cho thấy nó sai: cột input_tokens của gần như mọi hàng — kể cả
// provider 'claude' — ĐÃ BAO GỒM phần cache, vì chính host cộng vào trước khi
// gửi (hàng genspark khai trong thân input_tokens=1639 + cache_read=119838, DB
// ghi In=121477). Nên nhánh "cộng thêm" thu tiền cache HAI LẦN: 264.520.703
// token cache đọc của nhóm anthropic/claude bị tính thêm ~147,7 triệu
// micro-credit trên tổng 10,78 tỷ đã tính cho nhóm đó.
//
// Bằng chứng đúng nằm trong CHÍNH BỘ SỐ: cache đã gồm trong input thì
// input >= cache_read + cache_creation, phần dôi ra là token tươi (đo được 0 đến
// vài nghìn trên mọi nhà cung cấp). Còn quy ước tách rời thì input CHỈ là phần
// tươi và nhỏ hơn cache — 19 hàng claude cũ (id 3000–8000) đều có dạng đó, ví dụ
// input 2 với cache_creation 561.602.
//
// Ranh giới này có thể đọc sai đúng một trường hợp: quy ước tách rời mà phần
// tươi tình cờ lớn hơn cache. Khi đó hàm trả false và phần cache không được tính
// tiền. Chọn đúng chiều sai đó có chủ đích — thà thu thiếu một ít còn hơn thu
// hai lần của khách.
func cacheSeparateFromInput(inputTokens, cacheRead, cacheWrite int64) bool {
	cache := cacheRead + cacheWrite
	if cache == 0 {
		return false
	}
	return inputTokens < cache
}

// SeedPricing populates the pricing table with DefaultPrices if empty.
func SeedPricing(db *store.DB) error {
	var count int
	if errQuery := db.SQL().QueryRow(`SELECT COUNT(1) FROM pricing`).Scan(&count); errQuery != nil {
		return fmt.Errorf("count pricing: %w", errQuery)
	}
	if count > 0 {
		return nil
	}
	for _, p := range DefaultPrices() {
		if _, errExec := db.SQL().Exec(`
			INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
				cache_read_per_mtok, cache_write_per_mtok, hold_multiplier, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			p.Model, p.InputPerMtok, p.OutputPerMtok, p.ReasoningPerMtok,
			p.CacheReadPerMtok, p.CacheWritePerMtok, p.HoldMultiplier, store.Now()); errExec != nil {
			return fmt.Errorf("seed pricing %s: %w", p.Model, errExec)
		}
		log.Printf("[mkp] seeded pricing for %s", p.Model)
	}
	return nil
}

// UpdatePrice upserts one model's pricing row (admin management route).
func UpdatePrice(db *store.DB, p Price) error {
	_, err := db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
			cache_read_per_mtok, cache_write_per_mtok, per_call_credit, hold_multiplier, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(model) DO UPDATE SET
			input_per_mtok=excluded.input_per_mtok, output_per_mtok=excluded.output_per_mtok,
			reasoning_per_mtok=excluded.reasoning_per_mtok, cache_read_per_mtok=excluded.cache_read_per_mtok,
			cache_write_per_mtok=excluded.cache_write_per_mtok, per_call_credit=excluded.per_call_credit,
			hold_multiplier=excluded.hold_multiplier, updated_at=excluded.updated_at`,
		p.Model, p.InputPerMtok, p.OutputPerMtok, p.ReasoningPerMtok,
		p.CacheReadPerMtok, p.CacheWritePerMtok, p.PerCallCredit, p.HoldMultiplier, store.Now())
	return err
}

// DeletePrice bỏ hàng giá admin của một model, để giá quay về nguồn dưới nó
// (pricing_base đã sync → mặc định plugin → chưa có giá). Không có đường này thì
// admin đặt sai một model là mắc kẹt vĩnh viễn với con số đó.
func DeletePrice(db *store.DB, model string) error {
	_, err := db.SQL().Exec(`DELETE FROM pricing WHERE model = ?`, model)
	return err
}

// ListPrices returns all rows in the pricing table.
func ListPrices(db *store.DB) ([]Price, error) {
	rows, err := db.SQL().Query(`SELECT ` + priceColumns + ` FROM pricing ORDER BY model`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Price
	for rows.Next() {
		p, errScan := scanPrice(rows)
		if errScan != nil {
			return nil, errScan
		}
		out = append(out, p)
	}
	if out == nil {
		out = []Price{}
	}
	return out, rows.Err()
}
