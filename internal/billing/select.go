package billing

import (
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Denial codes returned to the client when no quota can serve a request. They
// travel as the error code inside a 402 response from intercept_before.
const (
	CodeQuotaExhausted      = "quota_exhausted"
	CodeInsufficientBalance = "insufficient_balance"
)

// Decision is the outcome of picking quota for one request.
type Decision struct {
	Allowed bool
	// Package is the package that will pay, when Source is "key_quota".
	Package store.KeyPackage
	// Source is "key_quota" or "wallet".
	Source string
	// Code and Message describe a denial (402).
	Code    string
	Message string
}

// SelectQuota decides which package pays for a request, applying the rules from
// the design:
//
//   - rolling packages are advanced first, so a cycle that ended while the key
//     was idle is current before eligibility is judged;
//   - derived states are refreshed, so an exhausted or expired package stops
//     being picked without waiting for a background job;
//   - the first eligible package in (priority, deadline, age) order pays;
//   - with no eligible package, the wallet pays only when the key opted in;
//   - otherwise the request is denied with quota_exhausted or, when the wallet
//     was allowed but too small, insufficient_balance.
//
// A rolling package that ran dry mid-cycle is deliberately NOT renewed early: it
// waits for its own cycle_end.
func SelectQuota(db *store.DB, key store.Key, estimate int64, now int64) (Decision, error) {
	repo := db.KeyPackages()

	if errRenew := repo.RenewDue(key.ID, now); errRenew != nil {
		return Decision{}, fmt.Errorf("renew due packages: %w", errRenew)
	}
	if errMark := repo.MarkStates(key.ID, now); errMark != nil {
		return Decision{}, fmt.Errorf("mark package states: %w", errMark)
	}

	eligible, errEligible := repo.Eligible(key.ID, now)
	if errEligible != nil {
		return Decision{}, fmt.Errorf("list eligible packages: %w", errEligible)
	}
	if len(eligible) > 0 {
		return Decision{Allowed: true, Package: eligible[0], Source: SourceKeyQuota}, nil
	}

	if !key.OverflowToWallet {
		return Decision{
			Allowed: false,
			Code:    CodeQuotaExhausted,
			Message: "all quota packages on this key are exhausted or expired",
		}, nil
	}

	user, errUser := db.Users().ByID(key.UserID)
	if errUser != nil {
		return Decision{}, fmt.Errorf("load user for wallet: %w", errUser)
	}
	// The wallet is always micro-credit, whatever dimension the packages used.
	if !user.CanSpend(estimate) {
		return Decision{
			Allowed: false,
			Code:    CodeInsufficientBalance,
			Message: "quota exhausted and the wallet cannot cover this request",
		}, nil
	}
	return Decision{Allowed: true, Source: SourceWallet}, nil
}

// Sources of a charge. Kept as constants because they are also CHECK-constrained
// values in reservations and usage_records.
const (
	SourceKeyQuota = "key_quota"
	SourceWallet   = "wallet"
)

// Charged records how much one package contributed to a spend, so the caller can
// write one ledger row per package.
type Charged struct {
	PackageID string
	Amount    int64
}

// ConsumePackages charges amount across a key's eligible packages in order,
// spilling onto the next package when one runs out mid-charge.
//
// It returns what each package paid and what could not be covered. Splitting is
// the normal case, not an error: a package drained by a concurrent request is
// simply skipped, and no package outside the ordered chain is ever touched.
func ConsumePackages(db *store.DB, keyID string, amount int64, now int64) (charged []Charged, uncovered int64, err error) {
	if amount <= 0 {
		return nil, 0, nil
	}
	repo := db.KeyPackages()
	eligible, errEligible := repo.Eligible(keyID, now)
	if errEligible != nil {
		return nil, amount, fmt.Errorf("list eligible for consume: %w", errEligible)
	}

	remaining := amount
	charged = make([]Charged, 0, 2)
	for _, pkg := range eligible {
		if remaining <= 0 {
			break
		}
		taken, errConsume := repo.Consume(pkg.ID, remaining)
		if errConsume != nil {
			return charged, remaining, fmt.Errorf("consume package %s: %w", pkg.ID, errConsume)
		}
		if taken <= 0 {
			continue // drained by someone else between listing and consuming
		}
		charged = append(charged, Charged{PackageID: pkg.ID, Amount: taken})
		remaining -= taken
	}

	// Refresh derived states so a package drained by this charge stops being
	// offered to the next request.
	if errMark := repo.MarkStates(keyID, now); errMark != nil {
		return charged, remaining, fmt.Errorf("mark states after consume: %w", errMark)
	}
	return charged, remaining, nil
}

// ConsumeFromPackage charges a specific package first — the one a hold reserved —
// and spills the remainder onto the rest of the chain.
//
// This is what settle uses: the hold already picked a package at admission time,
// and honouring that choice keeps attribution stable even if priorities changed
// while the request was in flight.
func ConsumeFromPackage(db *store.DB, keyID, packageID string, amount int64, now int64) (charged []Charged, uncovered int64, err error) {
	if amount <= 0 {
		return nil, 0, nil
	}
	charged = make([]Charged, 0, 2)
	remaining := amount

	if packageID != "" {
		taken, errConsume := db.KeyPackages().Consume(packageID, remaining)
		if errConsume != nil && !store.IsNotFound(errConsume) {
			return nil, amount, fmt.Errorf("consume held package %s: %w", packageID, errConsume)
		}
		if taken > 0 {
			charged = append(charged, Charged{PackageID: packageID, Amount: taken})
			remaining -= taken
		}
	}
	if remaining <= 0 {
		if errMark := db.KeyPackages().MarkStates(keyID, now); errMark != nil {
			return charged, 0, fmt.Errorf("mark states: %w", errMark)
		}
		return charged, 0, nil
	}

	spill, uncoveredSpill, errSpill := ConsumePackages(db, keyID, remaining, now)
	charged = append(charged, spill...)
	if errSpill != nil {
		return charged, uncoveredSpill, errSpill
	}
	return charged, uncoveredSpill, nil
}
