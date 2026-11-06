package portal_test

import (
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/live"
	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestGeminiLiveDiQuaCongNguoiDung canh đường duy nhất khách tới được Gemini
// Live: cổng người dùng, trên đúng đường của Google, cả dạng có tiền tố phiên
// bản và dạng dưới tiền tố trang. Live là WebSocket nên chỉ GET tới handler.
func TestGeminiLiveDiQuaCongNguoiDung(t *testing.T) {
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
		w.WriteHeader(http.StatusUpgradeRequired)
	})
	server, errStart := portal.StartWith(db, portal.Config{
		Listen: "127.0.0.1:0", Secret: paritySecret, Live: handler, LivePaths: live.Routes(),
	})
	if errStart != nil {
		t.Fatalf("dựng cổng người dùng: %v", errStart)
	}
	defer func() { _ = server.Close() }()
	base := "http://" + server.Addr()

	beta := live.Path("v1beta")
	want := []string{beta, "/v1beta" + beta, live.Path("v1alpha"), beta}
	for _, path := range []string{beta, "/v1beta" + beta, live.Path("v1alpha"), "/user" + beta} {
		resp, err := http.Get(base + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUpgradeRequired {
			t.Errorf("GET %s: mã %d, không tới handler Live", path, resp.StatusCode)
		}
	}
	resp, err := http.Post(base+beta, "application/json", strings.NewReader(`{}`))
	if err == nil {
		_ = resp.Body.Close()
	}
	mu.Lock()
	defer mu.Unlock()
	if len(thấy) != len(want) {
		t.Fatalf("handler nhận %v, muốn %v", thấy, want)
	}
	for i := range want {
		if thấy[i] != "GET "+want[i] {
			t.Errorf("lần %d: %q, muốn GET %s", i, thấy[i], want[i])
		}
	}
}
