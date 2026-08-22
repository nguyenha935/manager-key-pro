package store

import (
	"errors"
	"path/filepath"
	"testing"
)

// TestMigrateV6FreshDatabase: a fresh database lands on v6 and carries the new
// table with the stated columns.
func TestMigrateV6FreshDatabase(t *testing.T) {
	db, errOpen := Open(filepath.Join(t.TempDir(), "t.db"))
	if errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	version, errVersion := db.SchemaVersion()
	if errVersion != nil {
		t.Fatalf("version: %v", errVersion)
	}
	if version < 6 {
		t.Fatalf("version = %d, want at least 6", version)
	}
	for _, col := range []string{"scope", "scope_id", "multiplier", "note", "updated_at"} {
		if !hasColumn(t, db, "price_multipliers", col) {
			t.Fatalf("price_multipliers.%s missing", col)
		}
	}
}

// TestMigrateV6IsIdempotent: re-running v6 must not fail on the table it already
// created, and must not disturb rows the operator has since written.
func TestMigrateV6IsIdempotent(t *testing.T) {
	db := kpTestDB(t)
	if errSet := db.PriceMultipliers().Set(MultiplierScopeProvider, "anthropic", 1.5, "markup"); errSet != nil {
		t.Fatalf("set: %v", errSet)
	}

	if errAgain := db.migrateV6(); errAgain != nil {
		t.Fatalf("second migrateV6: %v", errAgain)
	}
	if errThird := db.migrateV6(); errThird != nil {
		t.Fatalf("third migrateV6: %v", errThird)
	}

	rows, errList := db.PriceMultipliers().List()
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	if len(rows) != 1 || rows[0].Multiplier != 1.5 || rows[0].Note != "markup" {
		t.Fatalf("rows after re-migration = %+v, want the one row untouched", rows)
	}
	version, _ := db.SchemaVersion()
	if version < 6 {
		t.Fatalf("version = %d, want at least 6", version)
	}
}

// TestPriceMultipliersCRUD covers the round trip: set, get, list, overwrite,
// delete.
func TestPriceMultipliersCRUD(t *testing.T) {
	db := kpTestDB(t)
	repo := db.PriceMultipliers()

	if _, ok, err := repo.Get(MultiplierScopeProvider, "anthropic"); err != nil || ok {
		t.Fatalf("empty table: ok = %v, err = %v, want false/nil", ok, err)
	}

	if errSet := repo.Set(MultiplierScopeProvider, "anthropic", 1.5, "cost of goods"); errSet != nil {
		t.Fatalf("set provider: %v", errSet)
	}
	if errSet := repo.Set(MultiplierScopeKey, "key_abc", 0.5, "loyal customer"); errSet != nil {
		t.Fatalf("set key: %v", errSet)
	}

	got, ok, errGet := repo.Get(MultiplierScopeProvider, "anthropic")
	if errGet != nil || !ok || got != 1.5 {
		t.Fatalf("get provider = %v/%v/%v, want 1.5/true/nil", got, ok, errGet)
	}

	// Overwrite must replace, not duplicate: the primary key is (scope, scope_id).
	if errSet := repo.Set(MultiplierScopeProvider, "anthropic", 2, "raised"); errSet != nil {
		t.Fatalf("overwrite: %v", errSet)
	}
	rows, errList := repo.List()
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2 (overwrite must not insert a second row)", len(rows))
	}
	// List is ordered by scope then scope_id: 'key' sorts before 'provider'.
	if rows[0].Scope != MultiplierScopeKey || rows[1].Scope != MultiplierScopeProvider {
		t.Fatalf("order = %q,%q, want key then provider", rows[0].Scope, rows[1].Scope)
	}
	if rows[1].Multiplier != 2 || rows[1].Note != "raised" {
		t.Fatalf("overwritten row = %+v, want 2/raised", rows[1])
	}
	if rows[1].UpdatedAt == 0 {
		t.Errorf("updated_at not stamped")
	}

	if errDelete := repo.Delete(MultiplierScopeProvider, "anthropic"); errDelete != nil {
		t.Fatalf("delete: %v", errDelete)
	}
	if _, ok, _ := repo.Get(MultiplierScopeProvider, "anthropic"); ok {
		t.Errorf("row still present after delete")
	}
	// Deleting again is not an error: the desired state already holds.
	if errDelete := repo.Delete(MultiplierScopeProvider, "anthropic"); errDelete != nil {
		t.Errorf("second delete: %v, want nil", errDelete)
	}
}

// TestPriceMultipliersRejectsInvalid pins the validation the schema deliberately
// does not do.
func TestPriceMultipliersRejectsInvalid(t *testing.T) {
	db := kpTestDB(t)
	repo := db.PriceMultipliers()

	cases := []struct {
		name    string
		scope   string
		scopeID string
		mult    float64
		wantErr error
	}{
		{"zero makes everything free", MultiplierScopeProvider, "anthropic", 0, ErrInvalidMultiplier},
		{"negative credits the customer", MultiplierScopeKey, "key_abc", -1, ErrInvalidMultiplier},
		{"above the ceiling is a units mistake", MultiplierScopeProvider, "anthropic", 1001, ErrInvalidMultiplier},
		{"unknown scope", "model", "gpt-4o", 1.5, ErrInvalidMultiplierScope},
		{"empty scope", "", "gpt-4o", 1.5, ErrInvalidMultiplierScope},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errSet := repo.Set(tc.scope, tc.scopeID, tc.mult, "")
			if !errors.Is(errSet, tc.wantErr) {
				t.Fatalf("Set error = %v, want %v", errSet, tc.wantErr)
			}
		})
	}
	// An empty scope_id is rejected too, though it has no sentinel.
	if errSet := repo.Set(MultiplierScopeKey, "  ", 1.5, ""); errSet == nil {
		t.Errorf("empty scope_id accepted, want an error")
	}
	// The ceiling itself is allowed: it is a bound, not an exclusion.
	if errSet := repo.Set(MultiplierScopeProvider, "anthropic", MaxPriceMultiplier, ""); errSet != nil {
		t.Errorf("multiplier at the ceiling rejected: %v", errSet)
	}
	// Nothing invalid landed.
	rows, _ := repo.List()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want only the one valid write", len(rows))
	}

	// Get and Delete validate the same way.
	if _, _, errGet := repo.Get("nonsense", "x"); !errors.Is(errGet, ErrInvalidMultiplierScope) {
		t.Errorf("Get scope error = %v, want ErrInvalidMultiplierScope", errGet)
	}
	if errDelete := repo.Delete("nonsense", "x"); !errors.Is(errDelete, ErrInvalidMultiplierScope) {
		t.Errorf("Delete scope error = %v, want ErrInvalidMultiplierScope", errDelete)
	}
}

// TestPriceMultipliersGetIgnoresCorruptRow: a value written behind the repo's
// back (hand-edited database) must read as "no multiplier", never as a free or
// insane charge.
func TestPriceMultipliersGetIgnoresCorruptRow(t *testing.T) {
	db := kpTestDB(t)
	if _, errExec := db.SQL().Exec(`
		INSERT INTO price_multipliers (scope, scope_id, multiplier, updated_at)
		VALUES ('provider', 'anthropic', 0, ?)`, Now()); errExec != nil {
		t.Fatalf("hand-insert: %v", errExec)
	}
	got, ok, errGet := db.PriceMultipliers().Get(MultiplierScopeProvider, "anthropic")
	if errGet != nil {
		t.Fatalf("get: %v", errGet)
	}
	if ok || got != 0 {
		t.Fatalf("get = %v/%v, want 0/false (a 0 row must not make calls free)", got, ok)
	}
}

// TestPriceMultipliersScopeNormalised: scope is matched case-insensitively and
// trimmed, so an admin form's stray whitespace does not create a second row.
func TestPriceMultipliersScopeNormalised(t *testing.T) {
	db := kpTestDB(t)
	repo := db.PriceMultipliers()
	if errSet := repo.Set(" PROVIDER ", " anthropic ", 1.25, ""); errSet != nil {
		t.Fatalf("set: %v", errSet)
	}
	got, ok, errGet := repo.Get(MultiplierScopeProvider, "anthropic")
	if errGet != nil || !ok || got != 1.25 {
		t.Fatalf("get = %v/%v/%v, want 1.25/true/nil", got, ok, errGet)
	}
}
