package extraprov

import "testing"

// TestKhoaMuonDoiGocTheoLoaiAPI: Cloudflare có gốc khác nhau theo loại API.
// Nguồn Decision hay Rerank mượn khoá của nguồn Embeddings Cloudflare (gốc
// ".../ai/v1") phải gọi ".../ai" (trước đây gọi ".../ai/v1/run" và luôn hỏng),
// và Embeddings mượn khoá của nguồn Decision phải gọi ".../ai/v1".
func TestKhoaMuonDoiGocTheoLoaiAPI(t *testing.T) {
	root := "https://api.cloudflare.com/client/v4/accounts/0123456789abcdef0123456789abcdef/ai"
	mem := func(base string) []ResolvedMember {
		return []ResolvedMember{{Group: "mkp:cf", Borrowed: endpointFor(base, "")}}
	}
	cases := []struct{ from, kind, want string }{
		{root + "/v1", KindSystemOne, root},
		{root + "/v1", KindRerank, root},
		{root, KindEmbed, root + "/v1"},
		{root, KindSystemOne, root},
	}
	for _, c := range cases {
		ep, ok, err := BorrowedEndpoint(mem(c.from), c.kind)
		if err != nil || !ok || ep.BaseURL != c.want {
			t.Errorf("mượn khoá %s cho %s: %q (ok=%v err=%v), muốn %s", c.from, c.kind, ep.BaseURL, ok, err, c.want)
		}
		if got, _ := EffectiveEndpoint(Source{Kind: c.kind}, mem(c.from)); got.BaseURL != c.want {
			t.Errorf("EffectiveEndpoint %s cho %s: %q, muốn %s", c.from, c.kind, got.BaseURL, c.want)
		}
	}
	// Nhà không có khuôn theo loại API giữ nguyên địa chỉ.
	if ep, _, _ := BorrowedEndpoint(mem("https://api.voyageai.com/v1"), KindRerank); ep.BaseURL != "https://api.voyageai.com/v1" {
		t.Errorf("Voyage bị đổi gốc: %s", ep.BaseURL)
	}
}
