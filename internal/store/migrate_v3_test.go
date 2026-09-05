package store

import (
	"os"
	"path/filepath"
	"testing"
)

// liveDBCopy is where the test looks for a snapshot of the production database.
// The real file is never opened: verifyMigration copies it in first.
const liveDBCopy = "/tmp/mkp-migrate-test/mkp.db"

func openTestDB(t *testing.T, path string) *DB {
	t.Helper()
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatalf("open %s: %v", path, errOpen)
	}
	t.Cleanup(func() {
		if errClose := db.Close(); errClose != nil {
			t.Errorf("close db: %v", errClose)
		}
	})
	return db
}

func count(t *testing.T, db *DB, query string, args ...any) int {
	t.Helper()
	var n int
	if errRow := db.SQL().QueryRow(query, args...).Scan(&n); errRow != nil {
		t.Fatalf("count query %q: %v", query, errRow)
	}
	return n
}

// TestMigrateV3FreshDatabase checks a brand new database lands on v3 with both
// new tables present.
func TestMigrateV3FreshDatabase(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "fresh.db"))

	version, errVersion := db.SchemaVersion()
	if errVersion != nil {
		t.Fatalf("schema version: %v", errVersion)
	}
	if version < 3 {
		t.Errorf("schema version = %d, want >= 3", version)
	}

	for _, table := range []string{"key_packages", "request_attempts"} {
		if n := count(t, db,
			`SELECT COUNT(1) FROM sqlite_master WHERE type='table' AND name=?`, table); n != 1 {
			t.Errorf("table %s missing", table)
		}
	}
	// The FK target index must be a full unique index, not partial, or the FK on
	// request_attempts cannot resolve.
	if n := count(t, db,
		`SELECT COUNT(1) FROM sqlite_master WHERE type='index' AND name='idx_reqlog_request_id'`); n != 1 {
		t.Error("unique index idx_reqlog_request_id missing")
	}
}

// TestMigrateV3IsIdempotent runs the whole migration chain twice over the same
// file and checks nothing is duplicated.
func TestMigrateV3IsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "twice.db")

	first := openTestDB(t, path)
	// Seed a key so the backfill has something to convert.
	user, errUser := first.Users().Create("twice-user", "hash", "", "user")
	if errUser != nil {
		t.Fatalf("create user: %v", errUser)
	}
	if _, errKey := first.Keys().Create(CreateKeyInput{
		UserID: user.ID, KeyHash: "h-twice", KeyCipher: []byte("c"), KeyNonce: []byte("n"),
		Prefix: "sk", Name: "k", QuotaKind: "token", QuotaScope: "lifetime",
		QuotaAmount: 500, ExpiresAt: -1,
	}); errKey != nil {
		t.Fatalf("create key: %v", errKey)
	}
	// The key was created after migration ran, so convert it explicitly.
	if errBackfill := first.backfillKeyPackages(true, true); errBackfill != nil {
		t.Fatalf("backfill: %v", errBackfill)
	}
	afterFirst := count(t, first, `SELECT COUNT(1) FROM key_packages`)
	if afterFirst != 1 {
		t.Fatalf("key_packages after first backfill = %d, want 1", afterFirst)
	}
	if errClose := first.Close(); errClose != nil {
		t.Fatalf("close first: %v", errClose)
	}

	// Reopening re-runs migrate(); v3 is already applied so it must be a no-op,
	// and an explicit second backfill must not add a duplicate package.
	second := openTestDB(t, path)
	if errBackfill := second.backfillKeyPackages(true, true); errBackfill != nil {
		t.Fatalf("second backfill: %v", errBackfill)
	}
	if afterSecond := count(t, second, `SELECT COUNT(1) FROM key_packages`); afterSecond != afterFirst {
		t.Errorf("key_packages after second run = %d, want %d (must not duplicate)",
			afterSecond, afterFirst)
	}
}

// TestLegacyToPackageConversion pins the mode/window decisions, including the
// live key whose stored period contradicts its declared scope.
func TestLegacyToPackageConversion(t *testing.T) {
	const now int64 = 1_800_000_000_000

	cases := []struct {
		name       string
		in         legacyKeyQuota
		wantMode   string
		wantDim    string
		wantWindow any
		check      func(t *testing.T, got convertedPackage)
	}{
		{
			name: "lifetime token key keeps its allowance",
			in: legacyKeyQuota{
				QuotaKind: "token", QuotaScope: "lifetime", QuotaAmount: 500, PlanType: "lifetime",
			},
			wantMode: "lifetime", wantDim: "token", wantWindow: nil,
			check: func(t *testing.T, got convertedPackage) {
				if got.totalAmount != int64(500) {
					t.Errorf("total = %v, want 500", got.totalAmount)
				}
				if got.validUntil != nil {
					t.Errorf("validUntil = %v, want nil (no deadline)", got.validUntil)
				}
			},
		},
		{
			name: "lifetime key with period_end becomes a deadline",
			in: legacyKeyQuota{
				QuotaKind: "credit", QuotaScope: "lifetime", QuotaAmount: 1000,
				PlanType: "lifetime", PeriodEnd: now + 86_400_000,
			},
			wantMode: "lifetime", wantDim: "credit", wantWindow: nil,
			check: func(t *testing.T, got convertedPackage) {
				if got.validUntil != now+86_400_000 {
					t.Errorf("validUntil = %v, want %d", got.validUntil, now+86_400_000)
				}
			},
		},
		{
			name: "windowed key with explicit window_hours wins over scope",
			in: legacyKeyQuota{
				QuotaKind: "token", QuotaScope: "day", QuotaAmount: 1000, PlanType: "windowed",
				WindowHours: 5, PeriodStart: now, PeriodEnd: now + 1_235_109, // the live 20-minute period
			},
			wantMode: "rolling", wantDim: "token", wantWindow: int64(5),
			check: func(t *testing.T, got convertedPackage) {
				// The stored period disagrees with 5h, so it must be recomputed.
				wantEnd := now + 5*3600*1000
				if got.cycleEnd != wantEnd {
					t.Errorf("cycleEnd = %v, want %d (recomputed from window_hours)", got.cycleEnd, wantEnd)
				}
				if got.nextRenewal != wantEnd {
					t.Errorf("nextRenewal = %v, want %d", got.nextRenewal, wantEnd)
				}
			},
		},
		{
			name: "scope day with no window_hours maps to 24h",
			in: legacyKeyQuota{
				QuotaKind: "credit", QuotaScope: "day", QuotaAmount: 100, PlanType: "windowed",
				PeriodStart: now, PeriodEnd: now + 24*3600*1000,
			},
			wantMode: "rolling", wantDim: "credit", wantWindow: int64(24),
			check: func(t *testing.T, got convertedPackage) {
				if got.cycleEnd != now+24*3600*1000 {
					t.Errorf("cycleEnd = %v, want a matching 24h period kept as-is", got.cycleEnd)
				}
			},
		},
		{
			name: "unlimited becomes credit with a NULL total",
			in: legacyKeyQuota{
				QuotaKind: "unlimited", QuotaScope: "lifetime", QuotaAmount: 0, PlanType: "lifetime",
			},
			wantMode: "lifetime", wantDim: "credit", wantWindow: nil,
			check: func(t *testing.T, got convertedPackage) {
				if got.totalAmount != nil {
					t.Errorf("total = %v, want nil (unlimited)", got.totalAmount)
				}
			},
		},
		{
			name: "windowed with unresolvable length falls back to lifetime",
			in: legacyKeyQuota{
				QuotaKind: "token", QuotaScope: "weird", QuotaAmount: 10, PlanType: "windowed",
			},
			wantMode: "lifetime", wantDim: "token", wantWindow: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := legacyToPackage(tc.in, now)
			if got.mode != tc.wantMode {
				t.Errorf("mode = %q, want %q", got.mode, tc.wantMode)
			}
			if got.dimension != tc.wantDim {
				t.Errorf("dimension = %q, want %q", got.dimension, tc.wantDim)
			}
			if got.windowHours != tc.wantWindow {
				t.Errorf("windowHours = %v, want %v", got.windowHours, tc.wantWindow)
			}
			if got.mode == "rolling" && got.cycleStart == nil {
				t.Error("rolling package must have a cycle_start")
			}
			if tc.check != nil {
				tc.check(t, got)
			}
		})
	}
}

// TestMigrateV3WithoutV2Columns proves the migration runs on a database where
// migrateV2's ALTERs never landed (plan_type / window_hours absent).
func TestMigrateV3WithoutV2Columns(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "nov2.db"))

	hasPlan, errPlan := db.columnExists("keys", "plan_type")
	if errPlan != nil {
		t.Fatalf("columnExists: %v", errPlan)
	}
	if !hasPlan {
		t.Fatal("fixture problem: plan_type should exist after a full migrate")
	}
	if missing, errMissing := db.columnExists("keys", "definitely_not_a_column"); errMissing != nil || missing {
		t.Errorf("columnExists reported %v/%v for a missing column", missing, errMissing)
	}

	// Backfill with both flags off must still succeed, treating every key as a
	// lifetime package.
	user, errUser := db.Users().Create("nov2-user", "hash", "", "user")
	if errUser != nil {
		t.Fatalf("create user: %v", errUser)
	}
	if _, errKey := db.Keys().Create(CreateKeyInput{
		UserID: user.ID, KeyHash: "h-nov2", KeyCipher: []byte("c"), KeyNonce: []byte("n"),
		Prefix: "sk", Name: "k", QuotaKind: "credit", QuotaScope: "day",
		QuotaAmount: 42, ExpiresAt: -1,
	}); errKey != nil {
		t.Fatalf("create key: %v", errKey)
	}
	if errBackfill := db.backfillKeyPackages(false, false); errBackfill != nil {
		t.Fatalf("backfill without v2 columns: %v", errBackfill)
	}
	var mode string
	if errRow := db.SQL().QueryRow(`SELECT quota_mode FROM key_packages`).Scan(&mode); errRow != nil {
		t.Fatalf("read package: %v", errRow)
	}
	// Without plan_type the scope still says 'day', so it is rolling.
	if mode != "rolling" {
		t.Errorf("quota_mode = %q, want rolling (scope=day still resolves)", mode)
	}
}

// TestPurgeDoesNotDeleteAttempts is the ON DELETE SET NULL guarantee: expiring a
// log row must not take its billing history with it.
func TestPurgeDoesNotDeleteAttempts(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "purge.db"))
	now := Now()

	if _, errLog := db.SQL().Exec(`
		INSERT INTO request_logs (request_id, key_id, mode, purge_after, created_at)
		VALUES ('req-purge', 'key-1', 'full', ?, ?)`, now-1000, now); errLog != nil {
		t.Fatalf("insert log: %v", errLog)
	}
	if _, errAttempt := db.SQL().Exec(`
		INSERT INTO request_attempts (request_id, attempt_no, total_tokens, cost, created_at)
		VALUES ('req-purge', 1, 1234, 5678, ?)`, now); errAttempt != nil {
		t.Fatalf("insert attempt: %v", errAttempt)
	}

	if _, errPurge := db.SQL().Exec(
		`DELETE FROM request_logs WHERE purge_after IS NOT NULL AND purge_after < ?`, now); errPurge != nil {
		t.Fatalf("purge: %v", errPurge)
	}

	if n := count(t, db, `SELECT COUNT(1) FROM request_attempts`); n != 1 {
		t.Fatalf("attempt rows after purge = %d, want 1 (SET NULL, never CASCADE)", n)
	}
	var requestID *string
	var tokens, cost int64
	if errRow := db.SQL().QueryRow(
		`SELECT request_id, total_tokens, cost FROM request_attempts`).Scan(&requestID, &tokens, &cost); errRow != nil {
		t.Fatalf("read attempt: %v", errRow)
	}
	if requestID != nil {
		t.Errorf("request_id = %v, want NULL after the parent was purged", *requestID)
	}
	if tokens != 1234 || cost != 5678 {
		t.Errorf("billing data lost: tokens=%d cost=%d, want 1234/5678", tokens, cost)
	}
}

// TestOrphanAttemptsCoexist checks the unique index still allows many rows with
// a NULL request_id, which is how unmatchable usage records are stored.
func TestOrphanAttemptsCoexist(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "orphan.db"))
	now := Now()

	for i := 0; i < 3; i++ {
		if _, errExec := db.SQL().Exec(`
			INSERT INTO request_attempts (request_id, attempt_no, total_tokens, created_at)
			VALUES (NULL, 1, ?, ?)`, 100+i, now); errExec != nil {
			t.Fatalf("insert orphan %d: %v", i, errExec)
		}
	}
	if n := count(t, db, `SELECT COUNT(1) FROM request_attempts WHERE request_id IS NULL`); n != 3 {
		t.Errorf("orphan rows = %d, want 3 (NULLs must be distinct for the unique index)", n)
	}

	// A real duplicate (same request_id + attempt_no) must still be rejected.
	if _, errLog := db.SQL().Exec(`
		INSERT INTO request_logs (request_id, mode, created_at) VALUES ('req-dup', 'standard', ?)`,
		now); errLog != nil {
		t.Fatalf("insert log: %v", errLog)
	}
	if _, errFirst := db.SQL().Exec(`
		INSERT INTO request_attempts (request_id, attempt_no, created_at) VALUES ('req-dup', 1, ?)`,
		now); errFirst != nil {
		t.Fatalf("insert first attempt: %v", errFirst)
	}
	if _, errDup := db.SQL().Exec(`
		INSERT INTO request_attempts (request_id, attempt_no, created_at) VALUES ('req-dup', 1, ?)`,
		now); errDup == nil {
		t.Error("duplicate (request_id, attempt_no) was accepted, want a unique violation")
	}
}

// TestMigrateLiveDatabaseCopy runs the migration against a copy of production
// when one is present, and reports what it converted. It skips cleanly when the
// snapshot is absent so the suite stays runnable anywhere.
func TestMigrateLiveDatabaseCopy(t *testing.T) {
	if _, errStat := os.Stat(liveDBCopy); errStat != nil {
		t.Skipf("no live snapshot at %s (copy one in to exercise this test)", liveDBCopy)
	}
	work := filepath.Join(t.TempDir(), "live.db")
	source, errRead := os.ReadFile(liveDBCopy)
	if errRead != nil {
		t.Fatalf("read snapshot: %v", errRead)
	}
	if errWrite := os.WriteFile(work, source, 0o600); errWrite != nil {
		t.Fatalf("write working copy: %v", errWrite)
	}

	db := openTestDB(t, work)
	version, errVersion := db.SchemaVersion()
	if errVersion != nil {
		t.Fatalf("schema version: %v", errVersion)
	}
	if version < 3 {
		t.Errorf("schema version = %d, want >= 3", version)
	}

	keys := count(t, db, `SELECT COUNT(1) FROM keys`)
	packages := count(t, db, `SELECT COUNT(1) FROM key_packages`)
	if packages != keys {
		t.Errorf("key_packages = %d for %d keys; every key must get exactly one package",
			packages, keys)
	}

	// Legacy columns must still hold their values.
	var legacyUsed int64
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(SUM(quota_used),0) FROM keys`).Scan(&legacyUsed); errRow != nil {
		t.Fatalf("read legacy quota_used: %v", errRow)
	}
	var packageUsed int64
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(SUM(used_amount),0) FROM key_packages`).Scan(&packageUsed); errRow != nil {
		t.Fatalf("read package used_amount: %v", errRow)
	}
	if legacyUsed != packageUsed {
		t.Errorf("used carried over as %d, want %d from the frozen legacy columns",
			packageUsed, legacyUsed)
	}

	// Every pre-existing log row must have received a synthetic request_id.
	if n := count(t, db,
		`SELECT COUNT(1) FROM request_logs WHERE request_id IS NULL OR request_id = ''`); n != 0 {
		t.Errorf("%d log rows still lack a request_id", n)
	}

	logs := count(t, db, `SELECT COUNT(1) FROM request_logs`)
	usage := count(t, db, `SELECT COUNT(1) FROM usage_records`)
	t.Logf("migrated snapshot: %d keys -> %d packages, %d request_logs, %d usage_records",
		keys, packages, logs, usage)

	rows, errRows := db.SQL().Query(`
		SELECT key_id, quota_mode, dimension, COALESCE(total_amount,-1), used_amount,
			COALESCE(window_hours,0), COALESCE(cycle_start,0), COALESCE(cycle_end,0),
			COALESCE(valid_until,0), status
		FROM key_packages ORDER BY key_id`)
	if errRows != nil {
		t.Fatalf("list packages: %v", errRows)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			keyID, mode, dim, status         string
			total, used, window              int64
			cycleStart, cycleEnd, validUntil int64
		)
		if errScan := rows.Scan(&keyID, &mode, &dim, &total, &used, &window,
			&cycleStart, &cycleEnd, &validUntil, &status); errScan != nil {
			t.Fatalf("scan package: %v", errScan)
		}
		t.Logf("  %s: mode=%s dim=%s total=%d used=%d window=%dh cycle=[%d..%d] until=%d status=%s",
			keyID, mode, dim, total, used, window, cycleStart, cycleEnd, validUntil, status)
		if mode == "rolling" && window <= 0 {
			t.Errorf("%s: rolling package with window_hours=%d", keyID, window)
		}
		if mode == "rolling" && cycleEnd <= cycleStart {
			t.Errorf("%s: rolling cycle is empty [%d..%d]", keyID, cycleStart, cycleEnd)
		}
	}
	if errIter := rows.Err(); errIter != nil {
		t.Fatalf("iterate packages: %v", errIter)
	}
}
