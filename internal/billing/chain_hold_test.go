package billing

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// seedChain attaches N lifetime token packages to one key, priority 10, 20, 30…
// so the fallback order is unambiguous. Each carries the given allowance.
func seedChain(t *testing.T, db *store.DB, totals ...int64) (store.Key, []store.PackageGroup) {
	t.Helper()
	key := seedKeyOnly(t, db)
	groups := make([]store.PackageGroup, 0, len(totals))
	for i, total := range totals {
		amount := total
		group, errCreate := db.PackageGroups().CreateGroup(store.CreateGroupInput{
			KeyID: key.ID, UserID: key.UserID,
			Label:         fmt.Sprintf("Plan %d", i+1),
			QuotaMode:     store.QuotaModeLifetime,
			GroupPriority: (i + 1) * 10,
			Windows: []store.GroupWindow{
				{Dimension: store.DimensionToken, TotalAmount: &amount},
			}, CreatedBy: "test"})
		if errCreate != nil {
			t.Fatalf("create plan %d: %v", i+1, errCreate)
		}
		groups = append(groups, group)
	}
	return key, groups
}

// TestHoldFallsThroughSpentPackage is the core of what Cậu described: a key with
// two packages, the first already spent, must be served by the second. The old
// code denied on the spot because it only ever looked at the first package.
func TestHoldFallsThroughSpentPackage(t *testing.T) {
	db := newTestDB(t)
	key, groups := seedChain(t, db, DefaultHoldTokens, DefaultHoldTokens*4)

	// Drain plan 1 exactly.
	first := groups[0].Members[0]
	if _, errConsume := db.KeyPackages().Consume(first.ID, DefaultHoldTokens); errConsume != nil {
		t.Fatalf("drain plan 1: %v", errConsume)
	}
	if errMark := db.KeyPackages().MarkStates(key.ID, store.Now()); errMark != nil {
		t.Fatalf("mark: %v", errMark)
	}

	out, errHold := PlaceHold(db, "req-fallthrough", key.ID, "gpt-4o")
	if errHold != nil {
		t.Fatalf("place hold: %v", errHold)
	}
	if out.Denied {
		t.Fatalf("denied with an unspent second package: %s", out.Message)
	}
	if !out.Placed {
		t.Fatal("hold not placed")
	}
	second := groups[1].Members[0]
	if out.PackageID != second.ID {
		t.Fatalf("paid by %s, want plan 2 (%s)", out.PackageID, second.ID)
	}
}

// TestHoldDrainsChainInPriorityOrder: three packages, each big enough for exactly
// one hold, must be spent 1 → 2 → 3, and only then deny.
func TestHoldDrainsChainInPriorityOrder(t *testing.T) {
	db := newTestDB(t)
	hold := DefaultHoldTokens
	key, groups := seedChain(t, db, hold, hold, hold)

	for i := range groups {
		requestID := fmt.Sprintf("req-order-%d", i)
		out, errHold := PlaceHold(db, requestID, key.ID, "gpt-4o")
		if errHold != nil {
			t.Fatalf("hold %d: %v", i, errHold)
		}
		if out.Denied {
			t.Fatalf("hold %d denied, want plan %d to pay: %s", i, i+1, out.Message)
		}
		want := groups[i].Members[0].ID
		if out.PackageID != want {
			t.Fatalf("hold %d paid by %s, want plan %d (%s)", i, out.PackageID, i+1, want)
		}
	}

	out, errHold := PlaceHold(db, "req-order-final", key.ID, "gpt-4o")
	if errHold != nil {
		t.Fatalf("final hold: %v", errHold)
	}
	if !out.Denied {
		t.Fatal("fourth request was served, want a denial once every package is spent")
	}
	if out.Code != CodeQuotaExhausted {
		t.Fatalf("code = %q, want %q", out.Code, CodeQuotaExhausted)
	}
}

// TestHoldRespectsOwnerReordering: the owner puts plan 2 first, and the next
// request must pay from plan 2 even though plan 1 still has room.
func TestHoldRespectsOwnerReordering(t *testing.T) {
	db := newTestDB(t)
	key, groups := seedChain(t, db, DefaultHoldTokens*4, DefaultHoldTokens*4)

	if errSet := db.KeyPackages().SetGroupPriority(key.ID, groups[1].ID, 1); errSet != nil {
		t.Fatalf("reorder: %v", errSet)
	}

	out, errHold := PlaceHold(db, "req-reordered", key.ID, "gpt-4o")
	if errHold != nil {
		t.Fatalf("place hold: %v", errHold)
	}
	if out.PackageID != groups[1].Members[0].ID {
		t.Fatalf("paid by %s, want the promoted plan 2 (%s)", out.PackageID, groups[1].Members[0].ID)
	}
}

// TestHoldChainUnderRace: 8 concurrent holds against a chain that can serve
// exactly 4 must place exactly 4 and deny the rest, never overspending a package.
func TestHoldChainUnderRace(t *testing.T) {
	db := newTestDB(t)
	hold := DefaultHoldTokens
	key, groups := seedChain(t, db, hold*2, hold*2)

	var wg sync.WaitGroup
	results := make([]HoldOutcome, 8)
	errs := make([]error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = PlaceHold(db, fmt.Sprintf("req-race-chain-%d", idx), key.ID, "gpt-4o")
		}(i)
	}
	wg.Wait()

	placed := 0
	for i, out := range results {
		if errs[i] != nil {
			t.Fatalf("hold %d errored: %v", i, errs[i])
		}
		if out.Placed {
			placed++
		}
	}
	if placed != 4 {
		t.Fatalf("placed %d holds, want exactly 4 (2 packages x 2 holds each)", placed)
	}
	for _, group := range groups {
		pkg, errPkg := db.KeyPackages().ByID(group.Members[0].ID)
		if errPkg != nil {
			t.Fatalf("reload: %v", errPkg)
		}
		if pkg.TotalAmount == nil {
			t.Fatal("package lost its allowance")
		}
		if pkg.UsedAmount > *pkg.TotalAmount {
			t.Fatalf("package %s overspent: used %d of %d", pkg.ID, pkg.UsedAmount, *pkg.TotalAmount)
		}
	}
}

// TestExhaustedMessageNamesSoonestReopen: the 402 must say the whole chain is out
// and point at the package that comes back first — not at the first package's
// line, which is what the old message did.
func TestExhaustedMessageNamesSoonestReopen(t *testing.T) {
	db := newTestDB(t)
	key := seedKeyOnly(t, db)

	slow := int64(10)
	fast := int64(10)
	if _, errSlow := db.PackageGroups().CreateGroup(store.CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Slow plan",
		QuotaMode: store.QuotaModeRolling, GroupPriority: 10,
		Windows: []store.GroupWindow{
			{Dimension: store.DimensionToken, TotalAmount: &slow, WindowHours: 168},
		}, CreatedBy: "test"}); errSlow != nil {
		t.Fatalf("create slow: %v", errSlow)
	}
	if _, errFast := db.PackageGroups().CreateGroup(store.CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: "Fast plan",
		QuotaMode: store.QuotaModeRolling, GroupPriority: 20,
		Windows: []store.GroupWindow{
			{Dimension: store.DimensionToken, TotalAmount: &fast, WindowHours: 5},
		}, CreatedBy: "test"}); errFast != nil {
		t.Fatalf("create fast: %v", errFast)
	}

	groups, errList := db.PackageGroups().ListGroups(key.ID)
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	for _, g := range groups {
		if _, errConsume := db.KeyPackages().Consume(g.Members[0].ID, 10); errConsume != nil {
			t.Fatalf("drain %s: %v", g.Label, errConsume)
		}
	}
	now := store.Now()
	if errMark := db.KeyPackages().MarkStates(key.ID, now); errMark != nil {
		t.Fatalf("mark: %v", errMark)
	}

	decision, errSelect := SelectQuota(db, key, 1, now)
	if errSelect != nil {
		t.Fatalf("select: %v", errSelect)
	}
	if decision.Allowed {
		t.Fatal("allowed with everything drained")
	}
	if !strings.Contains(decision.Message, "every quota package") {
		t.Fatalf("message %q does not say the whole chain is out", decision.Message)
	}
	if !strings.Contains(decision.Message, "Fast plan") {
		t.Fatalf("message %q does not name the 5h plan, which reopens first", decision.Message)
	}
}
