package config

import "github.com/nguyenha935/manager-key-pro/internal/ngonngu"

// Version là phiên bản của plugin, và là NƠI DUY NHẤT khai con số ấy.
//
// Panel CPA đọc nó qua metadata đăng ký, còn trang quản trị nhận nó qua phép
// thay chỗ trống lúc phục vụ. Bản trước để trang tự gõ cứng "v1", nên mã nguồn
// khai 0.5.0 mà trang vẽ v1 và không phép kiểm nào thấy.
//
// Đổi ở đây thì tag phát hành phải là đúng con số này: kho plugin của CPA lấy
// phiên bản từ tag của bản phát hành mới nhất.
const Version = "1.7.0"

// RegistrationMetadata trả về khối metadata cho plugin.register.
// ConfigFields là thứ điều khiển trình soạn cấu hình trực quan của panel, nên
// mỗi Name ở đây phải trùng đúng khoá YAML trong Config. enabled và priority là
// của CPA: nó tự đọc chúng, plugin thì không.
func RegistrationMetadata() map[string]any {
	khai := khaiPlugin()
	// Bản khai chỉ mang được một thứ tiếng cho mọi người dùng panel, và lúc khai thì chưa mở tệp
	// dữ liệu nên chưa biết hệ dùng thứ tiếng nào: chữ trong khung cấu hình luôn là tiếng Anh.
	for _, ô := range khai["ConfigFields"].([]map[string]any) {
		ô["Description"] = ngonngu.Dịch(ngonngu.Anh, ô["Description"].(string))
	}
	return khai
}

func khaiPlugin() map[string]any {
	return map[string]any{
		"Name":             "Manager Key Pro",
		"Version":          Version,
		"Author":           "Nguyen Thanh Ha",
		"GitHubRepository": "https://github.com/nguyenha935/manager-key-pro",
		// Panel CPA đọc trường này để vẽ logo ở mọi nơi nó nhắc tới plugin.
		// Thiếu nó thì panel vẽ một biểu tượng phích cắm chung cho mọi plugin.
		//
		// TIỀN TỐ /v0/resource, KHÔNG PHẢI ĐƯỜNG DẪN TRẦN. Đo trên bản đang
		// chạy, cùng một tệp logo dưới ba đường dẫn:
		//
		//	/plugins/manager-key-pro/brand                404
		//	/v0/management/plugins/manager-key-pro/brand  401, đòi khoá quản trị
		//	/v0/resource/plugins/manager-key-pro/brand    200 image/svg+xml
		//
		// Bản trước khai đường đầu nên panel tải ảnh hỏng và rơi về biểu tượng
		// chung. Đường /v0/management cũng không dùng được: panel vẽ logo bằng
		// một thẻ ảnh, mà thẻ ảnh không gửi được khoá quản trị. Chỉ
		// /v0/resource/plugins/<id>/ là đường máy chủ mở cho trình duyệt xem
		// thẳng.
		"Logo": "/v0/resource/plugins/manager-key-pro/brand",
		"ConfigFields": []map[string]any{
			{
				"Name":        "enabled",
				"Type":        "boolean",
				"Description": "Bật/tắt plugin Manager Key Pro.",
			},
			{
				"Name":        "priority",
				"Type":        "integer",
				"Description": "Thứ tự giữa các plugin của CPA. Số lớn hơn chạy trước.",
			},
			{
				"Name":        "db_path",
				"Type":        "string",
				"Description": "Đường dẫn tệp dữ liệu SQLite. Để trống = mkp.db cạnh config.yaml của CPA (tự tìm). Đổi chỗ này cần khởi động lại CPA; thư mục cha được tạo nếu chưa có.",
			},
			{
				"Name":        "encryption_key",
				"Type":        "string",
				"Description": "Mã hoá key của khách và khoá nhà cung cấp trong tệp dữ liệu. 64 ký tự hex, hoặc env:TÊN_BIẾN để đọc từ biến môi trường. Bắt buộc: thiếu nó thì không tạo được key. Giữ một bản sao, vì mất nó thì key đã lưu không xem lại được.",
			},
			{
				"Name":        "portal_listen",
				"Type":        "string",
				"Description": "Địa chỉ listener cho trang người dùng. Mặc định 127.0.0.1:8788: chỉ vào được từ chính máy, qua reverse proxy hoặc tunnel. Đặt :8788 để nghe mọi interface, cần khi CPA chạy trong Docker hoặc khách vào thẳng bằng IP trong mạng nội bộ.",
			},
			{
				"Name":        "cpa_config_path",
				"Type":        "string",
				"Description": "Đường dẫn config.yaml của CPA (chỉ đọc). Để trống = tự tìm đúng tệp CPA đang dùng: cờ -config, chế độ lưu trữ, hoặc thư mục làm việc. Trang quản trị (Hệ thống · Đường dẫn) cũng đặt được và thắng giá trị ở đây.",
			},
		},
	}
}
