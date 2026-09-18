// Package web giữ các trang nhúng sẵn: trang quản trị và lớp hàm dùng chung.
//
// Một tệp HTML, không khung, không thư viện ngoài. Trang được phục vụ từ chính
// tiến trình plugin nên nó không tải được gì từ mạng, và một thư viện ngoài sẽ
// chỉ là một ô trống trên màn hình của người vận hành.
//
// Hai thứ được thay vào lúc phục vụ chứ không viết trong HTML: bảng dịch mã lỗi
// và lớp hàm dùng chung. Bản trước có hai bảng dịch và hai bộ hàm định dạng
// viết tay, và chúng lệch nhau, nên cùng một request hiện hai con số tiền khác
// nhau ở hai màn hình.
package web

import (
	_ "embed"
	"regexp"
	"strings"
	"sync"

	"github.com/nguyenha935/manager-key-pro/internal/config"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/webshared"
)

//go:embed admin.html
var adminTemplate string

const (
	// errCodesPlaceholder là chỗ bảng dịch được thay vào.
	//
	// Nó gồm CẢ cặp ngoặc rỗng ngay sau khối chú thích, không chỉ khối chú
	// thích. Nhờ vậy tệp gốc vẫn là JavaScript hợp lệ (một đối tượng rỗng) khi
	// mở thẳng bằng trình duyệt, mà bản đã thay cũng hợp lệ. Thay mỗi khối chú
	// thích sẽ để lại cặp ngoặc rỗng đứng ngay sau khối JSON vừa chèn.
	errCodesPlaceholder = "/*__ERRCODES__*/{}"
	// sharedPlaceholder là chỗ lớp hàm dùng chung được thay vào.
	sharedPlaceholder = "/*__SHARED__*/"
	// verPlaceholder là chỗ phiên bản plugin được thay vào.
	//
	// Nó gồm CẢ chuỗi dự phòng ngay sau khối chú thích, cùng lý do như bảng mã
	// lỗi: tệp gốc mở thẳng bằng trình duyệt vẫn là JavaScript hợp lệ, và bản
	// đã thay cũng vậy.
	//
	// Thay lúc phục vụ chứ không để trang hỏi máy chủ: một lượt hỏi thêm nghĩa
	// là nhãn hiện sai vài trăm mili giây rồi mới nhảy sang số đúng.
	verPlaceholder = "/*__VERSION__*/'0.0.0-dev'"
	// bgPlaceholder là chỗ khối CSS của ảnh nền được thay vào.
	//
	// Nó nằm trong khối style chứ không do trang tự đặt sau khi hỏi máy chủ:
	// một lượt hỏi thêm nghĩa là trang hiện nền cũ vài trăm mili giây rồi mới
	// nhảy sang nền mới, và cú nhảy ấy nhìn như một lỗi.
	bgPlaceholder = "/*__BGSTYLE__*/"
)

var (
	sharedOnce sync.Once
	sharedJS   string

	adminOnce sync.Once
	adminPage []byte
)

// SharedJS trả lớp hàm dùng chung. Thân nó đã chuyển sang gói webshared vì
// luật bậc phụ thuộc: cổng người dùng ở bậc 3 không nhập được gói này ở bậc 5.
func SharedJS() string { return webshared.JS() }

// sharedCSSPlaceholder là chỗ khối CSS dùng chung được thay vào.
const sharedCSSPlaceholder = "/*__SHAREDCSS__*/"

// AdminHTML trả trang quản trị đã nhúng hai phần là hằng số của bản dựng.
//
// Phép thay chạy một lần: cả hai phần không đổi lúc chạy, nên dựng lại trang ở
// mỗi lần mở chỉ tốn việc mà không đổi kết quả.
func AdminHTML() []byte {
	adminOnce.Do(func() {
		page := strings.Replace(adminTemplate, sharedPlaceholder, SharedJS(), 1)
		page = strings.Replace(page, sharedCSSPlaceholder, webshared.CSS(), 1)
		page = strings.Replace(page, errCodesPlaceholder, string(outcome.LabelsJSON()), 1)
		page = strings.Replace(page, verPlaceholder, "'"+config.Version+"'", 1)
		adminPage = []byte(page)
	})
	return adminPage
}

// AdminHTMLWithBackground là AdminHTML cộng khối CSS của ảnh nền.
//
// Phần này KHÔNG đệm được cùng phần trên: nó là cài đặt người vận hành đổi
// được lúc đang chạy, và một bản đệm sẽ giữ cái nền cũ tới lần khởi động sau.
func AdminHTMLWithBackground(style string) []byte {
	return []byte(strings.Replace(string(AdminHTML()), bgPlaceholder, style, 1))
}

// APIPaths trả mọi đường dẫn API mà trang quản trị gọi tới.
//
// Nó xuất ra để một phép kiểm ở tầng cao hơn đối chiếu được với bảng tuyến
// thật. Bản trước có bốn tuyến giao diện gọi mà máy chủ không đăng ký, nên bốn
// thao tác trên màn hình lặng lẽ trả về không tìm thấy suốt nhiều tháng.
func APIPaths() []string {
	re := regexp.MustCompile(`api(?:Get|Post|Delete|Put)?\(\s*(?:'(?:GET|POST|PUT|DELETE)',\s*)?['"` + "`" + `]([^'"` + "`" + `?]+)`)
	seen := map[string]bool{}
	var out []string
	for _, m := range re.FindAllStringSubmatch(adminTemplate, -1) {
		path := m[1]
		// Vài lời gọi ghép đường dẫn từ biến; chúng không bắt đầu bằng gạch chéo
		// và phép canh này không nói được gì về chúng.
		if !strings.HasPrefix(path, "/") {
			continue
		}
		if !seen[path] {
			seen[path] = true
			out = append(out, path)
		}
	}
	return out
}
