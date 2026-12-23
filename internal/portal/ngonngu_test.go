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
