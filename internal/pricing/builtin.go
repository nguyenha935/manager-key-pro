package pricing

import "strings"

// Bảng giá SHIP KÈM CODE — cái đáy đỡ mà bản trước không có.
//
// Vì sao cần: trước bản này `defaultRates` chỉ có 3 tên (claude-sonnet-5,
// claude-opus-5, claude-haiku-5). Mọi model khác chỉ có giá NẾU pricing_base
// tình cờ đã sync xong. Đo trên DB thật 2026-09-03, 7 ngày / 33.512 lượt: chỉ
// 20.823 lượt (claude-opus-5 và -thinking) được built-in phủ, còn 12.689 lượt
// (38%) sống nhờ sync. Cài mới, hoặc sync lỗi cả ba nguồn, là 38% đó tính 0.
//
// 9Router không có lỗ này: `open-sse/providers/pricing.js` ship 101 tên chính xác
// + 51 pattern, nên máy vừa cài đã tính đúng tiền và sync chỉ làm số CHÍNH XÁC
// HƠN, không phải làm cho CÓ số. Bảng dưới đây là chỗ mkp học đúng cái đó.
//
// Số lấy nguyên từ PATTERN_PRICING của 9Router, đơn vị USD cho 1 triệu token
// (usdPerMtokToMicro đổi sang micro-credit lúc dùng). Thứ tự CÓ NGHĨA: pattern
// cụ thể đứng trước pattern rộng, và khớp là dừng — "*-codex-high" phải được thử
// trước "*-codex", nếu không mọi tầng codex đều tính theo giá tầng thấp nhất.
type builtinPattern struct {
	pattern string
	rate    Rate
}

// rateUSD dựng Rate từ giá USD/1M token, đúng thứ tự (vào, ra, cache đọc, cache
// ghi). Suy luận chiều còn lại: reasoning tính bằng giá ra, vì đó là token model
// sinh ra; HoldMultiplier 1.5 giống mọi đường giá khác của plugin.
func rateUSD(in, out, cachedRead, cacheWrite, reasoning float64) Rate {
	return Rate{
		InputPerMtok:      usdPerMtokToMicro(in),
		OutputPerMtok:     usdPerMtokToMicro(out),
		ReasoningPerMtok:  usdPerMtokToMicro(reasoning),
		CacheReadPerMtok:  usdPerMtokToMicro(cachedRead),
		CacheWritePerMtok: usdPerMtokToMicro(cacheWrite),
		HoldMultiplier:    1.5,
	}
}

// builtinTierPatterns: pattern NÊU TÊN TẦNG PHỤC VỤ. Chúng được tra bằng tên
// CHÍNH XÁC, TRƯỚC khi Resolve cắt hậu tố, vì tên tầng là bằng chứng về giá của
// tầng đó: gpt-5.1-codex-high đắt gấp 6,4 lần gpt-5.1-codex, nên để tên đã cắt
// lấy giá model gốc là thu thiếu đúng 6,4 lần. Đây chính là điều 9Router ghi rõ
// trong VARIANT_SUFFIXES và bản mkp trước đã làm ngược.
var builtinTierPatterns = []builtinPattern{
	// --- Codex: tầng phục vụ LÀ giá khác, không phải nhãn trang trí ---
	{"*-codex-xhigh", rateUSD(10.00, 40.00, 5.00, 10.00, 60.00)},
	{"*-codex-high", rateUSD(8.00, 32.00, 4.00, 8.00, 48.00)},
	{"*-codex-max", rateUSD(8.00, 32.00, 4.00, 8.00, 48.00)},
	{"*-codex-mini-*", rateUSD(1.50, 6.00, 0.75, 1.50, 9.00)},
	{"*-codex-mini", rateUSD(1.50, 6.00, 0.75, 1.50, 9.00)},
	{"*-codex-low", rateUSD(1.75, 14.00, 0.175, 1.75, 14.00)},
	{"*-codex-none", rateUSD(1.75, 14.00, 0.175, 1.75, 14.00)},
	{"*-codex-spark", rateUSD(3.00, 12.00, 0.30, 3.00, 12.00)},
	{"kimi-*-thinking", rateUSD(1.80, 7.20, 0.90, 1.80, 10.80)},
}

// builtinFamilyPatterns: pattern chỉ nêu HỌ MODEL. Đây là SÀN — tra sau cùng,
// sau khi cả pricing_base lẫn đường cắt hậu tố đều không ra gì. Với
// gemini-3.7-flash-high, giá thật của gemini-3.7-flash trong pricing_base
// (0,75/3,75) đúng hơn glob "gemini-*" (0,50/3,00), nên sàn phải xếp sau.
var builtinFamilyPatterns = []builtinPattern{
	// --- Codex trơn (không nêu tầng) ---
	{"codex-*", rateUSD(1.75, 14.00, 0.175, 1.75, 14.00)},
	{"*-codex", rateUSD(1.75, 14.00, 0.175, 1.75, 14.00)},

	// --- Claude ---
	{"claude-opus-*", rateUSD(5.00, 25.00, 0.50, 6.25, 25.00)},
	{"claude-sonnet-*", rateUSD(3.00, 15.00, 0.30, 3.75, 15.00)},
	{"claude-haiku-*", rateUSD(1.00, 5.00, 0.10, 1.25, 5.00)},
	{"claude-*", rateUSD(3.00, 15.00, 0.30, 3.75, 15.00)},

	// --- Gemini (cụ thể trước, rộng sau) ---
	{"gemini-*-flash-lite", rateUSD(0.15, 1.25, 0.015, 0.15, 1.875)},
	{"gemini-*-flash", rateUSD(0.30, 2.50, 0.03, 0.30, 3.75)},
	{"gemini-*-pro", rateUSD(2.00, 12.00, 0.25, 2.00, 18.00)},
	{"gemini-3-*", rateUSD(0.50, 3.00, 0.03, 0.50, 4.50)},
	{"gemini-2.5-*", rateUSD(0.30, 2.50, 0.03, 0.30, 3.75)},
	{"gemini-*", rateUSD(0.50, 3.00, 0.03, 0.50, 4.50)},

	// --- GPT ---
	{"gpt-5.6-*", rateUSD(2.50, 15.00, 0.25, 2.50, 15.00)},
	{"gpt-5.3-*", rateUSD(1.75, 14.00, 0.175, 1.75, 14.00)},
	{"gpt-5.2-*", rateUSD(1.75, 14.00, 0.175, 1.75, 14.00)},
	{"gpt-5.1-*", rateUSD(1.25, 10.00, 0.625, 1.25, 10.00)},
	{"gpt-5-*", rateUSD(1.25, 10.00, 0.625, 1.25, 10.00)},
	{"gpt-5*", rateUSD(1.25, 10.00, 0.625, 1.25, 10.00)},
	{"gpt-4o-*", rateUSD(0.15, 0.60, 0.075, 0.15, 0.90)},
	{"gpt-4o", rateUSD(2.50, 10.00, 1.25, 2.50, 15.00)},
	{"gpt-4*", rateUSD(2.50, 10.00, 1.25, 2.50, 15.00)},

	// --- o-series ---
	{"o1-*", rateUSD(3.00, 12.00, 1.50, 3.00, 18.00)},
	{"o1", rateUSD(15.00, 60.00, 7.50, 15.00, 90.00)},
	{"o3-*", rateUSD(10.00, 40.00, 5.00, 10.00, 60.00)},
	{"o4-*", rateUSD(2.00, 8.00, 1.00, 2.00, 12.00)},

	// --- Qwen ---
	{"qwen3-coder-*", rateUSD(1.00, 4.00, 0.50, 1.00, 6.00)},
	{"qwen*-coder-*", rateUSD(1.00, 4.00, 0.50, 1.00, 6.00)},
	{"qwen*", rateUSD(0.50, 2.00, 0.25, 0.50, 3.00)},

	// --- Kimi ---
	{"kimi-k3*", rateUSD(3.00, 15.00, 0.30, 3.00, 15.00)},
	{"kimi-k2*", rateUSD(1.20, 4.80, 0.60, 1.20, 7.20)},
	{"kimi-*", rateUSD(1.00, 4.00, 0.50, 1.00, 6.00)},

	// --- DeepSeek ---
	{"deepseek-*reasoner*", rateUSD(0.14, 0.28, 0.0028, 0.14, 0.28)},
	{"deepseek-r*", rateUSD(0.14, 0.28, 0.0028, 0.14, 0.28)},
	{"deepseek-v*", rateUSD(0.14, 0.28, 0.0028, 0.14, 0.28)},
	{"deepseek-*", rateUSD(0.14, 0.28, 0.0028, 0.14, 0.28)},

	// --- GLM ---
	{"glm-5*", rateUSD(1.00, 4.00, 0.50, 1.00, 6.00)},
	{"glm-4*", rateUSD(0.75, 3.00, 0.375, 0.75, 4.50)},
	{"glm-*", rateUSD(0.50, 2.00, 0.25, 0.50, 3.00)},

	// --- MiniMax ---
	{"minimax-*", rateUSD(0.50, 2.00, 0.25, 0.50, 3.00)},

	// --- Grok ---
	{"grok-code-*", rateUSD(0.50, 2.00, 0.25, 0.50, 3.00)},
	{"grok-*", rateUSD(0.50, 2.00, 0.25, 0.50, 3.00)},
}

// matchBuiltinPattern khớp tên model với một pattern có '*' là ký tự thay thế.
//
// Khớp NEO HAI ĐẦU, giống matchPattern của 9Router: "gemini-*-flash" KHÔNG khớp
// "gemini-3.7-flash-high". Đó không phải hạn chế mà là điều kiện đúng đắn — tên
// mang tầng phục vụ phải rơi xuống đường cắt hậu tố để lấy giá THẬT của model
// gốc trong pricing_base, chứ không lấy giá pattern chung chung.
func matchBuiltinPattern(pattern, model string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == model
	}
	if !strings.HasPrefix(model, parts[0]) {
		return false
	}
	rest := model[len(parts[0]):]
	last := parts[len(parts)-1]
	for _, mid := range parts[1 : len(parts)-1] {
		idx := strings.Index(rest, mid)
		if idx < 0 {
			return false
		}
		rest = rest[idx+len(mid):]
	}
	if len(rest) < len(last) {
		return false
	}
	return strings.HasSuffix(rest, last)
}

// builtinTierRate tra CHỈ các pattern nêu tên tầng, cho tên chính xác trước khi
// Resolve cắt hậu tố.
func builtinTierRate(name string) (Rate, bool) {
	for _, bp := range builtinTierPatterns {
		if matchBuiltinPattern(bp.pattern, name) {
			return bp.rate, true
		}
	}
	return Rate{}, false
}

// builtinRate tra một TÊN ĐÃ CHUẨN HOÁ: bảng tên chính xác, rồi pattern tầng,
// rồi pattern họ. Trả về false khi không gì nhận model này.
func builtinRate(name string) (Rate, bool) {
	if r, ok := defaultRates[name]; ok {
		return r, true
	}
	if r, ok := builtinTierRate(name); ok {
		return r, true
	}
	for _, bp := range builtinFamilyPatterns {
		if matchBuiltinPattern(bp.pattern, name) {
			return bp.rate, true
		}
	}
	return Rate{}, false
}
