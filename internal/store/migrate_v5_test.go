package store

import (
	"path/filepath"
	"testing"
)

// TestMigrateV5FreshDatabase: a fresh database lands on v5 and carries the three
// columns v5 adds.
func TestMigrateV5FreshDatabase(t *testing.T) {
	db, errOpen := Open(filepath.Join(t.TempDir(), "t.db"))
	if errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	defer db.Close()

	version, errVersion := db.SchemaVersion()
	if errVersion != nil {
		t.Fatalf("version: %v", errVersion)
	}
	if version < 5 {
		t.Fatalf("version = %d, want at least 5", version)
	}
	for _, col := range []struct{ table, column string }{
		{"key_packages", "group_priority"},
		{"packages", "quota_mode"},
		{"package_windows", "period_hours"},
	} {
		if !hasColumn(t, db, col.table, col.column) {
			t.Fatalf("%s.%s missing", col.table, col.column)
		}
	}
}

// TestMigrateV5IsIdempotent: re-running v5 must not fail on the columns it
// already added, and must not move a priority the owner has since set.
func TestMigrateV5IsIdempotent(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "v5idem")
	group, errCreate := db.PackageGroups().CreateGroup(CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Plan", QuotaMode: QuotaModeRolling,
		GroupPriority: 7,
		Windows: []GroupWindow{
			{Dimension: DimensionCredit, TotalAmount: amount(100), WindowHours: 5},
		}, CreatedBy: "test"})
	if errCreate != nil {
		t.Fatalf("create group: %v", errCreate)
	}

	if errAgain := db.migrateV5(); errAgain != nil {
		t.Fatalf("second migrateV5: %v", errAgain)
	}

	groups, errList := db.PackageGroups().ListGroups(key.ID)
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(groups))
	}
	if groups[0].Priority != 7 {
		t.Fatalf("priority = %d after re-migrate, want 7 (backfill must skip rows that already have one)", groups[0].Priority)
	}
	if groups[0].ID != group.ID {
		t.Fatalf("group id = %q, want %q", groups[0].ID, group.ID)
	}
}

// TestMigrateV5BackfillsFromMemberPriority: rows written before v5 have no
// group_priority, and the backfill must freeze the order they already had —
// lowest member priority in the group.
func TestMigrateV5BackfillsFromMemberPriority(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "v5backfill")
	group, errCreate := db.PackageGroups().CreateGroup(CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Legacy", QuotaMode: QuotaModeRolling,
		Windows: []GroupWindow{
			{Dimension: DimensionCredit, TotalAmount: amount(100), WindowHours: 5, Priority: 40},
			{Dimension: DimensionCredit, TotalAmount: amount(900), WindowHours: 168, Priority: 90},
		}, CreatedBy: "test"})
	if errCreate != nil {
		t.Fatalf("create group: %v", errCreate)
	}

	// Simulate a v4 row: the column exists but was never written.
	if _, errNull := db.SQL().Exec(
		`UPDATE key_packages SET group_priority = NULL WHERE key_id = ?`, key.ID); errNull != nil {
		t.Fatalf("null out group_priority: %v", errNull)
	}
	if errMigrate := db.migrateV5(); errMigrate != nil {
		t.Fatalf("migrateV5: %v", errMigrate)
	}

	groups, errList := db.PackageGroups().ListGroups(key.ID)
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	if len(groups) != 1 || groups[0].ID != group.ID {
		t.Fatalf("groups = %+v, want the one group back", groups)
	}
	if groups[0].Priority != 40 {
		t.Fatalf("priority = %d, want 40 (lowest member priority)", groups[0].Priority)
	}
	for _, m := range groups[0].Members {
		if m.GroupPriority != 40 {
			t.Fatalf("member %s group_priority = %d, want every member to share 40", m.ID, m.GroupPriority)
		}
	}
}

// TestMigrateV5PackageQuotaMode: catalog plans get their total kind from the
// legacy plan_type/quota_scope pair, one of the two values and nothing else.
func TestMigrateV5PackageQuotaMode(t *testing.T) {
	db := kpTestDB(t)
	windowed, errWindowed := db.Packages().Create(CreatePackageInput{
		Name: "Rolling plan", QuotaKind: "token", QuotaScope: "day",
		QuotaAmount: 1000, PriceCredit: 10,
	})
	if errWindowed != nil {
		t.Fatalf("create windowed: %v", errWindowed)
	}
	once, errOnce := db.Packages().Create(CreatePackageInput{
		Name: "Lifetime plan", QuotaKind: "token", QuotaScope: "lifetime",
		QuotaAmount: 1000, PriceCredit: 10,
	})
	if errOnce != nil {
		t.Fatalf("create lifetime: %v", errOnce)
	}
	if windowed.QuotaMode != QuotaModeRolling {
		t.Fatalf("windowed quota_mode = %q, want %q", windowed.QuotaMode, QuotaModeRolling)
	}
	if once.QuotaMode != QuotaModeLifetime {
		t.Fatalf("lifetime quota_mode = %q, want %q", once.QuotaMode, QuotaModeLifetime)
	}

	// Blank them out like a v4 row, then let the backfill decide.
	if _, errNull := db.SQL().Exec(`UPDATE packages SET quota_mode = NULL`); errNull != nil {
		t.Fatalf("null out quota_mode: %v", errNull)
	}
	if errMigrate := db.migrateV5(); errMigrate != nil {
		t.Fatalf("migrateV5: %v", errMigrate)
	}
	reloadedWindowed, errW := db.Packages().ByID(windowed.ID)
	if errW != nil {
		t.Fatalf("reload windowed: %v", errW)
	}
	reloadedOnce, errO := db.Packages().ByID(once.ID)
	if errO != nil {
		t.Fatalf("reload lifetime: %v", errO)
	}
	if reloadedWindowed.QuotaMode != QuotaModeRolling {
		t.Fatalf("backfilled windowed = %q, want %q", reloadedWindowed.QuotaMode, QuotaModeRolling)
	}
	if reloadedOnce.QuotaMode != QuotaModeLifetime {
		t.Fatalf("backfilled lifetime = %q, want %q", reloadedOnce.QuotaMode, QuotaModeLifetime)
	}
}

func hasColumn(t *testing.T, db *DB, table, column string) bool {
	t.Helper()
	rows, errQuery := db.SQL().Query(`SELECT name FROM pragma_table_info(?)`, table)
	if errQuery != nil {
		t.Fatalf("pragma_table_info(%s): %v", table, errQuery)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if errScan := rows.Scan(&name); errScan != nil {
			t.Fatalf("scan column: %v", errScan)
		}
		if name == column {
			return true
		}
	}
	if errRows := rows.Err(); errRows != nil {
		t.Fatalf("iterate columns: %v", errRows)
	}
	return false
}
