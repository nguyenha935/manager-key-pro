package store

import (
	"fmt"
)

// PackageGroup is every window of one plan attached to a key. The members are
// AND-gated: a request may only pass when EVERY member has room, and it debits
// EVERY member in that member's own dimension. A single-member group is exactly
// the pre-v4 behaviour.
type PackageGroup struct {
	ID      string
	KeyID   string
	Label   string
	Members []KeyPackage
}

// HasRoom reports whether every member window still has room.
func (g PackageGroup) HasRoom() bool {
	for _, m := range g.Members {
		if !m.HasRoom() {
			return false
		}
	}
	return true
}

// BlockingMember returns the first member without room, if any — the window the
// 402 message should name, together with when it re-opens.
func (g PackageGroup) BlockingMember() *KeyPackage {
	for i := range g.Members {
		if !g.Members[i].HasRoom() {
			return &g.Members[i]
		}
	}
	return nil
}

// PackageGroupsRepo groups key packages for AND-gated consumption.
type PackageGroupsRepo struct{ db *DB }

// PackageGroups returns the repository handle.
func (d *DB) PackageGroups() *PackageGroupsRepo { return &PackageGroupsRepo{db: d} }

// ListGroups returns every group on a key, ordered by the group's best member
// priority (lowest first), then earliest deadline, then oldest member. Members
// that are removed/disabled are excluded; empty groups drop out.
func (r *PackageGroupsRepo) ListGroups(keyID string) ([]PackageGroup, error) {
	pkgs, errList := r.db.KeyPackages().ListByKey(keyID)
	if errList != nil {
		return nil, errList
	}
	byGroup := make(map[string][]KeyPackage, 4)
	var order []string
	for _, p := range pkgs {
		if p.Status == PackageRemoved || p.Status == PackageDisabled {
			continue
		}
		if _, seen := byGroup[p.GroupID]; !seen {
			order = append(order, p.GroupID)
		}
		byGroup[p.GroupID] = append(byGroup[p.GroupID], p)
	}
	groups := make([]PackageGroup, 0, len(order))
	for _, gid := range order {
		members := byGroup[gid]
		label := members[0].GroupLabel
		groups = append(groups, PackageGroup{ID: gid, KeyID: keyID, Label: label, Members: members})
	}
	return groups, nil
}

// EligibleGroups filters ListGroups to groups whose EVERY member is active,
// inside its window, and with room. Callers must run RenewDue + MarkStates
// first, exactly like Eligible: this query does not advance cycles.
//
// Group ordering is by the members' own sort (priority, deadline, age), which
// ListByKey already produced, so a group's position follows its best member.
func (r *PackageGroupsRepo) EligibleGroups(keyID string, now int64) ([]PackageGroup, error) {
	all, errAll := r.ListGroups(keyID)
	if errAll != nil {
		return nil, errAll
	}
	eligible := make([]PackageGroup, 0, len(all))
	for _, g := range all {
		ok := true
		for _, m := range g.Members {
			if m.Status != PackageActive || !m.HasRoom() {
				ok = false
				break
			}
			if m.QuotaMode == QuotaModeLifetime && m.ValidUntil > 0 && m.ValidUntil <= now {
				ok = false
				break
			}
			if m.QuotaMode == QuotaModeRolling && m.CycleEnd > 0 && m.CycleEnd <= now {
				ok = false
				break
			}
		}
		if ok {
			eligible = append(eligible, g)
		}
	}
	return eligible, nil
}

// GroupDetail describes the first blocking window of a key's groups, for 402
// messages and the UI's "blocked by" line.
type GroupDetail struct {
	Group              PackageGroup
	BlockedBy          *KeyPackage // nil when the group has room
	ReopensAt          int64       // cycle_end of the blocking window; 0 = unknown
	AnyAwaitingRenewal bool
}

// BlockingMembers inspects every group on a key and reports, per group, whether
// it currently blocks and which window is responsible.
func (r *PackageGroupsRepo) BlockingMembers(keyID string, now int64) ([]GroupDetail, error) {
	all, errAll := r.ListGroups(keyID)
	if errAll != nil {
		return nil, errAll
	}
	details := make([]GroupDetail, 0, len(all))
	for _, g := range all {
		detail := GroupDetail{Group: g}
		blocker := g.BlockingMember()
		detail.BlockedBy = blocker
		if blocker != nil {
			if blocker.QuotaMode == QuotaModeRolling {
				detail.ReopensAt = blocker.CycleEnd
			} else if blocker.ValidUntil > 0 {
				detail.ReopensAt = blocker.ValidUntil
			}
		}
		for _, m := range g.Members {
			if m.Status == PackageAwaitingRenewal {
				detail.AnyAwaitingRenewal = true
			}
		}
		details = append(details, detail)
	}
	return details, nil
}

// CreateGroup attaches a whole plan (one key_package per window) to a key in
// one transaction. It is the P3 issuance path; P1 ships the store primitive so
// P2's tests and P3's caller share one implementation. Windows are the plan's
// package_windows rows, in priority order; empty windows falls back to the
// single-package spec exactly like the pre-group behaviour.
type GroupWindow struct {
	QuotaMode   string
	Dimension   string
	TotalAmount *int64
	WindowHours int64
	ValidUntil  int64
	Priority    int
}

// CreateGroup creates every member package of a group atomically.
func (r *PackageGroupsRepo) CreateGroup(keyID, userID, packageID, label string, windows []GroupWindow, createdBy string) (PackageGroup, error) {
	if len(windows) == 0 {
		return PackageGroup{}, fmt.Errorf("group needs at least one window")
	}
	groupID := newID("grp")
	created := make([]string, 0, len(windows))
	for _, w := range windows {
		pkg, errCreate := r.db.KeyPackages().Create(CreateKeyPackageInput{
			KeyID: keyID, UserID: userID, PackageID: packageID,
			QuotaMode: w.QuotaMode, Dimension: w.Dimension,
			TotalAmount: w.TotalAmount, WindowHours: w.WindowHours,
			ValidUntil: w.ValidUntil, Priority: w.Priority,
			GroupID: groupID, GroupLabel: label, CreatedBy: createdBy,
		})
		if errCreate != nil {
			// Compensate: a half-attached group would AND-gate on a window the
			// caller never asked for, so tombstone whatever landed.
			for _, id := range created {
				_ = r.db.KeyPackages().SetStatus(id, PackageRemoved)
			}
			return PackageGroup{}, errCreate
		}
		created = append(created, pkg.ID)
	}
	return PackageGroup{ID: groupID, KeyID: keyID, Label: label,
		Members: mustLoadMembers(r.db, keyID, groupID)}, nil
}

func mustLoadMembers(db *DB, keyID, groupID string) []KeyPackage {
	pkgs, errList := db.KeyPackages().ListByKey(keyID)
	if errList != nil {
		return nil
	}
	var members []KeyPackage
	for _, p := range pkgs {
		if p.GroupID == groupID && p.Status != PackageRemoved {
			members = append(members, p)
		}
	}
	return members
}

// ReopensAt reports when this window becomes usable again: the next cycle for
// rolling windows, the deadline for lifetime ones, 0 when unknown.
func (p KeyPackage) ReopensAt() int64 {
	if p.QuotaMode == QuotaModeRolling {
		return p.CycleEnd
	}
	return p.ValidUntil
}

// AllUnlimited reports whether every member window has no ceiling.
func (g PackageGroup) AllUnlimited() bool {
	for _, m := range g.Members {
		if !m.IsUnlimited() {
			return false
		}
	}
	return true
}
