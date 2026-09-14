package pricing

import (
	"regexp"
	"strings"
)

// Canonical là dạng lưu và dạng tra duy nhất của một tên model.
//
// Chỉ bỏ khoảng trắng thừa và hạ chữ thường. Tiền tố nhà bán lại và hậu tố
// tầng phục vụ được GIỮ NGUYÊN ở đây: chúng là một phần của danh tính, và việc
// cắt chúng là chuyện của Candidates, nơi thứ tự thử được kiểm soát.
func Canonical(model string) string {
	name := strings.ToLower(strings.TrimSpace(model))
	// Vài nhà bán lại khai model bằng TÊN HIỂN THỊ chứ không bằng mã: "Nemotron
	// 3.5 Lightning (Free)", "MiMo V2.5 (Free)". Nguồn giá thì niêm yết theo mã:
	// nvidia-nemotron-3.5-lightning, mimo-v2.5. Chuẩn hoá về cùng một dạng — bỏ
	// nhãn "(free)", khoảng trắng thành gạch — để tên hiển thị tra được. Đây là
	// chuẩn hoá cách viết, không phải đoán họ model: một tên không có trong nguồn
	// nào vẫn không có giá.
	name = freeTag.ReplaceAllString(name, "")
	name = strings.TrimSpace(name)
	name = spaces.ReplaceAllString(name, "-")
	return name
}

var (
	freeTag = regexp.MustCompile(`\s*\((?:free|beta|preview)\)\s*$`)
	spaces  = regexp.MustCompile(`\s+`)
)

// tierSuffixes là các hậu tố mà máy chủ gắn thêm nhưng bảng giá nhà cung cấp
// không có.
//
// Danh sách này đã được đo chứ không chọn theo cảm giác. Trên 5.802 hàng giá
// đã đồng bộ, đếm số cặp <tên có hậu tố, tên đã cắt> mà cùng một nguồn niêm yết
// hai giá khác nhau: -low 0 trên 2 cặp, -high 0 trên 6, -medium, -extra-*,
// -agentic, -agent, -reasoner đều 0, -nothink 0 trên 1. Hai hậu tố -thinking
// (11 trên 39) và -reasoning (6 trên 9) CÓ tên đắt hơn bản gốc, nên chúng chỉ
// an toàn nhờ một điều: tên chính xác luôn được thử trước, và mọi cặp lệch giá
// đó đều có hàng riêng trong nguồn.
var tierSuffixes = []string{
	"-extra-low", "-extra-high",
	"-low", "-medium", "-high",
	"-thinking", "-nothinking", "-nothink",
	"-agentic", "-agent", "-reasoning", "-reasoner",
}

// Candidates trả danh sách tên để tra, từ cụ thể nhất tới chung nhất.
//
// Thứ tự là toàn bộ độ an toàn của phép tra: tên chính xác đứng đầu, nên một
// tầng phục vụ có giá riêng không bao giờ rơi về giá của model gốc.
//
// Ba phép nới:
//   - cắt tiền tố nhà bán lại: "deepinfra/google/gemini-3.5" cũng tìm được
//     dưới "google/gemini-3.5" rồi "gemini-3.5".
//   - cắt hậu tố tầng phục vụ, lặp lại vì một tên có thể mang hai hậu tố.
//   - đổi dấu chấm và dấu gạch NẰM GIỮA HAI CHỮ SỐ: nguồn ghi
//     "claude-opus-4-8" còn máy chủ gọi "claude-opus-4.8".
//   - cắt hậu tố dạng "tên(giá trị)": máy chủ gắn hậu tố mức suy luận vào
//     tên model, còn nguồn giá thì không. Đã đếm: 0 trên 5.858 hàng giá
//     chứa dấu ngoặc, nên phép nới này chỉ có thể biến một tên chưa có giá
//     thành có giá, không thể đổi kết quả của một tên đang giải được.
func Candidates(model string) []string {
	name := Canonical(model)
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

	for i := len(name) - 1; i > 0; i-- {
		if name[i] == '/' {
			add(name[i+1:])
		}
	}
	if base, _, ok := splitParenSuffix(name); ok {
		add(base)
	}

	// Duyệt theo chiều rộng: mỗi tên đã có sinh ra biến thể chấm/gạch và các
	// bản đã cắt hậu tố, và chúng lại được duyệt tiếp.
	for i := 0; i < len(out); i++ {
		base := out[i]
		for _, v := range digitVariants(base) {
			add(v)
		}
		for _, suffix := range tierSuffixes {
			if strings.HasSuffix(base, suffix) && len(base) > len(suffix) {
				trimmed := strings.TrimSuffix(base, suffix)
				add(trimmed)
				for _, v := range digitVariants(trimmed) {
					add(v)
				}
			}
		}
	}
	return out
}

// digitVariants đổi qua lại dấu chấm và dấu gạch giữa hai chữ số.
//
// Chỉ đổi dấu gạch NẰM GIỮA HAI CHỮ SỐ. Đổi bừa mọi dấu gạch sẽ biến
// "claude-opus-4-8" thành "claude.opus.4.8", thứ không khớp với gì cả.
func digitVariants(s string) []string {
	out := []string{}
	if strings.Contains(s, ".") {
		out = append(out, strings.ReplaceAll(s, ".", "-"))
	}
	runes := []rune(s)
	changed := false
	for i := 1; i < len(runes)-1; i++ {
		if runes[i] == '-' && isDigit(runes[i-1]) && isDigit(runes[i+1]) {
			runes[i] = '.'
			changed = true
		}
	}
	if changed {
		out = append(out, string(runes))
	}
	return out
}

func isDigit(r rune) bool { return r >= '0' && r <= '9' }

// splitParenSuffix tách hậu tố dạng "tên(giá trị)", cắt ở dấu ngoặc mở CUỐI
// cùng và đòi tên kết thúc bằng ngoặc đóng, đúng cách máy chủ tách.
func splitParenSuffix(model string) (base, suffix string, ok bool) {
	open := strings.LastIndex(model, "(")
	if open == -1 || !strings.HasSuffix(model, ")") {
		return model, "", false
	}
	return model[:open], model[open+1 : len(model)-1], true
}
