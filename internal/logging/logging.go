// Package logging implements the three-mode request logging required by the
// design: full (context + response, redacted, TTL), standard (tokens/cost/state),
// error_only (full error detail, NO user context).
package logging

import (
	"database/sql"
	"encoding/json"
	"log"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Mode constants.
const (
	ModeFull      = "full"
	ModeStandard  = "standard"
	ModeErrorOnly = "error_only"
)

// MaxBodyCapture caps stored request/response context at 32KB (full mode only).
const MaxBodyCapture = 32 * 1024

// secretPatterns are substrings that mark a JSON key as holding a credential.
//
// Both separator styles must be listed: HTTP headers use "api-key" while JSON
// bodies use "api_key", and matching only the hyphen form let snake_case fields
// through. Matching is substring-based and case-insensitive, so "x-api-key" and
// "openai_api_key" are both covered by the bare forms.
var secretPatterns = []string{
	"authorization", "api-key", "api_key", "apikey",
	"secret", "password", "passwd", "credential",
	"access_token", "access-token", "refresh_token", "refresh-token",
	"cookie", "bearer", "session",
}

// bearerPattern matches an inline credential inside free text, so a secret is
// still removed when it does not sit under a recognisable key.
var bearerPattern = regexp.MustCompile(`(?i)(bearer|token|api[_-]?key)\s*[:=]?\s*[A-Za-z0-9._\-]{12,}`)

// RedactSecrets removes values that look like secrets from a raw string.
//
// Two failure modes of the previous version are fixed here:
//
//   - it only handled a top-level JSON OBJECT, so a top-level array or any
//     non-JSON body was returned verbatim — full-mode capture stored raw
//     credentials. Redaction now fails CLOSED: anything that is not
//     recognisable JSON goes through a textual pass instead of being trusted.
//   - it recursed into nested objects but not into ARRAYS, so secrets one level
//     inside a list survived. The walk now covers both, at any depth.
func RedactSecrets(raw string) string {
	if raw == "" {
		return ""
	}
	var parsed any
	if err := json.Unmarshal([]byte(raw), &parsed); err == nil {
		redacted := redactValue(parsed)
		out, errMarshal := json.Marshal(redacted)
		if errMarshal != nil {
			return redactText(raw)
		}
		return string(out)
	}
	// Not JSON: scrub textually rather than storing it as-is.
	return redactText(raw)
}

// redactValue walks any decoded JSON value, replacing secret-looking fields at
// every depth and inside arrays.
func redactValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		for key, inner := range typed {
			if isSecretKey(key) {
				typed[key] = "[REDACTED]"
				continue
			}
			typed[key] = redactValue(inner)
		}
		return typed
	case []any:
		for i, inner := range typed {
			typed[i] = redactValue(inner)
		}
		return typed
	case string:
		return redactText(typed)
	default:
		return value
	}
}

// isSecretKey reports whether a JSON key names a credential.
func isSecretKey(key string) bool {
	lower := strings.ToLower(key)
	for _, pattern := range secretPatterns {
		if strings.Contains(lower, pattern) {
			return true
		}
	}
	return false
}

// redactText scrubs credentials that appear inline in free text.
func redactText(raw string) string {
	return bearerPattern.ReplaceAllString(raw, "[REDACTED]")
}

// cap truncates a captured body to MaxBodyCapture bytes.
// CappedBody caps any captured body at MaxBodyCapture bytes. Response bodies
// arrive through two different hooks (whole-body and per-chunk) plus the request
// side; all three must share one ceiling or a chatty endpoint can still bloat a row.
func CappedBody(raw string) string { return capExcerpt(RedactSecrets(raw)) }

func capExcerpt(raw string) string {
	if len(raw) <= MaxBodyCapture {
		return raw
	}
	return raw[:MaxBodyCapture] + store.BodyTruncSuffix
}

// CapturedRequest is the redacted, capped request body plus its retention
// deadline, ready to be written onto the primary log row.
type CapturedRequest struct {
	Excerpt    string
	PurgeAfter int64
	Mode       string
	// Bytes là ĐỘ DÀI THẬT của thân request, đo TRƯỚC capExcerpt.
	//
	// Vì sao nó phải là một field riêng chứ không phải len(Excerpt): Excerpt bị
	// chặn ở MaxBodyCapture, nên với mọi prompt vượt trần len(Excerpt) là độ dài
	// của CÁI TRẦN, không của prompt. Đường tự đếm đọc chính con số này, và đó là
	// vế duy nhất cho phép nó đo đủ 100% context — xem migrate_v25.go để biết con
	// số 8.195 mà bản trước ghi cho mọi hàng đến từ đâu.
	//
	// Đo TRƯỚC RedactSecrets cũng vậy: phép lọc secret đổi độ dài chuỗi ([REDACTED]
	// dài khác token nó thay), mà upstream tính tiền trên thân THẬT đã gửi.
	Bytes int64
	// Chars là SỐ KÝ TỰ của thân request, đo cùng lúc và cùng chỗ với Bytes.
	//
	// Vì sao cần cả hai: Bytes là THƯỚC KIỂM CHÉO (store.InputTokensPlausible so
	// token khai với số byte), còn Chars là NGUỒN CỦA PHÉP CHIA khi phải tự đếm.
	// 9Router đếm tạm bằng JSON.stringify(body).length / 4, và length của JS đếm
	// đơn vị mã chứ không đếm byte — một ký tự tiếng Việt là 1 ký tự và 3 byte, nên
	// chia byte cho 4 là đếm phồng gần gấp ba cho mọi prompt tiếng Việt.
	Chars int64
	// HadCacheControl: thân request có dùng prompt caching (cache_control) hay
	// không. Khi true, Bytes (request_bytes) KHÔNG còn là thước hợp lệ cho phần
	// input host khai — thân gồm cả phần đã cache mà host không tính vào
	// input_tokens — nên mọi cửa gác plausibility phải tha hàng này. Xem
	// store/migrate_v37.go.
	HadCacheControl bool
}

// CaptureRequest prepares the full-mode request context for one request.
//
// The previous implementation parked this in a package-level map keyed by request
// id, which was mutated from concurrent RPC threads with no lock — a real data
// race, and unbounded growth whenever a usage record never arrived. The excerpt
// now travels with the log row itself, so there is no shared state to guard and
// nothing to leak when a request dies mid-flight.
func CaptureRequest(db *store.DB, keyID, requestID, body string) CapturedRequest {
	mode := EffectiveMode(db, keyID)
	out := CapturedRequest{Mode: mode}
	// ĐỘ DÀI đo ở MỌI chế độ log, không chỉ 'full'.
	//
	// Nó là một con số, không phải nội dung khách hàng — chế độ 'standard' hứa
	// không lưu nội dung, và một độ dài không tiết lộ nội dung nào. Gác nó sau
	// vế mode != ModeFull thì mọi key chạy chế độ standard mất hẳn đường tự đếm:
	// thân không lưu, độ dài cũng không, nên hàng nào host im lặng là cột In hiện
	// 0 vĩnh viễn — đúng lớp lỗi mà bậc thang này ra đời để đóng.
	out.Bytes = int64(len(body))
	out.Chars = int64(utf8.RuneCountInString(body))
	// cache_control đo ở MỌI chế độ log, cùng lý do với Bytes/Chars: nó là một cờ,
	// không phải nội dung khách hàng, và đường tính tiền cần nó dù key chạy chế độ
	// 'standard'. Một request có prompt caching thì thân mang khoá "cache_control"
	// (Anthropic Messages: {"cache_control":{"type":"ephemeral"}}). Dò chuỗi thô là
	// đủ và rẻ: hook này nằm trên đường request nên không parse JSON đầy đủ, và khoá
	// đó không xuất hiện ở đâu khác trong thân hợp lệ.
	out.HadCacheControl = strings.Contains(body, `"cache_control"`)
	if requestID == "" || body == "" || mode != ModeFull {
		return out
	}
	out.Excerpt = capExcerpt(RedactSecrets(body))
	hours := db.Settings().GetInt(store.SettingFullRetentionHours, 24)
	out.PurgeAfter = store.Now() + int64(hours)*3600*1000
	return out
}

// EffectiveMode resolves the mode for a key: per-key override wins, else global.
func EffectiveMode(db *store.DB, keyID string) string {
	if keyID != "" {
		var mode sql.NullString
		err := db.SQL().QueryRow(`SELECT log_mode FROM keys WHERE id = ?`, keyID).Scan(&mode)
		if err == nil && mode.Valid && mode.String != "" {
			return mode.String
		}
	}
	global := db.Settings().Get(store.SettingGlobalLogMode)
	if global == "" {
		return ModeStandard
	}
	return global
}

// Purge clears expired full-mode CONTENT without deleting the log rows.
//
// It used to DELETE them, which is no longer safe: request_attempts reference
// request_logs, so removing a row would either take its token and cost history
// with it or strand that history with no parent. Blanking the customer content
// honours the retention promise and keeps the accounting auditable.
func Purge(db *store.DB) int {
	n, errPurge := db.RequestLogs().PurgeExpired()
	if errPurge != nil {
		log.Printf("[mkp] purge expired logs: %v", errPurge)
		return 0
	}
	if n > 0 {
		log.Printf("[mkp] cleared content of %d expired full-mode logs", n)
	}
	return int(n)
}
