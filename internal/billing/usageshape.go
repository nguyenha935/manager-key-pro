package billing

import "strings"

// CỔNG PHÂN LOẠI TOKEN DUY NHẤT.
//
// Trước file này, quy ước cache được suy lại ở BỐN chỗ độc lập: ComputeCostScaled
// so `rec.Semantics`, estimate_charge tự gán Semantics, usage_recovery tự đọc tên
// trường, và dashboard tự cộng cache vào SELECT. Bốn chỗ đó lệch nhau ngay lần
// sửa đầu tiên — và đã lệch: 264.520.703 token cache của nhóm anthropic bị thu
// hai lần (~147,7 triệu micro) vì một chỗ quyết định theo TÊN provider.
//
// Giờ mọi đường đi qua ShapeOf và chỉ thấy Shape. Không tầng nào phía sau còn
// biết "cache có nằm trong input hay không" — câu đó được trả lời đúng một lần.
//
// GỐC CỦA BẢNG QUY ƯỚC LÀ CPA, KHÔNG PHẢI SUY DIỄN. CPA đã có sẵn cổng này ở
// sdk/cliproxy/usage/accounting.go:340 (tokenAccountingSemanticsFor) và mọi
// reporter.Publish đều chạy qua nó. Nhưng sdk/pluginapi/types.go:1396 UsageDetail
// chỉ gửi cho plugin 7 SỐ TRẦN — grep `Semantics` và `TokenBreakdown` trong toàn
// bộ ABI plugin cho 0 kết quả. Nên bản trước khai `Semantics string` với chú thích
// "supplied by CPA" là SAI SỰ THẬT: CPA chưa bao giờ gửi trường đó, nên nhánh
// cache-tách-rời trong ComputeCostScaled vĩnh viễn không chạy.
//
// Cái host CÓ gửi là Provider và ExecutorType — đúng hai tham số hàm quyết định
// của host dùng. Nên đây không phải "đoán theo tên": đây là chép CHÍNH bảng của
// host với CHÍNH đầu vào của host.

// Convention là quy ước gộp/tách của một họ giao thức.
type Convention string

const (
	// ConventionUnknown: không đủ bằng chứng. Token vẫn được ghi, nhưng phần
	// không phân loại được KHÔNG bị tính tiền theo giá đoán.
	ConventionUnknown Convention = "unknown"
	// ConventionSubset: cache NẰM TRONG input, reasoning NẰM TRONG output.
	// total = input + output.
	ConventionSubset Convention = "subset"
	// ConventionIndependent: input là phần TƯƠI, cache nằm ngoài, reasoning nằm
	// trong output. total = input + output + cacheRead + cacheWrite.
	// Đây là Anthropic Messages API gốc.
	ConventionIndependent Convention = "independent"
	// ConventionSeparateReasoning: cache NẰM TRONG input, reasoning nằm NGOÀI
	// output. total = input + output + reasoning. Đây là họ Gemini.
	ConventionSeparateReasoning Convention = "separate_reasoning"
)

// ShapeQuality nói bộ số đã được phân loại tới đâu.
type ShapeQuality string

const (
	// ShapeComplete: quy ước đã biết VÀ đẳng thức tổng khớp.
	ShapeComplete ShapeQuality = "complete"
	// ShapeInconsistent: quy ước đã biết nhưng tổng của host không khớp đẳng thức
	// của quy ước đó. Phần lệch đi vào Unclassified thay vì bị nhét vào một khoản
	// có giá.
	ShapeInconsistent ShapeQuality = "inconsistent"
	// ShapeUnclassified: không biết quy ước. Chỉ giữ tổng.
	ShapeUnclassified ShapeQuality = "unclassified"
)

// Shape là hình dạng token CHUẨN — hình dạng duy nhất mọi tầng sau cổng này thấy.
//
// Các khoản KHÔNG chồng nhau: cộng cả năm ra đúng Total. Đó là điều làm tầng giá
// trở thành một phép nhân thẳng, không còn nhánh if nào về cache.
type Shape struct {
	// UncachedInput là token vào TƯƠI — đã trừ cache, bất kể quy ước gốc gộp hay tách.
	UncachedInput int64
	CacheRead     int64
	CacheWrite    int64
	// Output là token ra KHÔNG gồm reasoning.
	Output    int64
	Reasoning int64
	// Unclassified là phần tổng không quy được về khoản nào. KHÔNG tính tiền.
	Unclassified int64
	Total        int64
	Quality      ShapeQuality
	Convention   Convention
}

// Billable là tổng token có thể tính tiền — tức trừ phần không phân loại được.
func (s Shape) Billable() int64 {
	return s.UncachedInput + s.CacheRead + s.CacheWrite + s.Output + s.Reasoning
}

// ConventionFor chép bảng quyết định của CPA (accounting.go:340).
//
// THỨ TỰ CÁC VẾ LÀ MỘT PHẦN CỦA LUẬT, KHÔNG PHẢI NGẪU NHIÊN. Vế
// openai-compatible đứng TRƯỚC vế claude/anthropic, và đó chính là chỗ bản vá
// trước làm sai: một nhà cung cấp openai-compatible phục vụ model tên "claude"
// thì khung usage của nó là hình dạng OPENAI (gateway đã dịch, cache nằm trong
// prompt_tokens) — quy ước SUBSET. Quyết định theo tên model/provider sẽ đọc ra
// "claude" và cộng thêm giá cache, tức thu hai lần.
//
// Đo trên hệ thật: 2.424 hàng claude/anthropic có cache, 2.390 hàng (98,6%) mang
// hình dạng SUBSET vì đi qua gateway; chỉ 34 hàng (1,4%) tách rời. Bảng theo
// executor cho đúng cả hai nhóm, phép so số thì không.
func ConventionFor(provider, executorType string) Convention {
	normalizedProvider := strings.ToLower(strings.TrimSpace(provider))
	normalizedExecutor := strings.ToLower(strings.TrimSpace(executorType))
	value := strings.TrimSpace(normalizedProvider + " " + normalizedExecutor)
	if value == "" || value == "unknown" || value == "unknown unknown" {
		return ConventionUnknown
	}
	// Vế executor đứng đầu: xem chú thích trên.
	if normalizedExecutor == "openaicompatexecutor" ||
		normalizedProvider == "openai-compatibility" ||
		strings.HasPrefix(normalizedProvider, "openai-compatible-") {
		return ConventionSubset
	}
	if strings.Contains(value, "claude") || strings.Contains(value, "anthropic") {
		return ConventionIndependent
	}
	for _, marker := range []string{"gemini", "aistudio", "antigravity", "vertex", "interaction"} {
		if strings.Contains(value, marker) {
			return ConventionSeparateReasoning
		}
	}
	for _, marker := range []string{"openai", "codex", "xai", "grok", "kimi", "qwen", "deepseek", "openrouter"} {
		if strings.Contains(value, marker) {
			return ConventionSubset
		}
	}
	return ConventionUnknown
}

// ConventionForSourceFormat là bảng quy ước cho đường TỰ ĐỌC THÂN.
//
// Đường này cần một bảng RIÊNG, và lý do nằm trong CPA source: khung tới hook
// response.intercept_stream_chunk là khung ĐÃ DỊCH sang định dạng CLIENT, không
// phải khung upstream. Executor dịch trước khi đẩy vào channel
// (claude_executor_stream.go:485 TranslateStream → out <- StreamChunk), rồi
// handlers_stream.go:435 mới gọi hook trên payload đã dịch, kèm
// SourceFormat: responseProtocol.
//
// Bản dịch ĐỔI QUY ƯỚC, đo trên chính translator:
//   - claude→openai (claude_openai_response.go:254 OpenAIUsage):
//     prompt_tokens = input + cacheCreation + cacheRead → GỘP thành SUBSET.
//   - openai→claude (openai_claude_response.go:420): bung lại thành
//     cache_read_input_tokens / cache_creation_input_tokens → INDEPENDENT.
//   - claude→gemini (claude_gemini_response.go:249): totalTokenCount = input +
//     output, cache chỉ nằm ở cachedContentTokenCount.
//
// Nên với thân, quy ước phải theo ĐỊNH DẠNG KHUNG, không theo provider. Đây là
// lý do message_start đếm được 0 hàng trên hệ thật: client gọi bằng giao thức
// OpenAI nên plugin thấy chat.completion.chunk, không thấy khung Anthropic.
func ConventionForSourceFormat(sourceFormat string) Convention {
	switch strings.ToLower(strings.TrimSpace(sourceFormat)) {
	case "claude":
		return ConventionIndependent
	case "gemini", "gemini-cli", "interactions", "antigravity":
		return ConventionSeparateReasoning
	case "openai", "openai-response", "codex":
		return ConventionSubset
	default:
		return ConventionUnknown
	}
}

// RawTokens là bộ số thô trước khi phân loại — đúng 7 số host gửi.
type RawTokens struct {
	InputTokens         int64
	OutputTokens        int64
	ReasoningTokens     int64
	CachedTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	TotalTokens         int64
}

// Classify áp một quy ước lên bộ số thô và KIỂM CHÉO bằng đẳng thức tổng.
//
// Bảng quy ước cho hình dạng DỰ KIẾN; đẳng thức XÁC NHẬN. Hai vế đó độc lập, nên
// một provider khai lệch bảng vẫn bị bắt thay vì được tin.
//
// Khi lệch, phần dư đi vào Unclassified và KHÔNG được tính tiền. Chọn chiều sai
// đó có chủ đích: thu thiếu một khoản không hiểu được vẫn hơn nhét nó vào khoản
// đắt nhất rồi trừ tiền khách.
func Classify(raw RawTokens, convention Convention) Shape {
	shape := Shape{Convention: convention}
	// CachedTokens là tên cũ host vẫn gửi khi không tách read/write. CPA làm đúng
	// vế này ở accounting.go:256 — chỉ dùng nó khi cache_read trống, và chỉ với
	// quy ước mà cache là tập con.
	cacheRead := raw.CacheReadTokens
	if cacheRead == 0 && raw.CachedTokens > 0 &&
		(convention == ConventionSubset || convention == ConventionSeparateReasoning) {
		cacheRead = raw.CachedTokens
	}
	cacheWrite := raw.CacheCreationTokens
	cache := cacheRead + cacheWrite

	if raw.InputTokens < 0 || raw.OutputTokens < 0 || raw.ReasoningTokens < 0 ||
		cacheRead < 0 || cacheWrite < 0 || raw.TotalTokens < 0 {
		shape.Quality = ShapeInconsistent
		shape.Total = maxInt64(raw.TotalTokens, 0)
		shape.Unclassified = shape.Total
		return shape
	}

	// cache > input LÀ BẰNG CHỨNG SỐ HỌC, KHÔNG PHẢI LÝ DO ĐỂ VỨT CACHE.
	//
	// Quy ước tập con nói cache NẰM TRONG input. Một bộ số có cache lớn hơn input thì
	// bất khả thi dưới quy ước đó — nên nó không phải "số lạ không hiểu được", nó là
	// một bộ số ĐÃ TỰ KHAI rằng cache nằm NGOÀI, tức hình dạng độc lập.
	//
	// Bản trước cho nhánh subset rơi xuống unclassifiedShape ở đúng ca này, và
	// unclassifiedShape thì không tính cache. Đó là THẤT THU, không phải phòng thu hai
	// lần: rủi ro thu hai lần chỉ có thật khi cache THẬT SỰ nằm trong input, mà ca này
	// đã loại trừ điều đó bằng chính bất đẳng thức. Đo trên hệ thật sau khi deploy:
	// request a16f69f5 (in 19.536, cache_read 95.660) và 9054e381 (in 13.432,
	// cache_read 29.896) đều ra settlement.cache_read = 0.
	//
	// Sửa ở ĐÂY chứ không ở người gọi: đây là câu hỏi về BỘ SỐ, không về ai hỏi. Cả
	// đường host (ConventionFor) lẫn đường tự đọc (recoveredShape) đều được chữa bằng
	// một vế, và không nhánh nào phía sau phải biết chuyện này.
	//
	// flippedFromSubset đánh dấu phép suy này, để vế kiểm tổng bên dưới biết khi nào
	// quy ước độc lập là SUY RA chứ không phải host khai — xem nhánh tổng < expected.
	flippedFromSubset := false
	if convention == ConventionSubset && cache > raw.InputTokens {
		convention = ConventionIndependent
		shape.Convention = convention
		flippedFromSubset = true
	}

	var expected int64
	switch convention {
	case ConventionSubset:
		// cache ⊂ input, reasoning ⊂ output. Vế `cache > input` đã được vế trên chuyển
		// sang quy ước độc lập, nên tới đây chỉ còn đẳng thức reasoning phải kiểm.
		if raw.ReasoningTokens > raw.OutputTokens {
			return unclassifiedShape(raw, convention)
		}
		shape.UncachedInput = raw.InputTokens - cache
		shape.CacheRead, shape.CacheWrite = cacheRead, cacheWrite
		shape.Output = raw.OutputTokens - raw.ReasoningTokens
		shape.Reasoning = raw.ReasoningTokens
		expected = raw.InputTokens + raw.OutputTokens
	case ConventionIndependent:
		// input tươi, cache ngoài, reasoning ⊂ output.
		if raw.ReasoningTokens > raw.OutputTokens {
			return unclassifiedShape(raw, convention)
		}
		shape.UncachedInput = raw.InputTokens
		shape.CacheRead, shape.CacheWrite = cacheRead, cacheWrite
		shape.Output = raw.OutputTokens - raw.ReasoningTokens
		shape.Reasoning = raw.ReasoningTokens
		expected = raw.InputTokens + cache + raw.OutputTokens
	case ConventionSeparateReasoning:
		// cache ⊂ input, reasoning NGOÀI output.
		if cache > raw.InputTokens {
			return unclassifiedShape(raw, convention)
		}
		shape.UncachedInput = raw.InputTokens - cache
		shape.CacheRead, shape.CacheWrite = cacheRead, cacheWrite
		shape.Output = raw.OutputTokens
		shape.Reasoning = raw.ReasoningTokens
		expected = raw.InputTokens + raw.OutputTokens + raw.ReasoningTokens
	default:
		return unclassifiedShape(raw, convention)
	}

	// Tổng host khai bằng 0 nghĩa là host KHÔNG khai, không phải "không có token".
	// Khi đó đẳng thức của quy ước là câu trả lời.
	if raw.TotalTokens == 0 {
		shape.Total = expected
		shape.Quality = ShapeComplete
		return shape
	}
	if raw.TotalTokens == expected {
		shape.Total = expected
		shape.Quality = ShapeComplete
		return shape
	}
	// Host khai tổng LỚN HƠN phần phân loại được: phần dư là thật nhưng không biết
	// nó thuộc khoản nào. Giữ nó ở Unclassified, không tính tiền.
	if raw.TotalTokens > expected {
		shape.Total = raw.TotalTokens
		shape.Unclassified = raw.TotalTokens - expected
		shape.Quality = ShapeInconsistent
		return shape
	}
	// Host khai tổng NHỎ HƠN phần phân loại được — bộ số tự mâu thuẫn. Không tin
	// phép chia nữa, chỉ giữ con số lớn hơn làm tổng.
	//
	// NGOẠI LỆ: khi quy ước độc lập là SUY RA từ `cache > input` (flippedFromSubset)
	// mà host total lại nhỏ hơn in+cache+out, chính host đang BÁC bỏ phép suy đó —
	// tổng của host không gồm cache như quy ước độc lập đòi hỏi. Hai bằng chứng trái
	// nhau nghĩa là bộ số rác, không phải hình dạng độc lập. Trả về 0 ở đây là vứt
	// cả input/output — đúng bài học unclassifiedShape đã ghi (thu 0 cho in+out là
	// lỗi tiền lớn hơn lỗi nó chữa: 624 request / 67,6 triệu micro). Lùi về
	// unclassifiedShape: thu in+out trần, không tin cache, không thu 0.
	if flippedFromSubset {
		return unclassifiedShape(raw, convention)
	}
	return Shape{
		Convention:   convention,
		Total:        expected,
		Unclassified: expected,
		Quality:      ShapeInconsistent,
	}
}

// unclassifiedShape xử lý ca KHÔNG BIẾT QUY ƯỚC CACHE.
//
// "Không biết quy ước" KHÔNG có nghĩa là "không biết gì". input_tokens và
// output_tokens là hai trường mọi nhà cung cấp đều khai cùng một nghĩa; điều duy
// nhất chưa biết là phần cache nằm TRONG input hay NGOÀI. Nên vế đúng là: thu
// input/output trần, và KHÔNG tin phần cache.
//
// BẢN ĐẦU CỦA HÀM NÀY ĐẨY CẢ TỔNG VÀO Unclassified, tức cost = 0. Đó là một lỗi
// tiền lớn hơn lỗi nó định chữa, và TestComputeCostCacheConventionByNumbers ca D
// bắt đúng nó (1.000 in + 200 out + 50 reasoning ra 0 thay vì 1.250). Đo lưu
// lượng thật 7 ngày: 624 request có cột provider RỖNG — tức rơi thẳng vào nhánh
// này — đang thu 67.617.998 micro. Giữ bản đầu là biến 624 request đó thành miễn
// phí, đúng lớp lỗi "thất thu vì một vế gác quá rộng" đã gây ra 734 request cost=0.
//
// Cache thì vẫn không được tính, và đó là chiều sai có chủ đích: cộng giá cache
// khi chưa biết nó có nằm trong input hay không là nguy cơ thu HAI LẦN trên cùng
// một lượng token — đúng lỗi 147,7 triệu micro. Thu thiếu phần cache của một nhà
// cung cấp lạ vẫn rẻ hơn thu hai lần của khách.
func unclassifiedShape(raw RawTokens, convention Convention) Shape {
	cache := raw.CacheReadTokens + raw.CacheCreationTokens
	if cache == 0 {
		cache = raw.CachedTokens
	}
	// Reasoning là KHOẢN RIÊNG ở nhánh này, không bóc khỏi output.
	//
	// Bản đầu coi reasoning "đã nằm trong output" khi nó nhỏ hơn output, để tránh
	// thu hai lần. Đó lại là phép SO SỐ — đúng lớp lỗi mà cả file này tồn tại để
	// xoá — và nó làm mất gần hết reasoning: đo 3.921 hàng có reasoning, tổng
	// 934.077 token, trong đó 933.790 (99,97%) có reasoning <= output. Luật đó bỏ
	// không tính tiền 99,97% lượng reasoning của hệ thống.
	//
	// Ở nhánh không-biết-quy-ước, cách đúng là tin ĐÚNG NHỮNG GÌ HOST KHAI: cột
	// reasoning_tokens là một khoản host gửi riêng, nên nó được cộng riêng. Nguy cơ
	// thu hai lần chỉ có thật khi quy ước NÓI reasoning nằm trong output — và khi
	// biết điều đó thì đã không rơi vào nhánh này.
	output, reasoning := raw.OutputTokens, raw.ReasoningTokens
	// Input trần: nếu cache lớn hơn input thì cache chắc chắn nằm NGOÀI, và phần
	// đó không được tính tiền — nhưng input vẫn là input.
	input := raw.InputTokens
	billable := input + output + reasoning
	// Tổng là chặn dưới đọc được. Một provider có thể khai total=0 mà vẫn khai các
	// khoản, hoặc khai total lớn hơn tổng các khoản.
	lower := input
	if cache > lower {
		lower = cache
	}
	lower += output + reasoning
	total := raw.TotalTokens
	if lower > total {
		total = lower
	}
	unclassified := total - billable
	if unclassified < 0 {
		unclassified = 0
	}
	return Shape{
		Convention:    convention,
		UncachedInput: input,
		Output:        output,
		Reasoning:     reasoning,
		Unclassified:  unclassified,
		Total:         total,
		Quality:       ShapeUnclassified,
	}
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
