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

// seedKey creates a user plus a token-quota key with the given allowance.
func seedKey(t *testing.T, db *store.DB, quotaAmount int64) store.Key {
	t.Helper()
	user, errUser := db.Users().Create("u"+newSuffix(t), "hash", "", "user")
	if errUser != nil {
		t.Fatalf("create user: %v", errUser)
	}
	key, errKey := db.Keys().Create(store.CreateKeyInput{
		UserID:      user.ID,
		KeyHash:     "hash" + newSuffix(t),
		KeyCipher:   []byte("cipher"),
		KeyNonce:    []byte("nonce12bytes"),
		Prefix:      "sk-test",
		Name:        "test key",
		QuotaKind:   "token",
		QuotaScope:  "lifetime",
		QuotaAmount: quotaAmount,
		ExpiresAt:   -1,
	})
	if errKey != nil {
		t.Fatalf("create key: %v", errKey)
	}
	return key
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

func reservationStatus(t *testing.T, db *store.DB, requestID string) (status string, hold int64) {
	t.Helper()
	errRow := db.SQL().QueryRow(
		`SELECT status, hold FROM reservations WHERE reservation_id = ?`, requestID).Scan(&status, &hold)
	if errRow != nil {
		t.Fatalf("read reservation %s: %v", requestID, errRow)
	}
	return status, hold
}

func quotaUsed(t *testing.T, db *store.DB, keyID string) int64 {
	t.Helper()
	key, errKey := db.Keys().ByID(keyID)
	if errKey != nil {
		t.Fatalf("reload key: %v", errKey)
	}
	return key.QuotaUsed
}

// TestSettleUsesItsOwnReservation is the regression test for the cross-settle
// bug: Settle used to take the oldest open hold for the key, so two concurrent
// requests settled each other's reservation.
func TestSettleUsesItsOwnReservation(t *testing.T) {
	db := newTestDB(t)
	key := seedKey(t, db, 1_000_000)

	Hold(db, "req-A", key.ID, key.UserID, "gpt-4o")
	Hold(db, "req-B", key.ID, key.UserID, "gpt-4o")

	_, holdA := reservationStatus(t, db, "req-A")
	_, holdB := reservationStatus(t, db, "req-B")
	if holdA != DefaultHoldTokens || holdB != DefaultHoldTokens {
		t.Fatalf("expected both holds = %d, got A=%d B=%d", DefaultHoldTokens, holdA, holdB)
	}

	// Settle B first: with the old code this would have consumed A's row.
	if _, settled := Settle(db, "req-B", key.ID, 100); !settled {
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

	// A can still settle its own hold afterwards.
	if _, settled := Settle(db, "req-A", key.ID, 200); !settled {
		t.Fatal("settling req-A should still succeed")
	}
	statusA, _ = reservationStatus(t, db, "req-A")
	if statusA != "settled" {
		t.Errorf("req-A status = %q, want settled", statusA)
	}

	// Both requests together spent 100+200 tokens.
	if used := quotaUsed(t, db, key.ID); used != 300 {
		t.Errorf("quota_used = %d, want 300 (100 + 200, holds fully refunded)", used)
	}
}

// TestSettleUnknownRequestChargesFullSpend proves an unidentifiable hold is
// never guessed: the caller is told to charge the full amount instead.
func TestSettleUnknownRequestChargesFullSpend(t *testing.T) {
	db := newTestDB(t)
	key := seedKey(t, db, 1_000_000)
	Hold(db, "req-live", key.ID, key.UserID, "gpt-4o")

	extra, settled := Settle(db, "req-missing", key.ID, 700)
	if settled {
		t.Error("settled = true for a request with no reservation")
	}
	if extra != 700 {
		t.Errorf("extra = %d, want 700 (full spend)", extra)
	}
	if status, _ := reservationStatus(t, db, "req-live"); status != "open" {
		t.Errorf("unrelated reservation status = %q, want open", status)
	}

	// An empty request id must behave the same way.
	if extra, settled = Settle(db, "", key.ID, 500); settled || extra != 500 {
		t.Errorf("empty requestID: got extra=%d settled=%v, want 500/false", extra, settled)
	}
}

// TestHoldDuplicateRequestIDRefunds covers the INSERT OR REPLACE bug: a second
// Hold for the same request id must not consume quota twice.
func TestHoldDuplicateRequestIDRefunds(t *testing.T) {
	db := newTestDB(t)
	key := seedKey(t, db, 1_000_000)

	Hold(db, "req-dup", key.ID, key.UserID, "gpt-4o")
	afterFirst := quotaUsed(t, db, key.ID)
	if afterFirst != DefaultHoldTokens {
		t.Fatalf("quota_used after first hold = %d, want %d", afterFirst, DefaultHoldTokens)
	}

	Hold(db, "req-dup", key.ID, key.UserID, "gpt-4o")
	if afterSecond := quotaUsed(t, db, key.ID); afterSecond != afterFirst {
		t.Errorf("quota_used after duplicate hold = %d, want %d (duplicate must be refunded)",
			afterSecond, afterFirst)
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
	key := seedKey(t, db, 10_000_000)

	const requests = 40
	const spendEach = 50

	var wg sync.WaitGroup
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			reqID := fmt.Sprintf("req-%03d", n)
			Hold(db, reqID, key.ID, key.UserID, "gpt-4o")
			if _, settled := Settle(db, reqID, key.ID, spendEach); !settled {
				t.Errorf("%s failed to settle its own hold", reqID)
			}
		}(i)
	}
	wg.Wait()

	want := int64(requests * spendEach)
	if used := quotaUsed(t, db, key.ID); used != want {
		t.Errorf("quota_used = %d, want %d", used, want)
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

// TestReleaseIsIdempotent guards the refund path against double-release, which
// is now reachable because the janitor and request.complete can both fire.
func TestReleaseIsIdempotent(t *testing.T) {
	db := newTestDB(t)
	key := seedKey(t, db, 1_000_000)

	Hold(db, "req-rel", key.ID, key.UserID, "gpt-4o")
	if used := quotaUsed(t, db, key.ID); used != DefaultHoldTokens {
		t.Fatalf("quota_used after hold = %d, want %d", used, DefaultHoldTokens)
	}

	Release(db, "req-rel")
	afterFirst := quotaUsed(t, db, key.ID)
	if afterFirst != 0 {
		t.Errorf("quota_used after release = %d, want 0", afterFirst)
	}

	Release(db, "req-rel")
	if afterSecond := quotaUsed(t, db, key.ID); afterSecond != afterFirst {
		t.Errorf("second release changed quota_used to %d, want %d", afterSecond, afterFirst)
	}
}

// TestSettleThenReleaseDoesNotRefundTwice is the ordering guarantee behind
// dropping billing.Release from the succeeded path of request.complete: once a
// hold is settled, a late release must be a no-op.
func TestSettleThenReleaseDoesNotRefundTwice(t *testing.T) {
	db := newTestDB(t)
	key := seedKey(t, db, 1_000_000)

	Hold(db, "req-order", key.ID, key.UserID, "gpt-4o")
	if _, settled := Settle(db, "req-order", key.ID, 400); !settled {
		t.Fatal("settle should succeed")
	}
	settledUsed := quotaUsed(t, db, key.ID)
	if settledUsed != 400 {
		t.Fatalf("quota_used after settle = %d, want 400", settledUsed)
	}

	Release(db, "req-order")
	if after := quotaUsed(t, db, key.ID); after != settledUsed {
		t.Errorf("release after settle changed quota_used to %d, want %d", after, settledUsed)
	}
}
