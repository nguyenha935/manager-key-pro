package api

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
)

func giữNgônNgữ(t *testing.T) {
	cũ := ngonngu.Chung()
	t.Cleanup(func() { ngonngu.Đặt(cũ) })
}

// TestNgonNguMacDinh: bản cài mới dùng tiếng Anh, hệ đã có khách giữ tiếng Việt, và lựa chọn
// đã ghi thì không lần khởi động nào đè lên.
func TestNgonNguMacDinh(t *testing.T) {
	giữNgônNgữ(t)
	mới := newTestApp(t)
	if _, err := mới.DB.SQL().Exec(`DELETE FROM keys; DELETE FROM users;`); err != nil {
		t.Fatal(err)
	}
	if err := ÁpNgônNgữ(mới.DB); err != nil || ngonngu.Chung() != ngonngu.Anh {
		t.Fatalf("bản cài mới: %q, lỗi %v", ngonngu.Chung(), err)
	}
	đangChạy := newTestApp(t)
	if _, err := account.Create(đangChạy.DB, account.CreateUserInput{Username: "cu", PasswordHash: "x"}); err != nil {
		t.Fatal(err)
	}
	if err := ÁpNgônNgữ(đangChạy.DB); err != nil || ngonngu.Chung() != ngonngu.Việt {
		t.Fatalf("hệ đã có khách: %q, lỗi %v", ngonngu.Chung(), err)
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

// TestHaiBanTrangQuanTri: mỗi thứ tiếng một tệp tĩnh, và câu lỗi đi theo trang đang hỏi.
func TestHaiBanTrangQuanTri(t *testing.T) {
	app := newTestApp(t)
	_, anh := call(t, app, "GET", "/index.html", nil)
	_, việt := call(t, app, "GET", "/vi.html", nil)
	if !bytes.Contains(anh, []byte(`<html lang="en"`)) || !bytes.Contains(việt, []byte(`<html lang="vi"`)) {
		t.Error("hai tệp trang không đúng thứ tiếng của nó")
	}
	_, lỗiAnh := call(t, app, "GET", "/keys/log?lang=en", nil)
	_, lỗiViệt := call(t, app, "GET", "/keys/log", nil)
	if !strings.Contains(string(lỗiViệt), "không có tuyến") || bytes.Equal(lỗiAnh, lỗiViệt) {
		t.Errorf("câu lỗi: anh %s, việt %s", lỗiAnh, lỗiViệt)
	}
}
