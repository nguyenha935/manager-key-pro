package embed

import (
	"slices"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

func TestChonGiaoThucTheoDangInput(t *testing.T) {
	all := []string{ProtocolOpenAI, ProtocolMultimodal, ProtocolContextual}
	cases := []struct {
		ten   string
		input string
		ok    []string
		want  string
	}{
		{"chữ ưu tiên /embeddings", `["a"]`, all, ProtocolOpenAI},
		{"chữ tới model chỉ có đa phương thức", `["a"]`, []string{ProtocolMultimodal}, ProtocolMultimodal},
		{"chữ tới model chỉ có theo ngữ cảnh", `["a"]`, []string{ProtocolContextual}, ProtocolContextual},
		{"ảnh ưu tiên đa phương thức", `[[{"type":"image_url","image_url":"https://x.test/a.png"}]]`, all, ProtocolMultimodal},
		{"ảnh tới Gemini", `[[{"type":"image_url","image_url":"https://x.test/a.png"}]]`, []string{ProtocolGemini}, ProtocolGemini},
		{"tài liệu chia đoạn", `[["a","b"]]`, all, ProtocolContextual},
		{"mảng token chỉ đi /embeddings", `[[1,2]]`, all, ProtocolOpenAI},
		// Không giao thức nào hợp: giao thức đầu, để bộ gọi của nó nói lý do.
		{"tài liệu tới model chỉ có đa phương thức", `[["a"]]`, []string{ProtocolMultimodal}, ProtocolMultimodal},
		{"chưa gọi thử", `["a"]`, nil, ""},
	}
	for _, c := range cases {
		req, err := parseEmbedRequest([]byte(`{"model":"m","input":` + c.input + `}`))
		if err != nil {
			t.Fatalf("%s: %v", c.ten, err)
		}
		if got := pickProtocol(c.ok, req); got != c.want {
			t.Errorf("%s: %q, muốn %q", c.ten, got, c.want)
		}
	}
	auto, _ := parseEmbedRequest([]byte(`{"model":"m","input":["tài liệu"],"enable_auto_chunking":true}`))
	if got := pickProtocol(all, auto); got != ProtocolContextual {
		t.Errorf("tự chia đoạn: %q, muốn contextual", got)
	}
}

func TestDiaChiBaGiaoThucKieuOpenAI(t *testing.T) {
	cases := []struct {
		kind, base, protocol, want string
	}{
		{"openai-compatibility:x", "https://api.voyageai.com/v1/", ProtocolMultimodal, "https://api.voyageai.com/v1/multimodalembeddings"},
		{"openai-compatibility:x", "https://api.voyageai.com/v1", ProtocolContextual, "https://api.voyageai.com/v1/contextualizedembeddings"},
		{"claude:apikey", "https://relay.example", ProtocolMultimodal, "https://relay.example/v1/multimodalembeddings"},
		{"gemini:apikey", "", ProtocolMultimodal, ""},
		{"openai-compatibility:x", "https://api.voyageai.com/v1", "khong-co", ""},
	}
	for _, c := range cases {
		cred := catalog.ConfigCredential{Kind: c.kind, BaseURL: c.base}
		if got := endpointOf(cred, c.protocol, "m"); got != c.want {
			t.Errorf("%s %s: %q, muốn %q", c.kind, c.protocol, got, c.want)
		}
	}
}

func TestOrderedProtocolsKhiPendingVaDaProbe(t *testing.T) {
	all := []string{ProtocolOpenAI, ProtocolMultimodal, ProtocolContextual}
	textReq, err := parseEmbedRequest([]byte(`{"model":"voyage-multimodal-3.5","input":["xin chào"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := orderedProtocols(all, textReq, false); !slices.Equal(got, all) {
		t.Errorf("pending + text: got %v, want %v", got, all)
	}
	if got := orderedProtocols(all, textReq, true); !slices.Equal(got, []string{ProtocolOpenAI}) {
		t.Errorf("probedOK + text: got %v, want [openai]", got)
	}
	tokReq, err := parseEmbedRequest([]byte(`{"model":"m","input":[[1,2,3]]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := orderedProtocols(all, tokReq, false); !slices.Equal(got, []string{ProtocolOpenAI}) {
		t.Errorf("pending + mảng token chỉ nên thử openai: got %v", got)
	}
}
