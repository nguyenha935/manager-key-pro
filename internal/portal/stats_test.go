package portal

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// statsTestDB: one user (u1, owner) + one key (k1, u1's) + one key (k2, someone
// else's). Requests under test must only ever see u1's data.
func statsTestDB(t *testing.T) *store.DB {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "stats.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })
	for _, u := range []struct{ id, name string }{{"u1", "alice"}, {"u2", "bob"}} {
		if _, errExec := db.SQL().Exec(`INSERT INTO users
			(id, username, role, status, referral_code, created_at)
			VALUES (?, ?, 'user', 'active', ?, 1)`, u.id, u.name, "ref-"+u.id); errExec != nil {
			t.Fatalf("seed user: %v", errExec)
		}
	}
	for _, k := range []struct{ id, user string }{{"k1", "u1"}, {"k2", "u2"}} {
		if _, errExec := db.SQL().Exec(`INSERT INTO keys
			(id, user_id, key_hash, key_cipher, key_nonce, prefix, name, status, created_at, updated_at)
			VALUES (?, ?, ?, x'00', x'00', 'sk-x', 'k', 'active', 1, 1)`,
			k.id, k.user, "hash-"+k.id); errExec != nil {
			t.Fatalf("seed key: %v", errExec)
		}
	}
	return db
}

func seedRequestLog(t *testing.T, db *store.DB, keyID, requestID, outcome string, createdAt int64) {
	t.Helper()
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(key_id, user_id, mode, model, outcome, request_id, cost, input_tokens, output_tokens, created_at)
		VALUES (?, NULL, 'standard', 'claude-fable-5', ?, ?, 1000, 10, 5, ?)`,
		keyID, outcome, requestID, createdAt); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}
}

func seedUsageRecord(t *testing.T, db *store.DB, userID, keyID, model, status string, cost int64, createdAt int64) {
	t.Helper()
	if _, errExec := db.SQL().Exec(`INSERT INTO usage_records
		(key_id, user_id, provider, model, status, cost, input_tokens, output_tokens, created_at)
		VALUES (?, ?, 'claude', ?, ?, ?, 10, 5, ?)`,
		keyID, userID, model, status, cost, createdAt); errExec != nil {
		t.Fatalf("seed usage: %v", errExec)
	}
}

// TestStatsBucketsAndTotals: the dashboard aggregates only the caller's rows,
// bucketed by hour, with per-key and per-model totals.
func TestStatsBucketsAndTotals(t *testing.T) {
	db := statsTestDB(t)
	now := store.Now()
	seedUsageRecord(t, db, "u1", "k1", "claude-fable-5", "ok", 1000, now-1000)
	seedUsageRecord(t, db, "u1", "k1", "claude-fable-5", "failed", 0, now-1000)
	seedUsageRecord(t, db, "u2", "k2", "claude-opus-5", "ok", 9999, now-1000)
	seedRequestLog(t, db, "k1", "r1", "success", now-1000)

	s := New(db, Config{Listen: "127.0.0.1:0"})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/me/stats?range=24h", nil)
	req.Header.Set("Authorization", "Bearer "+s.createSessionFrom("u1", "", ""))
	s.handleMyStats(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("stats status %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`"cost":1000`, `"failed":1`, `"per_key"`, `"per_model"`, `"claude-fable-5"`} {
		if !contains(body, want) {
			t.Fatalf("body missing %q: %s", want, body)
		}
	}
	if contains(body, "9999") {
		t.Fatal("other user's cost leaked into stats")
	}
	if contains(body, "claude-opus-5") {
		t.Fatal("other user's model leaked into stats")
	}
}

func contains(haystack, needle string) bool {
	return len(needle) == 0 || indexOf(haystack, needle) >= 0
}

func indexOf(haystack, needle string) int {
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if haystack[i:i+len(needle)] == needle {
			return i
		}
	}
	return -1
}

// TestKeyLogsOwnership: another user's key id yields 404, and logs of the
// owner's key never carry sensitive fields.
func TestKeyLogsOwnership(t *testing.T) {
	db := statsTestDB(t)
	now := store.Now()
	seedRequestLog(t, db, "k1", "own-req", "success", now-1000)
	seedRequestLog(t, db, "k2", "other-req", "success", now-1000)

	s := New(db, Config{Listen: "127.0.0.1:0"})
	// No session -> 401.
	rec := httptest.NewRecorder()
	s.handleMyKeyLogs(rec, httptest.NewRequest(http.MethodGet, "/me/keys/logs?key_id=k1", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("no session: %d", rec.Code)
	}

	// Seed a session for u1 and ask for u2's key -> 404 (not 403).
	token := s.createSessionFrom("u1", "", "")
	req := httptest.NewRequest(http.MethodGet, "/me/keys/logs?key_id=k2", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	s.handleMyKeyLogs(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("foreign key: %d %s", rec.Code, rec.Body.String())
	}

	// Own key: view contains the request but no sensitive fields.
	req = httptest.NewRequest(http.MethodGet, "/me/keys/logs?key_id=k1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	s.handleMyKeyLogs(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("own key: %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !contains(body, "own-req") {
		t.Fatal("own log missing")
	}
	for _, banned := range []string{"request_context", "response_body", "client_ip", "error_message", "upstream_body"} {
		if contains(body, banned) {
			t.Fatalf("sensitive field %q leaked: %s", banned, body)
		}
	}
}

// TestKeyLogDetailOwnership: request_id of a foreign key -> 404.
func TestKeyLogDetailOwnership(t *testing.T) {
	db := statsTestDB(t)
	now := store.Now()
	seedRequestLog(t, db, "k2", "foreign-req", "success", now-1000)

	s := New(db, Config{Listen: "127.0.0.1:0"})
	token := s.createSessionFrom("u1", "", "")
	req := httptest.NewRequest(http.MethodGet, "/me/keys/logs/detail?request_id=foreign-req", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	s.handleMyKeyLogDetail(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("foreign detail: %d %s", rec.Code, rec.Body.String())
	}
}
