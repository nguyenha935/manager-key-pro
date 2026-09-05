package issue

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// seedPlan creates a catalog plan declaring two windows.
func seedPlan(t *testing.T, db *store.DB, name string) store.Package {
	t.Helper()
	pkg, errCreate := db.Packages().Create(store.CreatePackageInput{
		Name: name, QuotaKind: "credit", QuotaScope: "lifetime", QuotaAmount: 0,
		PriceCredit: 1000,
	})
	if errCreate != nil {
		t.Fatalf("create plan: %v", errCreate)
	}
	five := int64(1000)
	week := int64(10000)
	if errWindows := db.PackageWindows().ReplaceWindows(pkg.ID, []store.PackageWindow{
		{PackageID: pkg.ID, WindowHours: 5, Dimension: store.DimensionCredit, TotalAmount: &five},
		{PackageID: pkg.ID, WindowHours: 168, Dimension: store.DimensionCredit, TotalAmount: &week},
	}); errWindows != nil {
		t.Fatalf("declare windows: %v", errWindows)
	}
	return pkg
}

// TestKeyFromMultiWindowPlan: issuing a key from a plan with 2 declared windows
// attaches one AND-gated group with 2 members.
func TestKeyFromMultiWindowPlan(t *testing.T) {
	db := issueTestDB(t)
	user := seedUser(t, db, "win", 0)
	plan := seedPlan(t, db, "Plan 5h+7d")

	key, _, errKey := Key(db, testSecret(), user.ID, Spec{
		Name: "k1", QuotaKind: "credit", QuotaScope: "lifetime",
		PackageID: plan.ID, ExpiresAt: -1,
	}, "test")
	if errKey != nil {
		t.Fatalf("issue key: %v", errKey)
	}
	groups, errGroups := db.PackageGroups().ListGroups(key.ID)
	if errGroups != nil {
		t.Fatalf("list groups: %v", errGroups)
	}
	if len(groups) != 1 || len(groups[0].Members) != 2 {
		t.Fatalf("groups = %+v, want one group of 2 windows", groups)
	}
	var hours []int64
	for _, m := range groups[0].Members {
		hours = append(hours, m.WindowHours)
	}
	if hours[0] != 5 || hours[1] != 168 {
		t.Fatalf("windows = %v, want [5 168]", hours)
	}
}

// TestBuyMultiWindowPlan: a portal purchase attaches the whole group and the
// wallet is debited exactly once.
func TestBuyMultiWindowPlan(t *testing.T) {
	db := issueTestDB(t)
	user := seedUser(t, db, "win", 0)
	if _, errAdjust := db.Users().AdjustBalance(user.ID, 5000, store.ReasonRecharge, "test", "test", ""); errAdjust != nil {
		t.Fatalf("top up wallet: %v", errAdjust)
	}
	plan := seedPlan(t, db, "Buyable")

	_, keyID, _, errBuy := BuyPackage(db, testSecret(), user.ID, plan.ID, "new_key", "")
	if errBuy != nil {
		t.Fatalf("buy: %v", errBuy)
	}
	groups, errGroups := db.PackageGroups().ListGroups(keyID)
	if errGroups != nil {
		t.Fatalf("list: %v", errGroups)
	}
	if len(groups) != 1 || len(groups[0].Members) != 2 {
		t.Fatalf("groups = %+v", groups)
	}
	after, _ := db.Users().ByID(user.ID)
	if after.Balance != 4000 {
		t.Fatalf("balance = %d, want 4000 (single debit)", after.Balance)
	}
}

// TestWindowValidation: non-preset lengths, duplicates and >4 windows rejected.
func TestWindowValidation(t *testing.T) {
	db := issueTestDB(t)
	plan := seedPlan(t, db, "X")
	v := int64(50)
	if err := db.PackageWindows().ReplaceWindows(plan.ID, []store.PackageWindow{
		{PackageID: plan.ID, WindowHours: 3, Dimension: store.DimensionCredit, TotalAmount: &v},
	}); err == nil {
		t.Fatal("3h window accepted, want preset rejection")
	}
	if err := db.PackageWindows().ReplaceWindows(plan.ID, []store.PackageWindow{
		{PackageID: plan.ID, WindowHours: 5, Dimension: store.DimensionCredit, TotalAmount: &v},
		{PackageID: plan.ID, WindowHours: 5, Dimension: store.DimensionToken, TotalAmount: &v},
	}); err == nil {
		t.Fatal("duplicate 5h accepted")
	}
	if err := db.PackageWindows().ReplaceWindows(plan.ID, []store.PackageWindow{
		{PackageID: plan.ID, WindowHours: 5, Dimension: store.DimensionCredit, TotalAmount: &v},
		{PackageID: plan.ID, WindowHours: 168, Dimension: store.DimensionCredit, TotalAmount: &v},
		{PackageID: plan.ID, WindowHours: 240, Dimension: store.DimensionCredit, TotalAmount: &v},
		{PackageID: plan.ID, WindowHours: 720, Dimension: store.DimensionCredit, TotalAmount: &v},
	}); err != nil {
		t.Fatalf("valid 4-window plan rejected: %v", err)
	}
	if err := db.PackageWindows().ReplaceWindows(plan.ID, append(
		make([]store.PackageWindow, 0, 5),
		store.PackageWindow{PackageID: plan.ID, WindowHours: 5, Dimension: store.DimensionCredit, TotalAmount: &v},
		store.PackageWindow{PackageID: plan.ID, WindowHours: 168, Dimension: store.DimensionCredit, TotalAmount: &v},
		store.PackageWindow{PackageID: plan.ID, WindowHours: 240, Dimension: store.DimensionCredit, TotalAmount: &v},
		store.PackageWindow{PackageID: plan.ID, WindowHours: 720, Dimension: store.DimensionCredit, TotalAmount: &v},
		store.PackageWindow{PackageID: plan.ID, WindowHours: 720, Dimension: store.DimensionToken, TotalAmount: &v},
	)); err == nil {
		t.Fatal("5 windows accepted")
	}
}
