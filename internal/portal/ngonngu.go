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

// ngônNgữCủa là thứ tiếng của một lượt mở trang: lựa chọn của khách, rồi tới cài đặt chung.
func ngônNgữCủa(r *http.Request) string {
	if c, err := r.Cookie(cookieNgữ); err == nil && c.Value != "" {
		return ngonngu.ChuẩnHoá(c.Value)
	}
	return ngonngu.Chung()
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
