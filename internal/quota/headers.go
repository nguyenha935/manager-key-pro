package quota

import (
	"math"
	"strconv"
	"strings"
)

// FromHeaders đọc hạn mức từ tiêu đề phản hồi của nhà cung cấp.
//
// Đây là nguồn KHÔNG TỐN GÌ CẢ: tiêu đề đã về cùng phản hồi, nên mỗi lượt gọi
// thật là một lần làm mới hạn mức miễn phí. Nó phủ được cả những credential
// không có API hạn mức nào, và phủ được ngay cả khi API ấy đang hỏng.
//
// Máy chủ giao đúng tiêu đề THÔ của nhà cung cấp cho hook chặn phản hồi
// (rawResponseHeaders, sdk/api/handlers/handlers_execution.go:103), tức cùng
// nguồn mà bộ thu của chính máy chủ dùng.
//
// VÀ NÓ ĐỌC ĐƯỢC NHIỀU HƠN BỘ THU CỦA MÁY CHỦ. Bộ thu ấy chỉ nhận hai họ nhà
// cung cấp và, với Anthropic, chỉ nhận tiền tố "anthropic-ratelimit-unified-".
// Đo trên nhật ký của máy này: tiền tố ấy xuất hiện KHÔNG lần nào, còn
// Anthropic-Ratelimit-Requests-* xuất hiện 5.684 lần và bị vứt sạch vì nhà cung
// cấp mang tên openai-compatible.
func FromHeaders(headers map[string][]string, now int64) []Observation {
	if len(headers) == 0 {
		return nil
	}
	h := normalizeHeaders(headers)
	out := make([]Observation, 0, 3)
	out = append(out, codexFromHeaders(h, now)...)
	out = append(out, anthropicFromHeaders(h, now)...)
	if len(out) == 0 {
		return nil
	}
	return out
}

// normalizeHeaders hạ tên tiêu đề về chữ thường và giữ giá trị CUỐI.
//
// Giá trị cuối vì một tiêu đề lặp lại thì lần sau mới là lần đúng, cùng cách
// bộ thu của máy chủ chọn.
func normalizeHeaders(headers map[string][]string) map[string]string {
	out := make(map[string]string, len(headers))
	for k, v := range headers {
		if len(v) == 0 {
			continue
		}
		out[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v[len(v)-1])
	}
	return out
}

// codexFromHeaders đọc hai cửa sổ của codex.
//
// Codex CHỈ cho phần trăm, không cho mẫu số, nên đại lượng là percent và phép
// đếm tại chỗ không vào được: không biết một lượt bằng bao nhiêu phần trăm.
//
// Hai cửa sổ là hai bể riêng, nên hai scope riêng. Gộp chúng bằng cách lấy cái
// cao hơn sẽ mất thông tin đúng lúc cần nhất: cửa sổ ngắn cạn mà cửa sổ tuần
// còn dư là một credential sắp dùng lại được, còn ngược lại thì không.
func codexFromHeaders(h map[string]string, now int64) []Observation {
	out := make([]Observation, 0, 2)
	for _, w := range []struct{ scope, used, window, resetAfter, resetAt string }{
		{"primary", "x-codex-primary-used-percent", "x-codex-primary-window-minutes",
			"x-codex-primary-reset-after-seconds", "x-codex-primary-reset-at"},
		{"secondary", "x-codex-secondary-used-percent", "x-codex-secondary-window-minutes",
			"x-codex-secondary-reset-after-seconds", "x-codex-secondary-reset-at"},
	} {
		raw, ok := h[w.used]
		if !ok {
			continue
		}
		// Cửa sổ dài không phút nào là cửa sổ KHÔNG TỒN TẠI, không phải cửa sổ
		// rỗng. Đo trên nhật ký máy này: 563 phản hồi khai
		// Secondary-Window-Minutes bằng 0 cùng với Secondary-Used-Percent bằng
		// 0, và ghi chúng thành "đã dùng 0 phần trăm" là khai một cái bể không
		// có. Phổ đo được của cột ấy: 0 (563 lần), 300 tức 5 giờ, 10080 tức 7
		// ngày, 43200 tức 30 ngày của gói miễn phí.
		if phut, okWin := parseFloatHeader(h, w.window); !okWin || phut <= 0 {
			continue
		}
		used, errParse := strconv.ParseFloat(raw, 64)
		if errParse != nil || math.IsNaN(used) {
			continue
		}
		o := FromRemainingPercent(100-used, DimPercent)
		o.Scope = w.scope
		o.Source = "header:codex"
		o.ObservedAt = now
		o.ResetAt = resetFromHeaders(h, w.resetAt, w.resetAfter, now)
		out = append(out, o)
	}
	return out
}

// anthropicFromHeaders đọc hạn mức LƯỢT GỌI trong cửa sổ của họ Anthropic.
//
// Đại lượng là lượt gọi, KHÔNG phải token và không phải phần trăm gói. Nó vì
// thế trừ tại chỗ được: một lượt MKP phục vụ là đúng một lượt trong cửa sổ ấy.
//
// Ba họ tiêu đề, và chỉ họ đầu tiên thấy được là được dùng, vì một phản hồi có
// thể mang cả ba và chúng nói về ba bể khác nhau. Requests đứng trước vì nó là
// họ xuất hiện trên 5.684 phản hồi, hai họ token chỉ 85.
func anthropicFromHeaders(h map[string]string, now int64) []Observation {
	out := make([]Observation, 0, 3)
	for _, b := range []struct{ scope, limit, remaining, reset string }{
		{"requests", "anthropic-ratelimit-requests-limit",
			"anthropic-ratelimit-requests-remaining", "anthropic-ratelimit-requests-reset"},
		{"input-tokens", "anthropic-ratelimit-input-tokens-limit",
			"anthropic-ratelimit-input-tokens-remaining", "anthropic-ratelimit-input-tokens-reset"},
		{"output-tokens", "anthropic-ratelimit-output-tokens-limit",
			"anthropic-ratelimit-output-tokens-remaining", "anthropic-ratelimit-output-tokens-reset"},
	} {
		limit, okLimit := parseFloatHeader(h, b.limit)
		remaining, okRem := parseFloatHeader(h, b.remaining)
		if !okLimit || !okRem || limit <= 0 {
			continue
		}
		dim := DimRequest
		if strings.Contains(b.scope, "token") {
			dim = DimToken
		}
		o := FromUsedTotal(limit-remaining, limit, dim)
		o.Scope = b.scope
		o.Source = "header:anthropic"
		o.ObservedAt = now
		o.ResetAt = resetMaybeSeconds(h[b.reset], now)
		out = append(out, o)
	}
	return out
}

// resetFromHeaders lấy mốc làm mới, ưu tiên mốc tuyệt đối rồi mới tới số giây.
//
// Mốc tuyệt đối đúng hơn khi có: số giây đo từ lúc nhà cung cấp gửi phản hồi,
// còn "now" ở đây là lúc plugin đọc nó, và hai mốc ấy lệch nhau bằng đúng độ
// trễ mạng.
func resetFromHeaders(h map[string]string, atKey, afterKey string, now int64) int64 {
	if at := ParseResetTime(h[atKey]); at > 0 {
		return at
	}
	if sec, ok := parseFloatHeader(h, afterKey); ok {
		return ResetAfterSeconds(sec, now)
	}
	return 0
}

func parseFloatHeader(h map[string]string, key string) (float64, bool) {
	raw, ok := h[key]
	if !ok || raw == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) {
		return 0, false
	}
	return v, true
}

// resetMaybeSeconds đọc một trường mốc làm mới về được CẢ HAI dạng.
//
// Đo trên nhật ký máy này: Anthropic-Ratelimit-Requests-Reset về vừa dạng mốc
// RFC 3339 (đúng cách Anthropic công bố) vừa dạng số nguyên nhỏ như 1, 25, 55
// (cách các reseller viết, nghĩa là còn bấy nhiêu giây nữa). Đọc "25" như một
// mốc từ 1970 ra một mốc đã qua từ lâu, và bản chụp sẽ hết hạn ngay giây nó
// được ghi: không sai tiền, nhưng vô dụng.
//
// Ngưỡng một tỷ: mốc Unix hiện tại khoảng 1,79 tỷ giây, còn số giây tới lúc
// làm mới lớn nhất có thể là cửa sổ 30 ngày, tức 2,6 triệu. Hai khoảng cách
// nhau gần bốn trăm lần, nên ngưỡng nằm giữa mà không chạm vào khoảng nào.
func resetMaybeSeconds(raw string, now int64) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if isAllDigits(raw) {
		if sec, err := strconv.ParseFloat(raw, 64); err == nil && sec > 0 && sec < 1e9 {
			return ResetAfterSeconds(sec, now)
		}
	}
	return ParseResetTime(raw)
}
