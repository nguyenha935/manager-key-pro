package billing

import (
	"database/sql"
	"fmt"
	"log"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// DefaultHoldMicro is the base hold (0.5 credit) when pricing has no per-call value.
const DefaultHoldMicro float64 = 500_000

// DefaultHoldTokens is the token hold for token-dimension packages (30k tokens ~
// an average request with some reasoning) when we have no better estimate.
const DefaultHoldTokens int64 = 30_000

// HoldAmount estimates what to reserve for one request, in the unit of the given
// dimension. Unlimited packages reserve nothing.
func HoldAmount(db *store.DB, dimension, model string) int64 {
	switch dimension {
	case store.DimensionToken:
		return DefaultHoldTokens
	case store.DimensionRequest:
		return 1
	default: // credit
		price, errPrice := LoadPrice(db, model)
		base := DefaultHoldMicro
		if errPrice == nil && price.PerCallCredit > 0 {
			base = price.PerCallCredit
		}
		mult := price.HoldMultiplier
		if mult <= 0 {
			mult = 1.5
		}
		return int64(base * mult)
	}
}

// HoldOutcome reports what a hold reserved, so the caller can deny the request
// when nothing could be reserved.
type HoldOutcome struct {
	Placed    bool
	Source    string
	PackageID string
	Amount    int64
	// Denied carries the 402 reason when quota could not cover the request.
	Denied  bool
	Code    string
	Message string
}

// PlaceHold reserves an estimate for one request against the key's packages or
// the owner's wallet, and records which package is on the hook.
//
// Unlike the previous version this reports a denial instead of silently letting
// an exhausted key through: intercept_before turns that into a 402 before any
// upstream call happens.
func PlaceHold(db *store.DB, requestID, keyID, model string) (HoldOutcome, error) {
	if requestID == "" || keyID == "" {
		return HoldOutcome{}, nil
	}
	key, errKey := db.Keys().ByID(keyID)
	if errKey != nil {
		return HoldOutcome{}, fmt.Errorf("load key for hold: %w", errKey)
	}
	now := store.Now()

	// Estimate in credit first: that is the unit the wallet path needs, and
	// SelectQuota compares it against the balance.
	creditEstimate := HoldAmount(db, store.DimensionCredit, model)

	decision, errSelect := SelectQuota(db, key, creditEstimate, now)
	if errSelect != nil {
		return HoldOutcome{}, errSelect
	}
	if !decision.Allowed {
		return HoldOutcome{
			Denied:  true,
			Code:    decision.Code,
			Message: decision.Message,
		}, nil
	}

	if decision.Source == SourceWallet {
		user, errUser := db.Users().ByID(key.UserID)
		if errUser != nil {
			return HoldOutcome{}, fmt.Errorf("load user for wallet hold: %w", errUser)
		}
		if !user.CanSpend(creditEstimate) {
			return HoldOutcome{
				Denied: true, Code: CodeInsufficientBalance,
				Message: "wallet cannot cover this request",
			}, nil
		}
		if _, errAdjust := db.Users().AdjustBalance(key.UserID, -creditEstimate,
			store.ReasonHold, "hold:"+requestID, "system", keyID); errAdjust != nil {
			return HoldOutcome{}, fmt.Errorf("hold wallet: %w", errAdjust)
		}
		if errInsert := insertReservation(db, requestID, keyID, key.UserID, model,
			creditEstimate, SourceWallet, ""); errInsert != nil {
			// The reservation did not stick, so give the money back rather than
			// leaving a silent debit with nothing to settle it.
			refundWalletHold(db, key, creditEstimate, requestID)
			return HoldOutcome{}, errInsert
		}
		return HoldOutcome{Placed: true, Source: SourceWallet, Amount: creditEstimate}, nil
	}

	pkg := decision.Package
	if pkg.IsUnlimited() {
		// Nothing to reserve, but the reservation row still records which package
		// serves the request so attribution stays correct.
		if errInsert := insertReservation(db, requestID, keyID, key.UserID, model,
			0, SourceKeyQuota, pkg.ID); errInsert != nil {
			return HoldOutcome{}, errInsert
		}
		return HoldOutcome{Placed: true, Source: SourceKeyQuota, PackageID: pkg.ID}, nil
	}

	want := HoldAmount(db, pkg.Dimension, model)
	if remaining := pkg.Remaining(); remaining >= 0 && want > remaining {
		want = remaining // never reserve more than the package has
	}
	taken, errConsume := db.KeyPackages().Consume(pkg.ID, want)
	if errConsume != nil {
		return HoldOutcome{}, fmt.Errorf("hold consume package: %w", errConsume)
	}
	if errInsert := insertReservation(db, requestID, keyID, key.UserID, model,
		taken, SourceKeyQuota, pkg.ID); errInsert != nil {
		if taken > 0 {
			if errRefund := db.KeyPackages().Refund(pkg.ID, taken); errRefund != nil {
				log.Printf("[mkp] hold undo package: %v", errRefund)
			}
		}
		return HoldOutcome{}, errInsert
	}
	return HoldOutcome{Placed: true, Source: SourceKeyQuota, PackageID: pkg.ID, Amount: taken}, nil
}

// insertReservation records the hold. ON CONFLICT DO NOTHING, never INSERT OR
// REPLACE: replacing a row would drop the previous hold without refunding the
// quota it consumed.
func insertReservation(db *store.DB, requestID, keyID, userID, model string,
	amount int64, source, packageID string) error {
	result, errExec := db.SQL().Exec(`
		INSERT INTO reservations (reservation_id, key_id, user_id, model, hold, source,
			status, key_package_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, 'open', ?, ?)
		ON CONFLICT(reservation_id) DO NOTHING`,
		requestID, keyID, userID, model, amount, source,
		nullIfEmpty(packageID), store.Now())
	if errExec != nil {
		return fmt.Errorf("insert reservation: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return fmt.Errorf("reservation rows affected: %w", errRows)
	}
	if affected == 0 {
		return fmt.Errorf("reservation %s already open", requestID)
	}
	return nil
}

func refundWalletHold(db *store.DB, key store.Key, amount int64, requestID string) {
	if amount <= 0 {
		return
	}
	if _, errAdjust := db.Users().AdjustBalance(key.UserID, amount, store.ReasonRefund,
		"hold-undo:"+requestID, "system", key.ID); errAdjust != nil {
		log.Printf("[mkp] hold undo wallet: %v", errAdjust)
	}
}

// heldReservation is the reservation belonging to one request.
type heldReservation struct {
	RequestID string
	KeyID     string
	UserID    string
	Source    string
	PackageID string
	Hold      int64
	Status    string
}

// loadHold reads the reservation for a request. Callers treat "not found" as
// "there is no hold", which is normal for requests admitted before this code ran
// or whose correlation failed.
func loadHold(db *store.DB, requestID string) (heldReservation, bool, error) {
	if requestID == "" {
		return heldReservation{}, false, nil
	}
	var held heldReservation
	var packageID sql.NullString
	errRow := db.SQL().QueryRow(`
		SELECT reservation_id, key_id, user_id, source, key_package_id, hold, status
		FROM reservations WHERE reservation_id = ?`, requestID).
		Scan(&held.RequestID, &held.KeyID, &held.UserID, &held.Source,
			&packageID, &held.Hold, &held.Status)
	if errRow != nil {
		if errRow == sql.ErrNoRows {
			return heldReservation{}, false, nil
		}
		return heldReservation{}, false, fmt.Errorf("load reservation: %w", errRow)
	}
	if packageID.Valid {
		held.PackageID = packageID.String
	}
	return held, true, nil
}

// SettleOutcome reports how a hold was resolved.
type SettleOutcome struct {
	Settled bool
	// Applied is how much of the spend the hold absorbed.
	Applied int64
	// Charged lists extra packages that covered a spend larger than the hold.
	Charged []Charged
}

// SettleHold finalizes the reservation for one request against the real spend.
//
// The reservation is found by request id — never guessed from key_id, which used
// to let two concurrent requests on one key settle each other's hold. A hold that
// cannot be identified is left alone for the janitor rather than approximated.
//
// When the spend exceeds the hold, the shortfall is charged to the same package
// first and then spills down the chain. When it is smaller, the difference goes
// back to whoever reserved it.
func SettleHold(db *store.DB, requestID, keyID string, actualSpend int64, now int64) (SettleOutcome, error) {
	out := SettleOutcome{}
	if requestID == "" {
		return out, nil
	}
	held, hasHold, errHold := loadHold(db, requestID)
	if errHold != nil {
		return out, errHold
	}
	if !hasHold || held.Status != "open" {
		return out, nil
	}

	switch {
	case actualSpend >= held.Hold:
		// The hold is fully consumed; charge the remainder.
		out.Applied = held.Hold
		extra := actualSpend - held.Hold
		if extra > 0 && held.Source == SourceKeyQuota {
			charged, uncovered, errConsume := ConsumeFromPackage(db, keyID, held.PackageID, extra, now)
			if errConsume != nil {
				return out, errConsume
			}
			out.Charged = charged
			out.Applied += extra - uncovered
		}
	default:
		// Spent less than reserved: return the difference to its source.
		refund := held.Hold - actualSpend
		out.Applied = actualSpend
		switch held.Source {
		case SourceWallet:
			if _, errAdjust := db.Users().AdjustBalance(held.UserID, refund, store.ReasonRefund,
				"settle:"+requestID, "system", keyID); errAdjust != nil {
				log.Printf("[mkp] settle refund wallet: %v", errAdjust)
			}
		case SourceKeyQuota:
			if held.PackageID != "" {
				if errRefund := db.KeyPackages().Refund(held.PackageID, refund); errRefund != nil {
					log.Printf("[mkp] settle refund package: %v", errRefund)
				}
			}
		}
	}

	// Mark it settled last, and only if it is still open, so a concurrent release
	// cannot double-refund.
	result, errExec := db.SQL().Exec(
		`UPDATE reservations SET status = 'settled' WHERE reservation_id = ? AND status = 'open'`,
		requestID)
	if errExec != nil {
		return out, fmt.Errorf("mark reservation settled: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return out, fmt.Errorf("settle rows affected: %w", errRows)
	}
	out.Settled = affected == 1
	return out, nil
}

// Release gives a whole hold back. Called for requests that never produced a
// usage record (timeouts, rejects, cancels) and by the stale sweep.
//
// The status guard makes it idempotent: a hold already settled or released is
// left alone, so a late request.complete cannot refund a charged request.
func Release(db *store.DB, requestID string) {
	if requestID == "" {
		return
	}
	held, hasHold, errHold := loadHold(db, requestID)
	if errHold != nil {
		log.Printf("[mkp] release lookup: %v", errHold)
		return
	}
	if !hasHold || held.Status != "open" {
		return
	}

	// Claim the row first. Whoever flips it from open owns the refund, so a
	// concurrent settle and release cannot both give the money back.
	result, errExec := db.SQL().Exec(
		`UPDATE reservations SET status = 'released' WHERE reservation_id = ? AND status = 'open'`,
		requestID)
	if errExec != nil {
		log.Printf("[mkp] release mark: %v", errExec)
		return
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil || affected != 1 {
		return // someone else resolved it
	}
	if held.Hold <= 0 {
		return
	}

	switch held.Source {
	case SourceWallet:
		if _, errAdjust := db.Users().AdjustBalance(held.UserID, held.Hold, store.ReasonRefund,
			"release:"+requestID, "system", held.KeyID); errAdjust != nil {
			log.Printf("[mkp] release refund wallet: %v", errAdjust)
		}
	case SourceKeyQuota:
		if held.PackageID != "" {
			if errRefund := db.KeyPackages().Refund(held.PackageID, held.Hold); errRefund != nil {
				log.Printf("[mkp] release refund package: %v", errRefund)
			}
		}
	}
}

// ReleaseStale frees reservations left open past maxAgeMs, for requests that died
// without a usage record. Run from the background janitor.
func ReleaseStale(db *store.DB, maxAgeMs int64) {
	rows, errQuery := db.SQL().Query(`
		SELECT reservation_id FROM reservations
		WHERE status = 'open' AND created_at < ?`, store.Now()-maxAgeMs)
	if errQuery != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if errScan := rows.Scan(&id); errScan == nil {
			ids = append(ids, id)
		}
	}
	if errClose := rows.Close(); errClose != nil {
		log.Printf("[mkp] release stale close: %v", errClose)
	}
	for _, id := range ids {
		Release(db, id)
	}
	if len(ids) > 0 {
		log.Printf("[mkp] released %d stale reservations", len(ids))
	}
}
