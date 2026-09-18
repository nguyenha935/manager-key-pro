package portal

import (
	_ "embed"
	"log"
	"net/http"
	"strings"
	"sync"

	"github.com/nguyenha935/manager-key-pro/internal/brand"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/ui"
	"github.com/nguyenha935/manager-key-pro/internal/webshared"
)

//go:embed portal.html
var pageTemplate string

// Ba chỗ dành sẵn trong tệp trang.
//
// Bảng dịch mã lỗi KHÔNG viết trong HTML: nó lấy từ outcome.LabelsJSON và
// thay vào lúc phục vụ. Bản trước có hai bảng dịch viết tay, một cho trang
// quản trị và một cho trang người dùng, và chúng lệch nhau — ba mã chỉ có ở
// bảng thứ nhất nên trang người dùng in ra nguyên chuỗi tiếng Anh.
//
// Chỗ dành cho mã lỗi nằm trong một khối chú thích JavaScript, nên tệp gốc vẫn
// mở bằng trình duyệt được khi cần soi giao diện mà không chạy cả plugin.
const (
	errCodesPlaceholder = "/*__ERRCODES__*/"
	// sharedPlaceholder là chỗ lớp hàm dùng chung được thay vào.
	//
	// Bản trước KHÔNG có nó, nên trang gọi Shared.fmtVND ở màn hình Ví mà Shared
	// chưa bao giờ tồn tại. Đo trên trang đang phục vụ thật: "fmtVND" xuất hiện
	// đúng một lần — chính chỗ gọi — còn "Shared =" thì không lần nào.
	sharedPlaceholder = "/*__SHARED__*/"
	// sharedCSSPlaceholder là chỗ khối CSS dùng chung được thay vào. Cùng một
	// khối với trang quản trị, nên hai trang không lệch nhau về giao diện.
	sharedCSSPlaceholder = "/*__SHAREDCSS__*/"
	bgPlaceholder        = "/*__BGSTYLE__*/"
	basePlaceholder      = "__MKP_BASE__"
	telegramPlaceholder  = "__MKP_TELEGRAM_BOT__"
)

// settingTelegramBotUsername là TÊN con bot, khác với token của nó. Login
// Widget của Telegram nhúng theo tên, không theo token, và token thì không bao
// giờ được rời khỏi máy chủ.
const settingTelegramBotUsername = "telegram_bot_username"

var (
	pageOnce sync.Once
	pageBase string
)

// pageWithLabels thay bảng dịch vào tệp trang, đúng một lần: bảng dịch là hằng
// số của bản dựng nên dựng lại ở mỗi lần mở trang chỉ tốn việc mà không đổi
// kết quả.
func pageWithLabels() string {
	pageOnce.Do(func() {
		// Thay bằng cả CÂU LỆNH gán, không chỉ bằng khối JSON: một khối JSON
		// đặt trần vào giữa mã nguồn là câu lệnh không hợp lệ, và khi đó cả
		// trang trắng chứ không chỉ hỏng mấy cái nhãn.
		pageBase = strings.Replace(pageTemplate, errCodesPlaceholder,
			"ERR_LABELS = "+string(outcome.LabelsJSON())+";", 1)
		// Lớp hàm dùng chung thay SAU, vì chính nó cũng mang một chỗ dành cho
		// bảng dịch và webshared.JS đã thay chỗ ấy rồi. Thay trước thì phép thay
		// ở trên sẽ với vào bên trong nó.
		pageBase = strings.Replace(pageBase, sharedPlaceholder, webshared.JS(), 1)
		pageBase = strings.Replace(pageBase, sharedCSSPlaceholder, webshared.CSS(), 1)
	})
	return pageBase
}

// index phục vụ trang người dùng.
//
// Hai giá trị còn lại thay ở MỖI lần mở vì chúng là cài đặt người vận hành đổi
// được lúc đang chạy: tiền tố đường dẫn quyết định trang gọi API ở đâu, và tên
// con bot quyết định nút đăng nhập Telegram có hiện hay không.
func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	// Mọi đường dẫn không khớp tuyến nào đều rơi vào đây vì "/" là mẫu bắt
	// tất. Một đường dẫn API gõ sai phải là 404 chứ không phải trang HTML: trả
	// trang cho một lời gọi API biến một lỗi rõ ràng thành một lỗi khó hiểu.
	if r.URL.Path != "/" {
		writeErr(w, http.StatusNotFound, "không có đường dẫn "+r.URL.Path)
		return
	}
	base := MountPath(s.setting(settingPortalPath, DefaultPortalPath))
	page := strings.NewReplacer(
		basePlaceholder, base,
		telegramPlaceholder, s.setting(settingTelegramBotUsername, ""),
		// Ảnh nền là cài đặt đổi được lúc đang chạy, nên khối CSS của nó thay ở
		// MỖI lần mở trang, giống hai giá trị trên.
		bgPlaceholder, ui.StyleFor(s.setting(ui.SettingBackground, ui.DefaultBackground), base,
			ui.BackgroundVersion(s.db)),
	).Replace(pageWithLabels())

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if _, err := w.Write([]byte(page)); err != nil {
		log.Printf("[mkp] ghi trang người dùng: %v", err)
	}
}

// brandAsset phục vụ ảnh thương hiệu.
//
// Ảnh lấy từ gói brand chứ không nhúng lại ở đây: trang quản trị và trang
// người dùng phải hiện CÙNG một dấu hiệu, và nhúng hai bản là mời chúng lệch
// nhau sau lần đổi logo đầu tiên.
func (s *Server) brandAsset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	if name == "" {
		name = r.URL.Query().Get("file")
	}
	if name == "" {
		name = brand.AutoMark
	}
	data, contentType, ok := brand.Asset(name)
	if !ok {
		writeErr(w, http.StatusNotFound, "không có tệp ảnh này")
		return
	}
	w.Header().Set("Content-Type", contentType)
	// Ảnh bất biến nên đệm được lâu: thiếu dòng này trang tải lại logo ở mọi
	// lần chuyển màn hình.
	w.Header().Set("Cache-Control", "public, max-age=86400")
	if _, err := w.Write(data); err != nil {
		log.Printf("[mkp] ghi tệp ảnh thương hiệu: %v", err)
	}
}

// uiBackground phục vụ ảnh nền người vận hành tải lên.
//
// Ảnh lấy từ gói ui chứ không chép sang đây: trang quản trị và trang người
// dùng phải hiện CÙNG một cái nền, và hai bản chép là mời chúng lệch nhau.
func (s *Server) uiBackground(w http.ResponseWriter, r *http.Request) {
	asset, found, err := ui.LoadBackground(s.db)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "không đọc được ảnh nền")
		return
	}
	if !found {
		writeErr(w, http.StatusNotFound, "chưa có ảnh nền nào")
		return
	}
	w.Header().Set("Content-Type", asset.ContentType)
	// Đệm lâu là an toàn vì địa chỉ mang số hiệu bản: tải ảnh mới lên thì số
	// hiệu đổi, tức địa chỉ đổi, tức trình duyệt hỏi lại.
	w.Header().Set("Cache-Control", "public, max-age=604800, immutable")
	if _, errWrite := w.Write(asset.Bytes); errWrite != nil {
		log.Printf("[mkp] ghi ảnh nền: %v", errWrite)
	}
}
