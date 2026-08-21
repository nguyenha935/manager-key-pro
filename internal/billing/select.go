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
	// Group is the package group that will pay, when Source is "key_quota".
	// Its members are AND-gated: every window must have room, every window is
	// debited in its own dimension.
	Group store.PackageGroup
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

	groups, errGroups := db.PackageGroups().EligibleGroups(key.ID, now)
	if errGroups != nil {
		return Decision{}, fmt.Errorf("list eligible groups: %w", errGroups)
	}
	if len(groups) > 0 {
		return Decision{Allowed: true, Group: groups[0], Source: SourceKeyQuota}, nil
	}

	if !key.OverflowToWallet {
		// Name the window that is actually blocking, with when it re-opens,
		// instead of a generic "exhausted": with AND-gating the 7d window can
		// still have room while the 5h one blocks the key.
		message := "all quota packages on this key are exhausted or expired"
		if details, errBlocking := db.PackageGroups().BlockingMembers(key.ID, now); errBlocking == nil {
			if blocker := firstBlockingWindow(details); blocker != nil {
				message = fmt.Sprintf(
					"quota window blocked: %s (%dh) — used %d of %d, reopens at %s",
					windowLabel(blocker), blocker.WindowHours,
					blocker.UsedAmount, *blocker.TotalAmount,
					store.FormatMillis(blocker.ReopensAt()))
			}
		}
		return Decision{
			Allowed: false,
			Code:    CodeQuotaExhausted,
			Message: message,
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
	return consumePackages(db, keyID, amount, now, "")
}

// consumePackages is ConsumePackages with an excludeGroupID: groups holding
// windows of the reservation being settled never receive spill, because
// sibling windows of one group are independent budgets by design.
func consumePackages(db *store.DB, keyID string, amount int64, now int64,
	excludeGroupID string) (charged []Charged, uncovered int64, err error) {
	if amount <= 0 {
		return nil, 0, nil
	}
	repo := db.KeyPackages()

	// Group-aware spill: whole groups pay in order, each group debiting ALL
	// member windows (in their own dimensions). The amount is in the primary
	// dimension; a singleton group keeps the exact pre-v4 behaviour.
	remaining := amount
	charged = make([]Charged, 0, 2)
	groups, errGroups := db.PackageGroups().EligibleGroups(keyID, now)
	if errGroups != nil {
		return nil, amount, fmt.Errorf("list eligible groups for consume: %w", errGroups)
	}
	for _, group := range groups {
		if remaining <= 0 {
			break
		}
		if group.ID == excludeGroupID {
			continue
		}
		paid := int64(0)
		for _, m := range group.Members {
			if remaining-paid <= 0 {
				break
			}
			take := remaining - paid
			taken, errConsume := repo.Consume(m.ID, take)
			if errConsume != nil {
				return charged, remaining, fmt.Errorf("consume package %s: %w", m.ID, errConsume)
			}
			if taken > 0 {
				charged = append(charged, Charged{PackageID: m.ID, Amount: taken})
				paid += taken
			}
		}
		remaining -= paid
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

// firstBlockingWindow picks the blocking window of the best-priority group, so
// the 402 message names the window the user can actually act on.
func firstBlockingWindow(details []store.GroupDetail) *store.KeyPackage {
	for _, d := range details {
		if d.BlockedBy != nil {
			return d.BlockedBy
		}
	}
	return nil
}

// windowLabel describes one window for a denial message.
func windowLabel(p *store.KeyPackage) string {
	switch p.Dimension {
	case store.DimensionToken:
		return "token window"
	case store.DimensionRequest:
		return "request window"
	default:
		return "credit window"
	}
}
