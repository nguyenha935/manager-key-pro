package embed

import (
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

// TestCohereGoiDuongTuongThichOpenAI: khoá ở địa chỉ Cohere gọi embeddings qua
// /compatibility/v1/embeddings (đo bằng khoá thật 2026-12-07: 200, khuôn
// OpenAI, có prompt_tokens). Hai đường riêng của Voyage không có ở Cohere.
func TestCohereGoiDuongTuongThichOpenAI(t *testing.T) {
	for _, base := range []string{"https://api.cohere.com", "https://api.cohere.ai/", "https://api.cohere.com/compatibility/v1"} {
		c := catalog.ConfigCredential{BaseURL: base}
		want := "https://" + map[bool]string{true: "api.cohere.ai", false: "api.cohere.com"}[base == "https://api.cohere.ai/"] +
			"/compatibility/v1/embeddings"
		if got := endpointOf(c, ProtocolOpenAI, "embed-v4.0"); got != want {
			t.Errorf("%s: %s, muốn %s", base, got, want)
		}
		for _, p := range []string{ProtocolMultimodal, ProtocolContextual} {
			if got := endpointOf(c, p, "embed-v4.0"); got != "" {
				t.Errorf("%s %s: Cohere không có đường này, nhận %s", base, p, got)
			}
		}
	}
	if got := endpointOf(catalog.ConfigCredential{BaseURL: "https://api.voyageai.com/v1"}, ProtocolOpenAI, "voyage-4"); got != "https://api.voyageai.com/v1/embeddings" {
		t.Errorf("nhà khác giữ nguyên: %s", got)
	}
}

// TestDuongRiengVoyageChiHoiNoiCoNo: lượt gọi thử từng gọi /multimodalembeddings
// và /contextualizedembeddings trên Cloudflare và nhận 400 "No route for that
// URI" cho mọi model (đo 2026-12-07 trên nguồn Cloudflare thật). Hai đường ấy
// chỉ hỏi ở Voyage và ở địa chỉ lạ (cổng phục vụ khuôn Voyage như MongoDB Atlas).
func TestDuongRiengVoyageChiHoiNoiCoNo(t *testing.T) {
	cases := map[string][]string{
		"https://api.cloudflare.com/client/v4/accounts/0123456789abcdef0123456789abcdef/ai/v1": {ProtocolOpenAI},
		"https://api.cohere.com":        {ProtocolOpenAI},
		"https://api.openai.com/v1":     {ProtocolOpenAI},
		"https://api.jina.ai/v1":        {ProtocolOpenAI},
		"https://api.voyageai.com/v1":   {ProtocolOpenAI, ProtocolMultimodal, ProtocolContextual},
		"https://ai.mongodb.example/v1": {ProtocolOpenAI, ProtocolMultimodal, ProtocolContextual},
	}
	for base, want := range cases {
		got := protocolsAt(DialectOpenAI, catalog.ConfigCredential{BaseURL: base})
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("%s: %v, muốn %v", base, got, want)
		}
	}
}
