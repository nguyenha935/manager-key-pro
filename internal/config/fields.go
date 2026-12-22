package config

// Version là phiên bản của plugin, và là NƠI DUY NHẤT khai con số ấy.
//
// Panel CPA đọc nó qua metadata đăng ký, còn trang quản trị nhận nó qua phép
// thay chỗ trống lúc phục vụ. Bản trước để trang tự gõ cứng "v1", nên mã nguồn
// khai 0.5.0 mà trang vẽ v1 và không phép kiểm nào thấy.
//
// Đổi ở đây thì phải đổi kèm hai chỗ NGOÀI kho: tag của kho, và trường
// "version" của mục manager-key-pro trong registry.json ở kho
// nguyenha935/cliproxy-plugins.
const Version = "1.3.0"

// RegistrationMetadata trả về khối metadata cho plugin.register.
// ConfigFields là thứ điều khiển trình soạn cấu hình trực quan của panel, nên
// mỗi Name ở đây phải trùng đúng khoá YAML trong Config.
func RegistrationMetadata() map[string]any {
	return map[string]any{
		"Name":             "Manager Key Pro",
		"Version":          Version,
		"Author":           "nguyenha935",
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
		// thẳng, và đó cũng là đường Kiro dùng.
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
				"Description": "Thứ tự ưu tiên auth. Số nhỏ hơn = chạy trước.",
			},
			{
				"Name":        "db_path",
				"Type":        "string",
				"Description": "Đường dẫn tệp dữ liệu SQLite. Để trống = mkp.db cạnh config.yaml của CPA (tự tìm). Đổi chỗ này cần khởi động lại CPA; thư mục cha được tạo nếu chưa có.",
			},
			{
				"Name":        "encryption_key",
				"Type":        "string",
				"Description": "Khóa AES-256 để reveal key. 64 ký tự hex, hoặc env:TÊN_BIẾN. BẮT BUỘC đặt trước khi dùng thật.",
			},
			{
				"Name":        "log_mode",
				"Type":        "enum",
				"EnumValues":  []string{"standard", "full", "error_only"},
				"Description": "Chế độ log. standard = mặc định, full = ghi context debug, error_only = chỉ log lỗi.",
			},
			{
				"Name":        "portal_listen",
				"Type":        "string",
				"Description": "Địa chỉ listener cho trang người dùng. Mặc định 127.0.0.1:8788: chỉ vào được từ chính máy, qua reverse proxy hoặc tunnel. Đặt :8788 để nghe mọi interface, cần khi CPA chạy trong Docker hoặc khách vào thẳng bằng IP trong mạng nội bộ.",
			},
			{
				"Name":        "portal_path",
				"Type":        "string",
				"Description": "Đường dẫn của trang người dùng. Mặc định /user — mọi tầng (kiểm tra key, dashboard user, chi tiết key) đều nằm TRONG đường dẫn này, không tách trang riêng.",
			},
			{
				"Name":        "portal_public_url",
				"Type":        "string",
				"Description": "URL công khai người dùng truy cập thật, VD https://api.example.com. Dùng để dựng link trang user và link giới thiệu. Để trống = tự suy ra từ tunnel (nếu bật) hoặc từ portal_listen.",
			},
			{
				"Name":        "portal_base_url",
				"Type":        "string",
				"Description": "Tên cũ của portal_public_url, giữ để cấu hình cũ không vỡ. Nếu đã đặt portal_public_url thì trường này bị bỏ qua.",
			},
			{
				"Name":        "tunnel_mode",
				"Type":        "enum",
				"EnumValues":  []string{"off", "quick", "named"},
				"Description": "Cách để trang người dùng có URL công khai. off = dùng thẳng địa chỉ listener (xấu nhưng chạy). quick = plugin tự chạy cloudflared (phải có sẵn trên máy) tạo tunnel tạm, chỉ cho trang người dùng, địa chỉ đổi mỗi lần bật lại. named = tên miền của người vận hành (Cloudflare Tunnel có tên hoặc reverse proxy), điền portal_public_url. Hướng dẫn và mẫu cấu hình ở Hệ thống · Trang người dùng.",
			},
			{
				"Name":        "tunnel_binary",
				"Type":        "string",
				"Description": "Đường dẫn cloudflared cho tunnel_mode=quick. Mặc định tìm 'cloudflared' trong PATH.",
			},
			{
				"Name":        "registration_open",
				"Type":        "boolean",
				"Description": "Cho phép người dùng tự đăng ký qua portal. Tắt = chỉ admin tạo được user.",
			},
			{
				"Name":        "require_approval",
				"Type":        "boolean",
				"Description": "User mới đăng ký phải chờ admin duyệt trước khi dùng được.",
			},
			{
				"Name":        "min_password_len",
				"Type":        "integer",
				"Description": "Độ dài tối thiểu của mật khẩu khi đăng ký. Mặc định 8.",
			},
			{
				"Name":        "login_lock_after",
				"Type":        "integer",
				"Description": "Số lần đăng nhập sai liên tiếp trước khi khóa tài khoản. Mặc định 5.",
			},
			{
				"Name":        "session_ttl_days",
				"Type":        "integer",
				"Description": "Số ngày session người dùng còn hiệu lực. Mặc định 14.",
			},
			{
				"Name":        "telegram_bot_token",
				"Type":        "string",
				"Description": "Bot token Telegram cho nút đăng nhập (plugin tự đặt webhook của bot) và webhook nạp ví. Để trống = tắt Telegram.",
			},
			{
				"Name":        "telegram_webhook_secret",
				"Type":        "string",
				"Description": "Secret chung cho webhook nạp ví Telegram (header X-Webhook-Secret).",
			},
			{
				"Name":        "cpa_config_path",
				"Type":        "string",
				"Description": "Đường dẫn config.yaml của CPA (chỉ đọc). Để trống = tự tìm đúng tệp CPA đang dùng: cờ -config, chế độ lưu trữ, hoặc thư mục làm việc. Trang quản trị (Hệ thống · Đường dẫn) cũng đặt được và thắng giá trị ở đây.",
			},
		},
	}
}
