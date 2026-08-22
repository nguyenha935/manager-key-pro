package keyview

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// This package is the one place a key, its plans and their quota lines get described.
// Both the admin panel and the user page read it, so these tests hold the meanings the
// two used to disagree about:
//
//   - a key with several plans spends them in ORDER, so the second plan being untouched
//     is "standby", not "the key is out of quota"
//   - inside one plan every line must have room, and the line that ran out first is the
//     one that stopped it
//   - a line with no limit is unlimited, and it never blocks and never shows a meter
//   - a rolling line with no period can never renew, which is a misconfiguration rather
//     than something the owner can wait out

func amount(v int64) *int64 { return &v }

const now int64 = 1_800_000_000_000

// line builds one active sub-quota line.
func line(dimension string, total *int64, used int64, periodHours int64) store.KeyPackage {
	return store.KeyPackage{
		ID: dimension + "-line", QuotaMode: store.QuotaModeRolling, Dimension: dimension,
		Status: store.PackageActive, TotalAmount: total, UsedAmount: used,
		WindowHours: periodHours, CycleEnd: now + 3_600_000,
	}
}

func group(id, label string, priority int, members ...store.KeyPackage) store.PackageGroup {
	for i := range members {
		members[i].ID = id + "-" + members[i].Dimension
		members[i].GroupID = id
	}
	return store.PackageGroup{
		ID: id, Label: label, QuotaMode: store.QuotaModeRolling,
		Priority: priority, Members: members,
	}
}

// TestChainOrderDecidesWhoIsServing: the first plan with room pays, the rest wait.
func TestChainOrderDecidesWhoIsServing(t *testing.T) {
	drained := line(store.DimensionToken, amount(1000), 1000, 5)
	drained.Status = store.PackageExhausted
	plans := PlansAt([]store.PackageGroup{
		// Deliberately out of priority order: the display order must come from the
		// priority the owner set, not from the order rows arrived in.
		group("g3", "Gói C", 30, line(store.DimensionToken, amount(1000), 0, 5)),
		group("g1", "Gói A", 10, drained),
		group("g2", "Gói B", 20, line(store.DimensionToken, amount(1000), 0, 5)),
	}, now)

	if len(plans) != 3 {
		t.Fatalf("got %d plans, want 3", len(plans))
	}
	wantStates := []struct{ label, state string }{
		{"Gói A", PlanExhausted},
		{"Gói B", PlanServing},
		{"Gói C", PlanStandby},
	}
	for i, want := range wantStates {
		if plans[i].Label != want.label {
			t.Fatalf("plan %d is %q, want %q — the chain is not in priority order", i, plans[i].Label, want.label)
		}
		if plans[i].State != want.state {
			t.Errorf("%s state = %q, want %q", want.label, plans[i].State, want.state)
		}
		if plans[i].Position != i+1 {
			t.Errorf("%s position = %d, want %d", want.label, plans[i].Position, i+1)
		}
	}

	// A key with a standby plan is working, whatever the drained plan ahead of it says.
	if state := KeyState(store.Key{Status: "active"}, plans, now); state != StateActive {
		t.Errorf("key state = %q, want %q — one usable plan is enough", state, StateActive)
	}
}

// TestFirstLimitHitIsTheOneReported: inside a plan, whichever line ran out stops it,
// and that line is the one flagged.
func TestFirstLimitHitIsTheOneReported(t *testing.T) {
	roomy := line(store.DimensionToken, amount(1_000_000), 5, 720)
	spent := line(store.DimensionRequest, amount(100), 100, 5)
	spent.Status = store.PackageExhausted

	plans := PlansAt([]store.PackageGroup{group("g1", "Gói A", 10, roomy, spent)}, now)
	if len(plans) != 1 {
		t.Fatalf("got %d plans, want 1", len(plans))
	}
	plan := plans[0]
	if plan.State != PlanExhausted {
		t.Fatalf("plan state = %q, want %q: one drained line stops the whole plan", plan.State, PlanExhausted)
	}
	if plan.BlockedBy == "" {
		t.Error("plan does not name the line that stopped it")
	}

	var blocking []string
	for _, l := range plan.Lines {
		if l.Blocking {
			blocking = append(blocking, l.Unit)
		}
	}
	if len(blocking) != 1 || blocking[0] != store.DimensionRequest {
		t.Errorf("blocking lines = %v, want exactly the request line", blocking)
	}
}

// TestUnlimitedLineNeverBlocksAndHasNoMeter.
func TestUnlimitedLineNeverBlocksAndHasNoMeter(t *testing.T) {
	plans := PlansAt([]store.PackageGroup{group("g1", "Gói A", 10,
		line(store.DimensionToken, nil, 9_999_999, 5),
		line(store.DimensionCredit, amount(1000), 10, 5),
	)}, now)

	plan := plans[0]
	if plan.State != PlanServing {
		t.Fatalf("plan state = %q, want it serving", plan.State)
	}
	var unlimited Line
	for _, l := range plan.Lines {
		if l.Unit == store.DimensionToken {
			unlimited = l
		}
	}
	if !unlimited.Unlimited {
		t.Fatal("a line with no limit is not marked unlimited")
	}
	if unlimited.UsedPercent != 0 {
		// A full-looking meter on a line that cannot run out is the worst reading of it.
		t.Errorf("used_percent = %d, want 0 for an unlimited line", unlimited.UsedPercent)
	}
	if unlimited.Remaining != nil {
		t.Errorf("remaining = %d, want none for an unlimited line", *unlimited.Remaining)
	}
	if unlimited.Blocking {
		t.Error("an unlimited line is blocking the plan")
	}
}

// TestRollingLineWithoutPeriodIsAMisconfiguration: it can never renew, so calling it
// "out of quota" would send the owner off to wait for a refill that never comes.
func TestRollingLineWithoutPeriodIsAMisconfiguration(t *testing.T) {
	broken := line(store.DimensionToken, amount(10), 10, 0)
	broken.Status = store.PackageExhausted
	broken.CycleEnd = 0

	plans := PlansAt([]store.PackageGroup{group("g1", "Gói A", 10, broken)}, now)
	if plans[0].State != StateInvalidAssignment {
		t.Errorf("plan state = %q, want %q", plans[0].State, StateInvalidAssignment)
	}
	if state := KeyState(store.Key{Status: "active"}, plans, now); state != StateInvalidAssignment {
		t.Errorf("key state = %q, want %q", state, StateInvalidAssignment)
	}
}

// TestWaitingOutranksInvalid: if anything on the key comes back on its own, that is
// what the owner needs to hear first.
func TestWaitingOutranksInvalid(t *testing.T) {
	waiting := line(store.DimensionToken, amount(10), 10, 5)
	waiting.Status = store.PackageAwaitingRenewal
	broken := line(store.DimensionRequest, amount(10), 10, 0)
	broken.Status = store.PackageExhausted
	broken.CycleEnd = 0

	plans := PlansAt([]store.PackageGroup{
		group("g1", "Gói A", 10, waiting),
		group("g2", "Gói B", 20, broken),
	}, now)
	if state := KeyState(store.Key{Status: "active"}, plans, now); state != StateWaitingRenewal {
		t.Errorf("key state = %q, want %q", state, StateWaitingRenewal)
	}
}

// TestLifecycleBeatsQuota: every status the keys table permits, with usable quota
// present, so only the lifecycle mapping can decide the label.
//
// The CHECK constraint allows active | disabled | banned | expired | exhausted. An
// earlier version switched on "revoked" and "suspended" — names no row can hold — so a
// banned key was labelled Active.
func TestLifecycleBeatsQuota(t *testing.T) {
	usable := PlansAt([]store.PackageGroup{
		group("g1", "Gói A", 10, line(store.DimensionToken, amount(100), 0, 5)),
	}, now)
	if usable[0].State != PlanServing {
		t.Fatalf("fixture plan is %q, want it serving", usable[0].State)
	}

	for status, want := range map[string]string{
		"active":    StateActive,
		"banned":    StateRevoked,
		"disabled":  StateSuspended,
		"expired":   StateExpired,
		"exhausted": StateActive, // quota decides this one; the column is advisory
	} {
		if got := KeyState(store.Key{Status: status}, usable, now); got != want {
			t.Errorf("status %q labelled %q, want %q", status, got, want)
		}
	}

	if got := KeyState(store.Key{Status: "active", ExpiresAt: now - 1}, usable, now); got != StateExpired {
		t.Errorf("an expired key labelled %q, want %q", got, StateExpired)
	}
	if got := KeyState(store.Key{Status: "active"}, nil, now); got != StateNoPackage {
		t.Errorf("a key with no plan labelled %q, want %q", got, StateNoPackage)
	}
}

// TestGroupsFromPackagesKeepsUngroupedLinesApart: two ungrouped rows are two
// independent plans. Pooling them would AND-gate lines that were never meant to gate
// each other, so a healthy row would be blocked by an unrelated drained one.
func TestGroupsFromPackagesKeepsUngroupedLinesApart(t *testing.T) {
	drained := line(store.DimensionToken, amount(10), 10, 5)
	drained.Status = store.PackageExhausted
	roomy := line(store.DimensionRequest, amount(10), 0, 5)

	groups := GroupsFromPackages([]store.KeyPackage{drained, roomy})
	if len(groups) != 2 {
		t.Fatalf("got %d groups, want 2 — ungrouped rows were pooled", len(groups))
	}
	plans := PlansAt(groups, now)
	if state := KeyState(store.Key{Status: "active"}, plans, now); state != StateActive {
		t.Errorf("key state = %q, want %q: the roomy row can still serve", state, StateActive)
	}
}

// TestGroupsFromPackagesDropsRemovedRows: a retired package is admin history and must
// not appear as a plan the owner can fall back to.
func TestGroupsFromPackagesDropsRemovedRows(t *testing.T) {
	removed := line(store.DimensionToken, amount(100), 0, 5)
	removed.Status = store.PackageRemoved
	removed.GroupID = "g1"

	if groups := GroupsFromPackages([]store.KeyPackage{removed}); len(groups) != 0 {
		t.Fatalf("got %d groups, want none", len(groups))
	}
}

// TestPeriodLabelReadsAsHumansWriteIt.
func TestPeriodLabelReadsAsHumansWriteIt(t *testing.T) {
	for hours, want := range map[int64]string{
		0:   "trọn đời",
		5:   "5 giờ",
		24:  "1 ngày",
		168: "7 ngày",
		720: "1 tháng",
	} {
		if got := PeriodLabel(hours); got != want {
			t.Errorf("PeriodLabel(%d) = %q, want %q", hours, got, want)
		}
	}
}

// TestEveryLabelHasATone: a UI colours badges by tone, never by matching label text.
// A label with no tone renders grey, which reads as "nothing to see here" on exactly
// the states that most need attention.
func TestEveryLabelHasATone(t *testing.T) {
	for _, label := range []string{
		StateActive, StateSuspended, StateRevoked, StateExpired, StateQuotaExhausted,
		StateWaitingRenewal, StateNoPackage, StateInvalidAssignment,
		PlanStandby, PlanDisabled, LineBlocked,
	} {
		if Tone(label) == "muted" && label != PlanDisabled {
			t.Errorf("label %q has no tone of its own", label)
		}
	}
}
