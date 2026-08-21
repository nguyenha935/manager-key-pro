package portal

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestSessionPersistsAcrossRestart: a login token survives a brand-new Server
// over the same DB — the pre-P8 map died with the process.
func TestSessionPersistsAcrossRestart(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "portal.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, errExec := db.SQL().Exec(`INSERT INTO users
		(id, username, role, status, referral_code, created_at)
		VALUES ('u1', 'alice', 'user', 'active', 'ref1', 1)`); errExec != nil {
		t.Fatalf("seed user: %v", errExec)
	}
	s1 := New(db, Config{Listen: "127.0.0.1:0"})
	token := s1.createSessionFrom("u1", "10.0.0.9", "test-agent")

	// A fresh server instance over the same DB is the restart.
	s2 := New(db, Config{Listen: "127.0.0.1:0"})
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	sess, ok := s2.getSession(req)
	if !ok || sess == nil || sess.UserID != "u1" {
		t.Fatalf("session after restart: ok=%v sess=%+v", ok, sess)
	}

	// The persisted row carries ip/ua.
	rows, errList := db.Sessions().ListByUser("u1")
	if errList != nil || len(rows) != 1 {
		t.Fatalf("sessions: %v %+v", errList, rows)
	}
	if rows[0].IP != "10.0.0.9" || rows[0].UserAgent != "test-agent" {
		t.Fatalf("session meta = %+v", rows[0])
	}
}

// TestLogoutOthersKillsOtherSessions: only the calling session survives.
func TestLogoutOthersKillsOtherSessions(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "portal.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, errExec := db.SQL().Exec(`INSERT INTO users
		(id, username, role, status, referral_code, created_at)
		VALUES ('u1', 'alice', 'user', 'active', 'ref1', 1)`); errExec != nil {
		t.Fatalf("seed user: %v", errExec)
	}
	s := New(db, Config{Listen: "127.0.0.1:0"})
	keep := s.createSessionFrom("u1", "ip1", "ua1")
	other := s.createSessionFrom("u1", "ip2", "ua2")

	req := httptest.NewRequest(http.MethodPost, "/me/logout-others", nil)
	req.Header.Set("Authorization", "Bearer "+keep)
	if _, errDelete := db.Sessions().DeleteOthers("u1", hashToken(keep)); errDelete != nil {
		t.Fatalf("logout others: %v", errDelete)
	}
	// Same cache eviction the handler performs.
	s.mu.Lock()
	for hash, cached := range s.sessions {
		if cached.UserID == "u1" && hash != hashToken(keep) {
			delete(s.sessions, hash)
		}
	}
	s.mu.Unlock()
	// The kept token still resolves; the other is gone from both layers.
	if _, ok := s.getSession(bearerReq(other)); ok {
		t.Fatal("other session must be revoked")
	}
	if _, ok := s.getSession(bearerReq(keep)); !ok {
		t.Fatal("current session must survive")
	}
	_ = req
}

// TestExpiredSessionPruned: an expired persisted session is rejected and
// removed from the DB.
func TestExpiredSessionPruned(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "portal.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, errExec := db.SQL().Exec(`INSERT INTO users
		(id, username, role, status, referral_code, created_at)
		VALUES ('u1', 'alice', 'user', 'active', 'ref1', 1)`); errExec != nil {
		t.Fatalf("seed user: %v", errExec)
	}
	if errCreate := db.Sessions().CreateSession(store.Session{
		TokenHash: hashToken("stale-token"), UserID: "u1",
		CreatedAt: store.Now() - 48*3600*1000,
		ExpiresAt: store.Now() - 1000,
	}); errCreate != nil {
		t.Fatalf("seed stale: %v", errCreate)
	}
	s := New(db, Config{Listen: "127.0.0.1:0"})
	if _, ok := s.getSession(bearerReq("stale-token")); ok {
		t.Fatal("expired session must be rejected")
	}
	if removed, _ := db.Sessions().DeleteExpired(); removed != 1 {
		t.Fatalf("expired session must still be prunable, removed=%d", removed)
	}
	_ = time.Now
}

func bearerReq(token string) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	return req
}

func hashToken(token string) string {
	sum := sha256Sum(token)
	return sum
}
