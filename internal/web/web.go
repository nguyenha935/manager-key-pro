// Package web giữ trang quản trị TẠM của giai đoạn này.
//
// Một tệp HTML nhúng sẵn, không khung, không thư viện ngoài. Trang được phục vụ
// từ chính tiến trình plugin nên nó không tải được gì từ mạng, và một thư viện
// ngoài sẽ chỉ là một ô trống trên màn hình của người vận hành.
//
// Bảng dịch mã lỗi KHÔNG viết trong HTML. Nó lấy từ outcome.LabelsJSON và được
// thay vào chỗ dành sẵn lúc phục vụ: bản trước có hai bảng dịch viết tay lệch
// nhau, nên cùng một mã hiện hai chữ khác nhau ở hai trang.
package web

import (
	_ "embed"
	"strings"
	"sync"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
)

//go:embed admin.html
var adminTemplate string

// errCodesPlaceholder là chỗ bảng dịch được thay vào. Nó nằm trong một khối
// chú thích của JavaScript, nên tệp HTML gốc vẫn mở bằng trình duyệt được khi
// cần soi giao diện mà không chạy cả plugin.
const errCodesPlaceholder = "/*__ERRCODES__*/"

var (
	adminOnce sync.Once
	adminPage []byte
)

// AdminHTML trả trang quản trị đã nhúng bảng dịch mã lỗi.
//
// Phép thay chạy một lần: bảng dịch là hằng số của bản dựng, nên dựng lại trang
// ở mỗi lần mở chỉ tốn việc mà không đổi kết quả.
func AdminHTML() []byte {
	adminOnce.Do(func() {
		labels := outcome.LabelsJSON()
		adminPage = []byte(strings.Replace(adminTemplate, errCodesPlaceholder, string(labels), 1))
	})
	return adminPage
}
