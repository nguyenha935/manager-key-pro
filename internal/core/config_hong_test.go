package core

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/embed"
	"github.com/nguyenha935/manager-key-pro/internal/live"
	"github.com/nguyenha935/manager-key-pro/internal/rerank"
)

// TestConfigHongVanPhucVuKhach: người vận hành lưu config.yaml sai một dòng. Khách vẫn gọi được
// nguồn riêng của plugin lẫn khoá đã đọc từ trước, và lượt quét không xoá hàng nào.
func TestConfigHongVanPhucVuKhach(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000_000_000)
	nhà := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/embeddings"):
			_, _ = w.Write([]byte(`{"data":[{"index":0,"embedding":[1,2]}],"usage":{"prompt_tokens":3}}`))
		case strings.HasSuffix(r.URL.Path, "/rerank"):
			_, _ = w.Write([]byte(`{"results":[{"index":0,"relevance_score":0.9}],"usage":{"total_tokens":3}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer nhà.Close()
	path := filepath.Join(t.TempDir(), "config.yaml")
	const tốt = `gemini-api-key:
  - api-key: gkey
    models:
      - name: gemini-3.8-live
`
	if err := os.WriteFile(path, []byte(tốt+`openai-compatibility:
  - name: thu
    base-url: `+nhà.URL+`/v1
    api-key-entries:
      - api-key: okey
    models:
      - name: text-embedding-3-small
`), 0o600); err != nil {
		t.Fatal(err)
	}
	đường := func() string { return path }
	e, r, l := embed.New(h.db, h.engine, đường), rerank.New(h.db, h.engine, đường), live.New(h.db, h.engine, đường)
	e.Secret, r.Secret = h.app.Secret, h.app.Secret
	if _, err := e.SaveProvider(embed.ProviderInput{Name: "E", Dialect: embed.DialectOpenAI, BaseURL: nhà.URL + "/v1", APIKey: "k",
		Models: []catalog.ConfigModel{{Name: "bge-m3"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.SaveProvider(rerank.ProviderInput{Name: "R", Dialect: rerank.DialectOpenAI, BaseURL: nhà.URL + "/v1", APIKey: "k",
		Models: []catalog.ConfigModel{{Name: "rr"}}}); err != nil {
		t.Fatal(err)
	}
	gọi := func(nơi, thân string, xử http.Handler) int {
		req := httptest.NewRequest(http.MethodPost, nơi, strings.NewReader(thân))
		req.Header.Set("Authorization", "Bearer "+h.plaintext)
		rec := httptest.NewRecorder()
		xử.ServeHTTP(rec, req)
		return rec.Code
	}
	soi := func(lúc string) {
		t.Helper()
		for _, model := range []string{"bge-m3", "text-embedding-3-small"} {
			if mã := gọi("/v1/embeddings", `{"model":"`+model+`","input":"a"}`, e); mã != http.StatusOK {
				t.Errorf("%s: embeddings %s trả %d", lúc, model, mã)
			}
		}
		if mã := gọi("/v1/rerank", `{"model":"rr","query":"q","documents":["a"]}`, r); mã != http.StatusOK {
			t.Errorf("%s: rerank trả %d", lúc, mã)
		}
		if có, biết := l.Serves("gemini-3.8-live"); !có || !biết {
			t.Errorf("%s: Live phục vụ=%v, có bằng chứng=%v", lúc, có, biết)
		}
	}
	quét := func() (lỗi int) {
		for _, f := range []func() error{
			func() error { _, err := e.Scan(); return err },
			func() error { _, err := r.Scan(); return err },
			func() error { _, err := l.Scan(); return err },
		} {
			if f() != nil {
				lỗi++
			}
		}
		return lỗi
	}
	hàng := func() (n int) {
		if err := h.db.SQL().QueryRow(`SELECT COUNT(*) FROM extra_targets`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := quét(); n != 0 {
		t.Fatalf("tiền đề sai: %d lượt quét hỏng", n)
	}
	soi("tệp tốt")
	trước := hàng()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("  hong: [\n")
	_ = f.Close()
	soi("tệp hỏng")
	if n := quét(); n != 3 {
		t.Errorf("tệp hỏng mà chỉ %d trên 3 lượt quét báo lỗi", n)
	}
	if n := hàng(); n != trước {
		t.Errorf("tệp hỏng làm mất hàng quét: %d còn %d", trước, n)
	}
	soi("tệp hỏng, đã quét")
}
