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
	// Group is the package the request should try FIRST, when Source is
	// "key_quota". Its sub-quota lines are AND-gated: every line must have room,
	// every line is debited in its own unit, and whichever line runs out first is
	// what stops the request.
	Group store.PackageGroup
	// Groups is the key's whole fallback chain in priority order, Group included
	// as its first entry. A key may hold several packages; when one is out the
	// request falls through to the next instead of failing, so the caller needs
	// the chain and not just the head of it.
	Groups []store.PackageGroup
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
//   - the first eligible package in the key's fallback order pays, and the rest
//     of the chain comes back with it so the caller can fall through when that
//     package turns out to be drained;
//   - with no eligible package at all, the wallet pays only when the key opted in;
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
		return Decision{Allowed: true, Group: groups[0], Groups: groups, Source: SourceKeyQuota}, nil
	}

	if !key.OverflowToWallet {
		return Decision{
			Allowed: false,
			Code:    CodeQuotaExhausted,
			Message: exhaustedMessage(db, key.ID, now),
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

// exhaustedMessage explains a 402 to whoever is holding the key.
//
// Reaching here means EVERY package on the key is out — the request already fell
// through the whole chain. The old message named the blocking line of the
// best-priority package, which read as "your 5h window is full" when the real
// situation was "nothing is left anywhere", and pointed at a reopen time that was
// not the soonest one.
//
// So: say the chain is empty, and name the package and line that reopens FIRST,
// because that is the only time the caller can act on.
func exhaustedMessage(db *store.DB, keyID string, now int64) string {
	const generic = "every quota package on this key is exhausted or expired"
	details, errBlocking := db.PackageGroups().BlockingMembers(keyID, now)
	if errBlocking != nil || len(details) == 0 {
		return generic
	}
	soonest := earliestReopen(details)
	if soonest == nil || soonest.BlockedBy == nil {
		return generic
	}
	blocker := soonest.BlockedBy
	label := soonest.Group.Label
	if label == "" {
		label = "package " + soonest.Group.ID
	}
	if soonest.ReopensAt <= 0 {
		return fmt.Sprintf("%s; the soonest to free up is %q, blocked on its %s and it does not reopen on its own",
			generic, label, lineLabel(blocker))
	}
	return fmt.Sprintf("%s; the soonest to free up is %q, blocked on its %s, which reopens at %s",
		generic, label, lineLabel(blocker), store.FormatMillis(soonest.ReopensAt))
}

// earliestReopen picks the blocked package that comes back first. A package with
// no reopen time at all (a lifetime one that is simply spent) is only reported
// when nothing else is coming back, since telling someone about a package that
// never reopens is no help while another one refills in an hour.
func earliestReopen(details []store.GroupDetail) *store.GroupDetail {
	var soonest *store.GroupDetail
	var fallback *store.GroupDetail
	for i := range details {
		d := &details[i]
		if d.BlockedBy == nil {
			continue
		}
		if d.ReopensAt <= 0 {
			if fallback == nil {
				fallback = d
			}
			continue
		}
		if soonest == nil || d.ReopensAt < soonest.ReopensAt {
			soonest = d
		}
	}
	if soonest != nil {
		return soonest
	}
	return fallback
}

// lineLabel describes one sub-quota line for a denial message: what it meters,
// over what period, and how much of it is gone.
func lineLabel(p *store.KeyPackage) string {
	unit := "credit"
	switch p.Dimension {
	case store.DimensionToken:
		unit = "token"
	case store.DimensionRequest:
		unit = "request"
	}
	period := "lifetime"
	if p.WindowHours > 0 {
		period = fmt.Sprintf("%dh", p.WindowHours)
	}
	if p.TotalAmount == nil {
		return fmt.Sprintf("%s limit (%s)", unit, period)
	}
	return fmt.Sprintf("%s limit (%s): %d of %d used", unit, period, p.UsedAmount, *p.TotalAmount)
}
