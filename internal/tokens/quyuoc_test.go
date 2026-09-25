package tokens

import "testing"

// Bộ kiểm này canh quy ước phần đệm theo BIỂU DIỄN đang đọc.
//
// Plugin đọc hai biểu diễn của cùng một lượt: khung CPA đã dịch sang định dạng
// trình khách (đường phản hồi), và bản ghi số thô của upstream (usage.handle).
// Translator của CPA đổi usage sang đúng quy ước gốc của định dạng đích, nên
// khung đã dịch đi theo định dạng trình khách, còn số thô đi theo nhà cung cấp.
// Chọn nhầm một bên là trừ hoặc cộng phần đệm thêm một lần.

// dựngRaw chép bộ số đã gom sang bộ số thô, đúng như Reconcile làm.
func dựngRaw(u Usage) Raw {
	return Raw{
		Input: u.Input, Output: u.Output, Reasoning: u.Reasoning,
		CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, Total: u.Total,
	}
}

// TestKhungDaDichDiTheoDinhDangTrinhKhach dựng lại NGUYÊN VĂN hai khung usage
// mà trình khách claude nhận ở request 5b8c9780 (hy4 qua hermesggate), log gốc
// ngày 2026-09-24.
//
// Upstream khai prompt_tokens 647.475 gồm 647.360 đệm, total 647.875. CPA đã
// trừ đệm nên khung cuối khai input_tokens 115. Khung mở đầu 681.411 là số CPA
// tự đếm, không phải lời khai.
func TestKhungDaDichDiTheoDinhDangTrinhKhach(t *testing.T) {
	var u Usage
	for _, k := range []string{
		`{"type":"message_start","message":{"id":"gen-1790232581-mGJRZ9fziKxUVFDTGqh8","type":"message","role":"assistant","model":"hy4","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":681411,"output_tokens":0}}}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"input_tokens":115,"output_tokens":400,"cache_read_input_tokens":647360}}`,
	} {
		u.Merge(k)
	}

	conv := ConventionOf(u, "claude", "openai-compatible-hermesggate")
	if conv != ConventionIndependent {
		t.Fatalf("quy ước = %q, muốn %q: khung đã dịch sang Claude mang quy ước"+
			" của Claude dù upstream là cổng tương thích OpenAI", conv, ConventionIndependent)
	}
	// Khung Claude đã dịch không mang total_tokens, nên ArbitrateByTotal không
	// cứu được quy ước sai ở đúng nhóm này. Phép chọn quy ước phải tự đúng.
	if u.Total != 0 {
		t.Fatalf("khung đã dịch mang total %d; phép kiểm này dựa trên việc nó không có", u.Total)
	}

	shape := Classify(dựngRaw(u), conv)
	if shape.UncachedInput != 115 || shape.CacheRead != 647360 {
		t.Fatalf("vào tươi %d, đệm đọc %d; muốn 115 và 647360",
			shape.UncachedInput, shape.CacheRead)
	}
	if vào := shape.UncachedInput + shape.CacheRead + shape.CacheWrite; vào != 647475 {
		t.Fatalf("tổng chiều vào = %d, muốn 647475 là prompt_tokens upstream khai", vào)
	}
	if shape.Total != 647875 {
		t.Fatalf("tổng = %d, muốn 647875 là total_tokens upstream khai", shape.Total)
	}
}

// TestHaiBieuDienMotHinhDang: cùng một lượt đọc qua hai biểu diễn phải ra cùng
// một hình dạng. Nguyên văn từ log gốc của request 1aa1ca75, deepseek qua
// hermesggate, trình khách claude.
//
// Đây là lượt sổ từng ghi phần tươi 67.715 thay vì 99.971, vì nó áp quy ước tập
// con của nhà cung cấp lên khung đã trừ đệm.
func TestHaiBieuDienMotHinhDang(t *testing.T) {
	var dịch Usage
	for _, k := range []string{
		`{"type":"message_start","message":{"id":"cmb-94904f1ab82e11f198d7462007c1b163","type":"message","role":"assistant","model":"hy4","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":158148,"output_tokens":0}}}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"input_tokens":99971,"output_tokens":219,"cache_read_input_tokens":32256}}`,
	} {
		dịch.Merge(k)
	}
	var thô Usage
	thô.Merge(`{"usage":{"prompt_tokens":132227,"completion_tokens":219,"total_tokens":132446,"completion_tokens_details":{"accepted_prediction_tokens":0,"audio_tokens":0,"reasoning_tokens":178,"rejected_prediction_tokens":0,"cached_tokens":0},"prompt_tokens_details":{"accepted_prediction_tokens":0,"audio_tokens":0,"reasoning_tokens":0,"rejected_prediction_tokens":0,"cached_tokens":32256}}}`)

	const nhàCungCấp = "openai-compatible-hermesggate"
	a := Classify(dựngRaw(dịch), ConventionOf(dịch, "claude", nhàCungCấp))
	b := Classify(dựngRaw(thô), ConventionOfUpstream(thô, nhàCungCấp))

	for _, s := range []struct {
		tên   string
		shape Shape
	}{{"khung đã dịch", a}, {"số thô", b}} {
		if s.shape.UncachedInput != 99971 || s.shape.CacheRead != 32256 {
			t.Errorf("%s: vào tươi %d, đệm đọc %d; muốn 99971 và 32256",
				s.tên, s.shape.UncachedInput, s.shape.CacheRead)
		}
		if s.shape.Total != 132446 {
			t.Errorf("%s: tổng = %d, muốn 132446", s.tên, s.shape.Total)
		}
		// Khung Claude không tách suy luận, số thô thì tách, nên chỉ tổng
		// chiều ra mới so được.
		if ra := s.shape.Output + s.shape.Reasoning; ra != 219 {
			t.Errorf("%s: chiều ra = %d, muốn 219", s.tên, ra)
		}
	}
}

// TestQuyUocGocCuaDinhDang canh bảng quy ước gốc của từng định dạng trình
// khách, và việc định dạng thắng nhà cung cấp lẫn tên trường.
//
// Nhánh claude và openai có số đo: 2.174 trên 2.174 lượt trình khách claude qua
// upstream họ OpenAI đã bị CPA trừ đệm, 92 trên 92 lượt trình khách openai và
// openai-response giữ nguyên tập con. Nhánh trình khách gemini chưa có lượt
// nào để đo.
func TestQuyUocGocCuaDinhDang(t *testing.T) {
	tách := Usage{SawSeparate: true}
	gộp := Usage{SawSubset: true}
	for _, c := range []struct {
		dạng, nhàCungCấp string
		u                Usage
		muốn             Convention
	}{
		{"claude", "openai-compatible-hermesggate", gộp, ConventionIndependent},
		{"claude", "codex", gộp, ConventionIndependent},
		{"anthropic", "gemini", Usage{}, ConventionIndependent},
		{"openai", "claude", tách, ConventionSubset},
		{"openai-response", "kiro", tách, ConventionSubset},
		{"codex", "claude", Usage{}, ConventionSubset},
		{"gemini", "claude", tách, ConventionSeparateReasoning},
		// Suy luận theo translator: chỉ antigravity vào OpenAI Chat để nó ngoài
		// completion_tokens. Vào Claude và vào Responses thì không.
		{"openai", "antigravity", gộp, ConventionSeparateReasoning},
		{"openai", "gemini", Usage{}, ConventionSubset},
		{"openai-response", "antigravity", Usage{}, ConventionSubset},
		{"claude", "antigravity", Usage{}, ConventionIndependent},
	} {
		if got := ConventionOf(c.u, c.dạng, c.nhàCungCấp); got != c.muốn {
			t.Errorf("định dạng %q qua %q cho %q, muốn %q", c.dạng, c.nhàCungCấp, got, c.muốn)
		}
	}
	// Định dạng lạ thì lùi về nhà cung cấp, rồi mới tới tên trường.
	if got := ConventionOf(tách, "", "openai-compatible-ai box"); got != ConventionSubset {
		t.Errorf("định dạng rỗng không lùi về nhà cung cấp: %q", got)
	}
	if got := ConventionOf(tách, "", "grok"); got != ConventionIndependent {
		t.Errorf("không biết cả định dạng lẫn nhà cung cấp mà không lùi về tên trường: %q", got)
	}
}

// TestAntigravityVaoOpenAITachSuyLuan dựng khung đúng như hàm
// setOpenAIUsageMetadata của translator antigravity vào OpenAI Chat phát ra,
// với số của dòng chốt f1bd1768, khớp từng số với bản ghi thô của
// AntigravityExecutor: vào 17.831, ra 16, suy luận 269, tổng 18.116.
//
// Cố ý BỎ total: không có tổng thì không có trọng tài nào đứng sau, và đọc bộ
// số này là tập con thì suy luận lớn hơn phần ra, Classify bỏ trọn vào phần
// không phân loại.
func TestAntigravityVaoOpenAITachSuyLuan(t *testing.T) {
	var u Usage
	u.Merge(`{"usage":{"prompt_tokens":17831,"completion_tokens":16,"completion_tokens_details":{"reasoning_tokens":269}}}`)

	conv := ConventionOf(u, "openai", "antigravity")
	if conv != ConventionSeparateReasoning {
		t.Fatalf("quy ước = %q, muốn %q", conv, ConventionSeparateReasoning)
	}
	shape := Classify(dựngRaw(u), conv)
	if shape.Output != 16 || shape.Reasoning != 269 || shape.Unclassified != 0 {
		t.Fatalf("ra %d, suy luận %d, không phân loại %d; muốn 16, 269, 0",
			shape.Output, shape.Reasoning, shape.Unclassified)
	}
	if shape.Total != 18116 {
		t.Fatalf("tổng = %d, muốn 18116", shape.Total)
	}
}

// TestAnthropicVanLaTachRoi: Anthropic thật qua trình khách claude, nơi phần
// đệm NẰM NGOÀI token vào.
//
// Trọng tài trên dữ liệu thật: 4 trên 4 lượt của nhà cung cấp claude có lời
// khai của máy chủ khớp đúng hình dạng tách rời.
func TestAnthropicVanLaTachRoi(t *testing.T) {
	usage := Usage{
		Input: 115, Output: 500, CacheRead: 31371, CacheWrite: 500,
		HaveInput: true, HaveOutput: true, SawSeparate: true,
	}
	raw := Raw{Input: 115, Output: 500, CacheRead: 31371, CacheWrite: 500}

	conv := ConventionOf(usage, "claude", "claude")
	if conv != ConventionIndependent {
		t.Fatalf("quy ước = %q, muốn %q", conv, ConventionIndependent)
	}
	shape := Classify(raw, conv)
	if shape.UncachedInput != 115 {
		t.Fatalf("token vào tươi = %d, muốn 115: Anthropic khai phần tươi riêng",
			shape.UncachedInput)
	}
	if shape.Total != 115+31371+500+500 {
		t.Fatalf("tổng = %d, muốn %d", shape.Total, 115+31371+500+500)
	}
}

// TestQuyUocTheoNhaCungCapDuBaNhom canh bảng nhà cung cấp mà số thô dùng, kèm
// vế lùi.
func TestQuyUocTheoNhaCungCapDuBaNhom(t *testing.T) {
	for _, c := range []struct {
		provider string
		muon     Convention
	}{
		{"claude", ConventionIndependent},
		{"anthropic", ConventionIndependent},
		{"kiro", ConventionIndependent},
		{"codex", ConventionSubset},
		{"openai", ConventionSubset},
		{"openai-compatible-hermesggate", ConventionSubset},
		{"openai-compatible-ai box", ConventionSubset},
		{"openai-compatibility:pix4k", ConventionSubset},
		{"gemini", ConventionSeparateReasoning},
		{"antigravity", ConventionSeparateReasoning},
	} {
		if got := conventionByProvider(c.provider); got != c.muon {
			t.Errorf("nhà cung cấp %q cho quy ước %q, muốn %q", c.provider, got, c.muon)
		}
	}
	// Nhà cung cấp chưa biết thì KHÔNG được đoán.
	for _, p := range []string{"", "mot-nha-cung-cap-la", "grok"} {
		if got := conventionByProvider(p); got != ConventionUnknown {
			t.Errorf("nhà cung cấp %q cho quy ước %q, muốn không biết", p, got)
		}
	}
	// Số thô: nhà cung cấp thắng tên trường, và chỉ nhà cung cấp lạ mới lùi
	// về tên trường.
	sep := Usage{Input: 10, Output: 5, CacheRead: 3, SawSeparate: true}
	if got := ConventionOfUpstream(sep, "openai-compatible-ai box"); got != ConventionSubset {
		t.Fatalf("số thô của cổng tương thích OpenAI cho %q, muốn tập con", got)
	}
	if got := ConventionOfUpstream(sep, "grok"); got != ConventionIndependent {
		t.Fatalf("không biết nhà cung cấp mà không lùi về tên trường: %q", got)
	}
}
