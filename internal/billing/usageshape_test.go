package billing

import "testing"

// TestConventionForMatchesCPATable canh bảng quy ước KHÔNG lệch bảng của CPA
// (sdk/cliproxy/usage/accounting.go:340). Nếu ai đổi thứ tự các vế, test này đỏ —
// và thứ tự là một phần của luật: vế openai-compatible phải đứng TRƯỚC vế
// claude/anthropic, nếu không một gateway phục vụ model tên claude sẽ bị tính
// theo quy ước tách rời và thu cache hai lần.
func TestConventionForMatchesCPATable(t *testing.T) {
	cases := []struct {
		provider, executor string
		want               Convention
	}{
		// Vế executor thắng vế tên model — đây là vế chống thu hai lần.
		{"openai-compatible-hermesgate", "OpenAICompatExecutor", ConventionSubset},
		{"openai-compatible-claude-gw", "OpenAICompatExecutor", ConventionSubset},
		{"claude", "OpenAICompatExecutor", ConventionSubset},
		{"openai-compatibility", "", ConventionSubset},
		// Claude executor thật: cache tách rời.
		{"claude", "ClaudeExecutor", ConventionIndependent},
		{"anthropic", "", ConventionIndependent},
		// Họ Gemini: reasoning nằm ngoài output.
		{"gemini", "GeminiExecutor", ConventionSeparateReasoning},
		{"vertex", "GeminiVertexExecutor", ConventionSeparateReasoning},
		{"antigravity", "AntigravityExecutor", ConventionSeparateReasoning},
		// Họ OpenAI và bạn bè: cache là tập con.
		{"codex", "CodexExecutor", ConventionSubset},
		{"deepseek", "", ConventionSubset},
		{"kimi", "KimiExecutor", ConventionSubset},
		{"xai", "XAIExecutor", ConventionSubset},
		// Không biết thì nói không biết, không đoán.
		{"", "", ConventionUnknown},
		{"unknown", "unknown", ConventionUnknown},
		{"some-new-vendor", "", ConventionUnknown},
	}
	for _, tc := range cases {
		if got := ConventionFor(tc.provider, tc.executor); got != tc.want {
			t.Errorf("ConventionFor(%q,%q) = %q, muốn %q", tc.provider, tc.executor, got, tc.want)
		}
	}
}

// TestClassifySubsetKhongThuCacheHaiLan là test canh chính của bug 147,7 triệu
// micro: với quy ước tập con, cache PHẢI bị trừ khỏi input, để tầng giá cộng ba
// khoản mà không đếm lại phần cache.
func TestClassifySubsetKhongThuCacheHaiLan(t *testing.T) {
	// Hình dạng thật của gateway: prompt_tokens đã gồm cache.
	raw := RawTokens{InputTokens: 121477, OutputTokens: 500,
		CacheReadTokens: 119838, TotalTokens: 121977}
	shape := Classify(raw, ConventionSubset)
	if shape.Quality != ShapeComplete {
		t.Fatalf("quality = %q, muốn complete", shape.Quality)
	}
	if shape.UncachedInput != 1639 {
		t.Errorf("UncachedInput = %d, muốn 1639 (121477-119838)", shape.UncachedInput)
	}
	if shape.CacheRead != 119838 {
		t.Errorf("CacheRead = %d, muốn 119838", shape.CacheRead)
	}
	// Các khoản KHÔNG chồng nhau: cộng lại đúng tổng.
	if shape.Billable() != shape.Total {
		t.Errorf("Billable=%d != Total=%d — các khoản chồng nhau", shape.Billable(), shape.Total)
	}
	if shape.Total != 121977 {
		t.Errorf("Total = %d, muốn 121977", shape.Total)
	}
}

// TestClassifyIndependentGiuInputTuoi: Anthropic Messages gốc — input là phần
// tươi, cache nằm ngoài, nên tổng phải cộng cả ba.
func TestClassifyIndependentGiuInputTuoi(t *testing.T) {
	raw := RawTokens{InputTokens: 2, OutputTokens: 100,
		CacheCreationTokens: 561602, TotalTokens: 0}
	shape := Classify(raw, ConventionIndependent)
	if shape.Quality != ShapeComplete {
		t.Fatalf("quality = %q, muốn complete", shape.Quality)
	}
	if shape.UncachedInput != 2 {
		t.Errorf("UncachedInput = %d, muốn 2 (không trừ cache)", shape.UncachedInput)
	}
	if shape.CacheWrite != 561602 {
		t.Errorf("CacheWrite = %d, muốn 561602", shape.CacheWrite)
	}
	// total=0 nghĩa là host không khai; đẳng thức của quy ước trả lời.
	if shape.Total != 561704 {
		t.Errorf("Total = %d, muốn 561704 (2+561602+100)", shape.Total)
	}
	if shape.Billable() != shape.Total {
		t.Errorf("Billable=%d != Total=%d", shape.Billable(), shape.Total)
	}
}

// TestClassifySeparateReasoning: họ Gemini — reasoning nằm NGOÀI output.
func TestClassifySeparateReasoning(t *testing.T) {
	raw := RawTokens{InputTokens: 1000, OutputTokens: 200, ReasoningTokens: 50,
		CachedTokens: 400, TotalTokens: 1250}
	shape := Classify(raw, ConventionSeparateReasoning)
	if shape.Quality != ShapeComplete {
		t.Fatalf("quality = %q, muốn complete", shape.Quality)
	}
	// CachedTokens là tên cũ; với quy ước tập con nó được đọc thành cache read.
	if shape.CacheRead != 400 {
		t.Errorf("CacheRead = %d, muốn 400 (từ CachedTokens)", shape.CacheRead)
	}
	if shape.UncachedInput != 600 {
		t.Errorf("UncachedInput = %d, muốn 600", shape.UncachedInput)
	}
	// reasoning KHÔNG bị trừ khỏi output ở quy ước này.
	if shape.Output != 200 || shape.Reasoning != 50 {
		t.Errorf("Output=%d Reasoning=%d, muốn 200/50", shape.Output, shape.Reasoning)
	}
	if shape.Billable() != shape.Total {
		t.Errorf("Billable=%d != Total=%d", shape.Billable(), shape.Total)
	}
}

// TestClassifyKhongTinBangKhiDangThucLech: bảng cho quy ước dự kiến, đẳng thức
// xác nhận. Lệch thì phần dư vào Unclassified và KHÔNG được tính tiền.
func TestClassifyKhongTinBangKhiDangThucLech(t *testing.T) {
	// Host khai tổng lớn hơn phần phân loại được 300 token.
	raw := RawTokens{InputTokens: 1000, OutputTokens: 200, TotalTokens: 1500}
	shape := Classify(raw, ConventionSubset)
	if shape.Quality != ShapeInconsistent {
		t.Fatalf("quality = %q, muốn inconsistent", shape.Quality)
	}
	if shape.Unclassified != 300 {
		t.Errorf("Unclassified = %d, muốn 300", shape.Unclassified)
	}
	if shape.Total != 1500 {
		t.Errorf("Total = %d, muốn 1500 (giữ số host khai)", shape.Total)
	}
	// Phần không hiểu được KHÔNG vào Billable.
	if shape.Billable() != 1200 {
		t.Errorf("Billable = %d, muốn 1200 (không gồm 300 chưa phân loại)", shape.Billable())
	}
}

// TestClassifyCacheVuotInputLaMauThuan: quy ước tập con nói cache ⊂ input. Cache
// lớn hơn input là bộ số tự mâu thuẫn — không được âm hoá UncachedInput.
func TestClassifyCacheVuotInputLaMauThuan(t *testing.T) {
	raw := RawTokens{InputTokens: 100, OutputTokens: 50,
		CacheReadTokens: 5000, TotalTokens: 150}
	shape := Classify(raw, ConventionSubset)
	if shape.Quality != ShapeUnclassified {
		t.Fatalf("quality = %q, muốn unclassified", shape.Quality)
	}
	if shape.UncachedInput < 0 || shape.CacheRead < 0 {
		t.Errorf("có khoản âm: UncachedInput=%d CacheRead=%d", shape.UncachedInput, shape.CacheRead)
	}
	// CHỐT TIỀN: thu in+out trần, KHÔNG thu 0. Đây là điểm phân biệt bản sửa với
	// bản trước: vế flip Subset→Independent gặp host total bác bỏ nó (150 < in+cache+out
	// = 5150) từng rơi xuống nhánh thu 0 — vứt cả input/output mà host đã khai.
	if shape.Billable() != 150 {
		t.Errorf("Billable = %d, muốn 150 (in+out trần, không thu 0)", shape.Billable())
	}
	if shape.CacheRead != 0 || shape.CacheWrite != 0 {
		t.Errorf("cache mâu thuẫn phải bỏ: CacheRead=%d CacheWrite=%d", shape.CacheRead, shape.CacheWrite)
	}
	// Tổng là chặn dưới đọc được, không phải con số host khai sai.
	if shape.Total != 5050 {
		t.Errorf("Total = %d, muốn 5050 (max(input,cache)+output)", shape.Total)
	}
}

// TestClassifyCacheVuotInputTotalKhongKhaiThuCache: cũng bộ số cache>input nhưng host
// KHÔNG khai tổng (TotalTokens=0) — đây đúng là đường tự đọc (recoveredShape) nộp vào
// cửa kết toán. Không có total để bác, vế flip Subset→Independent đứng vững: cache nằm
// NGOÀI input là thật, nên PHẢI thu cache. Đây là Lỗi B (cache bị vứt) được chữa:
// 1.499 hàng host khai cache>input trên hệ thật rơi vào ca này.
func TestClassifyCacheVuotInputTotalKhongKhaiThuCache(t *testing.T) {
	raw := RawTokens{InputTokens: 47, OutputTokens: 0,
		CacheReadTokens: 9979, CacheCreationTokens: 37692, TotalTokens: 0}
	shape := Classify(raw, ConventionSubset)
	if shape.Convention != ConventionIndependent {
		t.Fatalf("convention = %q, muốn independent (flip từ subset vì cache>input)", shape.Convention)
	}
	if shape.Quality != ShapeComplete {
		t.Fatalf("quality = %q, muốn complete (total=0 nên đẳng thức quy ước trả lời)", shape.Quality)
	}
	// input giữ tươi (không trừ cache), cache thu đủ hai khoản.
	if shape.UncachedInput != 47 {
		t.Errorf("UncachedInput = %d, muốn 47 (independent: không trừ cache)", shape.UncachedInput)
	}
	if shape.CacheRead != 9979 || shape.CacheWrite != 37692 {
		t.Errorf("cache = %d/%d, muốn 9979/37692", shape.CacheRead, shape.CacheWrite)
	}
	// Tổng = in + cache + out (đẳng thức independent).
	if shape.Total != 47718 {
		t.Errorf("Total = %d, muốn 47718 (47+9979+37692+0)", shape.Total)
	}
	if shape.Billable() != shape.Total {
		t.Errorf("Billable=%d != Total=%d — cache bị bỏ rơi", shape.Billable(), shape.Total)
	}
}

// TestClassifyUnknownVanThuInputOutput: "không biết quy ước CACHE" khác hẳn
// "không biết gì". input_tokens và output_tokens là hai trường mọi nhà cung cấp
// khai cùng một nghĩa, nên chúng vẫn phải được thu; chỉ phần CACHE là không tin.
//
// Bản đầu của hàm này đẩy cả tổng vào Unclassified, tức cost = 0 — và đó là lỗi
// tiền lớn hơn lỗi nó định chữa. Đo lưu lượng thật 7 ngày: 624 request có cột
// provider RỖNG (rơi thẳng vào nhánh unknown) đang thu 67.617.998 micro; bản đầu
// biến toàn bộ số đó thành miễn phí.
func TestClassifyUnknownVanThuInputOutput(t *testing.T) {
	raw := RawTokens{InputTokens: 1000, OutputTokens: 200,
		CacheReadTokens: 300, TotalTokens: 1200}
	shape := Classify(raw, ConventionUnknown)
	if shape.Quality != ShapeUnclassified {
		t.Fatalf("quality = %q, muốn unclassified", shape.Quality)
	}
	// input + output vẫn thu; cache KHÔNG thu (chưa biết nó nằm trong hay ngoài).
	if shape.Billable() != 1200 {
		t.Errorf("Billable = %d, muốn 1200 (in+out, không gồm cache)", shape.Billable())
	}
	if shape.CacheRead != 0 || shape.CacheWrite != 0 {
		t.Errorf("cache phải bằng 0 ở nhánh unknown, được %d/%d", shape.CacheRead, shape.CacheWrite)
	}
	// cache 300 <= input 1000 nên nó CÓ THỂ đã nằm trong input; chặn dưới của tổng
	// là max(in,cache)+out = 1200, không phải in+cache+out.
	if shape.Total != 1200 {
		t.Errorf("Total = %d, muốn 1200 (max(in,cache)+out)", shape.Total)
	}
}

// TestClassifyUnknownThuReasoningRieng: cột reasoning_tokens là khoản host gửi
// RIÊNG, nên ở nhánh unknown nó được cộng riêng.
//
// Bản đầu coi reasoning "đã nằm trong output" khi nó nhỏ hơn output — lại là phép
// SO SỐ, đúng lớp lỗi cả file này tồn tại để xoá. Đo 3.921 hàng có reasoning:
// 933.790/934.077 token (99,97%) có reasoning <= output, nên luật đó bỏ không tính
// tiền gần như toàn bộ reasoning của hệ thống.
func TestClassifyUnknownThuReasoningRieng(t *testing.T) {
	raw := RawTokens{InputTokens: 1000, OutputTokens: 200, ReasoningTokens: 50}
	shape := Classify(raw, ConventionUnknown)
	if shape.Billable() != 1250 {
		t.Errorf("Billable = %d, muốn 1250 (1000+200+50)", shape.Billable())
	}
	if shape.Reasoning != 50 {
		t.Errorf("Reasoning = %d, muốn 50 — khoản riêng, không bóc khỏi output", shape.Reasoning)
	}
}

// TestClassifyCachedTokensChiDungChoQuyUocTapCon: CachedTokens là tên cũ, gộp.
// Với quy ước TÁCH RỜI, gán nó thành cache read là bịa thêm một khoản có giá vào
// bộ số mà input đã là phần tươi.
func TestClassifyCachedTokensChiDungChoQuyUocTapCon(t *testing.T) {
	raw := RawTokens{InputTokens: 500, OutputTokens: 100, CachedTokens: 400}
	independent := Classify(raw, ConventionIndependent)
	if independent.CacheRead != 0 {
		t.Errorf("quy ước tách rời: CacheRead = %d, muốn 0 — CachedTokens không phải bằng chứng", independent.CacheRead)
	}
	subset := Classify(raw, ConventionSubset)
	if subset.CacheRead != 400 {
		t.Errorf("quy ước tập con: CacheRead = %d, muốn 400", subset.CacheRead)
	}
}

// TestClassifyKhongAmHoaVoiSoAm: số âm là dữ liệu rác, phải bị chặn chứ không
// lan vào phép tính tiền.
func TestClassifyKhongAmHoaVoiSoAm(t *testing.T) {
	raw := RawTokens{InputTokens: -5, OutputTokens: 100}
	shape := Classify(raw, ConventionSubset)
	if shape.Quality != ShapeInconsistent {
		t.Fatalf("quality = %q, muốn inconsistent", shape.Quality)
	}
	if shape.Billable() != 0 {
		t.Errorf("Billable = %d, muốn 0", shape.Billable())
	}
}

// TestConventionForSourceFormat canh bảng của đường TỰ ĐỌC THÂN. Khung tới hook
// là khung ĐÃ DỊCH sang định dạng client, nên quy ước theo định dạng khung —
// không theo provider.
func TestConventionForSourceFormat(t *testing.T) {
	cases := map[string]Convention{
		"claude":          ConventionIndependent,
		"openai":          ConventionSubset,
		"openai-response": ConventionSubset,
		"codex":           ConventionSubset,
		"gemini":          ConventionSeparateReasoning,
		"antigravity":     ConventionSeparateReasoning,
		"":                ConventionUnknown,
		"something-new":   ConventionUnknown,
	}
	for format, want := range cases {
		if got := ConventionForSourceFormat(format); got != want {
			t.Errorf("ConventionForSourceFormat(%q) = %q, muốn %q", format, got, want)
		}
	}
}
