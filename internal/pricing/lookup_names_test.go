package pricing

import "testing"

// Host phục vụ tên có TẦNG PHỤC VỤ ("gemini-3.5-flash-low",
// "gpt-oss-120b-medium") còn nguồn giá niêm yết dưới tên gốc
// ("gemini-3.5-flash"). lookupNames cũ chỉ cắt -thinking/-agentic/-reasoning nên
// bỏ sót toàn bộ họ gemini của host — mọi model đó rơi vào "chưa có giá".
func TestLookupNamesStripsServingTiers(t *testing.T) {
	cases := []struct{ model, want string }{
		{"gemini-3.5-flash-low", "gemini-3.5-flash"},
		{"gemini-3.5-flash-extra-low", "gemini-3.5-flash"},
		{"gemini-3.6-flash-high", "gemini-3.6-flash"},
		{"gemini-3.1-pro-low", "gemini-3.1-pro"},
		{"gemini-3-flash-agent", "gemini-3-flash"},
		{"gpt-oss-120b-medium", "gpt-oss-120b"},
		{"claude-opus-4-8-thinking", "claude-opus-4-8"},
		// Nguồn ghi bằng dấu chấm, host gọi bằng dấu gạch — và ngược lại.
		{"claude-opus-4-8", "claude-opus-4.8"},
		{"claude-opus-4.8", "claude-opus-4-8"},
		// Tên có tiền tố nhà bán lại.
		{"deepinfra/google/gemini-2.5-flash", "gemini-2.5-flash"},
	}
	for _, tc := range cases {
		names := lookupNames(tc.model)
		found := false
		for _, n := range names {
			if n == tc.want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s: khong sinh ra ung vien %q; co: %v", tc.model, tc.want, names)
		}
		// Tên gốc phải luôn được thử TRƯỚC: giá admin đặt riêng cho một tầng cụ
		// thể không được bị tên đã cắt chiếm chỗ.
		if names[0] != tc.model {
			t.Errorf("%s: ung vien dau tien phai la chinh no, la %q", tc.model, names[0])
		}
	}
}

// Cắt hậu tố KHÔNG được biến một model thành model khác họ, và không được cắt
// giữa tên.
func TestLookupNamesDoesNotCrossFamilies(t *testing.T) {
	for _, name := range lookupNames("gemini-3.5-flash-low") {
		if name == "gemini-3.5-pro" || name == "gemini-3-flash" {
			t.Errorf("gemini-3.5-flash-low sinh ra %q — sai ho model", name)
		}
	}
	for _, name := range lookupNames("agent-router-v1") {
		if name == "router-v1" {
			t.Error("cat '-agent' o giua ten")
		}
	}
	// Tên chỉ gồm đúng một hậu tố thì không được cắt thành chuỗi rỗng.
	for _, name := range lookupNames("-low") {
		if name == "" {
			t.Error("sinh ra ten rong")
		}
	}
}
