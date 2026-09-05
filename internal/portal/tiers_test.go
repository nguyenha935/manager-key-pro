package portal

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/keyview"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// The /user page has one URL and three tiers, so these tests hold the boundary each
// tier is supposed to enforce rather than the HTML it renders:
//
//	T1  holding the key is the whole credential, and it buys exactly that key
//	T2  a session sees every key it owns and nothing else
//	T3  the owner may reorder the chain; a stranger with the key may not
//
// The old split (a public page on CPA's port, a portal on another) had each side
// answering with its own view struct, which is how the two ended up disagreeing about
// the same key. Every tier here returns keyview.Key.

// tierDB seeds two users with one key each and returns the plaintext of u1's key.
func tierDB(t *testing.T) (*store.DB, string) {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "tiers.db"))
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
	plain := "mkp-live-u1-key"
	// Key names carry no account identifier, so the tier-1 leak test below is testing
	// the handler rather than the fixture.
	for _, k := range []struct{ id, user, hash, label string }{
		{"k1", "u1", crypto.HashKey(plain), "Máy ở nhà"},
		{"k2", "u2", crypto.HashKey("mkp-live-u2-key"), "Máy của người khác"},
	} {
		if _, errExec := db.SQL().Exec(`INSERT INTO keys
			(id, user_id, key_hash, key_cipher, key_nonce, prefix, last4, name, status, created_at, updated_at)
			VALUES (?, ?, ?, x'00', x'00', 'mkp_ab', '1234', ?, 'active', 1, 1)`,
			k.id, k.user, k.hash, k.label); errExec != nil {
			t.Fatalf("seed key: %v", errExec)
		}
	}
	return db, plain
}

// seedPlan attaches one plan to a key: a single total kind, one line per sub-quota.
func seedPlan(t *testing.T, db *store.DB, keyID, userID, label string, priority int, lines []store.GroupWindow) string {
	t.Helper()
	group, errCreate := db.PackageGroups().CreateGroup(store.CreateGroupInput{
		KeyID: keyID, UserID: userID, Label: label,
		QuotaMode: store.QuotaModeLifetime, GroupPriority: priority,
		Windows: lines, CreatedBy: "test",
	})
	if errCreate != nil {
		t.Fatalf("create group %q: %v", label, errCreate)
	}
	return group.ID
}

func amount(v int64) *int64 { return &v }

func decodeKey(t *testing.T, body []byte) keyview.Key {
	t.Helper()
	var wrapper struct {
		Key keyview.Key `json:"key"`
	}
	if errDecode := json.Unmarshal(body, &wrapper); errDecode != nil {
		t.Fatalf("decode key view %q: %v", body, errDecode)
	}
	return wrapper.Key
}

// TestTier1NeedsOnlyTheKey: no session, and the answer is that key's own view.
func TestTier1NeedsOnlyTheKey(t *testing.T) {
	db, plain := tierDB(t)
	seedPlan(t, db, "k1", "u1", "Gói A", 10, []store.GroupWindow{
		{Dimension: store.DimensionToken, TotalAmount: amount(1000)},
	})
	s := New(db, Config{Listen: "127.0.0.1:0"})

	t.Run("query parameter works because a page cannot set a header", func(t *testing.T) {
		rec := httptest.NewRecorder()
		s.handleKeyCheck(rec, httptest.NewRequest(http.MethodGet, "/v1/key/check?key="+plain, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		view := decodeKey(t, rec.Body.Bytes())
		if view.Masked == "" || view.State == "" || view.StateTone == "" {
			t.Errorf("view is missing its display fields: %+v", view)
		}
		if len(view.Plans) != 1 || len(view.Plans[0].Lines) != 1 {
			t.Fatalf("want one plan with one line, got %+v", view.Plans)
		}
		if view.Plans[0].State != keyview.PlanServing {
			t.Errorf("the only plan with room is %q, want it serving", view.Plans[0].State)
		}
	})

	t.Run("bearer header works for a script", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/v1/key/check", nil)
		req.Header.Set("Authorization", "Bearer "+plain)
		rec := httptest.NewRecorder()
		s.handleKeyCheck(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("an unknown key and a missing key answer alike", func(t *testing.T) {
		var codes []int
		for _, target := range []string{"/v1/key/check", "/v1/key/check?key=nope"} {
			rec := httptest.NewRecorder()
			s.handleKeyCheck(rec, httptest.NewRequest(http.MethodGet, target, nil))
			codes = append(codes, rec.Code)
		}
		if codes[0] != http.StatusUnauthorized || codes[1] != http.StatusUnauthorized {
			t.Fatalf("codes = %v, want both 401 so the endpoint is not an existence oracle", codes)
		}
	})
}

// TestTier1CarriesNoAccountData: the endpoint is world-reachable, so it must not
// describe the account behind the key.
func TestTier1CarriesNoAccountData(t *testing.T) {
	db, plain := tierDB(t)
	seedPlan(t, db, "k1", "u1", "Gói A", 10, []store.GroupWindow{
		{Dimension: store.DimensionCredit, TotalAmount: amount(500)},
	})
	s := New(db, Config{Listen: "127.0.0.1:0"})
	rec := httptest.NewRecorder()
	s.handleKeyCheck(rec, httptest.NewRequest(http.MethodGet, "/v1/key/check?key="+plain, nil))

	body := rec.Body.String()
	for _, forbidden := range []string{"alice", "u1", "key_hash", "key_cipher", plain} {
		if contains(body, forbidden) {
			t.Errorf("public payload leaks %q: %s", forbidden, body)
		}
	}
}

// TestTier2ListsOnlyOwnKeys: the session decides what the list contains.
func TestTier2ListsOnlyOwnKeys(t *testing.T) {
	db, _ := tierDB(t)
	s := New(db, Config{Listen: "127.0.0.1:0"})
	req := httptest.NewRequest(http.MethodGet, "/me/keys", nil)
	req.Header.Set("Authorization", "Bearer "+s.createSessionFrom("u1", "", ""))
	rec := httptest.NewRecorder()
	s.handleMyKeys(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var wrapper struct {
		Keys []keyview.Key `json:"keys"`
	}
	if errDecode := json.Unmarshal(rec.Body.Bytes(), &wrapper); errDecode != nil {
		t.Fatalf("decode: %v", errDecode)
	}
	if len(wrapper.Keys) != 1 || wrapper.Keys[0].ID != "k1" {
		t.Fatalf("keys = %+v, want only k1", wrapper.Keys)
	}
	if wrapper.Keys[0].Masked == "" || wrapper.Keys[0].StateTone == "" {
		// The old handler omitted both, so every badge on the page rendered grey.
		t.Errorf("key summary lost its display fields: %+v", wrapper.Keys[0])
	}
}

// TestTier2LogSpansEveryKeyAndRefusesForeignFilters.
func TestTier2LogSpansEveryKeyAndRefusesForeignFilters(t *testing.T) {
	db, _ := tierDB(t)
	now := store.Now()
	seedRequestLog(t, db, "k1", "mine", "success", now-1000)
	seedRequestLog(t, db, "k2", "theirs", "success", now-1000)
	// user_id is what handleMyLogs filters on, and the seed leaves it NULL.
	if _, errExec := db.SQL().Exec(`UPDATE request_logs SET user_id = 'u1' WHERE key_id = 'k1'`); errExec != nil {
		t.Fatalf("attribute log: %v", errExec)
	}
	s := New(db, Config{Listen: "127.0.0.1:0"})
	token := s.createSessionFrom("u1", "", "")

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/me/logs", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	s.handleMyLogs(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); !contains(body, "mine") || contains(body, "theirs") {
		t.Fatalf("log spans the wrong keys: %s", body)
	}

	// A key_id filter is honoured, but only for a key the session owns; otherwise the
	// shared filter would read another account's log.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/me/logs?key_id=k2", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	s.handleMyLogs(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("foreign key_id status = %d, want 404", rec.Code)
	}
}

// TestTier3DetailIsOwnerOnly.
func TestTier3DetailIsOwnerOnly(t *testing.T) {
	db, _ := tierDB(t)
	seedPlan(t, db, "k1", "u1", "Gói A", 10, []store.GroupWindow{
		{Dimension: store.DimensionToken, TotalAmount: amount(1000)},
	})
	s := New(db, Config{Listen: "127.0.0.1:0"})
	token := s.createSessionFrom("u1", "", "")

	for _, tc := range []struct {
		name, target string
		want         int
	}{
		{"own key", "/me/keys/detail?id=k1", http.StatusOK},
		{"someone else's key", "/me/keys/detail?id=k2", http.StatusNotFound},
		{"no id at all", "/me/keys/detail", http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.target, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			s.handleMyKeyDetail(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}

	t.Run("without a session", func(t *testing.T) {
		rec := httptest.NewRecorder()
		s.handleMyKeyDetail(rec, httptest.NewRequest(http.MethodGet, "/me/keys/detail?id=k1", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want 401", rec.Code)
		}
	})
}
