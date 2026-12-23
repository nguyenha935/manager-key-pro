package api

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
)

// Bộ kiểm này canh hai điều của mọi đường ghi gói: thông số sai trả 400 kèm lý
// do, và một lần ghi hỏng không để lại gì.

// dòngSai là các bộ dòng hạn mức bị từ chối, kèm chữ lời báo phải có.
var dòngSai = []struct{ tên, dòng, nói string }{
	{"chu kỳ quá dài", `[{"dimension":"token","total_amount":5,"window_hours":99999}]`, "99999 giờ"},
	{"quá số dòng", `[` + strings.Repeat(`{"dimension":"token","total_amount":5,"window_hours":1},`, 12) +
		`{"dimension":"token","total_amount":5,"window_hours":1}]`, "đang có 13"},
	{"đơn vị lạ", `[{"dimension":"km","total_amount":5,"window_hours":1}]`, "đơn vị lạ"},
	{"hạn mức âm", `[{"dimension":"token","total_amount":-5,"window_hours":1}]`, "không được âm"},
}

func TestTaoGoiThongSoSaiKhongDeLaiGi(t *testing.T) {
	for _, c := range dòngSai {
		t.Run(c.tên, func(t *testing.T) {
			app := newTestApp(t)
			status, body := call(t, app, "POST", "/packages",
				[]byte(`{"name":"gói hỏng","visible":true,"windows":`+c.dòng+`}`))
			if status != http.StatusBadRequest || !strings.Contains(string(body), c.nói) {
				t.Errorf("tạo gói trả %d %s, mong 400 kèm %q", status, body, c.nói)
			}
			if n := đếmGói(t, app); n != 0 {
				t.Errorf("lần tạo bị từ chối để lại %d gói trong danh mục", n)
			}
		})
	}
}

func TestSuaGoiThongSoSaiGiuNguyenGoiCu(t *testing.T) {
	app := newTestApp(t)
	_, tạo, _ := gọiGói(t, app, "/packages", `{"name":"Mint","visible":true,`+thânMint+`}`)
	for _, c := range dòngSai {
		status, _, body := gọiGói(t, app, "/packages/update",
			`{"id":"`+tạo.Package.ID+`","name":"Mint","visible":true,"windows":`+c.dòng+`}`)
		if status != http.StatusBadRequest || !strings.Contains(string(body), c.nói) {
			t.Errorf("%s: sửa gói trả %d %s, mong 400 kèm %q", c.tên, status, body, c.nói)
		}
	}
	var đangBán int
	if err := app.DB.SQL().QueryRow(
		`SELECT COUNT(*) FROM packages WHERE visible = 1 AND retired_at = 0`).Scan(&đangBán); err != nil {
		t.Fatal(err)
	}
	if n := đếmGói(t, app); n != 1 || đangBán != 1 {
		t.Errorf("sau các lần sửa bị từ chối có %d gói, %d đang bán; mong 1 và 1", n, đangBán)
	}
}

// Thân gói sai, hay gói không có dòng hạn mức nào, là lỗi của người gọi ở cả tạo và sửa. Gói
// không dòng nào mà lọt lên quầy thì khách thấy nút Mua nhưng lần mua nào cũng hỏng.
func TestThanGoiSaiTra400(t *testing.T) {
	const dòng = `"windows":[{"dimension":"token","total_amount":5,"window_hours":24}]`
	app := newTestApp(t)
	_, tạo, _ := gọiGói(t, app, "/packages", `{"name":"Mint","visible":true,`+dòng+`}`)
	for _, c := range []struct{ tên, thân, nói string }{
		{"không khai dòng nào", `"name":"Mint"`, "ít nhất một dòng hạn mức"},
		{"danh sách dòng rỗng", `"name":"Mint","windows":[]`, "ít nhất một dòng hạn mức"},
		{"thiếu tên", dòng, "gói phải có tên"},
		{"tên toàn khoảng trắng", `"name":"  ",` + dòng, "gói phải có tên"},
		{"thiếu tên, đổi cả giá", `"price_credit":5,` + dòng, "gói phải có tên"},
		{"giá âm", `"name":"Mint","price_credit":-1,` + dòng, "giá gói không được âm"},
		{"thời hạn âm", `"name":"Mint","duration_days":-1,` + dòng, "số ngày hiệu lực không được âm"},
		{"rate limit âm", `"name":"Mint","rpm":-1,` + dòng, "rpm không được âm"},
		{"số suất âm", `"name":"Mint","stock_total":-1,` + dòng, "số suất bán không được âm"},
		{"số lượt mua mỗi người âm", `"name":"Mint","max_per_user":-1,` + dòng, "số lượt mua mỗi người không được âm"},
		{"mốc ngừng bán âm", `"name":"Mint","sell_until":-1,` + dòng, "mốc hết hạn bán không được âm"},
		{"chế độ log lạ", `"name":"Mint","log_mode":"la",` + dòng, "chế độ log không hợp lệ"},
	} {
		for _, g := range []struct{ tuyến, thân string }{
			{"/packages", `{"visible":true,` + c.thân + `}`},
			{"/packages/update", `{"id":"` + tạo.Package.ID + `","visible":true,` + c.thân + `}`},
		} {
			status, body := call(t, app, "POST", g.tuyến, []byte(g.thân))
			if status != http.StatusBadRequest || !strings.Contains(string(body), c.nói) {
				t.Errorf("%s: %s trả %d %s, mong 400 kèm %q", c.tên, g.tuyến, status, body, c.nói)
			}
		}
	}
	var đangBán int
	if err := app.DB.SQL().QueryRow(
		`SELECT COUNT(*) FROM packages WHERE id = ? AND visible = 1 AND retired_at = 0`, tạo.Package.ID).Scan(&đangBán); err != nil {
		t.Fatal(err)
	}
	if n := đếmGói(t, app); n != 1 || đangBán != 1 {
		t.Errorf("sau các lần ghi bị từ chối có %d gói, gói gốc còn bán: %d; mong 1 và 1", n, đangBán)
	}
}

// Gói cũ đã lỡ nằm trên quầy mà không có dòng nào vẫn phải ẩn đi được.
func TestGoiKhongDongNaoVanAnDuoc(t *testing.T) {
	app := newTestApp(t)
	pkg, err := plans.CreatePackage(app.DB, plans.Package{Name: "Rỗng", Visible: true})
	if err != nil {
		t.Fatal(err)
	}
	status, sửa, body := gọiGói(t, app, "/packages/update", `{"id":"`+pkg.ID+`","name":"Rỗng","visible":false,"windows":[]}`)
	if status != http.StatusOK || sửa.Replaced || sửa.Package.Visible {
		t.Fatalf("ẩn gói không dòng nào trả %d %s", status, body)
	}
}

// Cơ sở dữ liệu hỏng giữa lúc ghi tập credential: gói và các dòng đã ghi trước
// đó phải mất theo, không được nằm lại trên quầy.
func TestTaoGoiGhiHongGiuaChungKhongDeLaiGi(t *testing.T) {
	app := newTestApp(t)
	gieoCredential(t, app, mãOAuth, "codex")
	if _, err := app.DB.SQL().Exec(`CREATE TRIGGER hong BEFORE INSERT ON package_credentials
		BEGIN SELECT RAISE(ABORT, 'đĩa hỏng'); END`); err != nil {
		t.Fatal(err)
	}
	status, body := call(t, app, "POST", "/packages",
		thânGói(`[{"account_ref":"`+mụcOAuth+`","cap_dimension":"token","cap_amount":5,"cap_window_hours":0}]`))
	if status != http.StatusInternalServerError {
		t.Fatalf("ghi hỏng mà trả %d %s, mong 500", status, body)
	}
	var dòng int
	if err := app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM package_windows`).Scan(&dòng); err != nil {
		t.Fatal(err)
	}
	if n := đếmGói(t, app); n != 0 || dòng != 0 {
		t.Errorf("lần tạo hỏng để lại %d gói và %d dòng hạn mức", n, dòng)
	}
}

// Gắn gói tự đặt với thông số sai là lỗi của người gọi, ở cả hai đường quản trị:
// gắn thêm vào key có sẵn và gắn ngay lúc tạo key.
func TestGanGoiThongSoSaiTra400(t *testing.T) {
	app := newTestApp(t)
	app.Secret = bytes.Repeat([]byte{7}, 32)
	gieoKey(t, app, "k1")
	ca := append(dòngSai[:len(dòngSai):len(dòngSai)], struct{ tên, dòng, nói string }{
		"theo chu kỳ mà thiếu số giờ", `[{"dimension":"token","total_amount":5}]`, "số giờ lớn hơn 0"})
	for _, c := range ca {
		gắn := `"quota_mode":"rolling","lines":` + c.dòng
		for _, g := range []struct{ tuyến, thân string }{
			{"/keys/packages", `{"key_id":"k1",` + gắn + `}`},
			{"/keys", `{"user_id":"u-k1","name":"key mới","attach":{` + gắn + `}}`},
		} {
			status, body := call(t, app, "POST", g.tuyến, []byte(g.thân))
			if status != http.StatusBadRequest || !strings.Contains(string(body), c.nói) {
				t.Errorf("%s: %s trả %d %s, mong 400 kèm %q", c.tên, g.tuyến, status, body, c.nói)
			}
		}
	}
	var keys, dòng int
	if err := app.DB.SQL().QueryRow(`SELECT (SELECT COUNT(*) FROM keys), (SELECT COUNT(*) FROM key_packages)`).
		Scan(&keys, &dòng); err != nil {
		t.Fatal(err)
	}
	if keys != 1 || dòng != 0 {
		t.Errorf("các lần gắn bị từ chối để lại %d key và %d dòng hạn mức; mong 1 và 0", keys, dòng)
	}
}
