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

// Entry describes one request to be logged.
type Entry struct {
	KeyID           string
	UserID          string
	Model           string
	Alias           string
	AliasModel      string
	Provider        string
	UpstreamAccount string
	Status          string // ok|failed
	ErrorMessage    string
	UpstreamStatus  int
	InputTokens     int64
	OutputTokens    int64
	CacheRead       int64
	CacheWrite      int64
	Cost            int64
	Source          string
	Attempt         int
	RequestContext  string // raw context, only stored when mode=full
	ResponseBody    string // raw response, only stored when mode=full
}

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
func capExcerpt(raw string) string {
	if len(raw) <= MaxBodyCapture {
		return raw
	}
	return raw[:MaxBodyCapture] + "…[truncated]"
}

// CapturedRequest is the redacted, capped request body plus its retention
// deadline, ready to be written onto the primary log row.
type CapturedRequest struct {
	Excerpt    string
	PurgeAfter int64
	Mode       string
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

// Write persists a plain entry (charge errors, plugin faults) according to mode.
func Write(db *store.DB, e Entry) {
	mode := EffectiveMode(db, e.KeyID)
	if mode == ModeErrorOnly && e.Status == "ok" {
		return
	}

	context := ""
	response := ""
	if mode == ModeFull {
		context = RedactSecrets(e.RequestContext)
		response = RedactSecrets(e.ResponseBody)
	}

	var purgeAfter any
	if mode == ModeFull {
		hours := db.Settings().GetInt(store.SettingFullRetentionHours, 24)
		purgeAfter = store.Now() + int64(hours)*3600*1000
	}

	_, err := db.SQL().Exec(`
		INSERT INTO request_logs (key_id, user_id, mode, model, alias, alias_model,
			input_tokens, output_tokens, cache_read_tokens, cache_creation_tokens,
			cost, source, status, request_context, response_body,
			error_code, upstream_status, provider, attempt, purge_after, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		nullStr(e.KeyID), nullStr(e.UserID), mode, nullStr(e.Model), nullStr(e.Alias), nullStr(e.AliasModel),
		e.InputTokens, e.OutputTokens, e.CacheRead, e.CacheWrite,
		e.Cost, nullStr(e.Source), e.Status, nullStr(context), nullStr(response),
		nullStr(e.ErrorMessage), nullInt(e.UpstreamStatus), nullStr(e.Provider),
		e.Attempt, purgeAfter, store.Now())
	if err != nil {
		log.Printf("[mkp] write request_log: %v", err)
	}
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

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(n int) any {
	if n == 0 {
		return nil
	}
	return n
}
