// Package keyview is the single source of truth for how a key, its packages and
// their quota lines are described to a screen.
//
// It exists because the admin page and the user portal each had their own copy of
// the same derivations — mode labels, status labels, badge tones, used-percent,
// the AND-gate that decides whether a key is serving — and the copies drifted.
// The visible symptom was the two pages disagreeing about the same key. Deriving
// it once, server-side, is also what keeps any of it out of JavaScript.
//
// The vocabulary here is what the UI renders verbatim. Tones (success | warn |
// danger | muted) are carried alongside every label so a UI never matches on
// label text; translating a label cannot break a badge colour.
package keyview

import (
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Key state labels.
const (
	StateActive            = "Đang dùng"
	StateSuspended         = "Tạm ngưng"
	StateRevoked           = "Đã thu hồi"
	StateExpired           = "Hết hạn"
	StateQuotaExhausted    = "Hết hạn mức"
	StateWaitingRenewal    = "Chờ gia hạn"
	StateNoPackage         = "Chưa có gói"
	StateInvalidAssignment = "Gán gói không hợp lệ"
)

// Plan (group) state labels. A key with several packages spends them in order, so
// a package that is merely next in line is standing by — not a problem, and in
// particular not the key being out of quota, which is the one state the old
// single-plan wording could express.
//
// Serving/exhausted/waiting deliberately reuse the key-level wording: a plan that
// is paying and a key that is working say the same thing to a reader, and giving
// them separate strings would only invite the two to drift. Standby is the label
// that did not exist before.
const (
	PlanServing   = StateActive
	PlanStandby   = "Dự bị"
	PlanExhausted = StateQuotaExhausted
	PlanWaiting   = StateWaitingRenewal
	PlanDisabled  = "Đã tắt"

	// A line whose limit is literally zero cannot pass, ever; saying "out of quota"
	// would suggest waiting for a refill that will not help.
	LineBlocked = "Bị chặn (hạn mức 0)"
	LineRemoved = "Đã bỏ"
)

// LineStatusLabel describes one quota line's own status. Exported because the
// admin handlers render the same line and must not invent a second wording.
func LineStatusLabel(pkg store.KeyPackage) string {
	switch pkg.Status {
	case store.PackageActive:
		if pkg.IsBlocked() {
			return LineBlocked
		}
		return StateActive
	case store.PackageExhausted:
		return StateQuotaExhausted
	case store.PackageExpired:
		return StateExpired
	case store.PackageAwaitingRenewal:
		return StateWaitingRenewal
	case store.PackageDisabled:
		return PlanDisabled
	case store.PackageRemoved:
		return LineRemoved
	default:
		return pkg.Status
	}
}

// Tone maps a label to a badge tone.
func Tone(label string) string {
	switch label {
	case StateActive: // == PlanServing
		return "success"
	case StateWaitingRenewal, StateSuspended, StateNoPackage, PlanStandby:
		return "warn"
	case StateRevoked, StateExpired, StateQuotaExhausted, StateInvalidAssignment, LineBlocked:
		return "danger"
	case LineRemoved:
		return "muted"
	default:
		return "muted"
	}
}

// ModeLabel names one of the two total kinds.
func ModeLabel(mode string) string {
	switch mode {
	case store.QuotaModeRolling:
		return "Hồi theo thời gian"
	case store.QuotaModeLifetime:
		return "Trọn đời"
	default:
		return mode
	}
}

// UnitLabel names a quota line's unit.
func UnitLabel(dimension string) string {
	switch dimension {
	case store.DimensionToken:
		return "token"
	case store.DimensionRequest:
		return "request"
	case store.DimensionCredit:
		return "credit"
	default:
		return dimension
	}
}

// PeriodLabel names a line's period. An empty period is not a missing value: it
// is a line with no period, which is what a lifetime plan's lines look like.
func PeriodLabel(hours int64) string {
	switch {
	case hours <= 0:
		return "trọn đời"
	case hours%(24*30) == 0:
		return fmt.Sprintf("%d tháng", hours/(24*30))
	case hours%24 == 0:
		return fmt.Sprintf("%d ngày", hours/24)
	default:
		return fmt.Sprintf("%d giờ", hours)
	}
}
