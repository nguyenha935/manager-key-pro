package pricing

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// TestTaiGiaBangKhoaKhongTheoChuyenHuong: lượt tải bảng giá có mang khoá không theo lệnh chuyển
// hướng sang máy khác.
func TestTaiGiaBangKhoaKhongTheoChuyenHuong(t *testing.T) {
	var lộ atomic.Int64
	lạ := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		lộ.Add(1)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer lạ.Close()
	srv := httptest.NewServer(http.RedirectHandler(lạ.URL, http.StatusFound))
	defer srv.Close()
	if _, err := authGet(context.Background(), srv.URL+"/v1/models", "khoa-thu"); err == nil || lộ.Load() != 0 {
		t.Errorf("máy lạ nhận %d lượt gọi kèm khoá, lỗi %v", lộ.Load(), err)
	}
}
