package account

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// telegramAuthWindow là khoảng thời gian một chữ ký đăng nhập còn dùng được.
//
// Telegram khuyến nghị chặn chữ ký cũ, vì chữ ký hợp lệ nhưng cũ nghĩa là nó
// đã nằm đâu đó một thời gian: trong lịch sử trình duyệt, trong log của một
// proxy, trong một ảnh chụp màn hình.
const telegramAuthWindow = 24 * time.Hour

// VerifyLoginWidget kiểm chữ ký của Telegram Login Widget.
//
// Cách kiểm do Telegram quy định, và từng bước đều phải giữ đúng:
//
//	khoá bí mật   = sha256(bot_token)
//	chuỗi để ký   = các cặp khoá=giá trị, BỎ khoá hash, sắp theo thứ tự chữ
//	                cái, nối bằng ký tự xuống dòng
//	chữ ký        = HMAC-SHA256(chuỗi để ký, khoá bí mật)
//
// Sắp theo thứ tự chữ cái không phải chi tiết phong cách: Telegram ký đúng thứ
// tự đó, nên sai thứ tự là mọi chữ ký đều trượt.
//
// Phép so cuối cùng dùng hmac.Equal trên byte chứ không so chuỗi, vì so chuỗi
// dừng ở byte lệch đầu tiên và thời gian dừng đó nói cho kẻ dò biết nó đã đoán
// đúng được bao nhiêu byte đầu.
func VerifyLoginWidget(botToken string, fields map[string]string) error {
	if botToken == "" {
		return fmt.Errorf("%w: thiếu bot token để kiểm chữ ký Telegram", ErrInvalidValue)
	}
	signature := fields["hash"]
	if signature == "" {
		return fmt.Errorf("%w: thiếu trường hash", ErrInvalidValue)
	}
	authDate := fields["auth_date"]
	if authDate == "" {
		return fmt.Errorf("%w: thiếu trường auth_date", ErrInvalidValue)
	}
	// auth_date của Telegram tính bằng GIÂY, không phải mili giây như mọi mốc
	// thời gian khác của hệ này. Đây là số của bên ngoài, không quy đổi.
	seconds, errParse := strconv.ParseInt(authDate, 10, 64)
	if errParse != nil {
		return fmt.Errorf("%w: auth_date không phải số", ErrInvalidValue)
	}
	if time.Since(time.Unix(seconds, 0)) > telegramAuthWindow {
		return fmt.Errorf("%w: chữ ký Telegram đã quá hạn 24 giờ", ErrInvalidValue)
	}

	keys := make([]string, 0, len(fields))
	for key := range fields {
		if key == "hash" {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)

	var builder strings.Builder
	for i, key := range keys {
		if i > 0 {
			builder.WriteByte('\n')
		}
		builder.WriteString(key)
		builder.WriteByte('=')
		builder.WriteString(fields[key])
	}

	secret := sha256.Sum256([]byte(botToken))
	mac := hmac.New(sha256.New, secret[:])
	mac.Write([]byte(builder.String()))
	want := mac.Sum(nil)

	// Telegram gửi chữ ký dạng chữ thường, nhưng chấp nhận cả chữ hoa là miễn
	// phí: giải mã hệ mười sáu rồi so byte, thay vì so hai chuỗi.
	got, errDecode := hex.DecodeString(strings.ToLower(signature))
	if errDecode != nil {
		return fmt.Errorf("%w: hash không phải chuỗi hệ mười sáu", ErrInvalidValue)
	}
	if !hmac.Equal(got, want) {
		return fmt.Errorf("%w: chữ ký Telegram không khớp", ErrInvalidValue)
	}
	return nil
}
