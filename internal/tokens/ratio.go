package tokens

import (
	"fmt"
	"sync"
)

// Tỷ lệ quy đổi ký tự sang token, dùng khi PHẢI tự ước lượng.
//
// VÌ SAO TÁCH HAI CHIỀU. Bản trước dùng đúng một hằng 4,0 cho cả chiều vào lẫn
// chiều ra, cho mọi model và mọi ngôn ngữ. Đo trên dữ liệu thật của chính hệ
// này, chỉ lấy các dòng nhà cung cấp CÓ khai số liệu:
//
//	chiều ra  : 2,799 ký tự một token (1.739 dòng) — claude 2,788, openai 3,444
//	chiều vào : 4,952 ký tự một token (201 dòng, chỉ các request không đệm)
//
// Hai chiều lệch nhau gần gấp đôi, nên một hằng chung sai ít nhất một chiều.
// Chiều ra chủ yếu là mã nguồn, JSON tham số công cụ và tiếng Việt, đều ngắn
// hơn văn xuôi tiếng Anh nhiều.
//
// VÌ SAO VẪN DỰNG LẠI ĐƯỢC PHÉP TÍNH. Bình luận của bản trước từ chối học tỷ lệ
// vì "một tỷ lệ học được sẽ trôi theo dữ liệu và làm hai lần chạy cùng một bộ
// số cho hai kết quả". Lo ngại đó đúng và được giữ nguyên bằng cách khác: mỗi
// dòng chốt có ước lượng đều GHI LẠI tỷ lệ đã dùng vào cột token_note, nên phép
// tính của một dòng dựng lại được bất kỳ lúc nào, mà tỷ lệ vẫn bám dữ liệu thật.
// CountingVersion là phiên bản CÁCH ĐẾM token của plugin, ghi vào ảnh chụp đơn
// giá của mỗi dòng chốt. Tăng nó mỗi khi quy tắc chọn quy ước, phép tự đếm hay
// phép đo tỷ lệ đổi, để một dòng cũ luôn nói được nó được đếm theo luật nào và
// phép đo sau này tách được hai lớp. Dòng chốt trước bản này không mang số nào.
//
//	1  quy ước theo biểu diễn đang đọc; tổng vào bằng 0 được ước lượng; token
//	   ảnh cộng vào phép ước lượng; tỷ lệ chiều vào bỏ thân có đính kèm, chiều
//	   ra bỏ lượt có suy luận (2026-09-25).
//	2  luồng đã dịch dừng trước khung usage cuối không lấy số máy chủ tự đếm ở
//	   khung mở đầu làm lời khai: nhân hệ số hiệu chỉnh của model khi đã học
//	   được, không thì dùng số tự đếm (2026-09-26).
//	3  kiểm chéo chiều ra cộng cả phần suy luận khai ngoài token ra, và đọc quy
//	   ước đã qua phép phân xử theo tổng; ký tự đã phục vụ gồm lệnh gọi hàm của
//	   Gemini và của Responses không luồng (2026-12-23).
const CountingVersion = 3

const (
	// DefaultInputCharsPerToken và DefaultOutputCharsPerToken là số đo ngày
	// 2026-09-15 trên 201 và 1.739 dòng. Chúng chỉ là điểm xuất phát: hệ tự đo
	// lại từ dữ liệu của chính nó và ghi đè khi mẫu đủ lớn.
	DefaultInputCharsPerToken  = 4.95
	DefaultOutputCharsPerToken = 2.80

	// Khoảng tin được của một tỷ lệ. Ngoài khoảng này là dữ liệu hỏng chứ không
	// phải một ngôn ngữ lạ: một token không thể ngắn hơn một ký tự theo bất kỳ
	// bộ mã hoá nào đang dùng, và 40 là chính ngưỡng nghi ngờ MaxBytesPerToken.
	minCharsPerToken = 1.0
	maxCharsPerToken = 40.0
)

// Ratios là cặp tỷ lệ dùng cho một lượt.
type Ratios struct {
	Input  float64 `json:"input"`
	Output float64 `json:"output"`
	// Source nói cặp số này đo từ đâu, để ghi vào token_note. Rỗng nghĩa là
	// mặc định dựng trong mã.
	Source string `json:"source,omitempty"`
	// InputSource và OutputSource nói TỪNG CHIỀU đo từ đâu.
	//
	// Hai chiều không nhất thiết cùng một bậc: một cặp model và định dạng có
	// thể đủ mẫu chiều vào mà chiều ra phải lùi xuống bậc định dạng. Bản trước
	// chỉ có một Source cho cả cặp, nên màn hình nói "trung vị của
	// claude-opus-5|claude" cho một con số thật ra là của bản chung.
	InputSource  string `json:"input_source,omitempty"`
	OutputSource string `json:"output_source,omitempty"`
}

// DefaultRatios là cặp dùng khi chưa đo được gì.
func DefaultRatios() Ratios {
	return Ratios{Input: DefaultInputCharsPerToken, Output: DefaultOutputCharsPerToken}
}

// Normalized trả về một cặp chắc chắn dùng được: ô nào ngoài khoảng tin được
// thì rơi về mặc định.
//
// Không báo lỗi ở đây là có chủ đích. Đây là đường chốt tiền của một request
// thật; một con số cấu hình hỏng không được làm hỏng lượt gọi, nó chỉ được mất
// quyền ảnh hưởng.
func (r Ratios) Normalized() Ratios {
	out := r
	if !usableRatio(out.Input) {
		out.Input = DefaultInputCharsPerToken
	}
	if !usableRatio(out.Output) {
		out.Output = DefaultOutputCharsPerToken
	}
	// Ô nào bị thay thì mất quyền khai nguồn của ô ấy: con số không còn là số
	// đo nữa. Hai chiều mất quyền riêng nhau, vì chúng lùi riêng nhau.
	if out.Input != r.Input {
		out.InputSource = ""
	}
	if out.Output != r.Output {
		out.OutputSource = ""
	}
	if out.Input != r.Input || out.Output != r.Output {
		out.Source = ""
	}
	return out
}

func usableRatio(v float64) bool {
	return v >= minCharsPerToken && v <= maxCharsPerToken
}

// RatioUsable nói một tỷ lệ ký tự trên token có nằm trong khoảng tin được hay
// không, để PHÉP ĐO cũng hỏi được câu mà phép đọc vẫn hỏi.
//
// VÌ SAO PHẢI MỞ RA. Khoảng này trước đây chỉ được áp lúc ĐỌC, trong
// Normalized, nên một mẫu bất khả thi vẫn đi thẳng vào bản đo và chỉ bị thay ở
// đầu ra. Hai lớp mà lớp sau cứu lớp trước: phép tính không sai, nhưng bản đo
// mang số rác và màn hình hiện số rác ấy.
//
// Đo trên bản đang phục vụ: cặp gpt-6-astra và openai-response học ra 0,29 ký
// tự một token chiều ra, tức 3,4 token cho mỗi ký tự. Con số ấy bất khả thi
// theo mọi bộ mã hoá, và nó là hệ quả của phép đếm chữ không đọc được khung
// Responses API chứ không phải một ngôn ngữ lạ.
func RatioUsable(v float64) bool { return usableRatio(v) }

// Note mô tả cặp tỷ lệ bằng chữ, để dán vào lý do của một dòng đã ước lượng.
func (r Ratios) Note() string {
	vao, ra := r.InputSource, r.OutputSource
	if vao == "" {
		vao = r.Source
	}
	if ra == "" {
		ra = r.Source
	}
	if vao == "" {
		vao = "mặc định"
	}
	if ra == "" {
		ra = "mặc định"
	}
	// Hai chiều KHAI RIÊNG khi chúng đến từ hai bậc khác nhau. Gộp vào một
	// ngoặc là cách bản trước làm, và khi đó một con số của bản chung mang tên
	// của cặp model.
	if vao == ra {
		return fmt.Sprintf("tỷ lệ %.2f ký tự một token vào và %.2f ra (%s)",
			r.Input, r.Output, vao)
	}
	return fmt.Sprintf("tỷ lệ %.2f ký tự một token vào (%s) và %.2f ra (%s)",
		r.Input, vao, r.Output, ra)
}

// ---------------------------------------------------------- bản đo đang dùng

// State là bản đo đã lưu, cộng cả cặp riêng của từng định dạng trình khách.
type State struct {
	// Global là cặp dùng khi định dạng của lượt gọi chưa đủ mẫu riêng.
	Global Ratios `json:"global"`
	// ByFormat là cặp riêng của từng định dạng. Chiều ra của claude và openai
	// lệch nhau khoảng 23 phần trăm nên tách ra là đáng.
	ByFormat map[string]Ratios `json:"by_format,omitempty"`
	// ByModel là cặp riêng của từng cặp model và định dạng, khoá "model|định
	// dạng". Đây là bản CHÍNH XÁC NHẤT và được tra trước hai bản kia.
	//
	// Tỷ lệ ký tự trên token là tính chất của bộ tách từ của MODEL, nên nó đổi
	// theo model chứ không theo định dạng trình khách: đo được 3,161 cho
	// claude-fable-5-1 và 4,632 cho gpt-5.6-terra, lệch nhau 47 phần trăm. Và
	// cùng một model qua hai định dạng cũng lệch: claude-opus-5 cho 3,325 qua
	// đường claude và 3,453 qua đường openai.
	ByModel map[string]Ratios `json:"by_model,omitempty"`
	// Samples ghi cỡ mẫu để người đọc biết con số đáng tin tới đâu.
	Samples map[string]int64 `json:"samples,omitempty"`
	// OpeningFactors là hệ số hiệu chỉnh số máy chủ tự đếm ở khung mở đầu, khoá
	// theo model đã phục vụ; xem OpeningFactor.
	OpeningFactors map[string]OpeningFactor `json:"opening_factors,omitempty"`
	At             int64                    `json:"at"`
}

// OpeningFactor là trung vị của lời khai chiều vào cuối chia số máy chủ tự đếm
// ở khung mở đầu, học trên luồng đã dịch chạy trọn của một model.
//
// VÌ SAO NHÂN MÀ KHÔNG DÙNG THẲNG SỐ MÁY CHỦ ĐẾM. Máy chủ đếm bằng tiktoken
// o200k, không phải bộ tách từ của model đã phục vụ, và bỏ qua khối ảnh. Đo
// trên log gốc ngày 2026-09-26: 3.196 luồng đã dịch, bỏ 387 luồng có đính kèm,
// học trên nửa đầu và thử trên 1.398 luồng nửa sau. Số thô nằm trong khoảng
// 10% của lời khai ở 52,9% luồng và tổng lệch +19,9%; nhân hệ số của model thì
// 81,4% và tổng lệch -7,1%. Hệ số lệch hẳn nhau giữa các model, từ 0,725 tới
// 1,013, nên một hệ số chung không dùng được.
type OpeningFactor struct {
	Value   float64 `json:"value"`
	Samples int64   `json:"samples"`
}

// Khoảng tin được của một hệ số hiệu chỉnh. Hệ số đo được nằm trong 0,725 tới
// 1,013; ngoài khoảng dưới đây là hai bộ tách từ không cùng một ngôn ngữ, hoặc
// dữ liệu hỏng.
const (
	minOpeningFactor = 0.25
	maxOpeningFactor = 4.0
)

// Usable nói hệ số có dùng được không.
func (f OpeningFactor) Usable() bool { return f.Samples > 0 && FactorPlausible(f.Value) }

// FactorPlausible nói một tỷ số lời khai trên số máy chủ đếm có nằm trong khoảng
// tin được không, để phép đo hỏi được câu mà phép đọc hỏi; cùng lý do với
// RatioUsable.
func FactorPlausible(v float64) bool { return v >= minOpeningFactor && v <= maxOpeningFactor }

// OpeningFactorFor trả hệ số hiệu chỉnh của một model, nếu đã học được.
func OpeningFactorFor(model string) (OpeningFactor, bool) {
	stateMu.RLock()
	defer stateMu.RUnlock()
	f, ok := byModel(measured.OpeningFactors, model, "")
	return f, ok && f.Usable()
}

// Bản đo giữ trong bộ nhớ, để đường chốt tiền không phải đọc cơ sở dữ liệu mỗi
// lượt. Gói này vẫn không biết gì về cơ sở dữ liệu: ai đo được thì gọi SetState.
var (
	stateMu  sync.RWMutex
	measured State
)

// SetState nạp bản đo. Ô nào ngoài khoảng tin được sẽ tự rơi về mặc định.
func SetState(s State) {
	s.Global = s.Global.Normalized()
	for k, v := range s.ByFormat {
		s.ByFormat[k] = v.Normalized()
	}
	for k, v := range s.ByModel {
		s.ByModel[k] = v.Normalized()
	}
	for k, v := range s.OpeningFactors {
		if !v.Usable() {
			delete(s.OpeningFactors, k)
		}
	}
	stateMu.Lock()
	measured = s
	stateMu.Unlock()
}

// CurrentState trả bản đo đang dùng, để màn hình nói được con số đến từ đâu.
func CurrentState() State {
	stateMu.RLock()
	defer stateMu.RUnlock()
	return measured
}

// byModel tra bản đo của một model, rồi của model gốc khi tên gọi kèm mức suy luận.
func byModel[T any](m map[string]T, model, suffix string) (T, bool) {
	v, ok := m[model+suffix]
	if base, _, split := SplitLevel(model); !ok && split {
		v, ok = m[base+suffix]
	}
	return v, ok
}

// RatioFor trả cặp tỷ lệ dùng cho một định dạng trình khách.
//
// Chưa đo được gì thì trả mặc định, và mặc định cũng là số đo thật chứ không
// phải số tròn cho đẹp.
func RatioFor(sourceFormat, model string) Ratios {
	stateMu.RLock()
	defer stateMu.RUnlock()
	// Bản riêng của cặp model và định dạng là bản sát nhất, nên nó đi trước.
	if model != "" {
		if r, ok := byModel(measured.ByModel, model, "|"+sourceFormat); ok {
			return r
		}
	}
	if r, ok := measured.ByFormat[sourceFormat]; ok {
		return r
	}
	if usableRatio(measured.Global.Input) || usableRatio(measured.Global.Output) {
		return measured.Global.Normalized()
	}
	return DefaultRatios()
}

// EstimateFrom quy đổi một số ký tự sang token theo tỷ lệ của một định dạng.
//
// Có mặt ở đây để KHÔNG tầng nào tự viết lại phép chia. Bản trước để câu SQL
// của màn hình log tự chia cho 4, nên sửa hằng số ở gói này không làm màn hình
// đổi theo, đúng kiểu "hai bảng đọc hai công thức" mà gói này sinh ra để chấm
// dứt.
func EstimateFrom(chars int64, sourceFormat, model string, output bool) int64 {
	r := RatioFor(sourceFormat, model)
	if output {
		return estimateFromChars(chars, r.Output)
	}
	return estimateFromChars(chars, r.Input)
}
