package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/account"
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

// TestViecChanNguoiKhongChoManHinh: người chiếm hết chỗ của màn hình cũng có thể
// là người đang bị chặn, nên ba nút chặn họ không được đứng chờ chính những chỗ
// ấy.
func TestViecChanNguoiKhongChoManHinh(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	if _, err := account.CreateSession(app.DB, "u1", "", "", 1); err != nil {
		t.Fatal(err)
	}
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
	for _, c := range []struct {
		method, path, body string
	}{
		{"DELETE", "/users/sessions?id=u1", ""},
		{"POST", "/keys/status", `{"id":"k1","status":"disabled"}`},
		{"POST", "/users/status", `{"id":"u1","status":"banned"}`},
	} {
		if status, body := call(t, app, c.method, c.path, []byte(c.body)); status != http.StatusOK {
			t.Errorf("%s %s trả %d khi màn hình hết chỗ: %s", c.method, c.path, status, body)
		}
	}
	// Bảng đi thẳng gọi tên tuyến bằng chữ: một tuyến đổi tên là ngoại lệ của nó
	// chết mà không ai thấy.
	for name := range khôngChờMànHình {
		if _, ok := app.lookup()[name]; !ok {
			t.Errorf("khôngChờMànHình có %q mà bảng tuyến không có", name)
		}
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
