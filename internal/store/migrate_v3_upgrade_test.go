package store

import (
	"path/filepath"
	"testing"
)

// TestRebuildLedgerCheckOnLegacyDB verifies a v2-era database whose
// credit_ledger CHECK lacks 'hold' gets widened by migration.
func TestRebuildLedgerCheckOnLegacyDB(t *testing.T) {
	dir := t.TempDir()
	db, errOpen := Open(filepath.Join(dir, "t.db"))
	if errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	defer db.Close()

	// Simulate the legacy constraint: rebuild the table without 'hold'.
	if _, errExec := db.SQL().Exec(`ALTER TABLE credit_ledger RENAME TO cl_old`); errExec != nil {
		t.Fatalf("rename: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`CREATE TABLE credit_ledger (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id TEXT NOT NULL REFERENCES users(id),
		key_id TEXT,
		delta INTEGER NOT NULL,
		reason TEXT NOT NULL,
		ref_id TEXT,
		channel TEXT,
		balance_after INTEGER NOT NULL,
		created_at INTEGER NOT NULL,
		CHECK (reason IN ('recharge','usage','purchase','renew','refund','overflow','referral_bonus','adjust'))
	)`); errExec != nil {
		t.Fatalf("create legacy: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO credit_ledger SELECT id, user_id, key_id, delta, reason, ref_id, channel, balance_after, created_at FROM cl_old`); errExec != nil {
		t.Fatalf("copy: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`DROP TABLE cl_old`); errExec != nil {
		t.Fatalf("drop: %v", errExec)
	}

	if errRebuild := db.rebuildLedgerCheck(); errRebuild != nil {
		t.Fatalf("rebuild: %v", errRebuild)
	}

	// The hold reason must now be accepted.
	uid := "usr_ledgertest_upgrade1"
	if _, errExec := db.SQL().Exec(`INSERT INTO users (id, username, password_hash, balance, referral_code, created_at)
		VALUES (?, 'ledgertest', 'x', 0, 'RC1', ?)`, uid, Now()); errExec != nil {
		t.Fatalf("seed user: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO credit_ledger (user_id, delta, reason, balance_after, created_at)
		VALUES (?, -100, 'hold', 0, ?)`, uid, Now()); errExec != nil {
		t.Fatalf("insert hold after widen: %v", errExec)
	}

	// Idempotent: run again, nothing breaks, no duplicate tables.
	if errRebuild := db.rebuildLedgerCheck(); errRebuild != nil {
		t.Fatalf("second rebuild: %v", errRebuild)
	}
	var cnt int
	if errQuery := db.SQL().QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = 'credit_ledger_v1check'`).Scan(&cnt); errQuery != nil {
		t.Fatalf("count leftovers: %v", errQuery)
	}
	if cnt != 0 {
		t.Fatalf("leftover temp table present")
	}
}
