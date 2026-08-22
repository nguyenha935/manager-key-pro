package keyview

import (
	"fmt"
	"sort"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Line is ONE sub-quota line of a plan, already reduced to what a screen shows.
type Line struct {
	ID          string `json:"id"`
	Unit        string `json:"unit"`
	UnitLabel   string `json:"unit_label"`
	PeriodHours int64  `json:"period_hours"`
	PeriodLabel string `json:"period_label"`
	Total       *int64 `json:"total_amount"`
	Used        int64  `json:"used_amount"`
	Remaining   *int64 `json:"remaining"`
	Unlimited   bool   `json:"unlimited"`
	UsedPercent int    `json:"used_percent"`
	// Blocking marks the line that is stopping this plan — whichever limit was
	// reached first. Exactly one line carries it when the plan is out.
	Blocking    bool   `json:"blocking"`
	ReopensAt   int64  `json:"reopens_at,omitempty"`
	CycleStart  int64  `json:"cycle_start,omitempty"`
	CycleEnd    int64  `json:"cycle_end,omitempty"`
	NextRenewal int64  `json:"next_renewal,omitempty"`
	ValidUntil  int64  `json:"valid_until,omitempty"`
	Status      string `json:"status"`
	StatusLabel string `json:"status_label"`
	StatusTone  string `json:"status_tone"`
}

// Plan is one package attached to a key: the total kind, its position in the
// key's fallback chain, and every quota line inside it.
type Plan struct {
	GroupID   string `json:"group_id"`
	Label     string `json:"label"`
	PackageID string `json:"package_id,omitempty"`
	Mode      string `json:"mode"`
	ModeLabel string `json:"mode_label"`
	// Priority is the plan's place in the chain, lowest first. The owner sets it.
	Priority int `json:"priority"`
	// Position is the plan's 1-based rank in the chain as displayed, so a screen
	// can say "gói 2/3" without recomputing the order.
	Position int    `json:"position"`
	State    string `json:"state"`
	Tone     string `json:"tone"`
	// BlockedBy names the line that stopped this plan, empty when it has room.
	BlockedBy string `json:"blocked_by,omitempty"`
	ReopensAt int64  `json:"reopens_at,omitempty"`
	Lines     []Line `json:"lines"`
	CreatedAt int64  `json:"created_at,omitempty"`
}

// Key is everything a screen shows about one key, at every tier: the public
// check, the owner's key list, and the per-key dashboard all render this.
type Key struct {
	ID            string   `json:"id"`
	Prefix        string   `json:"prefix"`
	Masked        string   `json:"masked"`
	Name          string   `json:"name"`
	Status        string   `json:"status"`
	State         string   `json:"state"`
	StateTone     string   `json:"state_tone"`
	ExpiresAt     int64    `json:"expires_at"`
	RPM           int      `json:"rpm"`
	AllowedModels []string `json:"allowed_models"`
	// AllowedProviders is the other half of the same restriction. It exists in
	// the store and the policy gate; leaving it out of the view meant a user
	// saw which models were limited but not that whole providers were.
	AllowedProviders []string `json:"allowed_providers"`
	// ServingPlan is the group that would pay for the next request, empty when
	// nothing can.
	ServingPlan      string `json:"serving_plan,omitempty"`
	Plans            []Plan `json:"plans"`
	OverflowToWallet bool   `json:"overflow_to_wallet"`
	CreatedAt        int64  `json:"created_at"`
	LastUsedAt       int64  `json:"last_used_at"`
}

// toLine derives one line's display fields. UsedPercent is computed here because
// four different places used to compute it in JavaScript, with three different
// answers for an unlimited line.
func toLine(pkg store.KeyPackage) Line {
	line := Line{
		ID: pkg.ID, Unit: pkg.Dimension, UnitLabel: UnitLabel(pkg.Dimension),
		PeriodHours: pkg.WindowHours, PeriodLabel: PeriodLabel(pkg.WindowHours),
		Total: pkg.TotalAmount, Used: pkg.UsedAmount, Unlimited: pkg.IsUnlimited(),
		CycleStart: pkg.CycleStart, CycleEnd: pkg.CycleEnd,
		NextRenewal: pkg.NextRenewal, ValidUntil: pkg.ValidUntil,
		Status: pkg.Status, StatusLabel: LineStatusLabel(pkg),
	}
	line.StatusTone = Tone(line.StatusLabel)
	if pkg.IsUnlimited() {
		// An unlimited line has no meter to fill; leaving UsedPercent at 0 is what
		// keeps a progress bar from rendering a full one.
		return line
	}
	remaining := pkg.Remaining()
	line.Remaining = &remaining
	if total := *pkg.TotalAmount; total > 0 {
		percent := int(pkg.UsedAmount * 100 / total)
		if percent > 100 {
			percent = 100
		}
		line.UsedPercent = percent
	} else {
		// total = 0 is the "block everything" convention, which reads as full.
		line.UsedPercent = 100
	}
	if pkg.ReopensAt() > 0 {
		line.ReopensAt = pkg.ReopensAt()
	}
	return line
}

// PlansAt turns a key's package rows into the display chain, in fallback order.
//
// The states here are what makes a multi-package key legible: the FIRST plan with
// room is serving, later plans with room are standing by, and the key is only out
// of quota when none of them can serve. Marking a standby plan as a problem is
// what the old single-plan wording did, and it made a healthy key look broken.
func PlansAt(groups []store.PackageGroup, now int64) []Plan {
	sorted := make([]store.PackageGroup, len(groups))
	copy(sorted, groups)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Priority < sorted[j].Priority })

	out := make([]Plan, 0, len(sorted))
	servingFound := false
	for i, group := range sorted {
		plan := Plan{
			GroupID: group.ID, Label: group.Label,
			Mode: group.QuotaMode, ModeLabel: ModeLabel(group.QuotaMode),
			Priority: group.Priority, Position: i + 1,
			Lines: make([]Line, 0, len(group.Members)),
		}
		if len(group.Members) > 0 {
			plan.PackageID = group.Members[0].PackageID
			plan.CreatedAt = group.Members[0].CreatedAt
			if plan.Mode == "" {
				plan.Mode = group.Members[0].QuotaMode
				plan.ModeLabel = ModeLabel(plan.Mode)
			}
		}
		for _, member := range group.Members {
			if member.Status == store.PackageRemoved {
				continue
			}
			plan.Lines = append(plan.Lines, toLine(member))
		}
		if len(plan.Lines) == 0 {
			continue
		}

		blocked := blocker(group, now)
		hasRoom := blocked == nil
		switch {
		case hasRoom && !servingFound:
			plan.State = PlanServing
			servingFound = true
		case hasRoom:
			plan.State = PlanStandby
		default:
			plan.State = PlanExhausted
			for lineIdx := range plan.Lines {
				if plan.Lines[lineIdx].ID == blocked.ID {
					plan.Lines[lineIdx].Blocking = true
					plan.BlockedBy = fmt.Sprintf("%s / %s",
						plan.Lines[lineIdx].UnitLabel, plan.Lines[lineIdx].PeriodLabel)
				}
			}
			if blocked.Status == store.PackageAwaitingRenewal {
				plan.State = PlanWaiting
			}
			// A rolling line with no period can never renew, so it is not a plan that
			// ran out — it is a plan that was configured wrong, and only an admin can
			// clear it. Saying "out of quota" would send the owner off to wait.
			if blocked.QuotaMode == store.QuotaModeRolling && blocked.WindowHours <= 0 {
				plan.State = StateInvalidAssignment
			}
			if blocked.ReopensAt() > 0 {
				plan.ReopensAt = blocked.ReopensAt()
			}
		}
		plan.Tone = Tone(plan.State)
		out = append(out, plan)
	}
	return out
}
