package store

import (
	"database/sql"
	"fmt"
	"sync"
	"testing"
)

// TestSingletonGroupPreservesLegacyBehaviour: a package created without an
// explicit group forms one single-member group, exactly the pre-v4 semantics.
func TestSingletonGroupPreservesLegacyBehaviour(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "single")
	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeRolling,
		Dimension: DimensionCredit, TotalAmount: amount(1000), WindowHours: 24,
	})
	groups, errList := db.PackageGroups().ListGroups(key.ID)
	if errList != nil {
		t.Fatalf("list groups: %v", errList)
	}
	if len(groups) != 1 || len(groups[0].Members) != 1 {
		t.Fatalf("groups = %+v, want one singleton", groups)
	}
	if groups[0].Members[0].ID != pkg.ID {
		t.Fatalf("member = %s, want %s", groups[0].Members[0].ID, pkg.ID)
	}
}

// TestEligibleGroupsAndGate: a group is eligible only when EVERY window has
// room; draining one window disqualifies the whole group even though the other
// windows still have room.
func TestEligibleGroupsAndGate(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "andgate")
	group, errCreate := db.PackageGroups().CreateGroup(CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Plan X", QuotaMode: QuotaModeRolling,
		Windows: []GroupWindow{
			{Dimension: DimensionCredit, TotalAmount: amount(100), WindowHours: 5},
			{Dimension: DimensionCredit, TotalAmount: amount(1000), WindowHours: 168},
		}, CreatedBy: "admin"})
	if errCreate != nil {
		t.Fatalf("create group: %v", errCreate)
	}
	if len(group.Members) != 2 {
		t.Fatalf("members = %d, want 2", len(group.Members))
	}

	now := Now()
	eligible, errEligible := db.PackageGroups().EligibleGroups(key.ID, now)
	if errEligible != nil {
		t.Fatalf("eligible: %v", errEligible)
	}
	if len(eligible) != 1 {
		t.Fatalf("eligible = %d, want 1", len(eligible))
	}

	// Drain the 5h window.
	var five *KeyPackage
	for i := range group.Members {
		if group.Members[i].WindowHours == 5 {
			five = &group.Members[i]
		}
	}
	if five == nil {
		t.Fatalf("5h member missing")
	}
	taken, errConsume := db.KeyPackages().Consume(five.ID, 100)
	if errConsume != nil {
		t.Fatalf("consume: %v", errConsume)
	}
	if taken != 100 {
		t.Fatalf("taken = %d, want 100", taken)
	}
	eligible, errEligible = db.PackageGroups().EligibleGroups(key.ID, now)
	if errEligible != nil {
		t.Fatalf("eligible after drain: %v", errEligible)
	}
	if len(eligible) != 0 {
		t.Fatalf("eligible after drain = %d, want 0 (AND gate)", len(eligible))
	}

	// BlockingMembers must name the 5h window and its re-open time.
	details, errBlocking := db.PackageGroups().BlockingMembers(key.ID, now)
	if errBlocking != nil {
		t.Fatalf("blocking: %v", errBlocking)
	}
	if len(details) != 1 || details[0].BlockedBy == nil {
		t.Fatalf("details = %+v", details)
	}
	if details[0].BlockedBy.WindowHours != 5 {
		t.Fatalf("blocked by %dh window, want 5h", details[0].BlockedBy.WindowHours)
	}
	if details[0].ReopensAt <= now {
		t.Fatalf("reopens_at = %d, want future", details[0].ReopensAt)
	}
}

// TestIndependentWindowRenewal: renewing the 5h window must not touch the 7d
// window's used_amount.
func TestIndependentWindowRenewal(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "renew")
	group, errCreate := db.PackageGroups().CreateGroup(CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Plan Y", QuotaMode: QuotaModeRolling,
		Windows: []GroupWindow{
			{Dimension: DimensionCredit, TotalAmount: amount(100), WindowHours: 5},
			{Dimension: DimensionCredit, TotalAmount: amount(1000), WindowHours: 168},
		}, CreatedBy: "admin"})
	if errCreate != nil {
		t.Fatalf("create group: %v", errCreate)
	}

	var five, week *KeyPackage
	for i := range group.Members {
		switch group.Members[i].WindowHours {
		case 5:
			five = &group.Members[i]
		case 168:
			week = &group.Members[i]
		}
	}
	if _, errConsume := db.KeyPackages().Consume(five.ID, 60); errConsume != nil {
		t.Fatalf("consume 5h: %v", errConsume)
	}
	if _, errConsume := db.KeyPackages().Consume(week.ID, 400); errConsume != nil {
		t.Fatalf("consume 168h: %v", errConsume)
	}

	// Force the 5h window's cycle to be due: rewind its cycle timestamps.
	past := five.CycleEnd - 5*3600*1000 - 1
	if _, errExec := db.SQL().Exec(`UPDATE key_packages
		SET cycle_start = ?, cycle_end = ?, next_renewal = ? WHERE id = ?`,
		past-5*3600*1000, past, past, five.ID); errExec != nil {
		t.Fatalf("rewind cycle: %v", errExec)
	}
	if errRenew := db.KeyPackages().RenewDue(key.ID, Now()); errRenew != nil {
		t.Fatalf("renew due: %v", errRenew)
	}

	fiveAfter := reload(t, db, five.ID)
	weekAfter := reload(t, db, week.ID)
	if fiveAfter.UsedAmount != 0 {
		t.Fatalf("5h used after renew = %d, want 0", fiveAfter.UsedAmount)
	}
	if weekAfter.UsedAmount != 400 {
		t.Fatalf("168h used after 5h renew = %d, want 400 (independent)", weekAfter.UsedAmount)
	}

	// And the drained 5h window being back makes the group eligible again.
	eligible, errEligible := db.PackageGroups().EligibleGroups(key.ID, Now())
	if errEligible != nil {
		t.Fatalf("eligible: %v", errEligible)
	}
	if len(eligible) != 1 {
		t.Fatalf("eligible after 5h renew = %d, want 1", len(eligible))
	}
}

// TestGroupOrdering: a lower-priority-number group sorts first, and a group's
// order follows its best member.
func TestGroupOrdering(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "order")
	if _, errCreate := db.PackageGroups().CreateGroup(CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Low prio", QuotaMode: QuotaModeLifetime,
		GroupPriority: 200,
		Windows: []GroupWindow{
			{Dimension: DimensionCredit, TotalAmount: amount(100)},
		}, CreatedBy: "admin"}); errCreate != nil {
		t.Fatalf("create low: %v", errCreate)
	}
	if _, errCreate := db.PackageGroups().CreateGroup(CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "High prio", QuotaMode: QuotaModeLifetime,
		GroupPriority: 10,
		Windows: []GroupWindow{
			{Dimension: DimensionCredit, TotalAmount: amount(100)},
		}, CreatedBy: "admin"}); errCreate != nil {
		t.Fatalf("create high: %v", errCreate)
	}
	groups, errList := db.PackageGroups().ListGroups(key.ID)
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	if len(groups) != 2 {
		t.Fatalf("groups = %d, want 2", len(groups))
	}
	if groups[0].Label != "High prio" || groups[1].Label != "Low prio" {
		t.Fatalf("order = [%s, %s], want High prio first", groups[0].Label, groups[1].Label)
	}
}

// TestConsumeTxAllOrNothing: consuming two windows inside one transaction, where
// the second fails, must roll the first one back — the P2 hold invariant.
func TestConsumeTxAllOrNothing(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "aon")
	group, errCreate := db.PackageGroups().CreateGroup(CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Plan Z", QuotaMode: QuotaModeRolling,
		Windows: []GroupWindow{
			{Dimension: DimensionCredit, TotalAmount: amount(100), WindowHours: 5},
			{Dimension: DimensionCredit, TotalAmount: amount(1000), WindowHours: 168},
		}, CreatedBy: "admin"})
	if errCreate != nil {
		t.Fatalf("create group: %v", errCreate)
	}
	var ids []string
	for _, m := range group.Members {
		ids = append(ids, m.ID)
	}

	errTx := db.Tx(func(tx *sql.Tx) error {
		if _, errConsume := db.KeyPackages().ConsumeTx(tx, ids[0], 50); errConsume != nil {
			return errConsume
		}
		// Simulate the second window losing room mid-transaction.
		return errAbort
	})
	if errTx == nil {
		t.Fatalf("expected tx error")
	}
	for _, id := range ids {
		pkg := reload(t, db, id)
		if pkg.UsedAmount != 0 {
			t.Fatalf("package %s used = %d after rollback, want 0", id, pkg.UsedAmount)
		}
	}
}

// errAbort is the sentinel used by the all-or-nothing test.
var errAbort = fmt.Errorf("abort")

// TestConcurrentGroupConsume: 8 goroutines racing Consume on the same window
// never exceed total_amount.
func TestConcurrentGroupConsume(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "race")
	group, errCreate := db.PackageGroups().CreateGroup(CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Race", QuotaMode: QuotaModeRolling,
		Windows: []GroupWindow{
			{Dimension: DimensionCredit, TotalAmount: amount(100), WindowHours: 5},
		}, CreatedBy: "admin"})
	if errCreate != nil {
		t.Fatalf("create group: %v", errCreate)
	}
	id := group.Members[0].ID

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = db.KeyPackages().Consume(id, 20)
		}()
	}
	wg.Wait()

	pkg := reload(t, db, id)
	if pkg.UsedAmount > 100 {
		t.Fatalf("used = %d exceeds total 100", pkg.UsedAmount)
	}
}
