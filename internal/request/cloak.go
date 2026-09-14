package request

import "strings"

// TÊN MODEL NGUỴ TRANG.
//
// Máy chủ CPA mã hoá mọi model không bắt đầu bằng "claude-" khi client là
// Anthropic: nó đảo ngược tên rồi gắn tiền tố. "gpt-5.5" đi ra ngoài thành
// "claude-fable-5-dd-5.5-tpg". Máy chủ tự giải lại, nhưng CHỈ ở hai tuyến
// POST /v1/messages và /v1/messages/count_tokens. Client nào liệt kê model qua
// đường Anthropic rồi gọi qua đường OpenAI sẽ mang tên nguỵ trang thẳng vào
// plugin này.
//
// Hệ quả nặng nhất không phải chuyện nhãn sai. Danh sách cho phép của key khớp
// wildcard hậu tố trên tên thô, nên một key khai ["claude-*"] gọi được MỌI
// model qua tên nguỵ trang. Vì vậy phép giải nằm TRƯỚC mọi phép canh, và tên
// nguỵ trang không bao giờ được giữ lại trong trường đem đi canh.

// claudeCloakPrefix phải khớp từng ký tự với hằng cùng tên bên máy chủ.
//
// CÁI BẪY: "claude-fable-5" và "claude-fable-5-1" là tên model THẬT, có giá
// thật, và chiếm quá nửa lưu lượng. Tiền tố nguỵ trang hơn chúng đúng một gạch
// nối cộng "dd-". Một phép thử tiền tố viết ẩu sẽ đảo ngược tên của hai model
// đông khách nhất.
const claudeCloakPrefix = "claude-fable-5-dd-"

// Uncloak trả tên thật và true khi tên vào là tên nguỵ trang.
//
// Không phải tên nguỵ trang thì trả nguyên văn và false. Hàm soi gương đúng
// ResolveClaudeModelIDPrefix của máy chủ, kể cả phép đảo THEO RUNE: đảo theo
// byte sẽ làm hỏng mọi tên có ký tự nhiều byte.
func Uncloak(model string) (string, bool) {
	base, suffix, hasSuffix := splitParenSuffix(model)
	if !strings.HasPrefix(base, claudeCloakPrefix) {
		return model, false
	}
	encoded := base[len(claudeCloakPrefix):]
	if encoded == "" {
		return model, false
	}
	real := reverseRunes(encoded)
	if hasSuffix {
		return real + "(" + suffix + ")", true
	}
	return real, true
}

// splitParenSuffix tách hậu tố dạng "tên(giá trị)".
//
// Máy chủ giữ nguyên hậu tố khi mã hoá, nên phép giải phải tách nó ra trước rồi
// nối lại sau, nếu không phần đảo ngược sẽ nuốt luôn dấu ngoặc.
func splitParenSuffix(model string) (base, suffix string, ok bool) {
	open := strings.LastIndex(model, "(")
	if open == -1 || !strings.HasSuffix(model, ")") {
		return model, "", false
	}
	return model[:open], model[open+1 : len(model)-1], true
}

func reverseRunes(s string) string {
	runes := []rune(s)
	for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
		runes[i], runes[j] = runes[j], runes[i]
	}
	return string(runes)
}
