package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// SỬA GÓI: chỉ đổi phần trưng bày thì lưu tại chỗ; đổi nội dung thì sinh gói
// mới và gói cũ ngừng bán (người vận hành chốt 2026-10-05). Máy chủ tự so để quyết, nên
// bộ kiểm canh ở tầng tuyến, nơi quyết định ấy được đưa ra.

type góiTrảVề struct {
	Replaced bool `json:"replaced"`
	Package  struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Visible   bool   `json:"visible"`
		RetiredAt int64  `json:"retired_at"`
	} `json:"package"`
}

func gọiGói(t *testing.T, app *App, path, thân string) (int, góiTrảVề, []byte) {
	t.Helper()
	status, body := call(t, app, "POST", path, []byte(thân))
	var out góiTrảVề
	if status == http.StatusOK {
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatalf("đọc trả lời %s: %v (%s)", path, err, body)
		}
	}
	return status, out, body
}

func đếmGói(t *testing.T, app *App) int {
	t.Helper()
	var n int
	if err := app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM packages`).Scan(&n); err != nil {
		t.Fatalf("đếm gói: %v", err)
	}
	return n
}

const thânMint = `"description":"gói thử","price_credit":0,"duration_days":3,"rpm":60,` +
	`"windows":[{"dimension":"credit","total_amount":50000000,"window_hours":24}]`

func TestSuaGoiTaiChoKhongSinhGoiMoi(t *testing.T) {
	app := newTestApp(t)
	status, tạo, body := gọiGói(t, app, "/packages", `{"name":"Mint","visible":true,`+thânMint+`}`)
	if status != http.StatusOK {
		t.Fatalf("tạo gói trả %d: %s", status, body)
	}
	id := tạo.Package.ID

	// Tắt hiển thị, đổi tên, khai điều kiện bán: cùng nội dung nên lưu tại chỗ.
	status, sửa, body := gọiGói(t, app, "/packages/update",
		`{"id":"`+id+`","name":"Mint 50$","visible":false,"stock_total":10,`+thânMint+`}`)
	if status != http.StatusOK {
		t.Fatalf("sửa phần trưng bày trả %d: %s", status, body)
	}
	if sửa.Replaced || sửa.Package.ID != id || sửa.Package.Name != "Mint 50$" || sửa.Package.Visible {
		t.Fatalf("sửa phần trưng bày mà replaced=%v, mã %q (gốc %q), tên %q, hiện %v",
			sửa.Replaced, sửa.Package.ID, id, sửa.Package.Name, sửa.Package.Visible)
	}
	if n := đếmGói(t, app); n != 1 {
		t.Fatalf("sửa phần trưng bày mà danh mục có %d gói, mong 1", n)
	}

	// Đổi giá là đổi nội dung: gói mới, gói cũ ngừng bán.
	giáMới := `"description":"gói thử","price_credit":1000000,"duration_days":3,"rpm":60,` +
		`"windows":[{"dimension":"credit","total_amount":50000000,"window_hours":24}]`
	status, mới, body := gọiGói(t, app, "/packages/update",
		`{"id":"`+id+`","name":"Mint 50$","visible":true,`+giáMới+`}`)
	if status != http.StatusOK {
		t.Fatalf("đổi giá trả %d: %s", status, body)
	}
	if !mới.Replaced || mới.Package.ID == id {
		t.Fatalf("đổi giá mà replaced=%v, mã %q (gốc %q)", mới.Replaced, mới.Package.ID, id)
	}
	var retired int64
	if err := app.DB.SQL().QueryRow(`SELECT retired_at FROM packages WHERE id = ?`, id).Scan(&retired); err != nil {
		t.Fatalf("đọc gói cũ: %v", err)
	}
	if retired == 0 {
		t.Fatal("đổi giá sinh gói mới mà gói cũ vẫn đang bán")
	}

	// Gói đã ngừng bán thì không sửa tại chỗ được, và không ghi gì.
	status, _, _ = gọiGói(t, app, "/packages/update",
		`{"id":"`+id+`","name":"Mint 50$","visible":true,"stock_total":10,`+thânMint+`}`)
	if status != http.StatusBadRequest {
		t.Fatalf("sửa tại chỗ gói đã ngừng bán trả %d, mong 400", status)
	}
	var visible int
	if err := app.DB.SQL().QueryRow(`SELECT visible FROM packages WHERE id = ?`, id).Scan(&visible); err != nil {
		t.Fatalf("đọc gói cũ: %v", err)
	}
	if visible != 0 {
		t.Fatal("gói đã ngừng bán bị bật hiển thị trở lại")
	}
}

// TestDoiHanDungGoiChuKyQuaTuyen: đúng thao tác người vận hành làm ngày 2026-10-05 — dời
// hạn một gói đặt lại theo chu kỳ — trước đây trả "không tìm thấy".
func TestDoiHanDungGoiChuKyQuaTuyen(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	now := store.Now()
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO key_packages (id, key_id, user_id, group_id, group_priority, quota_mode,
			dimension, total_amount, used_amount, window_hours, cycle_start, cycle_end,
			valid_until, status, created_at, updated_at)
		VALUES ('kpc','k1','u1','grpc',100,'rolling','credit',50,0,24,?,?,-1,'active',?,?)`,
		now, now+24*3600*1000, now, now); err != nil {
		t.Fatalf("gắn gói chu kỳ: %v", err)
	}
	hạn := now + 3*dayMs
	status, body := call(t, app, "POST", "/keys/packages/deadline",
		[]byte(`{"key_id":"k1","group_id":"grpc","valid_until":`+strconv.FormatInt(hạn, 10)+`}`))
	if status != http.StatusOK {
		t.Fatalf("dời hạn gói chu kỳ trả %d: %s", status, body)
	}
	var got int64
	if err := app.DB.SQL().QueryRow(`SELECT valid_until FROM key_packages WHERE id = 'kpc'`).Scan(&got); err != nil {
		t.Fatalf("đọc lại hạn: %v", err)
	}
	if got != hạn {
		t.Fatalf("hạn dùng = %d, mong %d", got, hạn)
	}
	if status, _ = call(t, app, "POST", "/keys/packages/deadline",
		[]byte(`{"key_id":"k1","group_id":"grp-lạ","valid_until":0}`)); status != http.StatusNotFound {
		t.Fatalf("gói không có trên key trả %d, mong 404", status)
	}
	// Tuyến dời hạn theo dòng đã bỏ: hạn dùng là của cả gói.
	if status, _ = call(t, app, "POST", "/keys/packages/update",
		[]byte(`{"id":"kpc","action":"extend","valid_until":0}`)); status != http.StatusBadRequest {
		t.Fatalf("action extend theo dòng trả %d, mong 400", status)
	}
}
