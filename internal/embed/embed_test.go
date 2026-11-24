package embed

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

func TestDocRequestNhanDuCacHinhDang(t *testing.T) {
	cases := []struct {
		body  string
		count int
		items bool
		err   string
	}{
		{`{"model":"m","input":"một"}`, 1, true, ""},
		{`{"model":"m","input":["a","b","c"]}`, 3, true, ""},
		{`{"model":"m","input":[1,2,3]}`, 1, false, ""},
		{`{"model":"m","input":[[1,2],[3]]}`, 2, false, ""},
		{`{"model":"m","input":[]}`, 0, false, "rỗng"},
		{`{"model":"m"}`, 0, false, "input"},
		{`{"input":"x"}`, 0, false, "model"},
		{`{"model":"m","input":{"a":1}}`, 0, false, "input"},
		{`{"model":"m","input":"x","dimensions":0}`, 0, false, "dimensions"},
		{`{"model":"m","input":"x","encoding_format":"int8"}`, 0, false, "encoding_format"},
		{`[1,2]`, 0, false, "đối tượng"},
	}
	for _, c := range cases {
		req, err := parseEmbedRequest([]byte(c.body))
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: lỗi %v, muốn chứa %q", c.body, err, c.err)
			}
			continue
		}
		if err != nil || req.count != c.count || (req.items != nil) != c.items {
			t.Errorf("%s: count=%d items=%v lỗi=%v", c.body, req.count, req.items, err)
		}
	}
	many := `{"model":"m","input":[` + strings.Repeat(`"x",`, maxInputs) + `"x"]}`
	if _, err := parseEmbedRequest([]byte(many)); err == nil {
		t.Errorf("%d câu lọt qua trần %d", maxInputs+1, maxInputs)
	}
}

func TestDiaChiGoiTheoLoaiKhoi(t *testing.T) {
	cases := []struct {
		kind, base, want string
	}{
		{"gemini:apikey", "", "https://generativelanguage.googleapis.com/v1beta/models/m-1:batchEmbedContents"},
		{"gemini-interactions:apikey", "https://gw.example/", "https://gw.example/v1beta/models/m-1:batchEmbedContents"},
		{"openai-compatibility:x", "https://api.x.example/v1/", "https://api.x.example/v1/embeddings"},
		{"openai-compatibility:x", "", ""},
		{"codex:apikey", "", "https://api.openai.com/v1/embeddings"},
		{"xai:apikey", "", "https://api.x.ai/v1/embeddings"},
		{"claude:apikey", "https://relay.example", "https://relay.example/v1/embeddings"},
		{"claude:apikey", "https://relay.example/v1", "https://relay.example/v1/embeddings"},
		{"vertex:apikey", "", ""},
	}
	for _, c := range cases {
		cred := catalog.ConfigCredential{Kind: c.kind, BaseURL: c.base}
		if got := endpointOf(cred, dialectOf(c.kind), "m-1"); got != c.want {
			t.Errorf("%s %q: %q, muốn %q", c.kind, c.base, got, c.want)
		}
	}
}

func TestPhanLoaiKetQuaGoi(t *testing.T) {
	cases := []struct {
		r    callResult
		want verdict
	}{
		{callResult{status: 200, vectors: 1}, verdictOK},
		{callResult{status: 200}, verdictTransient},
		{callResult{status: 0, message: "dial tcp"}, verdictTransient},
		{callResult{status: 429}, verdictTransient},
		{callResult{status: 503}, verdictTransient},
		{callResult{status: 401}, verdictCredential},
		{callResult{status: 403}, verdictCredential},
		{callResult{status: 404}, verdictModel},
		{callResult{status: 400}, verdictClient},
		{callResult{status: 422}, verdictClient},
	}
	for _, c := range cases {
		if got := classify(c.r); got != c.want {
			t.Errorf("%+v: %d, muốn %d", c.r, got, c.want)
		}
	}
}

func TestThoiGianChoTuNhaCungCap(t *testing.T) {
	h := http.Header{}
	h.Set("Retry-After", "42")
	if got := retryAfter(h, nil); got != 42*time.Second {
		t.Errorf("Retry-After: %s", got)
	}
	google := []byte(`{"error":{"code":429,"details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"17s"}]}}`)
	if got := retryAfter(nil, google); got != 17*time.Second {
		t.Errorf("RetryInfo: %s", got)
	}
	if got := restFor(callResult{status: 429, retryAfter: time.Hour}); got != 10*time.Minute {
		t.Errorf("trần nghỉ: %s", got)
	}
}

func TestKhongGhiMatKhauProxyVaoNhatKy(t *testing.T) {
	if got := redactProxy("http://user:bimat@proxy:8080"); strings.Contains(got, "bimat") {
		t.Errorf("mật khẩu proxy lọt vào nhật ký: %s", got)
	}
}

func TestModelCuaNguonRiengBiDanhVaTrungChuHoa(t *testing.T) {
	base := ProviderInput{Name: "N", Dialect: DialectOpenAI, BaseURL: "https://x/v1"}
	in := base
	in.Models = []catalog.ConfigModel{{Name: "", Alias: "emb-nho"}}
	if err := in.normalize(); err == nil || !strings.Contains(err.Error(), "emb-nho") {
		t.Errorf("bí danh không tên model phải bị từ chối: %v", err)
	}
	in = base
	in.Models = []catalog.ConfigModel{{Name: "a", Alias: "Emb"}, {Name: "emb"}}
	if err := in.normalize(); err == nil {
		t.Error("tên khách gọi trùng khác chữ hoa phải bị từ chối")
	}
	in = base
	in.Models = []catalog.ConfigModel{{Name: "models/text-embedding-004", Alias: "emb"}, {}}
	if err := in.normalize(); err != nil || len(in.Models) != 1 || in.Models[0].Name != "text-embedding-004" {
		t.Errorf("hàng trống bỏ, tiền tố models/ bỏ: %v %+v", err, in.Models)
	}
}
