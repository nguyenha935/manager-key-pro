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

func TestRerankDiQuaCongNguoiDung(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if errOpen != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", errOpen)
	}
	defer func() { _ = db.Close() }()
	var mu sync.Mutex
	var seen []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" "+r.URL.Path)
		mu.Unlock()
		_, _ = io.WriteString(w, `{"results":[]}`)
	})
	server, errStart := portal.StartWith(db, portal.Config{
		Listen: "127.0.0.1:0", Secret: paritySecret, Rerank: handler,
	})
	if errStart != nil {
		t.Fatalf("dựng cổng người dùng: %v", errStart)
	}
	defer func() { _ = server.Close() }()
	base := "http://" + server.Addr()

	for _, path := range []string{"/v1/rerank", "/v2/rerank", "/user/v1/rerank", "/user/v2/rerank"} {
		resp, err := http.Post(base+path, "application/json", strings.NewReader(`{}`))
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST %s: mã %d, muốn 200", path, resp.StatusCode)
		}
	}
	if len(seen) != 4 {
		t.Fatalf("handler nhận %v, muốn 4 đường", seen)
	}
	for _, path := range []string{"/v1/rerank", "/v2/rerank"} {
		resp, err := http.Get(base + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("GET %s: mã %d, muốn 405", path, resp.StatusCode)
		}
	}
}
