package logging

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestRedactSecretsNestedObjects is the case the old version already handled,
// kept so a rewrite cannot regress it.
func TestRedactSecretsNestedObjects(t *testing.T) {
	raw := `{"model":"gpt-4o","headers":{"Authorization":"Bearer sk-abc123456789","X-Api-Key":"secret-value-here"}}`
	got := RedactSecrets(raw)

	if strings.Contains(got, "sk-abc123456789") {
		t.Errorf("authorization survived redaction: %s", got)
	}
	if strings.Contains(got, "secret-value-here") {
		t.Errorf("api key survived redaction: %s", got)
	}
	if !strings.Contains(got, "gpt-4o") {
		t.Errorf("non-secret data was destroyed: %s", got)
	}
}

// TestRedactSecretsInsideArrays covers the gap: the old walk recursed into
// objects but not into arrays, so a secret one level inside a list survived.
func TestRedactSecretsInsideArrays(t *testing.T) {
	raw := `{"messages":[{"role":"user","api_key":"leaked-key-1"},{"role":"system","cookie":"session=leaked-2"}]}`
	got := RedactSecrets(raw)

	for _, secret := range []string{"leaked-key-1", "leaked-2"} {
		if strings.Contains(got, secret) {
			t.Errorf("%s survived redaction inside an array: %s", secret, got)
		}
	}
	if !strings.Contains(got, "user") {
		t.Errorf("array structure was lost: %s", got)
	}
}

// TestRedactSecretsTopLevelArray is the fail-open case: a JSON array is not a
// map, so the old code returned the whole body verbatim.
func TestRedactSecretsTopLevelArray(t *testing.T) {
	raw := `[{"authorization":"Bearer sk-top-level-leak"},{"text":"hello"}]`
	got := RedactSecrets(raw)

	if strings.Contains(got, "sk-top-level-leak") {
		t.Errorf("top-level array was stored unredacted: %s", got)
	}
	if !strings.Contains(got, "hello") {
		t.Errorf("array payload was destroyed: %s", got)
	}
	// It must still be valid JSON.
	var parsed []any
	if errUnmarshal := json.Unmarshal([]byte(got), &parsed); errUnmarshal != nil {
		t.Errorf("output is not valid JSON: %v (%s)", errUnmarshal, got)
	}
}

// TestRedactSecretsDeeplyNested checks the walk has no depth limit.
func TestRedactSecretsDeeplyNested(t *testing.T) {
	raw := `{"a":{"b":[{"c":{"d":[{"x-goog-api-key":"deep-secret-value"}]}}]}}`
	got := RedactSecrets(raw)
	if strings.Contains(got, "deep-secret-value") {
		t.Errorf("secret survived at depth: %s", got)
	}
}

// TestRedactSecretsNonJSONFailsClosed is the other half of the fail-open bug: a
// plain-text body was returned as-is.
func TestRedactSecretsNonJSONFailsClosed(t *testing.T) {
	raw := "POST /v1/chat\nAuthorization: Bearer sk-plain-text-leak-1234\n\nhello"
	got := RedactSecrets(raw)
	if strings.Contains(got, "sk-plain-text-leak-1234") {
		t.Errorf("plain-text credential was stored verbatim: %s", got)
	}
}

// TestRedactSecretsInlineStringValue covers a credential inside a JSON string
// value whose key looks innocent.
func TestRedactSecretsInlineStringValue(t *testing.T) {
	raw := `{"prompt":"use this token: sk-inline-value-987654321 to call it"}`
	got := RedactSecrets(raw)
	if strings.Contains(got, "sk-inline-value-987654321") {
		t.Errorf("inline credential survived: %s", got)
	}
}

// TestRedactSecretsEmptyAndPlain confirms harmless input is untouched.
func TestRedactSecretsEmptyAndPlain(t *testing.T) {
	if got := RedactSecrets(""); got != "" {
		t.Errorf("empty input returned %q", got)
	}
	plain := `{"model":"claude-sonnet","max_tokens":1024}`
	got := RedactSecrets(plain)
	if !strings.Contains(got, "claude-sonnet") || !strings.Contains(got, "1024") {
		t.Errorf("plain payload was altered: %s", got)
	}
}

// TestCapExcerptTruncates guards the 32KB cap and, implicitly, that the helper no
// longer shadows the builtin cap().
func TestCapExcerptTruncates(t *testing.T) {
	short := "small body"
	if got := capExcerpt(short); got != short {
		t.Errorf("short body was altered: %q", got)
	}
	long := strings.Repeat("x", MaxBodyCapture+500)
	got := capExcerpt(long)
	if len(got) <= MaxBodyCapture {
		t.Errorf("truncated to %d bytes, want just over %d with a marker", len(got), MaxBodyCapture)
	}
	if !strings.HasSuffix(got, "[truncated]") {
		t.Error("truncation marker missing")
	}
}
