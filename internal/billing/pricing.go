package billing

import (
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
	return ComputeCostOfShape(rec.Shape(), price, multiplier)
}

// ComputeCostOfShape là PHÉP TÍNH TIỀN DUY NHẤT, và nó không còn một nhánh if nào
// về cache.
//
// Đó là toàn bộ mục đích của cổng phân loại: Shape đảm bảo năm khoản KHÔNG CHỒNG
// NHAU, nên tiền là một phép nhân thẳng. Bản trước phải hỏi "cache nằm trong input
// chưa?" ngay tại đây — và vì câu hỏi đó được hỏi lại ở bốn tầng khác nhau, bốn
// tầng đã trả lời lệch nhau.
//
// KHÔNG CÓ GIÁ THÌ BỎ QUA KHOẢN ĐÓ, không rơi về giá input. Đo trên bảng giá thật:
// pricing_base có cache_read cho deepseek-v4-pro (0,165) và glm-5.3 (0,26) nhưng
// cache_creation NULL, nên khoản ghi cache của hai model đó không được tính. Rơi về
// giá input sẽ thu 1,65 và 1,45 cho một khoản nhà cung cấp chưa niêm yết giá — tự
// bịa ra tiền.
//
// Unclassified KHÔNG BAO GIỜ vào phép nhân. Nó là phần token có thật mà không quy
// được về khoản nào; gán cho nó bất kỳ giá nào cũng là đoán, và đoán ở đây là trừ
// tiền thật của khách.
func ComputeCostOfShape(shape Shape, price Price, multiplier float64) int64 {
	if multiplier <= 0 {
		multiplier = 1
	}
	micro := float64(shape.UncachedInput)*price.InputPerMtok +
		float64(shape.CacheRead)*price.CacheReadPerMtok +
		float64(shape.CacheWrite)*price.CacheWritePerMtok +
		float64(shape.Output)*price.OutputPerMtok +
		float64(shape.Reasoning)*price.ReasoningPerMtok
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

// KHÔNG CÓ SeedPricing, VÀ ĐỪNG THÊM LẠI.
//
// Bảng `pricing` là SỔ TAY CỦA ADMIN: một hàng ở đây nghĩa là "người vận hành đã
// tự quyết giá này", và nó là tầng cao nhất trong pricing.Resolve nên nó thắng cả
// giá đã sync. Vì thế chỉ UpdatePrice (route quản trị) được viết vào đây.
//
// Bản trước có SeedPricing() chạy lúc boot, chèn 3 giá hardcoded khi bảng rỗng.
// Hai chỗ sai, đo trên DB thật 2026-09-04:
//
//  1. `count == 0` không phân biệt "DB mới" với "ADMIN VỪA CỐ Ý XOÁ". Admin xoá
//     lúc 22:48:16, boot lúc 22:48:35 đặt lại y nguyên — audit_log ghi cả ba lần
//     vòng lặp này (10:17→16:41, 22:46→02:47, 22:48:16→22:48:35). Không đường nào
//     xoá được cái mà mỗi lần khởi động lại viết lại.
//  2. Con số hardcoded là giá ĐỜI TRƯỚC. claude-opus-5 được seed 15/75 trong khi
//     cả litellm, models.dev và openrouter đều niêm yết 5/25 — tức hàng mang nhãn
//     "admin" lại là con số đắt gấp 3 và cũ nhất trong hệ thống, trên 22.282 lượt
//     gọi. Ba tên đó cũng hardcoded chứ không đọc /v1/models của host, nên bảng
//     giá hiện cả model host không hề phục vụ.
//
// Đáy đỡ khi admin chưa đặt gì đã có sẵn và nằm ĐÚNG TẦNG: pricing_base (giá
// sync từ nhà cung cấp) rồi pricing.builtinRate. Xem internal/pricing/resolve.go.
// Bảng rỗng là trạng thái ĐÚNG, không phải trạng thái cần vá.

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
