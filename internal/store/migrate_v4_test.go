package store

import (
	"path/filepath"
	"testing"
)

// TestMigrateV4FreshDatabase checks the v4 objects exist on a fresh DB and the
// version gate landed.
func TestMigrateV4FreshDatabase(t *testing.T) {
	db, errOpen := Open(filepath.Join(t.TempDir(), "t.db"))
	if errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	defer db.Close()

	version, errVersion := db.SchemaVersion()
	if errVersion != nil {
		t.Fatalf("version: %v", errVersion)
	}
	// Fresh databases run every migration, so the version is whatever the newest
	// one set. This test only owns v4, so it asserts the v4 gate has passed
	// rather than pinning a number every later migration would have to bump.
	if version < 4 {
		t.Fatalf("version = %d, want at least 4", version)
	}
	for _, table := range []string{"package_windows", "reservation_packages", "upstream_accounts", "pricing_base"} {
		var cnt int
		if errQuery := db.SQL().QueryRow(
			`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`,
			table).Scan(&cnt); errQuery != nil {
			t.Fatalf("check %s: %v", table, errQuery)
		}
		if cnt != 1 {
			t.Fatalf("table %s missing", table)
		}
	}
}

// TestMigrateV4IsIdempotent: calling migrateV4 again must not fail on the
// already-added columns (isDuplicateColumn path) and must not duplicate rows.
func TestMigrateV4IsIdempotent(t *testing.T) {
	db, errOpen := Open(filepath.Join(t.TempDir(), "t.db"))
	if errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	defer db.Close()

	key := kpSeedKey(t, db, "idem")
	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeRolling,
		Dimension: DimensionCredit, TotalAmount: amount(1000), WindowHours: 24,
	})

	if errAgain := db.migrateV4(); errAgain != nil {
		t.Fatalf("second migrateV4: %v", errAgain)
	}

	reloaded := reload(t, db, pkg.ID)
	if reloaded.GroupID != "grp-"+pkg.ID {
		t.Fatalf("group_id = %q, want singleton grp-%s", reloaded.GroupID, pkg.ID)
	}
	var groups int
	if errQuery := db.SQL().QueryRow(
		`SELECT COUNT(DISTINCT group_id) FROM key_packages`).Scan(&groups); errQuery != nil {
		t.Fatalf("count groups: %v", errQuery)
	}
	if groups != 1 {
		t.Fatalf("distinct groups = %d, want 1", groups)
	}
}

// TestMigrateV4UpgradesExistingRows: a v3-style package (no group) and an open
// reservation must be backfilled into singleton group / reservation_packages.
func TestMigrateV4UpgradesExistingRows(t *testing.T) {
	db, errOpen := Open(filepath.Join(t.TempDir(), "t.db"))
	if errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	defer db.Close()

	key := kpSeedKey(t, db, "upgrade")
	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeRolling,
		Dimension: DimensionCredit, TotalAmount: amount(1000), WindowHours: 24,
	})
	now := Now()
	if _, errExec := db.SQL().Exec(`INSERT INTO reservations
		(reservation_id, key_id, user_id, model, hold, source, status, created_at, key_package_id)
		VALUES ('res_v4test', ?, ?, 'm', 100, 'key_quota', 'open', ?, ?)`,
		key.ID, key.UserID, now, pkg.ID); errExec != nil {
		t.Fatalf("seed reservation: %v", errExec)
	}

	// Simulate the upgrade: clear the group and the reservation_packages row.
	if _, errExec := db.SQL().Exec(`UPDATE key_packages SET group_id = NULL`); errExec != nil {
		t.Fatalf("clear group: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`DELETE FROM reservation_packages`); errExec != nil {
		t.Fatalf("clear reservation_packages: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`UPDATE schema_meta SET version = 3 WHERE id = 1`); errExec != nil {
		t.Fatalf("downgrade version: %v", errExec)
	}
	if errMigrate := db.migrate(); errMigrate != nil {
		t.Fatalf("re-migrate: %v", errMigrate)
	}

	reloaded := reload(t, db, pkg.ID)
	if reloaded.GroupID != "grp-"+pkg.ID {
		t.Fatalf("group backfill = %q", reloaded.GroupID)
	}
	var rpAmount int64
	if errQuery := db.SQL().QueryRow(
		`SELECT amount FROM reservation_packages WHERE reservation_id = 'res_v4test' AND key_package_id = ?`,
		pkg.ID).Scan(&rpAmount); errQuery != nil {
		t.Fatalf("reservation_packages backfill: %v", errQuery)
	}
	if rpAmount != 100 {
		t.Fatalf("reservation_packages amount = %d, want 100", rpAmount)
	}
}

// TestMigrateV4LegacyPackageWindow: a legacy windowed catalog plan gets a
// package_windows row on upgrade.
func TestMigrateV4LegacyPackageWindow(t *testing.T) {
	db, errOpen := Open(filepath.Join(t.TempDir(), "t.db"))
	if errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	defer db.Close()

	if _, errExec := db.SQL().Exec(`INSERT INTO packages
		(id, name, quota_kind, quota_scope, quota_amount, duration_days, price_credit, created_at)
		VALUES ('pkg_legacywin', 'Legacy Win', 'credit', 'week', 5000, -1, 0, ?)`, Now()); errExec != nil {
		t.Fatalf("seed legacy package: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`DELETE FROM package_windows`); errExec != nil {
		t.Fatalf("clear windows: %v", errExec)
	}
	if errAgain := db.migrateV4(); errAgain != nil {
		t.Fatalf("migrateV4: %v", errAgain)
	}
	var hours int64
	var total int64
	if errQuery := db.SQL().QueryRow(`SELECT window_hours, COALESCE(total_amount, -1)
		FROM package_windows WHERE package_id = 'pkg_legacywin'`).Scan(&hours, &total); errQuery != nil {
		t.Fatalf("package_windows backfill: %v", errQuery)
	}
	if hours != 168 || total != 5000 {
		t.Fatalf("window = (%d, %d), want (168, 5000)", hours, total)
	}
}
