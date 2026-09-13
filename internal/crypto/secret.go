package crypto

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// SecretBytes là độ dài khoá AES-256 yêu cầu.
const SecretBytes = 32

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
