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
	// SearchUnits là số đơn vị tìm kiếm (ví dụ Cohere Rerank billed_units.search_units)
	// dùng để nhân với đơn giá PerCallCredit khi model tính theo lượt.
	SearchUnits int64
	Total       int64
	Quality     Quality
	Convention  Convention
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

// ConventionOf chọn quy ước cho KHUNG MÀ PLUGIN NHẬN, tức khung máy chủ đã dịch
// sang định dạng trình khách.
//
// ĐỊNH DẠNG TRÌNH KHÁCH QUYẾT ĐỊNH, KHÔNG PHẢI NHÀ CUNG CẤP. Quy ước là thuộc
// tính của BIỂU DIỄN đang đọc, và plugin không đọc số thô của upstream: nó đọc
// khung CPA đã dịch. Mọi translator của CPA đổi usage sang ĐÚNG quy ước gốc của
// định dạng đích, theo cả hai chiều, và đã làm vậy từ commit cf9daf47
// (2026-01-19), trước khi plugin này có mặt:
//
//	vào Claude  : openai, codex, gemini, antigravity đều lấy token vào TRỪ đệm
//	              đọc rồi ghi cache_read_input_tokens riêng, và BỎ total_tokens
//	              (openai_claude_response.go:960-973, codex_claude_response.go,
//	              gemini_claude_response.go:268, antigravity_claude_response.go:409)
//	vào OpenAI  : lấy input_tokens CỘNG đệm đọc và đệm ghi thành prompt_tokens,
//	              và phát total_tokens (claude_openai_response.go:73,
//	              claude_openai-responses_response.go:148)
//
// Đo trên log gốc ngày 2026-09-25, so usage thô của upstream với usage đã dịch
// trên mọi lượt upstream có đệm: 2.174 lượt trình khách claude qua upstream họ
// OpenAI thì 2.174 lượt CPA đã trừ đệm và 0 lượt còn total; 92 lượt trình khách
// openai và openai-response thì 92 lượt giữ nguyên tập con và đều có total.
// Phần suy luận có một ngoại lệ theo translator, xem translatedConvention.
//
// TIỀN ĐỀ CŨ SAI. Bản trước đặt nhà cung cấp lên trước (từ 2026-09-18) với lý
// lẽ "máy chủ dịch khung OpenAI sang tên trường Anthropic nên phần đệm bị cộng
// hai lần". Máy chủ chưa bao giờ cộng: nó trừ. Chọn quy ước tập con theo tên
// nhà cung cấp cho một khung đã tách đệm là TRỪ ĐỆM LẦN THỨ HAI, và vì khung
// Claude đã dịch không còn total_tokens nên ArbitrateByTotal không bao giờ lên
// tiếng được ở đúng nhóm cần nó nhất. Chỉ nhánh lật trong Classify cứu được các
// lượt có đệm lớn hơn phần tươi. Đo trên sổ: 2.781 dòng trình khách claude qua
// upstream họ OpenAI chốt bằng quy ước tập con; 448 dòng đối chiếu được với số
// thô của máy chủ thì cả 448 bằng đúng số thô trừ HAI lần đệm, ví dụ request
// 1aa1ca75: thô 132.227 đã gồm 32.256 đệm, sổ ghi phần tươi 67.715 thay vì
// 99.971.
//
// Lượt dựng nên luật cũ, 7aac493f, KHÔNG phải cộng đệm hai lần như nó kết luận.
// Sổ ghi 411.293 vào cộng 324.736 đệm; upstream khai prompt_tokens 325.495 đã
// gồm 324.736 đệm, tức phần tươi là 759 và tổng đúng là 326.768. Con số 411.293
// là số CPA TỰ ĐẾM bằng tiktoken o200k rồi ghi vào message_start cho mọi luồng
// trình khách claude đi qua upstream không phải claude
// (helps/claude_input_tokens.go), và phép gộp theo từng trường hồi ấy giữ nó vì
// nó lớn nhất. Lỗi đó đã sửa ở Usage.mergeNode; luật "nhà cung cấp thắng" chỉ
// đổi 737.302 thành 412.566, vẫn sai, rồi làm sai thêm mọi lượt khác cùng nhóm.
//
// Nhà cung cấp và tên trường chỉ là dự phòng cho định dạng chưa biết.
func ConventionOf(u Usage, sourceFormat, provider string) Convention {
	if c := translatedConvention(sourceFormat, provider); c != ConventionUnknown {
		return c
	}
	if c := conventionByProvider(provider); c != ConventionUnknown {
		return c
	}
	return conventionByFields(u)
}

// ConventionOfUpstream chọn quy ước cho SỐ THÔ của upstream, tức bản ghi mà máy
// chủ gửi qua usage.handle.
//
// Ở đây nhà cung cấp mới đúng là bằng chứng: bản ghi ấy mang con số upstream
// khai, CHƯA qua translator nào. Đo được trên sổ: bản ghi codex khai input
// 73.867 đã gồm 1.536 đệm, tức hình dạng tập con của Responses API.
//
// Không lùi về định dạng trình khách như ConventionOf: định dạng ấy mô tả khung
// đã dịch, không mô tả số thô.
func ConventionOfUpstream(u Usage, provider string) Convention {
	if c := conventionByProvider(provider); c != ConventionUnknown {
		return c
	}
	return conventionByFields(u)
}

// ExpectedConvention là quy ước mà một dòng chốt từ khung đã dịch PHẢI mang.
// Phép đo tỷ lệ dùng nó để loại những dòng chốt bằng một quy ước không còn hiệu
// lực, vì đo trên chúng là học lại chính cái sai.
func ExpectedConvention(sourceFormat, provider string) Convention {
	return ConventionOf(Usage{}, sourceFormat, provider)
}

// translatedConvention là quy ước của khung CPA dịch từ upstream của provider
// sang định dạng format: quy ước gốc của định dạng, trừ đúng một translator.
//
// PHẦN SUY LUẬN có một ngoại lệ, còn phần đệm thì không. Mọi translator vào
// Claude cho output_tokens gồm cả suy luận, đúng lối Anthropic, và mọi
// translator vào OpenAI cộng suy luận vào completion_tokens, TRỪ antigravity
// vào OpenAI Chat: nó ghi completion_tokens bằng candidatesTokenCount và để
// thoughtsTokenCount riêng (antigravity_openai_response.go:288), trong khi
// phần đệm vẫn nằm trong prompt_tokens. Đó đúng là hình dạng suy luận tách
// rời. Đo trên sổ ngày 2026-09-25: 300 trên 301 dòng chốt của cặp này khớp
// từng số với bản ghi thô của AntigravityExecutor dưới quy ước ấy, và 192 dòng
// có suy luận lớn hơn phần ra: đọc chúng là tập con thì Classify bỏ trọn vào
// phần không phân loại.
//
// Đường không luồng của cặp này gọi sang translator gemini, nơi suy luận ĐÃ
// cộng vào completion_tokens, nên theo mã nguồn nó phải là tập con. Sổ không
// thấy khung nào như vậy (301 dòng, requests.stream đều bằng 0, đều tách rời),
// và khung OpenAI có mang total thì ArbitrateByTotal vẫn phân xử được.
func translatedConvention(format, provider string) Convention {
	f := normalizeFormat(format)
	if f == "openai" && strings.ToLower(strings.TrimSpace(provider)) == "antigravity" {
		return ConventionSeparateReasoning
	}
	return nativeConvention(f)
}

// nativeConvention là quy ước một định dạng mang tự nhiên.
func nativeConvention(format string) Convention {
	switch normalizeFormat(format) {
	case "claude", "anthropic":
		return ConventionIndependent
	case "openai", "openai-response", "codex":
		return ConventionSubset
	case "gemini", "gemini-cli", "antigravity":
		return ConventionSeparateReasoning
	}
	return ConventionUnknown
}

// conventionByFields đọc quy ước từ tên trường có mặt trong khung. Là dự phòng
// cuối: tên trường không đáng tin một mình, vì một translator có thể giữ tên
// của định dạng này mà đổi nghĩa con số.
func conventionByFields(u Usage) Convention {
	if u.SawSeparate {
		return ConventionIndependent
	}
	if u.SawSubset {
		return ConventionSubset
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
// lượt của relay box và 30 trên 33 lượt của một nhà trung gian khác khớp đúng hình dạng tập con.
//
// Gemini khai phần suy luận nằm ngoài token ra.
//
// Nhà cung cấp không nằm trong ba nhóm trả ConventionUnknown, và khi đó phép
// tra lùi về tên trường.
//
// Bằng chứng ở trên là của SỐ THÔ. Với khung đã dịch thì định dạng trình khách
// quyết định, xem ConventionOf. Số thô của executor claude đo lại ngày
// 2026-09-25: 299 trên 299 bản ghi có đệm mang total bằng đúng input + output +
// đệm, tức dạng tách rời.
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

// expectedTotal trả tổng mà một quy ước ĐÒI, cho đúng bộ số thô ấy.
//
// Tách ra khỏi Classify để trọng tài dưới đây hỏi được từng quy ước mà không
// phải dựng cả hình dạng, và để hai chỗ không bao giờ lệch công thức.
func expectedTotal(raw Raw, convention Convention) (int64, bool) {
	cache := raw.CacheRead + raw.CacheWrite
	switch convention {
	case ConventionSubset:
		if raw.Reasoning > raw.Output || cache > raw.Input {
			return 0, false
		}
		return raw.Input + raw.Output, true
	case ConventionIndependent:
		if raw.Reasoning > raw.Output {
			return 0, false
		}
		return raw.Input + cache + raw.Output, true
	case ConventionSeparateReasoning:
		if cache > raw.Input {
			return 0, false
		}
		return raw.Input + raw.Output + raw.Reasoning, true
	}
	return 0, false
}

// ArbitrateByTotal để CHÍNH TỔNG NHÀ CUNG CẤP KHAI phân xử quy ước.
//
// VÌ SAO CẦN, và vì sao trọng tài là con số chứ không phải tên trường.
//
// Quy ước được chọn theo biểu diễn: định dạng trình khách cho khung đã dịch,
// nhà cung cấp cho số thô. Nhãn nhà cung cấp là nhãn của credential, không
// phải lời khai về hình dạng số liệu, nên nó nói sai khi một credential mang
// nhãn claude lại trỏ vào một cổng trả khuôn OpenAI. Đo trên bản chạy thật:
// năm lượt của "Muse Spark 1.3 Contributor" qua credential claude:apikey có
// prompt_tokens 98.551 ĐÃ GỒM cached 95.345, mà quy ước độc lập lại cộng phần
// đệm thêm một lần nữa, ra 195.601 trong khi nhà cung cấp khai 100.256. Tổng
// lệch nên bộ số bị coi là tự mâu thuẫn, mọi khoản về 0, và lượt ấy MIỄN PHÍ.
// Luật theo định dạng đọc đúng năm lượt ấy ngay từ đầu (khung OpenAI là tập
// con), nhưng số thô và định dạng lạ vẫn đi theo nhãn nhà cung cấp, nên trọng
// tài vẫn cần.
//
// Tên trường không làm trọng tài được: nó cho biết lối viết, không cho biết
// con số đã gồm hay tách phần đệm. Translator vào Claude trừ đệm rồi viết tên
// Anthropic, còn một cổng tương thích OpenAI có thể giữ tên OpenAI mà khai
// theo lối khác. Tổng là lời khai về chính các con số.
//
// Trọng tài chỉ lên tiếng khi CÓ tổng khai và khi đúng MỘT quy ước khác khớp
// tổng ấy. Hai quy ước cùng khớp nghĩa là bộ số không phân biệt được chúng, và
// khi ấy giữ nguyên quy ước đã chọn là chỗ an toàn.
func ArbitrateByTotal(raw Raw, convention Convention) (Convention, bool) {
	if raw.Total <= 0 {
		return convention, false
	}
	if got, ok := expectedTotal(raw, convention); ok && got == raw.Total {
		return convention, false
	}
	// SO HÌNH DẠNG, KHÔNG SO TÊN QUY ƯỚC, và phép kiểm đã bắt đúng chỗ này.
	//
	// Bản đầu đòi duy nhất MỘT quy ước khác khớp tổng, rồi im khi có hai. Trên
	// bộ số thật nó im ngay: không có token suy luận thì tập con và suy luận
	// tách rời đòi CÙNG một tổng, vì cả hai đều là vào cộng ra. Hai cái tên,
	// nhưng chúng cho ra hình dạng GIỐNG NHAU TỪNG KHOẢN, nên chọn cái nào
	// cũng ra cùng số tiền.
	//
	// Điều đáng hỏi không phải "có mấy cái tên khớp" mà "chúng có cho cùng một
	// hình dạng hay không". Khác hình dạng nghĩa là bộ số thật sự không phân
	// biệt được, và khi ấy giữ quy ước đã chọn mới là chỗ an toàn.
	var chon Convention
	var mau Shape
	for _, c := range []Convention{ConventionSubset, ConventionIndependent, ConventionSeparateReasoning} {
		if c == convention {
			continue
		}
		got, ok := expectedTotal(raw, c)
		if !ok || got != raw.Total {
			continue
		}
		hinh := Classify(raw, c)
		if chon == "" {
			chon, mau = c, hinh
			continue
		}
		if !cungKhoan(mau, hinh) {
			return convention, false
		}
	}
	if chon == "" {
		return convention, false
	}
	return chon, true
}

// cungKhoan so hai hình dạng theo NĂM KHOẢN tính tiền, bỏ qua nhãn quy ước và
// nhãn chất lượng: hai hình dạng cùng khoản thì cùng số tiền, và tiền là thứ
// phép phân xử đang bảo vệ.
func cungKhoan(a, b Shape) bool {
	return a.UncachedInput == b.UncachedInput &&
		a.CacheRead == b.CacheRead &&
		a.CacheWrite == b.CacheWrite &&
		a.Output == b.Output &&
		a.Reasoning == b.Reasoning &&
		a.Unclassified == b.Unclassified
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

// SplitLevel tách hậu tố mức suy luận dạng "tên(giá trị)" mà CPA nhận trong tên
// model. Cắt ở dấu ngoặc mở CUỐI cùng và đòi tên kết thúc bằng ngoặc đóng, đúng cách
// máy chủ tách.
func SplitLevel(model string) (base, level string, ok bool) {
	open := strings.LastIndex(model, "(")
	if open == -1 || !strings.HasSuffix(model, ")") {
		return model, "", false
	}
	return model[:open], model[open+1 : len(model)-1], true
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
