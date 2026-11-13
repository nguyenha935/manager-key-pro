package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Hết chỗ của màn hình thì tuyến trả bận ngay, không xếp hàng tới khi máy chủ
// cắt. /health không đọc cơ sở dữ liệu nên vẫn trả lời.
func TestTuyenTraBanKhiHetChoManHinh(t *testing.T) {
	app := newTestApp(t)
	old := screenWait
	screenWait = 30 * time.Millisecond
	t.Cleanup(func() { screenWait = old })

	for i := 0; i < store.ScreenSlots; i++ {
		release, err := app.DB.HoldScreen(time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(release)
	}
	status, body := call(t, app, "GET", "/usage/live", nil)
	if status != http.StatusServiceUnavailable || !strings.Contains(string(body), `"busy"`) {
		t.Fatalf("hết chỗ mà trả %d %s, muốn 503 busy", status, body)
	}
	if status, body := call(t, app, "GET", "/health", nil); status != http.StatusOK {
		t.Fatalf("/health trả %d khi hết chỗ: %s", status, body)
	}
}

// Nhịp của trang Tổng quan chỉ lấy phần live; hai mươi hàng gần nhất chỉ có
// khi xin.
func TestNhipLiveChiLayHangKhiXin(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)

	status, body := call(t, app, "GET", "/usage/live", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /usage/live trả %d: %s", status, body)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if _, ok := out["live"]; !ok {
		t.Fatalf("thiếu phần live: %s", body)
	}
	if _, ok := out["recent"]; ok {
		t.Fatalf("không xin mà vẫn trả hàng gần nhất: %s", body)
	}

	status, body = call(t, app, "GET", "/usage/live?recent=1", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /usage/live?recent=1 trả %d: %s", status, body)
	}
	var withRows struct {
		Recent []logRow `json:"recent"`
	}
	if err := json.Unmarshal(body, &withRows); err != nil {
		t.Fatal(err)
	}
	if len(withRows.Recent) == 0 {
		t.Fatalf("xin hàng gần nhất mà không có hàng nào: %s", body)
	}
}
