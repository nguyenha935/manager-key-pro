package store

import (
	"testing"
)

// TestQuotaLinesSamePeriodDifferentUnits: "100k tokens AND 20 requests, both per
// 5h" is one plan with two lines. v4's UNIQUE(package_id, window_hours) made this
// impossible, which is the single most common shape sellers actually offer.
func TestQuotaLinesSamePeriodDifferentUnits(t *testing.T) {
	db := kpTestDB(t)
	plan := mustPlan(t, db, "Same period two units")

	if errReplace := db.PackageWindows().ReplaceWindows(plan.ID, []PackageWindow{
		{PackageID: plan.ID, WindowHours: 5, Dimension: DimensionToken, TotalAmount: amount(100_000)},
		{PackageID: plan.ID, WindowHours: 5, Dimension: DimensionRequest, TotalAmount: amount(20)},
	}); errReplace != nil {
		t.Fatalf("two units on one period rejected: %v", errReplace)
	}

	lines, errList := db.PackageWindows().ListByPackage(plan.ID)
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	if len(lines) != 2 {
		t.Fatalf("lines = %d, want 2", len(lines))
	}
}

// TestQuotaLineDuplicateUnitAndPeriodRejected: the same unit over the same period
// twice means one of the two could never bind, so it stays an error.
func TestQuotaLineDuplicateUnitAndPeriodRejected(t *testing.T) {
	db := kpTestDB(t)
	plan := mustPlan(t, db, "Duplicate line")

	if errReplace := db.PackageWindows().ReplaceWindows(plan.ID, []PackageWindow{
		{PackageID: plan.ID, WindowHours: 5, Dimension: DimensionToken, TotalAmount: amount(1)},
		{PackageID: plan.ID, WindowHours: 5, Dimension: DimensionToken, TotalAmount: amount(2)},
	}); errReplace == nil {
		t.Fatal("duplicate unit+period accepted, want rejection")
	}
}

// TestQuotaLineAnyPeriodAndNoPeriod: periods are not a whitelist. A custom length
// is allowed, and 0 is a line with no period at all — a lifetime plan's line.
func TestQuotaLineAnyPeriodAndNoPeriod(t *testing.T) {
	db := kpTestDB(t)
	plan := mustPlan(t, db, "Custom periods")

	if errReplace := db.PackageWindows().ReplaceWindows(plan.ID, []PackageWindow{
		{PackageID: plan.ID, WindowHours: 6, Dimension: DimensionToken, TotalAmount: amount(1000)},
		{PackageID: plan.ID, WindowHours: 2160, Dimension: DimensionCredit, TotalAmount: amount(50)},
		{PackageID: plan.ID, WindowHours: 0, Dimension: DimensionRequest, TotalAmount: amount(9)},
	}); errReplace != nil {
		t.Fatalf("custom periods rejected: %v", errReplace)
	}

	lines, errList := db.PackageWindows().ListByPackage(plan.ID)
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	if len(lines) != 3 {
		t.Fatalf("lines = %d, want 3", len(lines))
	}
	byPeriod := map[int64]PackageWindow{}
	for _, l := range lines {
		byPeriod[l.WindowHours] = l
	}
	for _, want := range []int64{6, 2160, 0} {
		if _, ok := byPeriod[want]; !ok {
			t.Fatalf("period %dh missing from %+v", want, lines)
		}
	}

	if errRange := db.PackageWindows().ReplaceWindows(plan.ID, []PackageWindow{
		{PackageID: plan.ID, WindowHours: maxWindowHours + 1, Dimension: DimensionToken, TotalAmount: amount(1)},
	}); errRange == nil {
		t.Fatal("absurd period accepted, want rejection")
	}
}

// TestQuotaLineUnlimited: a line left blank is stored as unlimited rather than
// zero — "not configured" and "configured as none" are different answers.
func TestQuotaLineUnlimited(t *testing.T) {
	db := kpTestDB(t)
	plan := mustPlan(t, db, "Unlimited line")

	if errReplace := db.PackageWindows().ReplaceWindows(plan.ID, []PackageWindow{
		{PackageID: plan.ID, WindowHours: 5, Dimension: DimensionToken, TotalAmount: nil},
		{PackageID: plan.ID, WindowHours: 5, Dimension: DimensionRequest, TotalAmount: amount(0)},
	}); errReplace != nil {
		t.Fatalf("replace: %v", errReplace)
	}
	lines, errList := db.PackageWindows().ListByPackage(plan.ID)
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	var sawUnlimited, sawZero bool
	for _, l := range lines {
		if l.Dimension == DimensionToken {
			sawUnlimited = l.TotalAmount == nil
		}
		if l.Dimension == DimensionRequest {
			sawZero = l.TotalAmount != nil && *l.TotalAmount == 0
		}
	}
	if !sawUnlimited {
		t.Fatal("blank line did not round-trip as unlimited")
	}
	if !sawZero {
		t.Fatal("zero line did not round-trip as zero")
	}
}

func mustPlan(t *testing.T, db *DB, name string) Package {
	t.Helper()
	plan, errCreate := db.Packages().Create(CreatePackageInput{
		Name: name, QuotaKind: "token", QuotaScope: "day",
		QuotaAmount: 1000, PriceCredit: 10,
	})
	if errCreate != nil {
		t.Fatalf("create plan %q: %v", name, errCreate)
	}
	return plan
}
