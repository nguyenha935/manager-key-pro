package portal_test

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestEmbeddingsDiQuaCongNguoiDung canh đường duy nhất khách tới được
// embeddings: cổng người dùng. Một reverse proxy có thể chuyển /v1/embeddings
// thẳng, hoặc chỉ chuyển dưới tiền tố trang (/user), nên cả hai phải tới đúng
// handler; GET thì không.
func TestEmbeddingsDiQuaCongNguoiDung(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if errOpen != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", errOpen)
	}
	defer func() { _ = db.Close() }()
	var mu sync.Mutex
	var thấy []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		thấy = append(thấy, r.Method+" "+r.URL.Path)
		mu.Unlock()
		_, _ = io.WriteString(w, `{"object":"list"}`)
	})
	server, errStart := portal.StartWith(db, portal.Config{
		Listen: "127.0.0.1:0", Secret: paritySecret, Embeddings: handler,
	})
	if errStart != nil {
		t.Fatalf("dựng cổng người dùng: %v", errStart)
	}
	defer func() { _ = server.Close() }()
	base := "http://" + server.Addr()

	for _, path := range []string{"/v1/embeddings", "/user/v1/embeddings"} {
		resp, err := http.Post(base+path, "application/json", strings.NewReader(`{}`))
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Errorf("POST %s: mã %d", path, resp.StatusCode)
		}
	}
	resp, err := http.Get(base + "/v1/embeddings")
	if err == nil {
		_ = resp.Body.Close()
	}
	mu.Lock()
	defer mu.Unlock()
	if len(thấy) != 2 || thấy[0] != "POST /v1/embeddings" || thấy[1] != "POST /v1/embeddings" {
		t.Errorf("handler nhận %v, muốn đúng hai POST /v1/embeddings", thấy)
	}
}
