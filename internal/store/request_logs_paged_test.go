package store

import (
	"fmt"
	"path/filepath"
	"testing"
)

func pagedTestDB(t *testing.T) *DB {
	t.Helper()
	db, errOpen := Open(filepath.Join(t.TempDir(), "paged.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	if _, errExec := db.sql.Exec(`INSERT INTO users (id, username, role, status, referral_code, created_at)
		VALUES ('u1', 'u1', 'user', 'active', 'ref1', 1)`); errExec != nil {
		t.Fatalf("seed user: %v", errExec)
	}
	t.Cleanup(func() {
		if errClose := db.Close(); errClose != nil {
			t.Errorf("close db: %v", errClose)
		}
	})
	return db
}

// seedLogRow inserts one minimal request_logs row and returns its id.
func seedLogRow(t *testing.T, db *DB, requestID, keyID, outcome string, createdAt int64) int64 {
	t.Helper()
	// The key must exist for the JOIN to mask it; create a bare row directly.
	if keyID != "" {
		if _, errExec := db.sql.Exec(`INSERT OR IGNORE INTO keys
			(id, user_id, key_hash, key_cipher, key_nonce, prefix, name, status, created_at, updated_at)
			VALUES (?, 'u1', ?, x'00', x'00', 'sk-abc', 'k', 'active', 1, 1)`, keyID, "hash-"+keyID); errExec != nil {
			t.Fatalf("seed key: %v", errExec)
		}
		if _, errExec := db.sql.Exec(`UPDATE keys SET last4 = 'xyz9' WHERE id = ?`, keyID); errExec != nil {
			t.Fatalf("last4: %v", errExec)
		}
	}
	res, errExec := db.sql.Exec(`INSERT INTO request_logs
		(key_id, mode, model, outcome, request_id, created_at)
		VALUES (?, 'standard', ?, ?, ?, ?)`, keyID, "claude-fable-5", outcome, requestID, createdAt)
	if errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}
	id, _ := res.LastInsertId()
	return id
}

// TestListPagedFiltersAndMask: filters compose, key_masked comes from the JOIN
// (never the UI), pagination counts respect the filter.
func TestListPagedFiltersAndMask(t *testing.T) {
	db := pagedTestDB(t)
	seedLogRow(t, db, "r1", "keyA", "success", 1000)
	seedLogRow(t, db, "r2", "keyA", "error", 2000)
	seedLogRow(t, db, "r3", "keyB", "success", 3000)

	logs, total, errList := db.RequestLogs().ListPaged(ListPagedInput{Outcome: "success"})
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	if total != 2 || len(logs) != 2 {
		t.Fatalf("total=%d len=%d, want 2/2", total, len(logs))
	}
	for _, lg := range logs {
		if lg.KeyMasked != "sk-abc******xyz9" {
			t.Fatalf("key_masked = %q, want sk-abc******xyz9", lg.KeyMasked)
		}
	}
	// Newest first.
	if logs[0].RequestID != "r3" || logs[1].RequestID != "r1" {
		t.Fatalf("order = %s,%s", logs[0].RequestID, logs[1].RequestID)
	}

	// Combined filter: key + outcome.
	logs, total, errList = db.RequestLogs().ListPaged(ListPagedInput{KeyID: "keyA", Outcome: "error"})
	if errList != nil || total != 1 || len(logs) != 1 || logs[0].RequestID != "r2" {
		t.Fatalf("keyA/error: %v %d %+v", errList, total, logs)
	}

	// Pagination: page beyond the data.
	logs, total, errList = db.RequestLogs().ListPaged(ListPagedInput{Page: 2, PageSize: 2})
	if errList != nil || total != 3 || len(logs) != 1 {
		t.Fatalf("page 2: %v %d %d", errList, total, len(logs))
	}

	// Time window.
	logs, _, errList = db.RequestLogs().ListPaged(ListPagedInput{FromMillis: 1500, ToMillis: 2500})
	if errList != nil || len(logs) != 1 || logs[0].RequestID != "r2" {
		t.Fatalf("window: %v %+v", errList, logs)
	}
}

// TestListPagedBaseURL: base_url resolves from the catalog for BOTH stored forms —
// full "provider:kind:id" (what AttachUsage writes now and what upstream_accounts.id
// stores) and a bare legacy hash. The account value itself is NEVER trimmed:
// cutting the prefix erased the provider from the credential column and broke
// every base_url lookup at once.
func TestListPagedBaseURL(t *testing.T) {
	db := pagedTestDB(t)
	seedLogRow(t, db, "r1", "keyA", "success", 1000)
	if errAccount := db.UpstreamAccounts().Upsert(UpstreamAccount{
		ID: "auth-1", Provider: "claude", BaseURL: "https://kiro.pix4k.com",
		Source: AccountSourceScheduler,
	}); errAccount != nil {
		t.Fatalf("seed account: %v", errAccount)
	}
	if _, errExec := db.sql.Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, outcome, created_at)
		VALUES ('r-bare', 'keyA', 'standard', 'succeeded', 2)`); errExec != nil {
		t.Fatalf("seed legacy log: %v", errExec)
	}
	if _, errExec := db.sql.Exec(`INSERT INTO usage_records
		(key_id, user_id, provider, model, upstream_account, status, request_id, created_at)
		VALUES ('keyA', 'u1', 'claude', 'claude-fable-5', 'claude:oauth:auth-1', 'ok', 'r1', 1),
		       ('keyA', 'u1', 'claude', 'claude-fable-5', 'auth-1', 'ok', 'r-bare', 2)`); errExec != nil {
		t.Fatalf("seed usage: %v", errExec)
	}
	logs, _, errList := db.RequestLogs().ListPaged(ListPagedInput{})
	if errList != nil || len(logs) != 2 {
		t.Fatalf("list: %v %d", errList, len(logs))
	}
	byReq := map[string]PagedLog{}
	for _, row := range logs {
		byReq[row.RequestID] = row
	}
	full := byReq["r1"]
	if full.UpstreamAccount != "claude:oauth:auth-1" {
		t.Errorf("id day du bi cat mat tien to: %q", full.UpstreamAccount)
	}
	if full.BaseURL != "https://kiro.pix4k.com" {
		t.Errorf("base_url tu id day du = %q", full.BaseURL)
	}
	bare := byReq["r-bare"]
	if bare.BaseURL != "https://kiro.pix4k.com" {
		t.Errorf("base_url tu id tro = %q", bare.BaseURL)
	}
}

// TestListPagedUnmaskedLegacyKey: a key row with no last4 (pre-v4 row whose
// decrypt failed) masks to the bare prefix, never an empty string.
func TestListPagedUnmaskedLegacyKey(t *testing.T) {
	db := pagedTestDB(t)
	if _, errExec := db.sql.Exec(`INSERT INTO keys
		(id, user_id, key_hash, key_cipher, key_nonce, prefix, name, status, created_at, updated_at)
		VALUES ('keyOld', 'u1', 'hash-old', x'00', x'00', 'sk-old', 'k', 'active', 1, 1)`); errExec != nil {
		t.Fatalf("seed key: %v", errExec)
	}
	res, errExec := db.sql.Exec(`INSERT INTO request_logs (key_id, mode, created_at)
		VALUES ('keyOld', 'standard', 1)`)
	if errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}
	id, _ := res.LastInsertId()
	logs, _, errList := db.RequestLogs().ListPaged(ListPagedInput{})
	if errList != nil || len(logs) != 1 {
		t.Fatalf("list: %v %d", errList, len(logs))
	}
	if logs[0].KeyMasked != "sk-old" {
		t.Fatalf("mask = %q", logs[0].KeyMasked)
	}
	_ = id
	_ = fmt.Sprint()
}
