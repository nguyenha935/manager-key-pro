package store

import (
	"testing"
)

// TestSetGroupPriorityReordersChain: the owner puts plan B before plan A, and the
// fallback order follows. This is the whole point of v5 — before it, the order was
// a side effect of the individual lines' priorities and could not be changed.
func TestSetGroupPriorityReordersChain(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "reorder")

	planA, errA := db.PackageGroups().CreateGroup(CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Plan A", QuotaMode: QuotaModeLifetime,
		GroupPriority: 10,
		Windows: []GroupWindow{
			{Dimension: DimensionCredit, TotalAmount: amount(100)},
		}, CreatedBy: "test"})
	if errA != nil {
		t.Fatalf("create A: %v", errA)
	}
	planB, errB := db.PackageGroups().CreateGroup(CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Plan B", QuotaMode: QuotaModeRolling,
		GroupPriority: 20,
		Windows: []GroupWindow{
			{Dimension: DimensionToken, TotalAmount: amount(5000), WindowHours: 5},
			{Dimension: DimensionRequest, TotalAmount: amount(50), WindowHours: 168},
		}, CreatedBy: "test"})
	if errB != nil {
		t.Fatalf("create B: %v", errB)
	}

	if order := groupLabels(t, db, key.ID); order[0] != "Plan A" || order[1] != "Plan B" {
		t.Fatalf("initial order = %v, want [Plan A, Plan B]", order)
	}

	if errSet := db.KeyPackages().SetGroupPriority(key.ID, planB.ID, 5); errSet != nil {
		t.Fatalf("set group priority: %v", errSet)
	}
	if order := groupLabels(t, db, key.ID); order[0] != "Plan B" || order[1] != "Plan A" {
		t.Fatalf("reordered = %v, want [Plan B, Plan A]", order)
	}

	// Every member of the reordered plan must agree, or the group would sort
	// unpredictably depending on which member the reader looked at.
	groups, errList := db.PackageGroups().ListGroups(key.ID)
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	for _, g := range groups {
		want := 5
		if g.ID == planA.ID {
			want = 10
		}
		if g.Priority != want {
			t.Fatalf("group %s priority = %d, want %d", g.Label, g.Priority, want)
		}
		for _, m := range g.Members {
			if m.GroupPriority != want {
				t.Fatalf("member %s of %s has group_priority %d, want %d", m.ID, g.Label, m.GroupPriority, want)
			}
		}
	}
}

// TestSetGroupPriorityRejectsBadInput: a zero or negative priority would sort
// ahead of every real plan and reads as "unset" to groupPriorityOf, so it is
// refused rather than stored.
func TestSetGroupPriorityRejectsBadInput(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "badprio")
	group, errCreate := db.PackageGroups().CreateGroup(CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Plan", QuotaMode: QuotaModeLifetime,
		Windows: []GroupWindow{
			{Dimension: DimensionCredit, TotalAmount: amount(100)},
		}, CreatedBy: "test"})
	if errCreate != nil {
		t.Fatalf("create: %v", errCreate)
	}
	if errZero := db.KeyPackages().SetGroupPriority(key.ID, group.ID, 0); errZero == nil {
		t.Fatal("priority 0 was accepted, want rejection")
	}
	if errMissing := db.KeyPackages().SetGroupPriority(key.ID, "grp-nope", 5); !IsNotFound(errMissing) {
		t.Fatalf("unknown group returned %v, want ErrNotFound", errMissing)
	}
	if errNoKey := db.KeyPackages().SetGroupPriority("", group.ID, 5); errNoKey == nil {
		t.Fatal("empty key_id was accepted, want rejection")
	}
}

// TestSetGroupPriorityIsScopedToKey: two keys can hold plans with the same
// priority numbers, and reordering one key must not touch the other.
func TestSetGroupPriorityIsScopedToKey(t *testing.T) {
	db := kpTestDB(t)
	first := kpSeedKey(t, db, "scope-a")
	second := kpSeedKey(t, db, "scope-b")

	groupA, errA := db.PackageGroups().CreateGroup(CreateGroupInput{
		KeyID: first.ID, UserID: first.UserID, Label: "A", QuotaMode: QuotaModeLifetime,
		GroupPriority: 10,
		Windows:       []GroupWindow{{Dimension: DimensionCredit, TotalAmount: amount(100)}},
		CreatedBy:     "test"})
	if errA != nil {
		t.Fatalf("create A: %v", errA)
	}
	if _, errB := db.PackageGroups().CreateGroup(CreateGroupInput{
		KeyID: second.ID, UserID: second.UserID, Label: "B", QuotaMode: QuotaModeLifetime,
		GroupPriority: 10,
		Windows:       []GroupWindow{{Dimension: DimensionCredit, TotalAmount: amount(100)}},
		CreatedBy:     "test"}); errB != nil {
		t.Fatalf("create B: %v", errB)
	}

	if errSet := db.KeyPackages().SetGroupPriority(first.ID, groupA.ID, 99); errSet != nil {
		t.Fatalf("set: %v", errSet)
	}
	otherGroups, errList := db.PackageGroups().ListGroups(second.ID)
	if errList != nil {
		t.Fatalf("list second: %v", errList)
	}
	if len(otherGroups) != 1 || otherGroups[0].Priority != 10 {
		t.Fatalf("second key groups = %+v, want its priority still 10", otherGroups)
	}
}

// TestGroupCarriesQuotaModeAndUnlimitedLines: a plan reports its own total kind,
// and a line left blank is unlimited — present in the group, never blocking.
func TestGroupCarriesQuotaModeAndUnlimitedLines(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "unlimited")
	group, errCreate := db.PackageGroups().CreateGroup(CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Mixed", QuotaMode: QuotaModeRolling,
		Windows: []GroupWindow{
			{Dimension: DimensionToken, TotalAmount: nil, WindowHours: 5},
			{Dimension: DimensionRequest, TotalAmount: amount(10), WindowHours: 5},
		}, CreatedBy: "test"})
	if errCreate != nil {
		t.Fatalf("create: %v", errCreate)
	}
	if group.QuotaMode != QuotaModeRolling {
		t.Fatalf("group quota_mode = %q, want %q", group.QuotaMode, QuotaModeRolling)
	}
	for _, m := range group.Members {
		if m.QuotaMode != QuotaModeRolling {
			t.Fatalf("member %s quota_mode = %q, want the plan's kind", m.ID, m.QuotaMode)
		}
	}

	var unlimited, capped *KeyPackage
	for i := range group.Members {
		if group.Members[i].TotalAmount == nil {
			unlimited = &group.Members[i]
		} else {
			capped = &group.Members[i]
		}
	}
	if unlimited == nil || capped == nil {
		t.Fatalf("want one unlimited and one capped line, got %+v", group.Members)
	}

	// Spending far past any sane ceiling on the unlimited line leaves the group
	// eligible; the capped line is what decides.
	if _, errConsume := db.KeyPackages().Consume(unlimited.ID, 1_000_000); errConsume != nil {
		t.Fatalf("consume unlimited: %v", errConsume)
	}
	eligible, errEligible := db.PackageGroups().EligibleGroups(key.ID, Now())
	if errEligible != nil {
		t.Fatalf("eligible: %v", errEligible)
	}
	if len(eligible) != 1 {
		t.Fatalf("eligible = %d, want 1 (an unlimited line must never block)", len(eligible))
	}

	// Draining the capped line takes the whole group out — whichever limit is
	// reached first stops the request.
	if _, errConsume := db.KeyPackages().Consume(capped.ID, 10); errConsume != nil {
		t.Fatalf("consume capped: %v", errConsume)
	}
	if errStates := db.KeyPackages().MarkStates(key.ID, Now()); errStates != nil {
		t.Fatalf("mark states: %v", errStates)
	}
	eligible, errEligible = db.PackageGroups().EligibleGroups(key.ID, Now())
	if errEligible != nil {
		t.Fatalf("eligible after drain: %v", errEligible)
	}
	if len(eligible) != 0 {
		t.Fatalf("eligible = %d, want 0 once the capped line is out", len(eligible))
	}
}

func groupLabels(t *testing.T, db *DB, keyID string) []string {
	t.Helper()
	groups, errList := db.PackageGroups().ListGroups(keyID)
	if errList != nil {
		t.Fatalf("list groups: %v", errList)
	}
	labels := make([]string, 0, len(groups))
	for _, g := range groups {
		labels = append(labels, g.Label)
	}
	return labels
}
