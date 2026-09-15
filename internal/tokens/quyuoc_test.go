package tokens

import "testing"

// Bộ kiểm này canh lỗi đắt nhất đã gặp: phần đệm bị cộng HAI LẦN vì quy ước
// nhận sai.
//
// Máy chủ dịch khung của nhà cung cấp sang định dạng trình khách trước khi đưa
// cho plugin, và phép dịch ĐỔI tên trường. Một khung OpenAI đi tới trình khách
// claude sẽ mang tên trường Anthropic, nên mọi phép tra theo tên trường đều
// kết luận sai. Nhà cung cấp là căn cứ duy nhất không bị phép dịch làm méo.

// TestQuyUocTheoNhaCungCapThangTenTruong dựng lại ĐÚNG hàng đã đo trên bản
// chạy thật: request 7aac493f của deepseek-v4.1-flash qua hermesggate.
//
// Nhà cung cấp khai 411.293 token vào đã GỒM 324.736 token đệm đọc, cộng 1.273
// token ra. Tổng đúng là 412.566. Trước bản sửa này hệ chốt 737.302, tức cộng
// phần đệm thêm một lần nữa.
func TestQuyUocTheoNhaCungCapThangTenTruong(t *testing.T) {
	// Khung đã được máy chủ dịch sang tên Anthropic, nên cờ tách rời bật.
	usage := Usage{
		Input: 411293, Output: 1273, CacheRead: 324736,
		HaveInput: true, HaveOutput: true,
		SawSeparate: true,
	}
	raw := Raw{Input: 411293, Output: 1273, CacheRead: 324736}

	// Trình khách là claude, nhưng nhà cung cấp là một cổng tương thích OpenAI.
	conv := ConventionOf(usage, "claude", "openai-compatible-hermesggate")
	if conv != ConventionSubset {
		t.Fatalf("quy ước = %q, muốn %q: nhà cung cấp phải thắng tên trường và định dạng",
			conv, ConventionSubset)
	}

	shape := Classify(raw, conv)
	if shape.Total != 412566 {
		t.Fatalf("tổng = %d, muốn 412566. Cộng phần đệm hai lần cho ra 737302",
			shape.Total)
	}
	if shape.UncachedInput != 411293-324736 {
		t.Fatalf("token vào tươi = %d, muốn %d", shape.UncachedInput, 411293-324736)
	}
	if shape.CacheRead != 324736 {
		t.Fatalf("token đệm đọc = %d, muốn 324736", shape.CacheRead)
	}
	// Năm khoản phải cộng lại đúng bằng tổng, không chồng lấn.
	if got := shape.Billable() + shape.Unclassified; got != shape.Total {
		t.Fatalf("năm khoản cộng lại = %d, tổng = %d", got, shape.Total)
	}
}

// TestAnthropicVanLaTachRoi là vế ngược: đổi quy ước cho cổng tương thích
// OpenAI không được làm sai Anthropic thật, nơi phần đệm NẰM NGOÀI token vào.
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

// TestQuyUocTheoNhaCungCapDuBaNhom canh cả ba nhóm cùng lúc, kèm vế lùi.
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
	// Nhà cung cấp chưa biết thì KHÔNG được đoán: phép tra phải lùi về tên
	// trường và định dạng trình khách như trước.
	for _, p := range []string{"", "mot-nha-cung-cap-la", "grok"} {
		if got := conventionByProvider(p); got != ConventionUnknown {
			t.Errorf("nhà cung cấp %q cho quy ước %q, muốn không biết", p, got)
		}
	}
	// Và khi không biết nhà cung cấp, tên trường vẫn được dùng.
	sep := Usage{Input: 10, Output: 5, CacheRead: 3, SawSeparate: true}
	if got := ConventionOf(sep, "", "grok"); got != ConventionIndependent {
		t.Fatalf("không biết nhà cung cấp mà không lùi về tên trường: %q", got)
	}
}
