package portal

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Phép đọc của trang người dùng giữ chỗ của màn hình; đường request của khách
// và các tuyến ghi thì không.
func TestTuyenNaoGiuChoManHinh(t *testing.T) {
	for _, c := range []struct {
		method, path string
		want         bool
	}{
		{"GET", "/me", true},
		{"GET", "/me/logs", true},
		{"GET", "/v1/key/usage", true},
		{"GET", "/v1/key/check", true},
		{"POST", "/me/keys/update", false},
		{"POST", "/v1/embeddings", false},
		{"GET", "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent", false},
		{"POST", "/webhook/recharge", false},
		{"GET", "/health", false},
		{"GET", "/messages", false},
	} {
		if got := gatedByScreen(httptest.NewRequest(c.method, c.path, nil)); got != c.want {
			t.Errorf("%s %s: giữ chỗ = %v, muốn %v", c.method, c.path, got, c.want)
		}
	}
}

func TestTrangNguoiDungTraBanKhiHetChoManHinh(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoidung", "matkhaurat-dai")

	old := screenWait
	screenWait = 30 * time.Millisecond
	t.Cleanup(func() { screenWait = old })
	for i := 0; i < store.ScreenSlots; i++ {
		release, err := h.db.HoldScreen(time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
	}

	if status, _ := h.call(c, "GET", "/me", nil, nil); status != http.StatusServiceUnavailable {
		t.Fatalf("hết chỗ mà /me trả %d, muốn 503", status)
	}
	if status, _ := h.call(c, "GET", "/health", nil, nil); status != http.StatusOK {
		t.Fatalf("hết chỗ mà /health trả %d", status)
	}
	if status, _ := h.call(c, "POST", "/auth/logout", nil, nil); status != http.StatusOK {
		t.Fatalf("hết chỗ mà đăng xuất trả %d", status)
	}
}
