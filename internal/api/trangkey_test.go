package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestNapThemSoKhongTra400: nạp thêm với số 0 hay trạng thái lạ là lỗi của
// người nhập. Bản trước trả 500, tức nói với người vận hành rằng hệ đang hỏng.
func TestNapThemSoKhongTra400(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	now := store.Now()
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO key_packages (id, key_id, user_id, group_id, group_priority, quota_mode,
			dimension, total_amount, used_amount, window_hours, cycle_start, cycle_end,
			valid_until, status, created_at, updated_at)
		VALUES ('kpn','k1','u1','grpn',100,'rolling','credit',50,0,24,?,?,-1,'active',?,?)`,
		now, now+24*3600*1000, now, now); err != nil {
		t.Fatalf("gắn gói: %v", err)
	}
	for _, body := range []string{
		`{"id":"kpn","action":"replenish","amount":0}`,
		`{"id":"kpn","action":"replenish","amount":null}`,
		`{"id":"kpn","action":"status","status":"lạ"}`,
	} {
		if status, out := call(t, app, "POST", "/keys/packages/update", []byte(body)); status != http.StatusBadRequest {
			t.Fatalf("%s trả %d, mong 400: %s", body, status, out)
		}
	}
	status, out := call(t, app, "POST", "/keys/packages/update", []byte(`{"id":"kpn","action":"replenish","amount":5000000}`))
	if status != http.StatusOK {
		t.Fatalf("nạp thêm 5$ trả %d: %s", status, out)
	}
	var total int64
	if err := app.DB.SQL().QueryRow(`SELECT total_amount FROM key_packages WHERE id = 'kpn'`).Scan(&total); err != nil {
		t.Fatalf("đọc trần: %v", err)
	}
	if total != 5000050 {
		t.Fatalf("trần sau khi nạp = %d, mong 5000050", total)
	}
}

// TestDaiDangChayLocTheoKey: dải "Đang chạy" trên trang key nằm dưới chữ "Chỉ
// key này". Bản trước đếm request của mọi key.
func TestDaiDangChayLocTheoKey(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	now := store.Now()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := app.DB.SQL().Exec(q, args...); err != nil {
			t.Fatalf("dựng dữ liệu: %v", err)
		}
	}
	exec(`INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce, created_at, updated_at)
		VALUES ('k2','u1','hash2',X'00',X'00',?,?)`, now, now)
	// Key khác đang chạy một lượt, mới hơn mọi lượt của k1.
	exec(`INSERT INTO requests (request_id, key_id, user_id, started_at) VALUES ('r2','k2','u1',?)`, now+1000)

	đọc := func(path string) map[string]any {
		t.Helper()
		status, body := call(t, app, "GET", path, nil)
		if status != http.StatusOK {
			t.Fatalf("%s trả %d: %s", path, status, body)
		}
		var out struct {
			Live map[string]any `json:"live"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("đọc %s: %v", path, err)
		}
		return out.Live
	}
	k1 := đọc("/usage/analytics?range=1h&group=model&metric=request&key_id=k1")
	if k1["inflight"].(float64) != 0 || int64(k1["last_request"].(float64)) > now {
		t.Fatalf("dải của k1 lẫn lượt của k2: %+v", k1)
	}
	k2 := đọc("/usage/analytics?range=1h&group=model&metric=request&key_id=k2")
	if k2["inflight"].(float64) != 1 || int64(k2["last_request"].(float64)) != now+1000 {
		t.Fatalf("dải của k2 sai: %+v", k2)
	}
	all := đọc("/usage/live")
	if all["inflight"].(float64) != 1 || all["minute_total"].(float64) != 2 {
		t.Fatalf("dải toàn hệ phải đếm cả hai key: %+v", all)
	}
}

// TestTrangKeyKemTranCuaHaiSo: hai sổ trên trang key bị cắt ở một trần, và trần ấy
// đi kèm câu trả lời để trang nói ra được là còn dòng cũ hơn.
func TestTrangKeyKemTranCuaHaiSo(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	for i := range keyHistoryLimit + 1 {
		for _, sql := range []string{
			`INSERT INTO quota_ledger (key_package_id, key_id, action, delta, used_after, created_at) VALUES ('kp', 'k1', 'charge', 1, 1, ?)`,
			`INSERT INTO audit_log (key_id, action, created_at) VALUES ('k1', 'key.update', ?)`,
		} {
			if _, err := app.DB.SQL().Exec(sql, i); err != nil {
				t.Fatal(err)
			}
		}
	}
	status, body := call(t, app, "GET", "/keys/state?id=k1", nil)
	if status != 200 {
		t.Fatalf("GET /keys/state trả %d: %s", status, body)
	}
	var out struct {
		Limit   int               `json:"history_limit"`
		History []quotaHistoryRow `json:"quota_history"`
		Audit   []keyAuditRow     `json:"audit"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.Limit != keyHistoryLimit || len(out.History) != out.Limit || len(out.Audit) != out.Limit {
		t.Fatalf("trần %d, sổ hạn mức %d dòng, sổ thao tác %d dòng; muốn cả ba là %d",
			out.Limit, len(out.History), len(out.Audit), keyHistoryLimit)
	}
	if out.History[0].CreatedAt != keyHistoryLimit || out.Audit[0].CreatedAt != keyHistoryLimit {
		t.Fatalf("dòng đầu của hai sổ là %d và %d, muốn dòng mới nhất", out.History[0].CreatedAt, out.Audit[0].CreatedAt)
	}
}
