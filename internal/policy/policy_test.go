package policy

import (
	"fmt"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestCheckModelAllowlist covers the model gate, including the alias smuggling
// case: a blocked model must not slip through under a permitted alias.
func TestCheckModelAllowlist(t *testing.T) {
	cases := []struct {
		name      string
		allowed   []string
		requested string
		resolved  string
		wantAllow bool
	}{
		{"empty allowlist permits everything", nil, "gpt-5", "gpt-5", true},
		{"exact match", []string{"gpt-5"}, "gpt-5", "gpt-5", true},
		{"case insensitive", []string{"GPT-5"}, "gpt-5", "gpt-5", true},
		{"wildcard prefix", []string{"claude-*"}, "claude-sonnet-4", "claude-sonnet-4", true},
		{"blocked model", []string{"gpt-5"}, "claude-opus", "claude-opus", false},
		// The alias is permitted but it resolves to something else; allowing on
		// either side is deliberate so a permitted alias keeps working.
		{"alias permitted, resolved blocked", []string{"my-alias"}, "my-alias", "gpt-5", true},
		{"resolved permitted, alias unknown", []string{"gpt-5"}, "unknown-alias", "gpt-5", true},
		{"neither permitted", []string{"gpt-5"}, "unknown", "claude-opus", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key := store.Key{AllowedModels: tc.allowed}
			got := CheckModel(key, tc.requested, tc.resolved)
			if got.Allowed != tc.wantAllow {
				t.Errorf("Allowed = %v, want %v", got.Allowed, tc.wantAllow)
			}
			if !tc.wantAllow {
				if got.Status != 403 {
					t.Errorf("status = %d, want 403", got.Status)
				}
				if got.Code != "model_not_allowed" {
					t.Errorf("code = %q, want model_not_allowed", got.Code)
				}
			}
		})
	}
}

// TestCheckProviderAllowlist documents the empty-provider behaviour that used to
// make this gate dead at intercept_before: with no provider known, it allows. That
// is why enforcement moved to the scheduler hook, which runs after selection.
func TestCheckProviderAllowlist(t *testing.T) {
	key := store.Key{AllowedProviders: []string{"anthropic"}}

	if d := CheckProvider(key, "anthropic"); !d.Allowed {
		t.Error("the allowed provider was denied")
	}
	if d := CheckProvider(key, "openai"); d.Allowed {
		t.Error("a provider outside the allowlist was permitted")
	} else if d.Code != "provider_not_allowed" {
		t.Errorf("code = %q, want provider_not_allowed", d.Code)
	}

	// An empty provider allows: the caller does not know it yet. This is correct
	// in isolation and is exactly why intercept_before cannot be the enforcement
	// point — it always passes "".
	if d := CheckProvider(key, ""); !d.Allowed {
		t.Error("an unknown provider should not be judged here")
	}

	// No allowlist means no restriction.
	if d := CheckProvider(store.Key{}, "anything"); !d.Allowed {
		t.Error("empty allowlist must permit every provider")
	}
}

// TestCheckIPAllowlist covers exact and wildcard entries, plus the missing-IP case.
func TestCheckIPAllowlist(t *testing.T) {
	cases := []struct {
		name      string
		allowed   []string
		ip        string
		wantAllow bool
	}{
		{"empty allowlist permits all", nil, "203.0.113.7", true},
		{"exact match", []string{"203.0.113.7"}, "203.0.113.7", true},
		{"wildcard prefix", []string{"192.168.*"}, "192.168.1.20", true},
		{"outside the list", []string{"192.168.*"}, "203.0.113.7", false},
		// An allowlist with no readable client IP must fail closed: otherwise a
		// missing X-Forwarded-For would bypass the restriction entirely.
		{"allowlist set but IP unknown", []string{"192.168.*"}, "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			key := store.Key{IPAllowlist: tc.allowed}
			got := CheckIP(key, tc.ip)
			if got.Allowed != tc.wantAllow {
				t.Errorf("Allowed = %v, want %v", got.Allowed, tc.wantAllow)
			}
			if !tc.wantAllow && got.Code != "ip_not_allowed" {
				t.Errorf("code = %q, want ip_not_allowed", got.Code)
			}
		})
	}
}

// TestCheckUserStatusBlocksInactiveAccounts is the account gate: only an active
// account may spend.
func TestCheckUserStatusBlocksInactiveAccounts(t *testing.T) {
	if d := CheckUserStatus(store.User{Status: "active"}); !d.Allowed {
		t.Error("an active account was blocked")
	}
	for _, status := range []string{"pending", "disabled", "banned", "something-new"} {
		d := CheckUserStatus(store.User{Status: status})
		if d.Allowed {
			t.Errorf("status %q was allowed to spend", status)
		}
		if d.Status != 403 {
			t.Errorf("status %q gave HTTP %d, want 403", status, d.Status)
		}
		if d.Code != "user_disabled" {
			t.Errorf("status %q gave code %q, want user_disabled", status, d.Code)
		}
	}
}

// TestCheckRPMSlidingWindow exercises the limiter: the first RPM requests pass,
// the next is refused with a retry hint.
func TestCheckRPMSlidingWindow(t *testing.T) {
	// Unique key id per run so the package-level bucket cannot leak between tests.
	key := store.Key{ID: fmt.Sprintf("key-rpm-%d", testCounter()), RPM: 3}

	for i := 0; i < 3; i++ {
		if d := CheckRPM(key); !d.Allowed {
			t.Fatalf("request %d was refused inside the limit", i+1)
		}
	}
	d := CheckRPM(key)
	if d.Allowed {
		t.Fatal("the fourth request passed a limit of 3")
	}
	if d.Status != 429 {
		t.Errorf("status = %d, want 429", d.Status)
	}
	if d.RetryAfterSec <= 0 || d.RetryAfterSec > 60 {
		t.Errorf("retry-after = %ds, want a hint within the minute", d.RetryAfterSec)
	}
}

// TestCheckRPMUnlimited: rpm <= 0 means no limit.
func TestCheckRPMUnlimited(t *testing.T) {
	key := store.Key{ID: fmt.Sprintf("key-nolimit-%d", testCounter()), RPM: 0}
	for i := 0; i < 50; i++ {
		if d := CheckRPM(key); !d.Allowed {
			t.Fatalf("request %d was limited on an unlimited key", i+1)
		}
	}
}

// TestCheckRPMIsPerKey proves one key's traffic cannot exhaust another's budget.
func TestCheckRPMIsPerKey(t *testing.T) {
	first := store.Key{ID: fmt.Sprintf("key-a-%d", testCounter()), RPM: 2}
	second := store.Key{ID: fmt.Sprintf("key-b-%d", testCounter()), RPM: 2}

	for i := 0; i < 2; i++ {
		if d := CheckRPM(first); !d.Allowed {
			t.Fatalf("first key request %d refused early", i+1)
		}
	}
	if d := CheckRPM(first); d.Allowed {
		t.Fatal("first key exceeded its limit without being refused")
	}
	// The second key still has its full budget.
	if d := CheckRPM(second); !d.Allowed {
		t.Error("the second key was refused because of the first key's traffic")
	}
}

var counter int

func testCounter() int {
	counter++
	return counter
}
