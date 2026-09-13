package core

import (
	"github.com/nguyenha935/manager-key-pro/internal/config"
	"github.com/nguyenha935/manager-key-pro/internal/plugin"
)

// pluginRegistration dựng bản khai năng lực gửi cho máy chủ.
//
// Bản khai nằm ở gói cổng ABI chứ không ở đây, và đó là điều bắt buộc chứ
// không phải sở thích: kịch bản dựng thư viện đọc số phiên bản lược đồ bằng
// biểu thức chính quy TRÊN VĂN BẢN của tệp đó. Một bản sao thứ hai ở gói này
// sẽ làm bản kê khai ghi một số còn envelope gửi đi mang một số khác, và không
// ai nhìn thấy độ lệch.
//
// Phần mô tả trường cấu hình phải đi kèm: nó là thứ dựng nên trình soạn cấu
// hình trên bảng điều khiển của máy chủ. Thiếu nó thì người vận hành mất luôn
// màn hình đó.
func pluginRegistration() ([]byte, error) {
	return plugin.RegistrationEnvelope(config.RegistrationMetadata())
}
