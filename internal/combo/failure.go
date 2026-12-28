// Chép có sửa từ cpa-plugin-model-router v0.8.3 (1517c7e), MIT © 2026 Mark.Huang; xem LICENSE-model-router.txt.

package combo

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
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

type verdict int

const (
	stop verdict = iota
	next
	nextAndCool
)

// judge quyết định sau một đích hỏng, khi khách VẪN CÒN đó.
//
// refused là chính plugin này từ chối vì quyền của key: đích không hỏng, nên không cooldown.
func judge(err error, refused bool) verdict {
	if refused {
		return next
	}
	status, text := statusOf(err), err.Error()
	switch {
	case status == 0 && lostSource(text):
		return nextAndCool
	case status == 0, status == 499:
		return next
	case status >= 500:
		return nextAndCool
	case status == http.StatusNotFound && notPersisted(text):
		return stop
	case status == http.StatusBadRequest && missingProvider(text):
		return nextAndCool
	}
	switch status {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden,
		http.StatusNotFound, http.StatusRequestTimeout, http.StatusTooManyRequests:
		return nextAndCool
	}
	return stop
}

// lostSource nhận một lỗi không có mã HTTP mà câu chữ nói rõ nguồn đang hỏng: mất kết nối, hết giờ,
// hết lượt, không còn credential.
func lostSource(text string) bool {
	text = strings.ToLower(text)
	for _, sign := range []string{
		"rate limit", "ratelimit", "too many requests", "quota", "exceed your account",
		"auth_not_found", "auth_unavailable", "model_cooldown", "no auth available", "no active auth", "no available auth",
		"no active account", "no available account", "account disabled", "auth disabled", "credential disabled", "credentials disabled",
		"unknown provider", "no provider for model", "provider unavailable", "model unavailable",
		"timed out", "timeout", "connection reset", "connection refused", "connection aborted", "broken pipe",
		"no such host", "network is unreachable", "temporary failure", "eof",
	} {
		if strings.Contains(text, sign) {
			return true
		}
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

// notPersisted là 404 nói về chính yêu cầu (store tắt nên không có gì để đọc lại): đích nào
// cũng trả như vậy.
func notPersisted(text string) bool {
	text = strings.ToLower(text)
	return strings.Contains(text, "items are not persisted") || storeOff.MatchString(text)
}

func routeError(status int, code, alias, message, detail string) *Error {
	body := map[string]any{"code": code, "message": message, "alias": alias}
	if detail = strings.TrimSpace(detail); detail != "" {
		body["detail"] = detail
	}
	raw, err := json.Marshal(map[string]any{"error": body})
	if err != nil {
		raw = []byte(message)
	}
	return &Error{Status: status, Code: code, Message: string(raw)}
}

func unavailable(alias string, last error) *Error {
	detail := ""
	if last != nil {
		detail = last.Error()
	}
	return routeError(http.StatusServiceUnavailable, "model_route_unavailable", alias,
		fmt.Sprintf("no available candidate for model route %q", alias), detail)
}

func allCooling(alias string, wait time.Duration) *Error {
	return routeError(http.StatusTooManyRequests, "model_route_cooldown", alias,
		fmt.Sprintf("all candidates for model route %q are cooling down", alias),
		fmt.Sprintf("retry after %d seconds", max(int(math.Ceil(wait.Seconds())), 1)))
}
