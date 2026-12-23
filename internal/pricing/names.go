package pricing

import (
	"regexp"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/tokens"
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
	// Bỏ tới khi hết nhãn: tên đã chuẩn hoá được tra lại bằng chính nó, nên chuẩn hoá
	// lần nữa phải ra đúng tên ấy.
	for nhãn := freeTag.FindStringIndex(name); nhãn != nil; nhãn = freeTag.FindStringIndex(name) {
		name = strings.TrimSpace(name[:nhãn[0]])
	}
	return spaces.ReplaceAllString(name, "-")
}

var (
	freeTag = regexp.MustCompile(`[\s-]*\((?:free|beta|preview)\)\s*$`)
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
	// MỌI tên tra được cho model gốc cũng phải tra được cho "model(mức)", theo cùng thứ
	// tự. Sót một dạng ("nhà/model(high)", "Model (Free)(high)") là tên ấy không có giá, và
	// khách gọi miễn phí chỉ bằng cách thêm ngoặc.
	if base, _, ok := tokens.SplitLevel(name); ok {
		// Giá đặt riêng cho một mức, viết theo lối chấm hay gạch nào, cũng đứng trước giá
		// của model gốc.
		for _, v := range digitVariants(name) {
			add(v)
		}
		for _, c := range Candidates(strings.Trim(base, "-")) {
			add(c)
		}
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

// maxCandidates rộng gấp nhiều lần tên thật nhiều dạng nhất, xem test.
const maxCandidates = 256

// Convoluted nói một tên model sinh ra quá nhiều dạng để tra. Gạch chéo nhân với ngoặc hay
// hậu tố thì một tên 200 ký tự thành vài nghìn dạng: mỗi lần tra giá mất hai giây và mỗi tên
// ghi vài trăm KB vào bảng tên chưa có giá. Từ chối cả tên chứ không cắt danh sách: cắt là
// một tên có giá thành không có giá, tức miễn phí.
func Convoluted(model string) bool { return len(Candidates(model)) > maxCandidates }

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
