package embed

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

// TestOpenAIChiTraTruongChuan: một nguồn là cổng trung gian thì câu trả lời của nó mang
// tên nhà cung cấp và giá gốc. Khách chỉ nhận các trường của khuôn OpenAI, đúng như
// nguồn khai, trường nguồn không khai thì không bịa ra.
func TestOpenAIChiTraTruongChuan(t *testing.T) {
	cases := []struct {
		ten, usage, muon string
		token            int64
	}{
		{"đủ hai số", `{"prompt_tokens":7,"total_tokens":7,"cost":0.1,"cost_details":{"upstream_inference_cost":0.1}}`,
			`,"usage":{"prompt_tokens":7,"total_tokens":7}`, 7},
		{"chỉ có tổng", `{"total_tokens":9,"cost":0.1}`, `,"usage":{"total_tokens":9}`, 9},
		{"không khai", ``, ``, 0},
	}
	for _, c := range cases {
		usage := ""
		if c.usage != "" {
			usage = `,"usage":` + c.usage
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, `{"id":"gen-1","provider":"nha-goc","object":"list","model":"ten-goc",`+
				`"data":[{"object":"embedding","index":0,"embedding":[0.1,-2]}]`+usage+`}`)
		}))
		req, err := parseEmbedRequest([]byte(`{"model":"ten-khach-goi","input":"a"}`))
		if err != nil {
			t.Fatal(err)
		}
		res := callOpenAI(context.Background(), srv.Client(), srv.URL, catalog.ConfigCredential{},
			target{Model: "ten-khach-goi", Upstream: "ten-goc"}, req)
		srv.Close()
		muốn := `{"data":[{"object":"embedding","index":0,"embedding":[0.1,-2]}],"model":"ten-khach-goi","object":"list"` + c.muon + `}`
		if string(res.body) != muốn {
			t.Errorf("%s: khách nhận\n%s\nmuốn\n%s", c.ten, res.body, muốn)
		}
		if res.tokens != c.token || res.usage != (c.token > 0) || res.vectors != 1 || res.dims != 2 {
			t.Errorf("%s: đọc ra %d token, usage=%v, %d vector × %d", c.ten, res.tokens, res.usage, res.vectors, res.dims)
		}
	}
}
