package tokens

import "strings"

// Convention nói phần bộ nhớ đệm và phần suy luận nằm trong hay nằm ngoài hai
// con số chính.
type Convention string

const (
	// ConventionUnknown: không đủ bằng chứng. Token vào và ra vẫn được tính,
	// phần đệm thì không.
	ConventionUnknown Convention = "unknown"
	// ConventionSubset: đệm NẰM TRONG token vào, suy luận NẰM TRONG token ra.
	// Tổng = vào + ra.
	ConventionSubset Convention = "subset"
	// ConventionIndependent: token vào là phần tươi, đệm nằm ngoài, suy luận
	// nằm trong token ra. Tổng = vào + ra + đệm. Đây là lối Anthropic gốc.
	ConventionIndependent Convention = "independent"
	// ConventionSeparateReasoning: đệm nằm trong token vào, suy luận nằm NGOÀI
	// token ra. Tổng = vào + ra + suy luận. Đây là họ Gemini.
	ConventionSeparateReasoning Convention = "separate_reasoning"
)

// Quality nói bộ số đã phân loại được tới đâu.
type Quality string

const (
	// QualityComplete: biết quy ước và đẳng thức tổng khớp.
	QualityComplete Quality = "complete"
	// QualityInconsistent: biết quy ước nhưng tổng nhà cung cấp khai không
	// khớp đẳng thức. Phần lệch đi vào khoản không phân loại, không tính tiền.
	QualityInconsistent Quality = "inconsistent"
	// QualityEstimated: con số này KHÔNG phải lời khai của nhà cung cấp, hoặc
	// lời khai đã bị thay một phần. Đặt sau cùng bởi Reconcile, vì chỉ ở đó mới
	// biết số liệu có bị thay hay không.
	QualityEstimated Quality = "estimated"
	// QualityUnclassified: không biết quy ước. Tính vào và ra trần.
	QualityUnclassified Quality = "unclassified"
)

// Shape là hình dạng token chuẩn, và là hình dạng DUY NHẤT mà mọi tầng phía
// sau nhìn thấy.
//
// Năm khoản không chồng lên nhau: cộng cả năm ra đúng Total. Nhờ vậy tầng tính
// giá chỉ còn là một phép nhân thẳng, không còn nhánh rẽ nào về bộ nhớ đệm.
type Shape struct {
	// UncachedInput là token vào TƯƠI, đã trừ phần đệm, bất kể quy ước gốc gộp
	// hay tách.
	UncachedInput int64
	CacheRead     int64
	CacheWrite    int64
	// Output KHÔNG gồm phần suy luận.
	Output    int64
	Reasoning int64
	// Unclassified là phần tổng không quy được về khoản nào. Không tính tiền.
	Unclassified int64
	Total        int64
	Quality      Quality
	Convention   Convention
}

// Billable là phần được tính tiền: mọi khoản trừ phần không phân loại.
func (s Shape) Billable() int64 {
	return s.UncachedInput + s.CacheRead + s.CacheWrite + s.Output + s.Reasoning
}

// Raw là bộ số thô trước khi phân loại.
type Raw struct {
	Input      int64
	Output     int64
	Reasoning  int64
	CacheRead  int64
	CacheWrite int64
	Total      int64
}

// ConventionOf chọn quy ước cho một bộ số đã gom.
//
// NHÀ CUNG CẤP QUYẾT ĐỊNH, KHÔNG PHẢI TÊN TRƯỜNG. Đây là bài học đã trả giá
// bằng tiền thật.
//
// Bản trước tin vào tên trường trong khung, với lý lẽ "tên trường nói thẳng
// phần đệm nằm trong hay ngoài". Chính bình luận của nó cũng ghi rằng máy chủ
// dịch khung sang định dạng trình khách trước khi đưa cho plugin và phép dịch
// ĐỔI quy ước — rồi vẫn tin tên trường. Hậu quả đo được trên bản chạy thật:
// máy chủ dịch khung OpenAI sang tên trường Anthropic cho trình khách claude,
// nên cờ SawSeparate bật sai và phần đệm bị cộng THÊM vào token vào thay vì
// nằm trong đó.
//
// Số đo, so tổng plugin chốt với tổng máy chủ khai, trên 1.952 dòng chốt:
//
//	openai-compatible-hermesggate   756 lượt   lệch 2,167 lần
//	codex                            71 lượt   lệch 1,885 lần
//	openai-compatible-nguyễn thanh hà 111 lượt  lệch 1,863 lần
//	claude                          955 lượt   lệch 1,005 lần
//	ai box, nexusmmo, kiro          101 lượt   lệch 1,000 lần
//
// Lệch xảy ra ĐÚNG ở các nhà cung cấp có phần đệm, và đúng bằng tỷ lệ phần
// đệm. Ba nhà cung cấp không có đệm thì khớp tuyệt đối. Đó là chữ ký của việc
// cộng phần đệm hai lần.
//
// Thứ tự mới: nhà cung cấp trước, rồi mới tới tên trường và định dạng trình
// khách làm dự phòng cho nhà cung cấp chưa biết.
func ConventionOf(u Usage, sourceFormat, provider string) Convention {
	if c := conventionByProvider(provider); c != ConventionUnknown {
		return c
	}
	if u.SawSeparate {
		return ConventionIndependent
	}
	if u.SawSubset {
		return ConventionSubset
	}
	switch normalizeFormat(sourceFormat) {
	case "claude", "anthropic":
		return ConventionIndependent
	case "openai", "openai-response", "codex":
		return ConventionSubset
	case "gemini", "gemini-cli", "antigravity":
		return ConventionSeparateReasoning
	}
	return ConventionUnknown
}

// conventionByProvider tra quy ước theo nhà cung cấp đã thật sự phục vụ.
//
// Ba nhóm, và mỗi nhóm có bằng chứng riêng:
//
// Anthropic khai input_tokens là phần TƯƠI, phần đệm nằm ngoài. Trọng tài trên
// dữ liệu thật: 4 trên 4 lượt của nhà cung cấp claude có lời khai của máy chủ
// khớp đúng hình dạng tách rời.
//
// OpenAI và mọi cổng tương thích OpenAI khai phần đệm NẰM TRONG prompt_tokens.
// Bằng chứng mạnh nhất là tài liệu của chính nhà cung cấp: trang giá DeepSeek
// niêm yết "1M input tokens (cache hit)" và "1M input tokens (cache miss)" như
// hai LOẠI của cùng một khoản input. Trọng tài trên dữ liệu thật: 36 trên 36
// lượt của ai box và 30 trên 33 lượt của nexusmmo khớp đúng hình dạng tập con.
//
// Gemini khai phần suy luận nằm ngoài token ra.
//
// Nhà cung cấp không nằm trong ba nhóm trả ConventionUnknown, và khi đó phép
// tra lùi về tên trường rồi định dạng trình khách như trước.
func conventionByProvider(provider string) Convention {
	p := strings.ToLower(strings.TrimSpace(provider))
	if p == "" {
		return ConventionUnknown
	}
	switch p {
	case "claude", "anthropic", "kiro":
		return ConventionIndependent
	case "codex", "openai", "openai-response":
		return ConventionSubset
	case "gemini", "gemini-cli", "antigravity", "vertex":
		return ConventionSeparateReasoning
	}
	// Mọi cổng tương thích OpenAI. Máy chủ đặt tên chúng là
	// "openai-compatible-<tên>" hoặc "openai-compatibility:<tên>".
	if strings.HasPrefix(p, "openai-compatib") {
		return ConventionSubset
	}
	return ConventionUnknown
}

// Classify chia bộ số thô thành năm khoản không chồng nhau.
func Classify(raw Raw, convention Convention) Shape {
	shape := Shape{Convention: convention}
	cache := raw.CacheRead + raw.CacheWrite

	if raw.Input < 0 || raw.Output < 0 || raw.Reasoning < 0 ||
		raw.CacheRead < 0 || raw.CacheWrite < 0 || raw.Total < 0 {
		shape.Quality = QualityInconsistent
		shape.Total = max64(raw.Total, 0)
		shape.Unclassified = shape.Total
		return shape
	}

	// Phần đệm lớn hơn token vào LÀ BẰNG CHỨNG SỐ HỌC, không phải lý do để vứt
	// phần đệm.
	//
	// Quy ước tập con nói đệm nằm trong token vào. Một bộ số có đệm lớn hơn
	// token vào là bất khả thi dưới quy ước đó, nên nó không phải "số lạ không
	// hiểu nổi": nó là bộ số TỰ KHAI rằng đệm nằm ngoài. Bản trước cho nhóm này
	// rơi xuống nhánh không phân loại, tức bỏ luôn phần đệm, và đó là thất thu
	// chứ không phải phòng ngừa: rủi ro thu hai lần chỉ có thật khi đệm thật sự
	// nằm trong token vào, mà chính bất đẳng thức đã loại trừ điều đó.
	//
	// Cờ flipped nhớ rằng quy ước độc lập ở đây là SUY RA chứ không phải nhà
	// cung cấp khai, để phép kiểm tổng bên dưới biết đường xử lý khi hai bằng
	// chứng chọi nhau.
	flipped := false
	if convention == ConventionSubset && cache > raw.Input {
		convention = ConventionIndependent
		shape.Convention = convention
		flipped = true
	}

	var expected int64
	switch convention {
	case ConventionSubset:
		if raw.Reasoning > raw.Output {
			return unclassified(raw, convention)
		}
		shape.UncachedInput = raw.Input - cache
		shape.CacheRead, shape.CacheWrite = raw.CacheRead, raw.CacheWrite
		shape.Output = raw.Output - raw.Reasoning
		shape.Reasoning = raw.Reasoning
		expected = raw.Input + raw.Output
	case ConventionIndependent:
		if raw.Reasoning > raw.Output {
			return unclassified(raw, convention)
		}
		shape.UncachedInput = raw.Input
		shape.CacheRead, shape.CacheWrite = raw.CacheRead, raw.CacheWrite
		shape.Output = raw.Output - raw.Reasoning
		shape.Reasoning = raw.Reasoning
		expected = raw.Input + cache + raw.Output
	case ConventionSeparateReasoning:
		if cache > raw.Input {
			return unclassified(raw, convention)
		}
		shape.UncachedInput = raw.Input - cache
		shape.CacheRead, shape.CacheWrite = raw.CacheRead, raw.CacheWrite
		shape.Output = raw.Output
		shape.Reasoning = raw.Reasoning
		expected = raw.Input + raw.Output + raw.Reasoning
	default:
		return unclassified(raw, convention)
	}

	// Tổng bằng 0 nghĩa là nhà cung cấp KHÔNG khai tổng, không phải "không có
	// token". Khi đó đẳng thức của quy ước là câu trả lời.
	if raw.Total == 0 || raw.Total == expected {
		shape.Total = expected
		shape.Quality = QualityComplete
		return shape
	}
	// Khai tổng LỚN HƠN phần phân loại được: phần dư là thật nhưng không biết
	// thuộc khoản nào. Giữ ở khoản không phân loại, không tính tiền.
	if raw.Total > expected {
		shape.Total = raw.Total
		shape.Unclassified = raw.Total - expected
		shape.Quality = QualityInconsistent
		return shape
	}
	// Khai tổng NHỎ HƠN phần phân loại được: bộ số tự mâu thuẫn.
	//
	// Khi quy ước độc lập là suy ra từ bất đẳng thức ở trên mà tổng lại nhỏ
	// hơn, chính nhà cung cấp đang bác phép suy đó. Hai bằng chứng chọi nhau
	// nghĩa là bộ số rác, không phải hình dạng độc lập. Lùi về nhánh không phân
	// loại để vẫn tính vào và ra trần, thay vì tính 0.
	if flipped {
		return unclassified(raw, convention)
	}
	return Shape{
		Convention:   convention,
		Total:        expected,
		Unclassified: expected,
		Quality:      QualityInconsistent,
	}
}

// unclassified xử lý ca KHÔNG BIẾT QUY ƯỚC.
//
// Không biết quy ước không có nghĩa là không biết gì. Token vào và token ra là
// hai con số mọi nhà cung cấp khai cùng một nghĩa; thứ duy nhất chưa biết là
// phần đệm nằm trong hay ngoài. Nên vế đúng là: tính vào và ra trần, không tin
// phần đệm.
//
// Bản đầu của nhánh này đẩy cả tổng vào khoản không phân loại, tức tính 0. Đó
// là lỗi tiền lớn hơn lỗi nó định chữa: đo bảy ngày lưu lượng thật, 624 request
// rơi đúng vào đây và chúng đang thu 67,6 triệu micro.
//
// Phần đệm vẫn không được tính, và đó là chiều sai có chủ đích: cộng giá đệm
// khi chưa biết nó có nằm trong token vào hay không là nguy cơ thu HAI LẦN trên
// cùng một lượng token. Thu thiếu phần đệm của một nhà cung cấp lạ vẫn rẻ hơn
// thu hai lần của khách.
func unclassified(raw Raw, convention Convention) Shape {
	plain := raw.Input + raw.Output
	return Shape{
		UncachedInput: raw.Input,
		Output:        raw.Output,
		Total:         max64(raw.Total, plain),
		Unclassified:  max64(raw.Total-plain, 0),
		Quality:       QualityUnclassified,
		Convention:    convention,
	}
}

// SameModel so hai tên model sau khi bỏ tiền tố vùng và hậu tố tầng phục vụ.
// Dùng để ghép bản ghi mức dùng về sau với request đã mở, nơi máy chủ có thể
// cắt bớt tên.
func SameModel(a, b string) bool {
	return trimModel(a) == trimModel(b)
}

func trimModel(m string) string {
	m = strings.ToLower(strings.TrimSpace(m))
	if i := strings.LastIndex(m, "/"); i >= 0 {
		m = m[i+1:]
	}
	for _, suffix := range []string{
		"-extra-low", "-extra-high", "-low", "-medium", "-high",
		"-thinking", "-nothinking", "-nothink",
		"-agentic", "-agent", "-reasoning", "-reasoner",
	} {
		m = strings.TrimSuffix(m, suffix)
	}
	return m
}

// ConventionForProvider là conventionByProvider mở ra cho gói khác dùng.
//
// Phép đo tỷ lệ cần nó để loại những dòng chốt mang quy ước không còn hiệu lực:
// hình dạng token của chúng đã sai từ lúc ghi, nên đo trên chúng là học lại
// chính cái sai. Trả chuỗi rỗng khi nhà cung cấp chưa biết.
func ConventionForProvider(provider string) Convention {
	if c := conventionByProvider(provider); c != ConventionUnknown {
		return c
	}
	return ""
}
