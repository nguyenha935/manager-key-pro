package billing

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// newTestDB opens a throwaway database. Every test gets its own file so the
// suite never touches the live mkp.db.
func newTestDB(t *testing.T) *store.DB {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if errOpen != nil {
		t.Fatalf("open test db: %v", errOpen)
	}
	t.Cleanup(func() {
		if errClose := db.Close(); errClose != nil {
			t.Errorf("close test db: %v", errClose)
		}
	})
	return db
}

var suffixMu sync.Mutex
var suffixSeq int

func newSuffix(t *testing.T) string {
	t.Helper()
	suffixMu.Lock()
	defer suffixMu.Unlock()
	suffixSeq++
	return fmt.Sprintf("%s-%d", t.Name(), suffixSeq)
}

// seedKeyWithPackage creates a user, a key, and one token-dimension package
// holding the given allowance. Quota lives in key_packages now, so the key's own
// legacy quota columns are left at their defaults.
func seedKeyWithPackage(t *testing.T, db *store.DB, total int64) (store.Key, store.KeyPackage) {
	t.Helper()
	key := seedKeyOnly(t, db)
	pkg, errPkg := db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionToken, TotalAmount: &total,
	})
	if errPkg != nil {
		t.Fatalf("create package: %v", errPkg)
	}
	return key, pkg
}

func seedKeyOnly(t *testing.T, db *store.DB) store.Key {
	t.Helper()
	suffix := newSuffix(t)
	user, errUser := db.Users().Create("u"+suffix, "hash", "", "user")
	if errUser != nil {
		t.Fatalf("create user: %v", errUser)
	}
	key, errKey := db.Keys().Create(store.CreateKeyInput{
		UserID:    user.ID,
		KeyHash:   "hash" + suffix,
		KeyCipher: []byte("cipher"),
		KeyNonce:  []byte("nonce12bytes"),
		Prefix:    "sk-test",
		Name:      "test key",
		QuotaKind: "credit",
		ExpiresAt: -1,
	})
	if errKey != nil {
		t.Fatalf("create key: %v", errKey)
	}
	return key
}

func reservationStatus(t *testing.T, db *store.DB, requestID string) (status string, hold int64) {
	t.Helper()
	errRow := db.SQL().QueryRow(
		`SELECT status, hold FROM reservations WHERE reservation_id = ?`, requestID).Scan(&status, &hold)
	if errRow != nil {
		t.Fatalf("read reservation %s: %v", requestID, errRow)
	}
	return status, hold
}

func packageUsed(t *testing.T, db *store.DB, packageID string) int64 {
	t.Helper()
	pkg, errPkg := db.KeyPackages().ByID(packageID)
	if errPkg != nil {
		t.Fatalf("reload package: %v", errPkg)
	}
	return pkg.UsedAmount
}

func mustPlaceHold(t *testing.T, db *store.DB, requestID string, key store.Key) HoldOutcome {
	t.Helper()
	out, errHold := PlaceHold(db, requestID, key.ID, "gpt-4o")
	if errHold != nil {
		t.Fatalf("place hold %s: %v", requestID, errHold)
	}
	return out
}

// TestSettleUsesItsOwnReservation is the regression test for the cross-settle
// bug: settle used to take the oldest open hold for the key, so two concurrent
// requests settled each other's reservation.
func TestSettleUsesItsOwnReservation(t *testing.T) {
	db := newTestDB(t)
	key, pkg := seedKeyWithPackage(t, db, 1_000_000)
	now := store.Now()

	mustPlaceHold(t, db, "req-A", key)
	mustPlaceHold(t, db, "req-B", key)

	_, holdA := reservationStatus(t, db, "req-A")
	_, holdB := reservationStatus(t, db, "req-B")
	if holdA != DefaultHoldTokens || holdB != DefaultHoldTokens {
		t.Fatalf("expected both holds = %d, got A=%d B=%d", DefaultHoldTokens, holdA, holdB)
	}

	// Settle B first: with the old code this consumed A's row instead.
	outB, errB := SettleHold(db, "req-B", key.ID, 100, now)
	if errB != nil {
		t.Fatalf("settle B: %v", errB)
	}
	if !outB.Settled {
		t.Fatal("settling req-B should succeed")
	}
	statusA, _ := reservationStatus(t, db, "req-A")
	statusB, _ := reservationStatus(t, db, "req-B")
	if statusB != "settled" {
		t.Errorf("req-B status = %q, want settled", statusB)
	}
	if statusA != "open" {
		t.Errorf("req-A status = %q, want open — B must not settle A's hold", statusA)
	}

	outA, errA := SettleHold(db, "req-A", key.ID, 200, now)
	if errA != nil || !outA.Settled {
		t.Fatalf("settle A = %v/%v, want settled", outA.Settled, errA)
	}

	// Both requests together spent 100+200; the rest of both holds came back.
	if used := packageUsed(t, db, pkg.ID); used != 300 {
		t.Errorf("package used = %d, want 300 (100 + 200, holds refunded)", used)
	}
}

// TestSettleUnknownRequestLeavesHoldsAlone proves an unidentifiable hold is never
// guessed at: nothing is settled and the live reservation is untouched.
func TestSettleUnknownRequestLeavesHoldsAlone(t *testing.T) {
	db := newTestDB(t)
	key, _ := seedKeyWithPackage(t, db, 1_000_000)
	now := store.Now()
	mustPlaceHold(t, db, "req-live", key)

	out, errSettle := SettleHold(db, "req-missing", key.ID, 700, now)
	if errSettle != nil {
		t.Fatalf("settle: %v", errSettle)
	}
	if out.Settled {
		t.Error("settled a request that has no reservation")
	}
	if out.Applied != 0 {
		t.Errorf("applied = %d, want 0", out.Applied)
	}
	if status, _ := reservationStatus(t, db, "req-live"); status != "open" {
		t.Errorf("unrelated reservation status = %q, want open", status)
	}

	// An empty request id must be a no-op too.
	if outEmpty, _ := SettleHold(db, "", key.ID, 500, now); outEmpty.Settled {
		t.Error("settled with an empty request id")
	}
}

// TestHoldDuplicateRequestIDDoesNotDoubleConsume covers the INSERT OR REPLACE
// bug: a second hold for the same request must not consume quota twice.
func TestHoldDuplicateRequestIDDoesNotDoubleConsume(t *testing.T) {
	db := newTestDB(t)
	key, pkg := seedKeyWithPackage(t, db, 1_000_000)

	mustPlaceHold(t, db, "req-dup", key)
	afterFirst := packageUsed(t, db, pkg.ID)
	if afterFirst != DefaultHoldTokens {
		t.Fatalf("used after first hold = %d, want %d", afterFirst, DefaultHoldTokens)
	}

	// The duplicate is reported as an error and must leave the books unchanged.
	if _, errSecond := PlaceHold(db, "req-dup", key.ID, "gpt-4o"); errSecond == nil {
		t.Error("duplicate hold silently succeeded")
	}
	if afterSecond := packageUsed(t, db, pkg.ID); afterSecond != afterFirst {
		t.Errorf("used after duplicate hold = %d, want %d", afterSecond, afterFirst)
	}

	var rows int
	if errRow := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM reservations WHERE reservation_id = ?`, "req-dup").Scan(&rows); errRow != nil {
		t.Fatalf("count reservations: %v", errRow)
	}
	if rows != 1 {
		t.Errorf("reservation rows = %d, want 1", rows)
	}
}

// TestConcurrentHoldSettleKeepsQuotaExact runs many requests through the full
// hold/settle path at once and checks the arithmetic survives.
func TestConcurrentHoldSettleKeepsQuotaExact(t *testing.T) {
	db := newTestDB(t)
	key, pkg := seedKeyWithPackage(t, db, 10_000_000)
	now := store.Now()

	const requests = 40
	const spendEach = 50

	var wg sync.WaitGroup
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			reqID := fmt.Sprintf("req-%03d", n)
			if _, errHold := PlaceHold(db, reqID, key.ID, "gpt-4o"); errHold != nil {
				t.Errorf("%s hold: %v", reqID, errHold)
				return
			}
			out, errSettle := SettleHold(db, reqID, key.ID, spendEach, now)
			if errSettle != nil {
				t.Errorf("%s settle: %v", reqID, errSettle)
				return
			}
			if !out.Settled {
				t.Errorf("%s failed to settle its own hold", reqID)
			}
		}(i)
	}
	wg.Wait()

	want := int64(requests * spendEach)
	if used := packageUsed(t, db, pkg.ID); used != want {
		t.Errorf("package used = %d, want %d", used, want)
	}

	var open int
	if errRow := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM reservations WHERE status = 'open'`).Scan(&open); errRow != nil {
		t.Fatalf("count open: %v", errRow)
	}
	if open != 0 {
		t.Errorf("open reservations = %d, want 0", open)
	}
}

// TestReleaseIsIdempotent guards the refund path against double-release, now
// reachable because the janitor and request.complete can both fire.
func TestReleaseIsIdempotent(t *testing.T) {
	db := newTestDB(t)
	key, pkg := seedKeyWithPackage(t, db, 1_000_000)

	mustPlaceHold(t, db, "req-rel", key)
	if used := packageUsed(t, db, pkg.ID); used != DefaultHoldTokens {
		t.Fatalf("used after hold = %d, want %d", used, DefaultHoldTokens)
	}

	Release(db, "req-rel")
	afterFirst := packageUsed(t, db, pkg.ID)
	if afterFirst != 0 {
		t.Errorf("used after release = %d, want 0", afterFirst)
	}

	Release(db, "req-rel")
	if afterSecond := packageUsed(t, db, pkg.ID); afterSecond != afterFirst {
		t.Errorf("second release changed used to %d, want %d", afterSecond, afterFirst)
	}
}

// TestSettleThenReleaseDoesNotRefundTwice is the ordering guarantee behind
// dropping Release from the succeeded path of request.complete: request.complete
// runs in its own goroutine and can beat the final usage record, so a late
// release must be a no-op once the hold is settled.
func TestSettleThenReleaseDoesNotRefundTwice(t *testing.T) {
	db := newTestDB(t)
	key, pkg := seedKeyWithPackage(t, db, 1_000_000)
	now := store.Now()

	mustPlaceHold(t, db, "req-order", key)
	if out, errSettle := SettleHold(db, "req-order", key.ID, 400, now); errSettle != nil || !out.Settled {
		t.Fatalf("settle = %v/%v, want settled", out.Settled, errSettle)
	}
	settledUsed := packageUsed(t, db, pkg.ID)
	if settledUsed != 400 {
		t.Fatalf("used after settle = %d, want 400", settledUsed)
	}

	Release(db, "req-order")
	if after := packageUsed(t, db, pkg.ID); after != settledUsed {
		t.Errorf("release after settle changed used to %d, want %d", after, settledUsed)
	}
}

// TestConcurrentSettleAndReleaseRefundOnce is the race itself: both hooks fire at
// the same instant and exactly one must win.
func TestConcurrentSettleAndReleaseRefundOnce(t *testing.T) {
	db := newTestDB(t)
	key, pkg := seedKeyWithPackage(t, db, 1_000_000)
	now := store.Now()

	mustPlaceHold(t, db, "req-race", key)

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if _, errSettle := SettleHold(db, "req-race", key.ID, 500, now); errSettle != nil {
			t.Errorf("settle: %v", errSettle)
		}
	}()
	go func() {
		defer wg.Done()
		Release(db, "req-race")
	}()
	wg.Wait()

	used := packageUsed(t, db, pkg.ID)
	// Either settle won (500 charged) or release won (nothing charged). What must
	// never happen is a double refund driving usage below zero, or both applying.
	if used != 500 && used != 0 {
		t.Errorf("package used = %d, want 500 (settle won) or 0 (release won)", used)
	}
	status, _ := reservationStatus(t, db, "req-race")
	if status != "settled" && status != "released" {
		t.Errorf("reservation status = %q, want settled or released", status)
	}
}

// TestPlaceHoldDeniesExhaustedKey is the admission gate: with no quota left and
// no wallet overflow, the request must be refused rather than served free.
func TestPlaceHoldDeniesExhaustedKey(t *testing.T) {
	db := newTestDB(t)
	key, pkg := seedKeyWithPackage(t, db, 100)

	// Drain the package.
	if _, errConsume := db.KeyPackages().Consume(pkg.ID, 100); errConsume != nil {
		t.Fatalf("drain: %v", errConsume)
	}

	out, errHold := PlaceHold(db, "req-denied", key.ID, "gpt-4o")
	if errHold != nil {
		t.Fatalf("place hold: %v", errHold)
	}
	if !out.Denied {
		t.Fatal("exhausted key was admitted; it would be served for free")
	}
	if out.Code != CodeQuotaExhausted {
		t.Errorf("code = %q, want %q", out.Code, CodeQuotaExhausted)
	}
	if out.Placed {
		t.Error("a denied request must not hold anything")
	}
}

// TestPlaceHoldDeniesWhenWalletTooSmall separates the two denial codes.
func TestPlaceHoldDeniesWhenWalletTooSmall(t *testing.T) {
	db := newTestDB(t)
	key, pkg := seedKeyWithPackage(t, db, 100)
	if _, errConsume := db.KeyPackages().Consume(pkg.ID, 100); errConsume != nil {
		t.Fatalf("drain: %v", errConsume)
	}
	if errOverflow := db.Keys().SetOverflow(key.ID, true); errOverflow != nil {
		t.Fatalf("enable overflow: %v", errOverflow)
	}

	out, errHold := PlaceHold(db, "req-poor", key.ID, "gpt-4o")
	if errHold != nil {
		t.Fatalf("place hold: %v", errHold)
	}
	if !out.Denied {
		t.Fatal("empty wallet was admitted")
	}
	if out.Code != CodeInsufficientBalance {
		t.Errorf("code = %q, want %q", out.Code, CodeInsufficientBalance)
	}
}

// TestPlaceHoldPicksPackageInOrder proves the hold records which package pays,
// following priority order.
func TestPlaceHoldPicksPackageInOrder(t *testing.T) {
	db := newTestDB(t)
	key := seedKeyOnly(t, db)

	low := int64(1_000_000)
	second, errSecond := db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionToken, TotalAmount: &low, Priority: 50,
	})
	if errSecond != nil {
		t.Fatalf("create second: %v", errSecond)
	}
	first, errFirst := db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionToken, TotalAmount: &low, Priority: 10,
	})
	if errFirst != nil {
		t.Fatalf("create first: %v", errFirst)
	}

	out := mustPlaceHold(t, db, "req-order-pkg", key)
	if out.PackageID != first.ID {
		t.Errorf("hold took package %s, want the priority-10 one %s", out.PackageID, first.ID)
	}
	if used := packageUsed(t, db, second.ID); used != 0 {
		t.Errorf("lower-priority package was charged %d, want 0", used)
	}
}

// TestSettleSpillsOntoNextPackage covers a spend larger than the hold whose own
// package cannot cover the rest.
func TestSettleSpillsOntoNextPackage(t *testing.T) {
	db := newTestDB(t)
	key := seedKeyOnly(t, db)
	now := store.Now()

	small := int64(DefaultHoldTokens + 10)
	firstPkg, errFirst := db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionToken, TotalAmount: &small, Priority: 10,
	})
	if errFirst != nil {
		t.Fatalf("create first: %v", errFirst)
	}
	big := int64(1_000_000)
	secondPkg, errSecond := db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
		Dimension: store.DimensionToken, TotalAmount: &big, Priority: 20,
	})
	if errSecond != nil {
		t.Fatalf("create second: %v", errSecond)
	}

	out := mustPlaceHold(t, db, "req-spill", key)
	if out.PackageID != firstPkg.ID {
		t.Fatalf("hold took %s, want %s", out.PackageID, firstPkg.ID)
	}

	// Spend far more than both the hold and the first package can cover.
	spend := DefaultHoldTokens + 5000
	settle, errSettle := SettleHold(db, "req-spill", key.ID, spend, now)
	if errSettle != nil {
		t.Fatalf("settle: %v", errSettle)
	}
	if !settle.Settled {
		t.Fatal("settle failed")
	}

	firstUsed := packageUsed(t, db, firstPkg.ID)
	secondUsed := packageUsed(t, db, secondPkg.ID)
	if firstUsed != small {
		t.Errorf("first package used = %d, want it drained to %d", firstUsed, small)
	}
	if secondUsed == 0 {
		t.Error("the spend did not spill onto the next package")
	}
	if total := firstUsed + secondUsed; total != spend {
		t.Errorf("total charged = %d, want %d (no loss, no double charge)", total, spend)
	}
}
