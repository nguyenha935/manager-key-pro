// Chép có sửa từ cpa-plugin-model-router v0.8.3 (1517c7e), MIT © 2026 Mark.Huang; xem LICENSE-model-router.txt.

package combo

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// Error là lỗi của một lượt chạy, mang mã HTTP trả cho khách. Message giữ nguyên từng byte.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

// errGone là lượt mà khách đã bỏ: không thử đích nào nữa, không tính cho đích nào.
var errGone = &Error{Status: 499, Code: "client_gone", Message: "context canceled"}

var errClosing = &Error{Status: http.StatusServiceUnavailable, Code: "model_route_unavailable",
	Message: "manager-key-pro is shutting down"}

var statusInText = regexp.MustCompile(`(?i)(?:status|http status|status_code)[^0-9]*(\d{3})`)

func statusOf(err error) int {
	var e *Error
	if errors.As(err, &e) && e.Status > 0 {
		return e.Status
	}
	if m := statusInText.FindStringSubmatch(err.Error()); m != nil {
		if n, errParse := strconv.Atoi(m[1]); errParse == nil && n >= 100 && n <= 599 {
			return n
		}
	}
	return 0
}

// badRequest nói model chê chính yêu cầu của khách. Model kế vẫn được thử, nhưng khi không model nào
// nhận thì khách phải thấy đúng lời chê ấy chứ không phải một câu "hết model".
func badRequest(err error) bool {
	text := err.Error()
	switch statusOf(err) {
	case http.StatusBadRequest:
		return !missingProvider(text)
	case http.StatusConflict, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return true
	case http.StatusNotFound:
		return notPersisted(text)
	}
	return false
}

// missingProvider nhận đúng câu CPA trả cho một tên model không nguồn nào phục vụ.
func missingProvider(text string) bool {
	if i := strings.IndexByte(text, '{'); i >= 0 {
		text = text[i:]
	}
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(text), &body) != nil || body.Error.Code != "model_not_found" {
		return false
	}
	return strings.HasPrefix(body.Error.Message, "unknown provider for model ") ||
		strings.HasPrefix(body.Error.Message, "no provider for model ")
}

var storeOff = regexp.MustCompile(`\bstore\b\W*(?:is\W*)?(?:set\W*)?(?:to\W*)?false\b`)

// notPersisted là 404 nói về chính yêu cầu: store tắt nên không có gì để đọc lại.
func notPersisted(text string) bool {
	text = strings.ToLower(text)
	return strings.Contains(text, "items are not persisted") || storeOff.MatchString(text)
}

// unavailable là câu trả khách khi mọi model của combo đều hỏng.
func unavailable(alias string, last error) *Error {
	const code = "model_route_unavailable"
	message := fmt.Sprintf("no available candidate for model route %q", alias)
	raw, err := json.Marshal(map[string]any{"error": map[string]any{
		"code": code, "message": message, "alias": alias, "detail": strings.TrimSpace(last.Error())}})
	if err != nil {
		raw = []byte(message)
	}
	return &Error{Status: http.StatusServiceUnavailable, Code: code, Message: string(raw)}
}
