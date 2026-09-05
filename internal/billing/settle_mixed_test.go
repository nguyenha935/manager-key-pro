package billing

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// The mis-charge shape, pinned so it cannot come back: one group with a token
// line and a credit line, settled through SettleHold — the wallet/legacy entry
// that has no dimension. The old code charged BOTH lines the same figure (probe:
// token 4000 AND credit 50 for a single 4000 spend). A credit figure on a
// token-metered line is a number from the wrong scale.
//
// With the fix the unit comes from the reservation rows themselves; a line in
// another unit is released rather than charged, and the real multi-unit
// conversion path is SettleWindows, which gets the usage record.
func TestSettleHoldMixedUnitsChargesOnlyItsOwnUnit(t *testing.T) {
	db := openBillingDB(t)
	tok, cr := int64(10_000), int64(50)
	key := seedKeyOnly(t, db)
	if err := UpdatePrice(db, Price{Model: "m", InputPerMtok: 1_000_000, OutputPerMtok: 1_000_000, HoldMultiplier: 1.5}); err != nil {
		t.Fatalf("seed price: %v", err)
	}
	if _, err := db.PackageGroups().CreateGroup(store.CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "mixed", QuotaMode: store.QuotaModeLifetime,
		Windows: []store.GroupWindow{
			{Dimension: store.DimensionToken, TotalAmount: &tok},
			{Dimension: store.DimensionCredit, TotalAmount: &cr},
		},
		CreatedBy: "test",
	}); err != nil {
		t.Fatal(err)
	}
	if _, errHold := PlaceHold(db, "req-mixed", key.ID, "m"); errHold != nil {
		t.Fatalf("hold: %v", errHold)
	}

	settled, errSettle := SettleHold(db, "req-mixed", key.ID, 4_000, store.Now())
	if errSettle != nil {
		t.Fatalf("settle: %v", errSettle)
	}
	if settled.Applied != 4_000 {
		t.Fatalf("applied = %d, want exactly the token figure 4000 (old code: 4050)", settled.Applied)
	}

	pkgs, errList := db.KeyPackages().ListByKey(key.ID)
	if errList != nil {
		t.Fatal(errList)
	}
	for _, p := range pkgs {
		switch p.Dimension {
		case store.DimensionToken:
			if p.UsedAmount != 4_000 {
				t.Errorf("token line used = %d, want 4000", p.UsedAmount)
			}
		case store.DimensionCredit:
			if p.UsedAmount != 0 {
				t.Errorf("credit line absorbed %d from a token-figure settle — wrong scale", p.UsedAmount)
			}
		}
	}
}

func openBillingDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "billing.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
