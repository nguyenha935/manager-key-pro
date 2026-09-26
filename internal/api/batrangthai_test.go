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
