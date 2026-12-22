package api

import (
	"bytes"
	"net/http"
	"strings"
	"testing"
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
