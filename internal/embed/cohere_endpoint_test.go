package embed

import (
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
