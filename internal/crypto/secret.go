package crypto

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// SecretBytes là độ dài khoá AES-256 yêu cầu.
const SecretBytes = 32

// Hai lỗi của khoá mã hoá. Câu chữ đi thẳng ra trang quản trị, nên nói luôn việc
// phải làm: người gặp nó thường là người vừa cài xong và chưa đọc tài liệu.
var (
	// ErrSecret: chưa đặt khoá, hoặc khoá đặt sai dạng.
	ErrSecret = errors.New("chưa có khoá mã hoá dùng được. Đặt encryption_key (64 ký tự hex, tạo bằng lệnh openssl rand -hex 32) trong cấu hình plugin manager-key-pro của CPA rồi khởi động lại CPA. Khai env:TÊN thì biến ấy phải đặt cho dịch vụ hoặc container chạy CPA")
	// ErrSecretMismatch: khoá đúng dạng nhưng không giải được bản mã.
	ErrSecretMismatch = errors.New("khoá mã hoá đang dùng không giải được dữ liệu đã lưu. Đặt lại đúng encryption_key đã dùng lúc tạo rồi khởi động lại CPA")
)

// ParseSecret đổi khoá mã hoá từ dạng người viết trong cấu hình sang 32 byte.
//
// Ba dạng được nhận vì ba nơi viết khác nhau: tệp cấu hình của máy chủ ghi 64
// ký tự hex, một số hướng dẫn ghi base64, và một khoá dán tay có thể đúng 32 ký
// tự thô.
//
// Hàm này tồn tại vì phép đổi đó từng bị bỏ sót ở lớp nối dây: khoá 64 ký tự hex
// được đưa thẳng vào dưới dạng 64 byte, và phép mã hoá từ chối mọi độ dài khác
// 32. Hậu quả trên bản chạy thật là tạo key và lộ lại key đều hỏng, trong khi
// công cụ dòng lệnh vẫn chạy được vì nó tự giải đúng. Giờ chỉ còn MỘT phép đổi,
// và mọi nơi gọi nó.
func ParseSecret(raw string) ([]byte, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, fmt.Errorf("khoá mã hoá rỗng")
	}
	if decoded, err := hex.DecodeString(raw); err == nil && len(decoded) == SecretBytes {
		return decoded, nil
	}
	if decoded, err := base64.StdEncoding.DecodeString(raw); err == nil && len(decoded) == SecretBytes {
		return decoded, nil
	}
	if len(raw) == SecretBytes {
		return []byte(raw), nil
	}
	// KHÔNG in giá trị khoá ra thông điệp lỗi: thông điệp đó đi vào nhật ký.
	return nil, fmt.Errorf("khoá mã hoá không phải %d byte dưới dạng hex, base64 hay thô (độ dài nhận được %d ký tự)",
		SecretBytes, len(raw))
}
