// Package config đọc khối cấu hình mà CPA gửi kèm plugin.register.
//
// AN TOÀN: khối này mang encryption_key, khoá giải mã MỌI key khách hàng trong
// DB. Không hàm nào trong gói được in nội dung cấu hình ra log hay nhét nó vào
// chuỗi lỗi: lỗi của Parse được gọi bên trên log ra journal của systemd, journal
// nằm trên đĩa, ai đọc được journal thì đọc được khoá. Chỉ được in ĐỘ DÀI.
package config

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config là những khoá plugin đọc trong khối plugins.configs.manager-key-pro.
//
// Chỉ có những gì phải biết TRƯỚC khi mở tệp dữ liệu. Mọi cài đặt khác (đăng ký,
// Telegram, đường hầm, tên miền...) nằm trong tệp ấy và sửa ở trang quản trị. Bản
// trước khai thêm mười ba khoá không ai đọc: điền require_approval: true ở đây
// không chặn ai, và gõ sai tunnel_mode thì cả plugin không khởi động.
//
// Khoá lạ trong YAML bị bỏ qua, nên config.yaml còn mang các khoá cũ vẫn chạy.
type Config struct {
	DBPath        string `yaml:"db_path"`
	EncryptionKey string `yaml:"encryption_key"` // hex, hoặc "env:TÊN" để đọc từ biến môi trường
	// EncryptionKeyEnv là TÊN biến môi trường khai ở encryption_key, để câu báo thiếu
	// khoá nói đúng biến nào đang rỗng.
	EncryptionKeyEnv string `yaml:"-"`
	PortalListen     string `yaml:"portal_listen"` // ví dụ "127.0.0.1:8788"
	CPAConfigPath    string `yaml:"cpa_config_path"`
}

// Parse giải mã khối YAML thô CPA gửi trong plugin.register.
func Parse(raw string) (Config, error) {
	// db_path và cpa_config_path KHÔNG có mặc định ở đây: để trống nghĩa là
	// tự tìm (gói hostpath và core.resolveDBPath). Bản trước ghim cả hai vào
	// /root/cliproxyapi, tức bố cục máy của tác giả, nên một bản cài ở chỗ khác
	// không mở được tệp dữ liệu và plugin không khởi động.
	cfg := Config{
		// Mặc định để một bản cài mới chạy được khi chưa có cấu hình nào mà không
		// tự mở gì ra ngoài: cổng này là HTTP trần và nhận mật khẩu, nên chỉ nghe
		// trên chính máy, chờ reverse proxy hoặc tunnel có HTTPS đứng trước. Muốn
		// nghe mọi interface (mạng nội bộ, Docker) thì khai ":8788".
		PortalListen: "127.0.0.1:8788",
	}
	// CPA mã hoá base64 khối YAML trước khi gửi (quan sát được trong observed.jsonl
	// của bản PoC). Giải được thì dùng bản đã giải, không giải được thì coi như
	// YAML thuần, vì YAML thật gần như luôn chứa ký tự ngoài bảng chữ base64.
	data := []byte(raw)
	if decoded, errDec := base64.StdEncoding.DecodeString(strings.TrimSpace(raw)); errDec == nil && len(decoded) > 0 {
		data = decoded
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		// CHỈ IN ĐỘ DÀI. Mã cũ đính kèm 80 byte đầu của khối thô vào lỗi này, và
		// bên gọi log lỗi đó ra journal, nên một khối cấu hình đặt encryption_key
		// lên đầu là rò thẳng khoá ra đĩa.
		return cfg, fmt.Errorf("parse config yaml: %w (raw len=%d)", err, len(raw))
	}
	// Giải dạng env: cho khoá mã hoá.
	if strings.HasPrefix(cfg.EncryptionKey, "env:") {
		// Biến rỗng để lại KHOÁ RỖNG, không trả lỗi. Điều phải chặn ở đây là
		// hồi sinh một khoá dự phòng, và khoá ấy đã bị xoá khỏi tệp này. Trả
		// lỗi thì Register thất bại, plugin không bao giờ sẵn sàng, và mọi lượt
		// gọi của khách nhận not_ready 503 - xem core/handlers.go. Đổi một chỗ
		// gõ sai trong cấu hình thành một lần ngừng phục vụ toàn phần là cái
		// giá không tương xứng. Khoá không dùng được đi ra /health thành
		// secret_fault và ô tình trạng chuyển đỏ.
		cfg.EncryptionKeyEnv = strings.TrimSpace(strings.TrimPrefix(cfg.EncryptionKey, "env:"))
		cfg.EncryptionKey = os.Getenv(cfg.EncryptionKeyEnv)
	}
	// KHÔNG có khoá dự phòng, và KHÔNG từ chối khởi động vì thiếu khoá.
	//
	// Bản trước rơi về một khoá 64 hex ghi cứng ngay trong tệp này, tức một
	// khoá NẰM TRONG KHO MÃ: ai có kho mã cộng một bản sao mkp.db là giải được
	// toàn bộ key đã lưu. Hằng số ấy đã bị xoá, và ĐÓ là bản vá bảo mật.
	//
	// Phép từ chối khởi động thì đã bỏ, vì đo được nó giáng hậu quả lớn hơn lên
	// cái sai dễ mắc hơn: Parse trả lỗi -> Register thất bại -> plugin không
	// bao giờ sẵn sàng -> MỌI lượt gọi của khách nhận not_ready 503, trong khi
	// một khoá SAI chỉ làm hỏng hai tuyến. Cả ba ca (rỗng, rác, lệch) nay đi
	// cùng một đường: crypto.ParseSecret và keys.KiemKhoa ở core/app.go báo ra
	// /health thành secret_fault, ô tình trạng trên mọi trang chuyển đỏ, còn
	// hai tuyến cần khoá thì tự nói lý do.
	return cfg, nil
}
