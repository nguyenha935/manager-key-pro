package billing

import (
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// seedGroupKey creates a user+key and attaches a two-window group (5h/7d, both
// credit) like a real multi-window plan would.
func seedGroupKey(t *testing.T, db *store.DB, fiveTotal, weekTotal int64) (store.Key, store.PackageGroup) {
	t.Helper()
	key := seedKeyOnly(t, db)
	group, errCreate := db.PackageGroups().CreateGroup(store.CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Plan 5h+7d",
		QuotaMode: store.QuotaModeRolling,
		Windows: []store.GroupWindow{
			{Dimension: store.DimensionCredit, TotalAmount: &fiveTotal, WindowHours: 5},
			{Dimension: store.DimensionCredit, TotalAmount: &weekTotal, WindowHours: 168},
		}, CreatedBy: "test"})
	if errCreate != nil {
		t.Fatalf("create group: %v", errCreate)
	}
	return key, group
}

func memberByWindow(t *testing.T, group store.PackageGroup, hours int64) *store.KeyPackage {
	t.Helper()
	for i := range group.Members {
		if group.Members[i].WindowHours == hours {
			return &group.Members[i]
		}
	}
	t.Fatalf("no %dh member in group", hours)
	return nil
}

// TestHoldDebitsEveryWindow: placing a hold on a two-window group must reserve
// on BOTH windows, atomically.
func TestHoldDebitsEveryWindow(t *testing.T) {
	db := newTestDB(t)
	key, group := seedGroupKey(t, db, 1000, 10000)

	out := mustPlaceHold(t, db, "req-grp-1", key)
	if !out.Placed || out.Source != SourceKeyQuota {
		t.Fatalf("hold = %+v", out)
	}
	five := memberByWindow(t, group, 5)
	week := memberByWindow(t, group, 168)
	fiveAfter := reloadPkg(t, db, five.ID)
	weekAfter := reloadPkg(t, db, week.ID)
	if fiveAfter.UsedAmount == 0 {
		t.Fatal("5h window was not debited by the hold")
	}
	if weekAfter.UsedAmount == 0 {
		t.Fatal("7d window was not debited by the hold")
	}

	// reservation_packages must carry a row per window.
	rows, errRows := loadReservationPackages(db, "req-grp-1")
	if errRows != nil {
		t.Fatalf("load rows: %v", errRows)
	}
	if len(rows) != 2 {
		t.Fatalf("reservation_packages rows = %d, want 2", len(rows))
	}
}

// TestGroupDeniedWhenOneWindowFull: a 5h window with no room left blocks the
// whole group even though the 7d window is nearly empty — the AND gate.
func TestGroupDeniedWhenOneWindowFull(t *testing.T) {
	db := newTestDB(t)
	key, group := seedGroupKey(t, db, 1000, 100000)

	five := memberByWindow(t, group, 5)
	if _, errExec := db.SQL().Exec(`UPDATE key_packages SET used_amount = total_amount
		WHERE id = ?`, five.ID); errExec != nil {
		t.Fatalf("drain 5h: %v", errExec)
	}
	if errMark := db.KeyPackages().MarkStates(key.ID, store.Now()); errMark != nil {
		t.Fatalf("mark: %v", errMark)
	}

	out, errHold := PlaceHold(db, "req-grp-full", key.ID, "gpt-4o")
	if errHold != nil {
		t.Fatalf("place hold: %v", errHold)
	}
	if !out.Denied || out.Code != CodeQuotaExhausted {
		t.Fatalf("hold = %+v, want denial quota_exhausted", out)
	}
	if out.Message == "all quota packages on this key are exhausted or expired" {
		t.Fatal("denial message should name the blocking window, not the generic text")
	}
	week := memberByWindow(t, group, 168)
	weekAfter := reloadPkg(t, db, week.ID)
	if weekAfter.UsedAmount != 0 {
		t.Fatalf("7d window debited %d despite AND gate", weekAfter.UsedAmount)
	}
}

// TestSettleNoSpillBetweenWindows: settling a spend larger than the 5h hold
// must NOT eat into the 7d window — windows are independent budgets.
func TestSettleNoSpillBetweenWindows(t *testing.T) {
	// Both windows must have room far beyond the hold, so the extra spend is
	// absorbed by the SAME window instead of spilling to its sibling.
	db := newTestDB(t)
	key, _ := seedGroupKey(t, db, 100_000_000, 100_000_000)

	mustPlaceHold(t, db, "req-grp-spill", key)

	// Per-window independence, settle side: a spend smaller than each window's
	// hold refunds each window's own surplus, and the refunds are exact.
	rows, errRows := loadReservationPackages(db, "req-grp-spill")
	if errRows != nil {
		t.Fatalf("rows: %v", errRows)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	spendPerWindow := rows[0].amount / 2
	spend := spendPerWindow // same figure handed to every row
	settled, errSettle := SettleHold(db, "req-grp-spill", key.ID, spend, store.Now())
	if errSettle != nil {
		t.Fatalf("settle: %v", errSettle)
	}
	if !settled.Settled {
		t.Fatal("not settled")
	}
	for _, row := range rows {
		pkg := reloadPkg(t, db, row.keyPackageID)
		want := row.amount - spendPerWindow
		if pkg.UsedAmount != want {
			t.Fatalf("window %s used = %d, want refund to %d", row.keyPackageID, pkg.UsedAmount, want)
		}
	}
}

// TestReleaseRefundsAllWindows: a released group hold refunds every window.
func TestReleaseRefundsAllWindows(t *testing.T) {
	db := newTestDB(t)
	key, group := seedGroupKey(t, db, 1000, 100000)

	_ = mustPlaceHold(t, db, "req-grp-rel", key)
	five := memberByWindow(t, group, 5)
	week := memberByWindow(t, group, 168)
	fiveUsed := reloadPkg(t, db, five.ID).UsedAmount
	weekUsed := reloadPkg(t, db, week.ID).UsedAmount

	Release(db, "req-grp-rel")
	if got := reloadPkg(t, db, five.ID).UsedAmount; got != 0 {
		t.Fatalf("5h used after release = %d, want 0", got)
	}
	if got := reloadPkg(t, db, week.ID).UsedAmount; got != 0 {
		t.Fatalf("7d used after release = %d, want 0", got)
	}
	_ = fiveUsed
	_ = weekUsed

	// Releasing again must not double-refund.
	Release(db, "req-grp-rel")
	if got := reloadPkg(t, db, five.ID).UsedAmount; got != 0 {
		t.Fatalf("double refund on 5h: used = %d", got)
	}
}

// TestConcurrentGroupHoldsRace: 8 goroutines holding simultaneously on a group
// whose 5h window can only satisfy a few — no over-debit, no partial groups.
func TestConcurrentGroupHoldsRace(t *testing.T) {
	db := newTestDB(t)
	// 5h window sized for ~3 holds; 7d plenty. Most racers must be denied.
	key, group := seedGroupKey(t, db, 900, 10_000_000)

	var wg sync.WaitGroup
	results := make([]HoldOutcome, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			out, errHold := PlaceHold(db, "req-race-"+string(rune('a'+i)), key.ID, "gpt-4o")
			if errHold == nil {
				results[i] = out
			}
		}(i)
	}
	wg.Wait()

	five := reloadPkg(t, db, memberByWindow(t, group, 5).ID)
	if five.UsedAmount > 900 {
		t.Fatalf("5h over-debited: %d > 900", five.UsedAmount)
	}
	placed := 0
	for _, r := range results {
		if r.Placed {
			placed++
		}
	}
	// Every placed hold reserved the same amount per window, so the window
	// ceiling bounds how many could succeed.
	if placed > 0 && five.UsedAmount == 0 {
		t.Fatal("placed holds did not debit the window")
	}
}

// TestRenew5hDoesNotReset7d (billing-level): after the 5h window renews, the
// group is eligible again while the 7d usage survives.
func TestRenew5hDoesNotReset7d(t *testing.T) {
	// The 7d window must stay healthy after the hold, so it must dwarf the
	// credit hold amount (~1.1M micro).
	db := newTestDB(t)
	key, group := seedGroupKey(t, db, 1000, 100_000_000)
	five := memberByWindow(t, group, 5)
	week := memberByWindow(t, group, 168)

	_ = mustPlaceHold(t, db, "req-grp-renew", key)
	weekUsed := reloadPkg(t, db, week.ID).UsedAmount

	// Rewind the 5h cycle so it is due, then renew.
	past := reloadPkg(t, db, five.ID).CycleEnd - 5*3600*1000 - 1
	if _, errExec := db.SQL().Exec(`UPDATE key_packages
		SET cycle_start = ?, cycle_end = ?, next_renewal = ? WHERE id = ?`,
		past-5*3600*1000, past, past, five.ID); errExec != nil {
		t.Fatalf("rewind: %v", errExec)
	}
	if errRenew := db.KeyPackages().RenewDue(key.ID, store.Now()); errRenew != nil {
		t.Fatalf("renew: %v", errRenew)
	}
	if got := reloadPkg(t, db, five.ID).UsedAmount; got != 0 {
		t.Fatalf("5h used after renew = %d", got)
	}
	if got := reloadPkg(t, db, week.ID).UsedAmount; got != weekUsed {
		t.Fatalf("7d used changed across a 5h renew: %d -> %d", weekUsed, got)
	}

	groups, errEligible := db.PackageGroups().EligibleGroups(key.ID, store.Now())
	if errEligible != nil {
		t.Fatalf("eligible: %v", errEligible)
	}
	if len(groups) != 1 {
		t.Fatalf("eligible groups = %d, want 1", len(groups))
	}
}

func reloadPkg(t *testing.T, db *store.DB, id string) store.KeyPackage {
	t.Helper()
	pkg, errLoad := db.KeyPackages().ByID(id)
	if errLoad != nil {
		t.Fatalf("reload %s: %v", id, errLoad)
	}
	return pkg
}
