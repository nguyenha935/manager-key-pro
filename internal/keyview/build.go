package keyview

import (
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// blocker reports which line stops this plan from serving right now, and nil when
// the plan can serve.
//
// The test matches billing's EligibleGroups exactly — status, room, and the line's
// own window — because a screen that says "serving" while the gate returns 402 is
// worse than no label at all. store.PackageGroup.BlockingMember only checks room,
// which misses an expired line and a cycle that has rolled past its end.
func blocker(group store.PackageGroup, now int64) *store.KeyPackage {
	for i := range group.Members {
		member := &group.Members[i]
		if member.Status == store.PackageRemoved {
			continue
		}
		if member.Status != store.PackageActive || !member.HasRoom() {
			return member
		}
		if member.QuotaMode == store.QuotaModeLifetime && member.ValidUntil > 0 && member.ValidUntil <= now {
			return member
		}
		if member.QuotaMode == store.QuotaModeRolling && member.CycleEnd > 0 && member.CycleEnd <= now {
			return member
		}
	}
	return nil
}

// KeyState is the single label describing a key, derived from its plans.
//
// Lifecycle wins over quota: a revoked key is revoked whatever its packages say.
// After that the chain decides, and it takes only ONE plan able to serve for the
// key to be active — that is what "gói cạn thì nhảy sang gói khác" means at the
// display layer too.
func KeyState(key store.Key, plans []Plan, now int64) string {
	switch key.Status {
	case "banned", "revoked":
		return StateRevoked
	case "disabled", "suspended":
		return StateSuspended
	case "expired":
		return StateExpired
	}
	if key.ExpiresAt > 0 && key.ExpiresAt <= now {
		return StateExpired
	}
	if len(plans) == 0 {
		return StateNoPackage
	}
	waiting := false
	invalid := false
	for _, plan := range plans {
		switch plan.State {
		case PlanServing, PlanStandby:
			return StateActive
		case PlanWaiting:
			waiting = true
		case StateInvalidAssignment:
			invalid = true
		}
	}
	// Waiting outranks invalid: if anything on the key will come back on its own,
	// that is what the owner needs to know first.
	if waiting {
		return StateWaitingRenewal
	}
	if invalid {
		return StateInvalidAssignment
	}
	return StateQuotaExhausted
}

// GroupsFromPackages rebuilds the plan chain from loose package rows, for callers
// that already hold the rows and must not query again.
//
// Rows without a group are given one of their own rather than being pooled: two
// ungrouped lines are two independent plans, and merging them would AND-gate lines
// that were never meant to gate each other.
func GroupsFromPackages(packages []store.KeyPackage) []store.PackageGroup {
	groups := make([]store.PackageGroup, 0, len(packages))
	index := make(map[string]int, len(packages))
	for i, pkg := range packages {
		if pkg.Status == store.PackageRemoved {
			continue
		}
		id := pkg.GroupID
		if id == "" {
			id = fmt.Sprintf("pkg-%d", i)
		}
		at, seen := index[id]
		if !seen {
			at = len(groups)
			index[id] = at
			groups = append(groups, store.PackageGroup{
				ID: id, Label: pkg.GroupLabel,
				QuotaMode: pkg.QuotaMode, Priority: pkg.GroupPriority,
			})
		}
		groups[at].Members = append(groups[at].Members, pkg)
	}
	return groups
}

// Build assembles the whole view of one key. Cycles are advanced and derived
// states refreshed first, so a screen never shows "exhausted" for a window that
// has already rolled over — the same order SelectQuota uses before it decides.
func Build(db *store.DB, key store.Key, now int64) (Key, error) {
	if errRenew := db.KeyPackages().RenewDue(key.ID, now); errRenew != nil {
		return Key{}, fmt.Errorf("renew due packages: %w", errRenew)
	}
	if errMark := db.KeyPackages().MarkStates(key.ID, now); errMark != nil {
		return Key{}, fmt.Errorf("mark package states: %w", errMark)
	}
	groups, errGroups := db.PackageGroups().ListGroups(key.ID)
	if errGroups != nil {
		return Key{}, fmt.Errorf("list groups: %w", errGroups)
	}

	plans := PlansAt(groups, now)
	view := Key{
		ID: key.ID, Prefix: key.Prefix, Masked: crypto.Mask(key.Prefix, key.Last4),
		Name: key.Name, Status: key.Status,
		ExpiresAt: key.ExpiresAt, RPM: key.RPM,
		AllowedModels: key.AllowedModels, AllowedProviders: key.AllowedProviders,
		Plans:            plans,
		OverflowToWallet: key.OverflowToWallet,
		CreatedAt:        key.CreatedAt, LastUsedAt: key.LastUsedAt,
	}
	if view.AllowedProviders == nil {
		view.AllowedProviders = []string{}
	}
	if view.AllowedModels == nil {
		view.AllowedModels = []string{}
	}
	for _, plan := range plans {
		if plan.State == PlanServing {
			view.ServingPlan = plan.GroupID
			break
		}
	}
	view.State = KeyState(key, plans, now)
	view.StateTone = Tone(view.State)
	return view, nil
}
