package store

import (
	"fmt"
	"sort"
)

// PackageGroup is one plan attached to a key: the total kind (lifetime or
// rolling) plus every sub-quota line declared inside it.
//
// Two rules, and they are different rules:
//   - INSIDE a group the members are AND-gated. A request passes only when
//     EVERY line still has room, and it debits every line in that line's own
//     unit. Whichever line runs out first is what stops the request.
//   - BETWEEN groups it is an ordered fallback. When this group is out, the key
//     falls through to the next group by Priority. The key is only blocked once
//     every group is out.
//
// A line with TotalAmount == nil is unlimited and never blocks.
type PackageGroup struct {
	ID    string
	KeyID string
	Label string
	// Priority orders the fallback chain, lowest first. It is the group's own
	// value (key_packages.group_priority, shared by every member), so the owner
	// can reorder whole plans instead of individual lines.
	Priority int
	// QuotaMode is the group's total kind: QuotaModeLifetime or QuotaModeRolling.
	// It is read from the members, which all share it.
	QuotaMode string
	Members   []KeyPackage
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

// ListGroups returns every group on a key in fallback order: group_priority
// ascending, then the oldest group first as a stable tie-break.
//
// The order is applied here explicitly rather than inherited from the member
// query. Relying on ListByKey's ORDER BY made the plan order a side effect of
// individual line priorities, so reordering plans was not expressible; the
// group now carries its own priority. Members that are removed/disabled are
// excluded; empty groups drop out.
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
		groups = append(groups, PackageGroup{
			ID: gid, KeyID: keyID,
			Label:     members[0].GroupLabel,
			Priority:  groupPriorityOf(members),
			QuotaMode: members[0].QuotaMode,
			Members:   members,
		})
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].Priority != groups[j].Priority {
			return groups[i].Priority < groups[j].Priority
		}
		return groups[i].createdAt() < groups[j].createdAt()
	})
	return groups, nil
}

// groupPriorityOf reads the group's shared priority. Rows written before v5 have
// no group_priority, so the lowest member priority stands in — the same value
// that ordered them before the column existed.
func groupPriorityOf(members []KeyPackage) int {
	best := 0
	found := false
	for _, m := range members {
		p := m.GroupPriority
		if p == 0 {
			p = m.Priority
		}
		if !found || p < best {
			best = p
			found = true
		}
	}
	if !found {
		return defaultPackagePriority
	}
	return best
}

// createdAt is the group's age, used only as a stable tie-break between groups
// that share a priority.
func (g PackageGroup) createdAt() int64 {
	oldest := int64(0)
	for _, m := range g.Members {
		if oldest == 0 || m.CreatedAt < oldest {
			oldest = m.CreatedAt
		}
	}
	return oldest
}

// EligibleGroups filters ListGroups to groups whose EVERY member is active,
// inside its window, and with room. Callers must run RenewDue + MarkStates
// first, exactly like Eligible: this query does not advance cycles.
//
// Ordering is ListGroups' fallback order (group priority, then age), so the
// first eligible group returned is the one a hold should try first.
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

// GroupWindow is ONE sub-quota line inside a plan: how much of what unit, over
// what period. A nil TotalAmount is the "left blank" case and means unlimited —
// the line exists but never blocks.
//
// Period: WindowHours is the line's period and only means anything when the
// plan's total kind is rolling. A lifetime plan's lines have no period at all;
// they are bounded by the allowance and by ValidUntil.
//
// QuotaMode is normally left empty and inherited from the plan (see
// CreateGroupInput.QuotaMode). It is kept per line only so the store can still
// write a mixed group for a caller that genuinely wants one.
type GroupWindow struct {
	QuotaMode   string
	Dimension   string
	TotalAmount *int64
	WindowHours int64
	ValidUntil  int64
	Priority    int
}

// CreateGroupInput describes one whole plan being attached to a key.
//
// This mirrors the shape the owner actually configures: pick exactly ONE total
// kind (QuotaMode: lifetime or rolling), then declare every sub-quota line of
// that plan at once in Windows. Every line is AND-gated against the others, so
// whichever line runs out first stops the request; a line left unlimited never
// stops anything.
//
// GroupPriority places the plan in the key's fallback chain (lowest first). When
// this plan is out, the key falls through to the next one instead of failing,
// which is why the priority belongs to the plan and not to its lines.
type CreateGroupInput struct {
	KeyID     string
	UserID    string
	PackageID string // catalog plan it came from; empty for ad-hoc
	Label     string
	// QuotaMode is the plan's single total kind and is copied onto every line
	// that did not name its own. Empty means "each line already says".
	QuotaMode     string
	GroupPriority int
	Windows       []GroupWindow
	CreatedBy     string
}

// CreateGroup attaches a whole plan to a key: one key_packages row per sub-quota
// line, all sharing the group ID and the group's priority.
//
// It takes an input struct rather than positional arguments because the plan now
// carries its own total kind and fallback position on top of the identifiers,
// and a seven-argument call told the reader nothing about which string was which.
//
// Not a single SQL transaction: rows go in one at a time and a failure part-way
// tombstones what landed, because a half-attached plan would AND-gate the key on
// a line nobody asked for. Consumption is what has to be atomic, and that is
// ConsumeTx's job.
func (r *PackageGroupsRepo) CreateGroup(input CreateGroupInput) (PackageGroup, error) {
	if len(input.Windows) == 0 {
		return PackageGroup{}, fmt.Errorf("group needs at least one quota line")
	}
	if input.QuotaMode != "" &&
		input.QuotaMode != QuotaModeLifetime && input.QuotaMode != QuotaModeRolling {
		return PackageGroup{}, fmt.Errorf("invalid group quota_mode %q", input.QuotaMode)
	}
	priority := input.GroupPriority
	if priority <= 0 {
		priority = groupPriorityFromWindows(input.Windows)
	}
	groupID := newID("grp")
	created := make([]string, 0, len(input.Windows))
	for _, w := range input.Windows {
		mode := w.QuotaMode
		if mode == "" {
			mode = input.QuotaMode
		}
		pkg, errCreate := r.db.KeyPackages().Create(CreateKeyPackageInput{
			KeyID: input.KeyID, UserID: input.UserID, PackageID: input.PackageID,
			QuotaMode: mode, Dimension: w.Dimension,
			TotalAmount: w.TotalAmount, WindowHours: w.WindowHours,
			ValidUntil: w.ValidUntil, Priority: w.Priority,
			GroupID: groupID, GroupLabel: input.Label, GroupPriority: priority,
			CreatedBy: input.CreatedBy,
		})
		if errCreate != nil {
			for _, id := range created {
				_ = r.db.KeyPackages().SetStatus(id, PackageRemoved)
			}
			return PackageGroup{}, errCreate
		}
		created = append(created, pkg.ID)
	}
	members := mustLoadMembers(r.db, input.KeyID, groupID)
	mode := input.QuotaMode
	if mode == "" && len(members) > 0 {
		mode = members[0].QuotaMode
	}
	return PackageGroup{ID: groupID, KeyID: input.KeyID, Label: input.Label,
		Priority: priority, QuotaMode: mode, Members: members}, nil
}

// groupPriorityFromWindows keeps a caller that only set per-line priorities
// working: the plan lands where its most urgent line would have put it, which is
// the position it had before the group carried its own priority.
func groupPriorityFromWindows(windows []GroupWindow) int {
	best := 0
	for _, w := range windows {
		if w.Priority > 0 && (best == 0 || w.Priority < best) {
			best = w.Priority
		}
	}
	if best == 0 {
		return defaultPackagePriority
	}
	return best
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
