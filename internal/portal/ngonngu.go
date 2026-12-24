package portal

import (
	"net/http"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
)

const (
	// cookieNgữ là thứ tiếng khách tự chọn trên trang. Trang ghi, máy chủ chỉ đọc.
	cookieNgữ = "mkp_ngu"
	// tiêuĐềNgữ vừa nói với trình duyệt câu trả lời viết bằng tiếng gì, vừa là chỗ
	// writeJSON biết có phải dịch hay không.
	tiêuĐềNgữ = "Content-Language"
)

// CàiĐặtNgữTheoMáy là khoá trong bảng settings: khách chưa tự chọn thì trang theo ngôn ngữ
// máy của khách. Tắt, hay máy dùng thứ tiếng MKP không có, thì theo cài đặt chung.
const CàiĐặtNgữTheoMáy = "portal_language_auto"

// ngônNgữCủa là thứ tiếng của một lượt mở trang.
func (s *Server) ngônNgữCủa(r *http.Request) string {
	if c, err := r.Cookie(cookieNgữ); err == nil {
		if ngữ, có := ngonngu.Nhận(c.Value); có {
			return ngữ
		}
	}
	if s.settingBool(CàiĐặtNgữTheoMáy) {
		if ngữ, có := ngữCủaMáy(r.Header.Get("Accept-Language")); có {
			return ngữ
		}
	}
	return ngonngu.Chung()
}

// ngữCủaMáy lấy thứ tiếng đứng trước nhất mà MKP có. Trình duyệt xếp sẵn theo thứ tự ưu tiên
// giảm dần nên không cần đọc q.
func ngữCủaMáy(tiêuĐề string) (string, bool) {
	for _, mục := range strings.Split(tiêuĐề, ",") {
		mã, _, _ := strings.Cut(mục, ";")
		if ngữ, có := ngonngu.Nhận(mã); có {
			return ngữ, true
		}
	}
	return "", false
}

// đườngCủaTrang nói một đường dẫn có phải của trang người dùng không. Còn lại là API plugin
// tự phục vụ, mà câu lỗi của chúng đi theo thứ tiếng chung.
func (s *Server) đườngCủaTrang(r *http.Request) bool {
	for _, đầu := range []string{"/v1/embeddings", "/v1/rerank", "/v2/rerank", "/v1/systemone", "/ws/"} {
		if strings.HasPrefix(r.URL.Path, đầu) {
			return false
		}
	}
	return true
}
