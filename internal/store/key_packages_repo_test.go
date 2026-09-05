package store

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
)

func kpTestDB(t *testing.T) *DB {
	t.Helper()
	db, errOpen := Open(filepath.Join(t.TempDir(), "kp.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	t.Cleanup(func() {
		if errClose := db.Close(); errClose != nil {
			t.Errorf("close db: %v", errClose)
		}
	})
	return db
}

// kpSeedKey creates a user + key to hang packages off. Quota columns on the key
// are irrelevant now: quota lives in key_packages.
func kpSeedKey(t *testing.T, db *DB, name string) Key {
	t.Helper()
	user, errUser := db.Users().Create("user-"+name, "hash", "", "user")
	if errUser != nil {
		t.Fatalf("create user: %v", errUser)
	}
	key, errKey := db.Keys().Create(CreateKeyInput{
		UserID: user.ID, KeyHash: "hash-" + name, KeyCipher: []byte("c"), KeyNonce: []byte("n"),
		Prefix: "sk", Name: name, QuotaKind: "credit", QuotaScope: "lifetime", ExpiresAt: -1,
	})
	if errKey != nil {
		t.Fatalf("create key: %v", errKey)
	}
	return key
}

func amount(v int64) *int64 { return &v }

func mustCreatePackage(t *testing.T, db *DB, in CreateKeyPackageInput) KeyPackage {
	t.Helper()
	pkg, errCreate := db.KeyPackages().Create(in)
	if errCreate != nil {
		t.Fatalf("create package: %v", errCreate)
	}
	return pkg
}

func reload(t *testing.T, db *DB, id string) KeyPackage {
	t.Helper()
	pkg, errLoad := db.KeyPackages().ByID(id)
	if errLoad != nil {
		t.Fatalf("reload package: %v", errLoad)
	}
	return pkg
}

// --- Mode 1: lifetime -------------------------------------------------------

// P7 case 1: allowance runs out before the deadline.
func TestLifetimeExhaustsOnAmount(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "life-amount")
	now := Now()

	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: amount(100), ValidUntil: now + 86_400_000,
	})

	taken, errConsume := db.KeyPackages().Consume(pkg.ID, 100)
	if errConsume != nil {
		t.Fatalf("consume: %v", errConsume)
	}
	if taken != 100 {
		t.Fatalf("taken = %d, want 100", taken)
	}

	if errMark := db.KeyPackages().MarkStates(key.ID, now); errMark != nil {
		t.Fatalf("mark states: %v", errMark)
	}
	if got := reload(t, db, pkg.ID); got.Status != PackageExhausted {
		t.Errorf("status = %q, want exhausted", got.Status)
	}

	eligible, errEligible := db.KeyPackages().Eligible(key.ID, now)
	if errEligible != nil {
		t.Fatalf("eligible: %v", errEligible)
	}
	if len(eligible) != 0 {
		t.Errorf("eligible = %d packages, want 0 once exhausted", len(eligible))
	}

	// Waiting must not restore anything: Mode 1 never recovers on its own.
	if errMark := db.KeyPackages().MarkStates(key.ID, now+30*86_400_000); errMark != nil {
		t.Fatalf("mark states later: %v", errMark)
	}
	later := reload(t, db, pkg.ID)
	if later.UsedAmount != 100 {
		t.Errorf("used = %d after waiting, want 100 (no self-recovery)", later.UsedAmount)
	}
}

// P7 case 2: the deadline passes while allowance remains.
func TestLifetimeExpiresOnDeadlineKeepingAmount(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "life-deadline")
	now := Now()

	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionCredit, TotalAmount: amount(1000), ValidUntil: now - 1000,
	})

	if errMark := db.KeyPackages().MarkStates(key.ID, now); errMark != nil {
		t.Fatalf("mark states: %v", errMark)
	}
	got := reload(t, db, pkg.ID)
	if got.Status != PackageExpired {
		t.Errorf("status = %q, want expired", got.Status)
	}
	if got.UsedAmount != 0 || got.Remaining() != 1000 {
		t.Errorf("used=%d remaining=%d, want the allowance untouched", got.UsedAmount, got.Remaining())
	}
	eligible, _ := db.KeyPackages().Eligible(key.ID, now)
	if len(eligible) != 0 {
		t.Errorf("expired package is still eligible")
	}
}

// P7 case 3: a lifetime package never renews, however long it sits.
func TestLifetimeNeverRenews(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "life-norenew")
	now := Now()

	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: amount(50),
	})
	if _, errConsume := db.KeyPackages().Consume(pkg.ID, 50); errConsume != nil {
		t.Fatalf("consume: %v", errConsume)
	}

	// Far in the future, RenewDue must leave it alone.
	if errRenew := db.KeyPackages().RenewDue(key.ID, now+365*24*3600*1000); errRenew != nil {
		t.Fatalf("renew due: %v", errRenew)
	}
	got := reload(t, db, pkg.ID)
	if got.UsedAmount != 50 {
		t.Errorf("used = %d, want 50 (lifetime must not reset)", got.UsedAmount)
	}
	if got.CycleStart != 0 || got.CycleEnd != 0 {
		t.Errorf("lifetime package grew a cycle: start=%d end=%d", got.CycleStart, got.CycleEnd)
	}
	// An explicit CAS attempt must also refuse.
	if renewed, errCAS := db.KeyPackages().RenewCAS(pkg.ID, 0); errCAS != nil || renewed {
		t.Errorf("RenewCAS on lifetime = %v/%v, want false/nil", renewed, errCAS)
	}
}

// P7 case 13: admin recovery for Mode 1.
func TestReplenishAndResetRecoverLifetime(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "life-recover")
	now := Now()

	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionRequest, TotalAmount: amount(10),
	})
	if _, errConsume := db.KeyPackages().Consume(pkg.ID, 10); errConsume != nil {
		t.Fatalf("consume: %v", errConsume)
	}
	if errMark := db.KeyPackages().MarkStates(key.ID, now); errMark != nil {
		t.Fatalf("mark: %v", errMark)
	}

	if errReplenish := db.KeyPackages().Replenish(pkg.ID, 5); errReplenish != nil {
		t.Fatalf("replenish: %v", errReplenish)
	}
	afterReplenish := reload(t, db, pkg.ID)
	if afterReplenish.Status != PackageActive {
		t.Errorf("status after replenish = %q, want active", afterReplenish.Status)
	}
	if afterReplenish.Remaining() != 5 {
		t.Errorf("remaining after replenish = %d, want 5", afterReplenish.Remaining())
	}

	// Drain again, then reset instead of topping up.
	if _, errConsume := db.KeyPackages().Consume(pkg.ID, 5); errConsume != nil {
		t.Fatalf("consume again: %v", errConsume)
	}
	if errMark := db.KeyPackages().MarkStates(key.ID, now); errMark != nil {
		t.Fatalf("mark again: %v", errMark)
	}
	if errReset := db.KeyPackages().Reset(pkg.ID); errReset != nil {
		t.Fatalf("reset: %v", errReset)
	}
	afterReset := reload(t, db, pkg.ID)
	if afterReset.Status != PackageActive || afterReset.UsedAmount != 0 {
		t.Errorf("after reset: status=%q used=%d, want active/0", afterReset.Status, afterReset.UsedAmount)
	}
}

// --- Mode 2: rolling --------------------------------------------------------

// P7 cases 4-6: the three presets renew with contiguous anchors.
func TestRollingRenewsAtEachPreset(t *testing.T) {
	for _, hours := range []int64{5, 168, 720} {
		t.Run(fmt.Sprintf("%dh", hours), func(t *testing.T) {
			db := kpTestDB(t)
			key := kpSeedKey(t, db, fmt.Sprintf("roll-%d", hours))

			pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
				KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeRolling,
				Dimension: DimensionToken, TotalAmount: amount(1000), WindowHours: hours,
			})
			if _, errConsume := db.KeyPackages().Consume(pkg.ID, 400); errConsume != nil {
				t.Fatalf("consume: %v", errConsume)
			}

			before := reload(t, db, pkg.ID)
			span := hours * 3600 * 1000
			if before.CycleEnd-before.CycleStart != span {
				t.Fatalf("cycle span = %d, want %d", before.CycleEnd-before.CycleStart, span)
			}

			// Renew exactly at the boundary.
			if errRenew := db.KeyPackages().RenewDue(key.ID, before.CycleEnd); errRenew != nil {
				t.Fatalf("renew: %v", errRenew)
			}
			after := reload(t, db, pkg.ID)
			if after.UsedAmount != 0 {
				t.Errorf("used after renew = %d, want 0", after.UsedAmount)
			}
			// The new cycle must start exactly where the old one ended: no drift.
			if after.CycleStart != before.CycleEnd {
				t.Errorf("cycle_start = %d, want %d (contiguous anchor)", after.CycleStart, before.CycleEnd)
			}
			if after.CycleEnd != before.CycleEnd+span {
				t.Errorf("cycle_end = %d, want %d", after.CycleEnd, before.CycleEnd+span)
			}
			if after.NextRenewal != after.CycleEnd {
				t.Errorf("next_renewal = %d, want %d", after.NextRenewal, after.CycleEnd)
			}
		})
	}
}

// P7 case 7: no early renewal.
func TestRollingDoesNotRenewEarly(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "roll-early")

	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeRolling,
		Dimension: DimensionCredit, TotalAmount: amount(500), WindowHours: 5,
	})
	if _, errConsume := db.KeyPackages().Consume(pkg.ID, 200); errConsume != nil {
		t.Fatalf("consume: %v", errConsume)
	}
	before := reload(t, db, pkg.ID)

	if errRenew := db.KeyPackages().RenewDue(key.ID, before.CycleEnd-1); errRenew != nil {
		t.Fatalf("renew: %v", errRenew)
	}
	after := reload(t, db, pkg.ID)
	if after.UsedAmount != 200 {
		t.Errorf("used = %d, want 200 (must not reset before cycle_end)", after.UsedAmount)
	}
	if after.CycleStart != before.CycleStart {
		t.Error("cycle advanced before its end")
	}
}

// A rolling package drained mid-cycle waits instead of opening a new window.
func TestRollingWaitsForRenewalWhenDrained(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "roll-wait")
	now := Now()

	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeRolling,
		Dimension: DimensionToken, TotalAmount: amount(100), WindowHours: 5,
	})
	if _, errConsume := db.KeyPackages().Consume(pkg.ID, 100); errConsume != nil {
		t.Fatalf("consume: %v", errConsume)
	}
	if errMark := db.KeyPackages().MarkStates(key.ID, now); errMark != nil {
		t.Fatalf("mark: %v", errMark)
	}

	waiting := reload(t, db, pkg.ID)
	if waiting.Status != PackageAwaitingRenewal {
		t.Errorf("status = %q, want awaiting_renewal", waiting.Status)
	}
	if eligible, _ := db.KeyPackages().Eligible(key.ID, now); len(eligible) != 0 {
		t.Error("drained rolling package is still eligible mid-cycle")
	}
	// The window must not have moved just because it ran dry.
	if waiting.CycleEnd != pkg.CycleEnd {
		t.Errorf("cycle_end moved to %d from %d — draining must not open a new cycle",
			waiting.CycleEnd, pkg.CycleEnd)
	}

	// At the boundary it comes back by itself.
	if errRenew := db.KeyPackages().RenewDue(key.ID, waiting.CycleEnd); errRenew != nil {
		t.Fatalf("renew: %v", errRenew)
	}
	revived := reload(t, db, pkg.ID)
	if revived.Status != PackageActive || revived.UsedAmount != 0 {
		t.Errorf("after renewal: status=%q used=%d, want active/0", revived.Status, revived.UsedAmount)
	}
}

// P7 case 8: many concurrent renewals advance the cycle exactly once.
func TestConcurrentRenewAdvancesOnce(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "roll-cas")

	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeRolling,
		Dimension: DimensionToken, TotalAmount: amount(1000), WindowHours: 5,
	})
	before := reload(t, db, pkg.ID)

	const racers = 50
	var wg sync.WaitGroup
	wins := make(chan bool, racers)
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			renewed, errCAS := db.KeyPackages().RenewCAS(pkg.ID, before.CycleEnd)
			if errCAS != nil {
				t.Errorf("RenewCAS: %v", errCAS)
				return
			}
			wins <- renewed
		}()
	}
	wg.Wait()
	close(wins)

	won := 0
	for renewed := range wins {
		if renewed {
			won++
		}
	}
	if won != 1 {
		t.Errorf("%d goroutines won the CAS, want exactly 1", won)
	}
	after := reload(t, db, pkg.ID)
	if after.CycleStart != before.CycleEnd {
		t.Errorf("cycle advanced %d times", (after.CycleStart-before.CycleStart)/(5*3600*1000))
	}
}

// A package idle for many windows catches up to the present.
func TestRenewDueCatchesUpMultipleWindows(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "roll-catchup")

	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeRolling,
		Dimension: DimensionToken, TotalAmount: amount(100), WindowHours: 5,
	})
	before := reload(t, db, pkg.ID)
	span := int64(5 * 3600 * 1000)

	// Jump ten windows ahead.
	target := before.CycleEnd + 10*span
	if errRenew := db.KeyPackages().RenewDue(key.ID, target); errRenew != nil {
		t.Fatalf("renew: %v", errRenew)
	}
	after := reload(t, db, pkg.ID)
	if after.CycleEnd <= target {
		t.Errorf("cycle_end = %d, want > %d (must cover now)", after.CycleEnd, target)
	}
	if after.CycleStart > target {
		t.Errorf("cycle_start = %d overshot past %d", after.CycleStart, target)
	}
	// Anchors stay on the original grid.
	if (after.CycleStart-before.CycleStart)%span != 0 {
		t.Error("catch-up broke the cycle grid")
	}
}

// --- Selection & consumption ------------------------------------------------

// P7 case 10: order is priority, then deadline, then age.
func TestEligibleOrderPriorityThenDeadline(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "order")
	now := Now()

	// Deliberately created out of order.
	late := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: amount(100), Priority: 50,
		ValidUntil: now + 90*86_400_000,
	})
	soon := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: amount(100), Priority: 50,
		ValidUntil: now + 3600_000,
	})
	first := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: amount(100), Priority: 10,
	})

	eligible, errEligible := db.KeyPackages().Eligible(key.ID, now)
	if errEligible != nil {
		t.Fatalf("eligible: %v", errEligible)
	}
	if len(eligible) != 3 {
		t.Fatalf("eligible = %d, want 3", len(eligible))
	}
	want := []string{first.ID, soon.ID, late.ID}
	for i, id := range want {
		if eligible[i].ID != id {
			t.Errorf("position %d = %s, want %s (priority, then earliest deadline)",
				i, eligible[i].ID, id)
		}
	}
}

// Unlimited and blocking totals follow the 9Router convention.
func TestUnlimitedAndBlockingTotals(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "totals")
	now := Now()

	unlimited := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionCredit, TotalAmount: nil, Priority: 20,
	})
	blocked := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionCredit, TotalAmount: amount(0), Priority: 10,
	})

	if got := reload(t, db, unlimited.ID); !got.IsUnlimited() || got.Remaining() != -1 {
		t.Errorf("unlimited package: IsUnlimited=%v remaining=%d", got.IsUnlimited(), got.Remaining())
	}
	if got := reload(t, db, blocked.ID); !got.IsBlocked() {
		t.Error("total_amount = 0 must report IsBlocked")
	}

	eligible, _ := db.KeyPackages().Eligible(key.ID, now)
	if len(eligible) != 1 || eligible[0].ID != unlimited.ID {
		t.Errorf("eligible = %v, want only the unlimited package", eligible)
	}

	// Unlimited consumption records spend without a ceiling.
	taken, errConsume := db.KeyPackages().Consume(unlimited.ID, 1_000_000)
	if errConsume != nil || taken != 1_000_000 {
		t.Errorf("unlimited consume = %d/%v, want 1000000/nil", taken, errConsume)
	}
}

// P7 case 9: concurrent consumption never exceeds the ceiling.
func TestConcurrentConsumeNeverExceedsTotal(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "concurrent")

	const total int64 = 1000
	const each int64 = 30
	const workers = 100

	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: amount(total),
	})

	var wg sync.WaitGroup
	var mu sync.Mutex
	var totalTaken int64
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			taken, errConsume := db.KeyPackages().Consume(pkg.ID, each)
			if errConsume != nil {
				t.Errorf("consume: %v", errConsume)
				return
			}
			mu.Lock()
			totalTaken += taken
			mu.Unlock()
		}()
	}
	wg.Wait()

	got := reload(t, db, pkg.ID)
	if got.UsedAmount > total {
		t.Errorf("used = %d, exceeds total %d", got.UsedAmount, total)
	}
	if got.UsedAmount < 0 {
		t.Errorf("used = %d, went negative", got.UsedAmount)
	}
	if got.UsedAmount != totalTaken {
		t.Errorf("used = %d but consumers took %d — accounting disagrees",
			got.UsedAmount, totalTaken)
	}
	// 100 workers × 30 = 3000 requested against a 1000 ceiling, so it must cap.
	if got.UsedAmount != total {
		t.Errorf("used = %d, want the package fully drained to %d", got.UsedAmount, total)
	}
}

// Partial consumption reports the shortfall so the caller can split.
func TestConsumeReportsShortfallForSplit(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "split")

	small := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: amount(30), Priority: 10,
	})
	big := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: amount(500), Priority: 20,
	})

	const spend int64 = 100
	taken, errConsume := db.KeyPackages().Consume(small.ID, spend)
	if errConsume != nil {
		t.Fatalf("consume small: %v", errConsume)
	}
	if taken != 30 {
		t.Fatalf("taken from small = %d, want 30 (drained to its limit)", taken)
	}
	remainder := spend - taken

	takenBig, errBig := db.KeyPackages().Consume(big.ID, remainder)
	if errBig != nil {
		t.Fatalf("consume big: %v", errBig)
	}
	if takenBig != remainder {
		t.Errorf("taken from big = %d, want %d", takenBig, remainder)
	}
	if got := reload(t, db, small.ID); got.UsedAmount != 30 {
		t.Errorf("small used = %d, want 30", got.UsedAmount)
	}
	if got := reload(t, db, big.ID); got.UsedAmount != remainder {
		t.Errorf("big used = %d, want %d", got.UsedAmount, remainder)
	}
}

// An inactive package takes nothing, so a stale id cannot silently charge.
func TestConsumeSkipsInactivePackage(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "inactive")

	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: amount(100),
	})
	if errStatus := db.KeyPackages().SetStatus(pkg.ID, PackageDisabled); errStatus != nil {
		t.Fatalf("disable: %v", errStatus)
	}
	taken, errConsume := db.KeyPackages().Consume(pkg.ID, 50)
	if errConsume != nil {
		t.Fatalf("consume: %v", errConsume)
	}
	if taken != 0 {
		t.Errorf("taken = %d from a disabled package, want 0", taken)
	}
}

// Refund is clamped at zero so a double refund cannot break the CHECK.
func TestRefundClampsAtZero(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "refund")

	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: amount(100),
	})
	if _, errConsume := db.KeyPackages().Consume(pkg.ID, 40); errConsume != nil {
		t.Fatalf("consume: %v", errConsume)
	}
	if errRefund := db.KeyPackages().Refund(pkg.ID, 40); errRefund != nil {
		t.Fatalf("refund: %v", errRefund)
	}
	if errRefund := db.KeyPackages().Refund(pkg.ID, 40); errRefund != nil {
		t.Fatalf("double refund must not error: %v", errRefund)
	}
	if got := reload(t, db, pkg.ID); got.UsedAmount != 0 {
		t.Errorf("used = %d after double refund, want 0", got.UsedAmount)
	}
}

// P7 case 14: moving a key to another owner keeps history, repoints packages.
func TestTransferOwnerRepointsPackages(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "transfer")

	pkg := mustCreatePackage(t, db, CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: amount(100),
	})
	newOwner, errUser := db.Users().Create("new-owner", "hash", "", "user")
	if errUser != nil {
		t.Fatalf("create user: %v", errUser)
	}
	if errTransfer := db.KeyPackages().TransferOwner(key.ID, newOwner.ID); errTransfer != nil {
		t.Fatalf("transfer: %v", errTransfer)
	}
	if got := reload(t, db, pkg.ID); got.UserID != newOwner.ID {
		t.Errorf("package user_id = %s, want %s", got.UserID, newOwner.ID)
	}
}

// Validation rejects impossible packages up front.
func TestCreatePackageValidation(t *testing.T) {
	db := kpTestDB(t)
	key := kpSeedKey(t, db, "validate")

	cases := []struct {
		name string
		in   CreateKeyPackageInput
	}{
		{"bad mode", CreateKeyPackageInput{KeyID: key.ID, UserID: key.UserID,
			QuotaMode: "weekly", Dimension: DimensionToken, TotalAmount: amount(1)}},
		{"bad dimension", CreateKeyPackageInput{KeyID: key.ID, UserID: key.UserID,
			QuotaMode: QuotaModeLifetime, Dimension: "dollars", TotalAmount: amount(1)}},
		{"rolling without window", CreateKeyPackageInput{KeyID: key.ID, UserID: key.UserID,
			QuotaMode: QuotaModeRolling, Dimension: DimensionToken, TotalAmount: amount(1)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, errCreate := db.KeyPackages().Create(tc.in); errCreate == nil {
				t.Error("expected an error, got nil")
			}
		})
	}
}
