package api

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
	"github.com/nguyenha935/manager-key-pro/internal/portal"
)

func giữNgônNgữ(t *testing.T) {
	cũ := ngonngu.Chung()
	t.Cleanup(func() { ngonngu.Đặt(cũ) })
}

func càiĐặt(t *testing.T, app *App, khoá string) string {
	t.Helper()
	tất, err := readSettings(app)
	if err != nil {
		t.Fatal(err)
	}
	return tất[khoá]
}

// TestNgonNguMacDinh: bản cài mới để ngỏ cho trang quản trị ghi ngôn ngữ của CPA và cho trang
// khách theo máy của khách, hệ đã có khách giữ tiếng Việt, và lựa chọn đã ghi thì không lần
// khởi động nào đè lên.
func TestNgonNguMacDinh(t *testing.T) {
	giữNgônNgữ(t)
	mới := newTestApp(t)
	if _, err := mới.DB.SQL().Exec(`DELETE FROM keys; DELETE FROM users;`); err != nil {
		t.Fatal(err)
	}
	if err := ÁpNgônNgữ(mới.DB); err != nil || ngonngu.Chung() != ngonngu.Anh {
		t.Fatalf("bản cài mới: %q, lỗi %v", ngonngu.Chung(), err)
	}
	if đã := ngônNgữĐãChọn(mới.DB); đã != "" || càiĐặt(t, mới, portal.CàiĐặtNgữTheoMáy) != "true" {
		t.Errorf("bản cài mới phải để ngỏ ngôn ngữ và theo máy của khách, đang là %q", đã)
	}
	if status, body := call(t, mới, "POST", "/settings", []byte(`{"`+ngonngu.CàiĐặt+`":"zh-TW"}`)); status != 200 {
		t.Fatalf("ghi ngôn ngữ của CPA trả %d: %s", status, body)
	}
	if _, err := account.Create(mới.DB, account.CreateUserInput{Username: "moi", PasswordHash: "x"}); err != nil {
		t.Fatal(err)
	}
	if err := ÁpNgônNgữ(mới.DB); err != nil || ngonngu.Chung() != ngonngu.TrungPhồn {
		t.Errorf("khởi động lại sau khi có khách đầu tiên: %q, lỗi %v", ngonngu.Chung(), err)
	}
	đangChạy := newTestApp(t)
	if _, err := account.Create(đangChạy.DB, account.CreateUserInput{Username: "cu", PasswordHash: "x"}); err != nil {
		t.Fatal(err)
	}
	if err := ÁpNgônNgữ(đangChạy.DB); err != nil || ngonngu.Chung() != ngonngu.Việt {
		t.Fatalf("hệ đã có khách: %q, lỗi %v", ngonngu.Chung(), err)
	}
	if ngônNgữĐãChọn(đangChạy.DB) != ngonngu.Việt || càiĐặt(t, đangChạy, portal.CàiĐặtNgữTheoMáy) != "" {
		t.Error("hệ đã có khách mà trang khách bị đổi sang theo máy")
	}
	if status, body := call(t, đangChạy, "POST", "/settings", []byte(`{"`+ngonngu.CàiĐặt+`":"en"}`)); status != 200 {
		t.Fatalf("đổi ngôn ngữ trả %d: %s", status, body)
	}
	if ngonngu.Chung() != ngonngu.Anh {
		t.Error("lưu cài đặt mà ngôn ngữ chung chưa đổi")
	}
	ngonngu.Đặt(ngonngu.Việt)
	if err := ÁpNgônNgữ(đangChạy.DB); err != nil || ngonngu.Chung() != ngonngu.Anh {
		t.Errorf("khởi động lại không giữ lựa chọn đã lưu: %q, lỗi %v", ngonngu.Chung(), err)
	}
}

// TestMoiThuTiengMotTepTrang: mỗi thứ tiếng một tệp tĩnh, CPA biết đủ các tệp ấy, và câu lỗi
// đi theo trang đang hỏi.
func TestMoiThuTiengMotTepTrang(t *testing.T) {
	app := newTestApp(t)
	khai, err := Registration()
	if err != nil {
		t.Fatal(err)
	}
	for ngữ, tệp := range map[string]string{ngonngu.Anh: "/index.html", ngonngu.Việt: "/vi.html",
		ngonngu.TrungGiản: "/zh-CN.html", ngonngu.TrungPhồn: "/zh-TW.html"} {
		if _, trang := call(t, app, "GET", tệp, nil); !bytes.Contains(trang, []byte(`<html lang="`+ngữ+`"`)) {
			t.Errorf("%s không phải trang %s", tệp, ngữ)
		}
		if !bytes.Contains(khai, []byte(routePrefix+tệp+`"`)) {
			t.Errorf("bản khai với CPA thiếu %s", tệp)
		}
	}
	_, lỗiAnh := call(t, app, "GET", "/keys/log?lang=en", nil)
	_, lỗiViệt := call(t, app, "GET", "/keys/log", nil)
	if !strings.Contains(string(lỗiViệt), "không có tuyến") || bytes.Equal(lỗiAnh, lỗiViệt) {
		t.Errorf("câu lỗi: anh %s, việt %s", lỗiAnh, lỗiViệt)
	}
}
