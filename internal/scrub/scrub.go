// Package scrub khử thông tin nội bộ và bí mật khỏi câu lỗi trước khi trả khách
// hoặc ghi nhật ký, và ẩn mật khẩu URL khi hiện trên trang quản trị.
//
// Đây là gói thuần ở bậc 0: chỉ dùng thư viện chuẩn, mọi đường API bổ sung
// (embeddings, rerank, Gemini Live, System One) dùng chung một bộ lọc duy nhất.
package scrub

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const maxErrorRunes = 300

var (
	reURL = regexp.MustCompile(`(?:https?|wss?)://[^\s"'<>)]+`)
	// IPv6 trong ngoặc vuông (kèm :port tuỳ chọn): chỉ khớp dạng có :: hoặc đủ 8 nhóm
	// (hoặc 6 nhóm + IPv4) để không ăn nhầm các chuỗi như [0] hay [03:44:51].
	reIPv6Bracket = regexp.MustCompile(`(?i)\[(?:(?:[0-9a-f]{1,4}:){7}[0-9a-f]{1,4}|(?:[0-9a-f]{1,4}:){6}(?:\d{1,3}\.){3}\d{1,3}|[0-9a-f:.]*::[0-9a-f:.]*)(?:%[^\s\]]+)?\](?::\d+)?`)
	// IPv6 trần đủ 8 nhóm hex.
	reIPv6Full = regexp.MustCompile(`(?i)\b(?:[0-9a-f]{1,4}:){7}[0-9a-f]{1,4}\b`)
	// IPv6 trần dạng rút gọn có tiền tố trước :: (vd fe80::1, 2001:db8::1, 2001:db8::).
	// Không khớp dấu giờ 03:44:51 và không ăn nhầm định danh kiểu std::vector.
	reIPv6Compact = regexp.MustCompile(`(?i)\b(?:(?:[0-9a-f]{1,4}:){1,7}:(?:(?:[0-9a-f]{1,4}:){0,5}(?:\d{1,3}\.){3}\d{1,3}\b|[0-9a-f]{1,4}(?::[0-9a-f]{1,4})*\b)|(?:[0-9a-f]{1,4}:){2,7}:)(?:%[0-9a-zA-Z._-]+)?`)
	// IPv6 trần bắt đầu bằng :: (vd ::1, ::ffff:10.0.0.5) đứng sau khoảng trắng/dấu mở.
	reIPv6Leading = regexp.MustCompile(`(^|[\s("',=])(::(?:(?:[0-9a-fA-F]{1,4}:){0,5}(?:\d{1,3}\.){3}\d{1,3}|[0-9a-fA-F]{1,4}(?::[0-9a-fA-F]{1,4})*))\b(?:%[0-9a-zA-Z._-]+)?`)
	reIPv4        = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?\b`)
	reBearer      = regexp.MustCompile(`(?i)\bBearer\s+[^\s"'<>.,;)]+`)
	reAPIKey      = regexp.MustCompile(`\b(?:sk-(?:proj-|ant-|live-|test-)?[A-Za-z0-9_-]{16,}|AIza[A-Za-z0-9_-]{20,}|pa-[A-Za-z0-9_-]{16,}|jina_[A-Za-z0-9_-]{16,})\b`)
	reNewline     = regexp.MustCompile(`[\r\n]+`)
)

// ScrubError khử URL (http/https/ws/wss), địa chỉ IPv4/IPv6 (kèm cổng nếu có) và
// khoá/token lộ trong câu lỗi, đồng thời gộp xuống dòng và cắt ngắn về 300 rune.
func ScrubError(s string) string {
	s = reURL.ReplaceAllStringFunc(s, func(m string) string {
		trimmed := strings.TrimRight(m, ".,;:!?")
		trail := m[len(trimmed):]
		return "<nguồn>" + trail
	})
	s = reIPv6Bracket.ReplaceAllString(s, "<máy chủ>")
	s = reIPv6Full.ReplaceAllString(s, "<máy chủ>")
	s = reIPv6Compact.ReplaceAllString(s, "<máy chủ>")
	s = reIPv6Leading.ReplaceAllString(s, "${1}<máy chủ>")
	s = reIPv4.ReplaceAllString(s, "<máy chủ>")
	s = reBearer.ReplaceAllString(s, "Bearer <khoá>")
	s = reAPIKey.ReplaceAllString(s, "<khoá>")
	s = strings.TrimSpace(reNewline.ReplaceAllString(s, " "))
	if r := []rune(s); len(r) > maxErrorRunes {
		s = string(r[:maxErrorRunes]) + "…"
	}
	return s
}

// ClientMessage là câu trả KHÁCH khi một lượt gọi nhà cung cấp hỏng. Lỗi của chính
// request thì trả lý do của nhà cung cấp, vì khách cần nó để sửa thân request. Lỗi
// của nguồn (khoá, tiền, quá tải) là chuyện của người vận hành: câu của nhà cung cấp
// có thể mang mã tổ chức, hạn mức và tên máy chủ của tài khoản gốc, nên khách chỉ
// biết lỗi ở phía nào.
func ClientMessage(clientFault bool, status int, message string) string {
	switch {
	case clientFault && message != "":
		return message
	case status == 0:
		return "không gọi được nhà cung cấp"
	case status < http.StatusBadRequest:
		return "nhà cung cấp trả lời không đúng khuôn"
	}
	return fmt.Sprintf("nhà cung cấp trả HTTP %d", status)
}

// ShowAdminURL trả địa chỉ gốc để hiện trên trang quản trị, chỉ gỡ mật khẩu nếu
// URL có user:pass@. Khác ScrubError, vốn thay hẳn cả đường dẫn trước khi trả khách.
func ShowAdminURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	u.User = url.User(u.User.Username())
	return u.String()
}
