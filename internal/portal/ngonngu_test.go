package portal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
)

// TestNgonNguCuaKhach: lựa chọn của khách thắng cài đặt chung, cho cả trang lẫn câu lỗi.
func TestNgonNguCuaKhach(t *testing.T) {
	cũ := ngonngu.Chung()
	t.Cleanup(func() { ngonngu.Đặt(cũ) })
	s := newHarness(t).server
	hỏi := func(đường, cookie string) string {
		r := httptest.NewRequest(http.MethodGet, đường, nil)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: cookieNgữ, Value: cookie})
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, r)
		return rec.Body.String()
	}
	for _, ca := range []struct{ chung, cookie, lang, lỗi string }{
		{"vi", "", "vi", "chưa đăng nhập"},
		{"en", "", "en", "not signed in"},
		{"vi", "en", "en", "not signed in"},
		{"en", "vi", "vi", "chưa đăng nhập"},
	} {
		ngonngu.Đặt(ca.chung)
		if trang := hỏi("/", ca.cookie); !strings.Contains(trang, `<html lang="`+ca.lang+`"`) {
			t.Errorf("chung %s, khách chọn %q: trang không phải %s", ca.chung, ca.cookie, ca.lang)
		}
		if lỗi := hỏi("/me", ca.cookie); !strings.Contains(lỗi, ca.lỗi) {
			t.Errorf("chung %s, khách chọn %q: câu lỗi %s", ca.chung, ca.cookie, lỗi)
		}
	}
}

// TestTheoMayCuaKhach: bật thì khách chưa chọn thấy thứ tiếng của máy mình, tiếng lạ thì về mặc
// định; lựa chọn của khách luôn thắng; tắt thì tiêu đề của trình duyệt không có tác dụng.
func TestTheoMayCuaKhach(t *testing.T) {
	cũ := ngonngu.Chung()
	t.Cleanup(func() { ngonngu.Đặt(cũ) })
	ngonngu.Đặt(ngonngu.Việt)
	s := newHarness(t).server
	for _, ca := range []struct{ bật, máy, cookie, muốn string }{
		{"true", "zh-TW,zh;q=0.9,en;q=0.8", "", ngonngu.TrungPhồn},
		{"true", "ru-RU,ru;q=0.9,zh-CN;q=0.5", "", ngonngu.TrungGiản},
		{"true", "ru", "", ngonngu.Việt},
		{"true", "", "", ngonngu.Việt},
		{"true", "zh-CN", "en", ngonngu.Anh},
		{"true", "zh-CN", "gi-do", ngonngu.TrungGiản},
		{"false", "zh-CN", "", ngonngu.Việt},
	} {
		if _, err := s.db.SQL().Exec(`INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, CàiĐặtNgữTheoMáy, ca.bật); err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.Header.Set("Accept-Language", ca.máy)
		if ca.cookie != "" {
			r.AddCookie(&http.Cookie{Name: cookieNgữ, Value: ca.cookie})
		}
		if ra := s.ngônNgữCủa(r); ra != ca.muốn {
			t.Errorf("%+v: ra %s", ca, ra)
		}
	}
}
