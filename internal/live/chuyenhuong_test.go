package live

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
)

// TestBatTayLiveKhongTheoChuyenHuong: lượt bắt tay WebSocket bị chuyển hướng sang máy khác thì
// khoá Gemini không đi theo.
func TestBatTayLiveKhongTheoChuyenHuong(t *testing.T) {
	var lộ atomic.Int64
	lạ := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { lộ.Add(1) }))
	defer lạ.Close()
	srv := httptest.NewServer(http.RedirectHandler(lạ.URL, http.StatusTemporaryRedirect))
	defer srv.Close()
	_, status, err := New(nil, nil, nil).dial(context.Background(),
		catalog.ConfigCredential{BaseURL: srv.URL, APIKey: "khoa-thu"}, "", "v1beta")
	if err == nil || !strings.Contains(err.Error(), "chuyển hướng sang máy khác") || lộ.Load() != 0 {
		t.Errorf("máy lạ nhận %d lượt, lỗi %v", lộ.Load(), err)
	}
	if v := classifyHandshake(status); v != verdictTransient {
		t.Errorf("chuyển hướng bị xếp loại %d, muốn lỗi của nguồn chứ không của khách", v)
	}
}
