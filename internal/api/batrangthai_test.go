package api

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestThongKeDemBaTrangThai: ô đầu trang đếm thành công, stream canceled và
// thất bại riêng nhau. total_requests là số request có token, nên nó gồm cả
// stream canceled và không được đọc thành "số request thành công".
func TestThongKeDemBaTrangThai(t *testing.T) {
	app := newTestApp(t)
	now := store.Now()
	for i, o := range []string{"ok", "ok", "ok", "canceled", "failed"} {
		if _, err := app.DB.SQL().Exec(`
			INSERT INTO requests (request_id, key_id, user_id, started_at, finalized_at, outcome)
			VALUES (?, 'k1', 'u1', ?, ?, ?)`, fmt.Sprint("r", i), now, now, o); err != nil {
			t.Fatal(err)
		}
	}
	status, body := call(t, app, "GET", "/stats", nil)
	if status != 200 {
		t.Fatalf("GET /stats trả %d: %s", status, body)
	}
	var out struct {
		OK       int64 `json:"ok_requests"`
		Canceled int64 `json:"canceled_requests"`
		Failed   int64 `json:"failed_requests"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.OK != 3 || out.Canceled != 1 || out.Failed != 1 {
		t.Fatalf("thống kê %+v, muốn 3 thành công, 1 stream canceled, 1 thất bại", out)
	}
}

// TestThongKeUserNapTruPhanDaThuLai: gõ nhầm số tiền rồi trừ lại thì "User nạp"
// phải khớp với tiền thật đã vào ví, không giữ khoản đã thu về.
func TestThongKeUserNapTruPhanDaThuLai(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	for _, micro := range []int64{1000_000_000, -1000_000_000, 100_000_000} {
		if status, body := call(t, app, "POST", "/users/recharge",
			[]byte(fmt.Sprintf(`{"user_id":"u1","amount":%d}`, micro))); status != 200 {
			t.Fatalf("nạp %d trả %d: %s", micro, status, body)
		}
	}
	status, body := call(t, app, "GET", "/stats", nil)
	if status != 200 {
		t.Fatalf("GET /stats trả %d: %s", status, body)
	}
	var out struct {
		Revenue int64 `json:"revenue_micro"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.Revenue != 100_000_000 {
		t.Fatalf("user nạp = %d micro, muốn 100000000", out.Revenue)
	}
}
