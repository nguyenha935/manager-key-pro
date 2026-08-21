package portal

import (
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// packageView is one quota package as the portal reports it. Every derived value
// is computed here so the portal page and the admin page cannot disagree — both
// used to recompute percentages in their own JavaScript.
type packageView struct {
	Mode        string `json:"mode"`
	ModeLabel   string `json:"mode_label"`
	Dimension   string `json:"dimension"`
	Total       *int64 `json:"total_amount"`
	Used        int64  `json:"used_amount"`
	Remaining   *int64 `json:"remaining"`
	Unlimited   bool   `json:"unlimited"`
	UsedPercent int    `json:"used_percent"`
	WindowHours int64  `json:"window_hours,omitempty"`
	CycleEnd    int64  `json:"cycle_end,omitempty"`
	NextRenewal int64  `json:"next_renewal,omitempty"`
	ValidUntil  int64  `json:"valid_until,omitempty"`
	Status      string `json:"status"`
	StatusLabel string `json:"status_label"`
	StatusTone  string `json:"status_tone"`
	Priority    int    `json:"priority"`
	GroupID     string `json:"group_id,omitempty"`
	GroupLabel  string `json:"group_label,omitempty"`
}

// keyPackageViews loads a key's packages, advancing due cycles first so a user
// never sees "exhausted" for a window that has already rolled over.
func keyPackageViews(db *store.DB, keyID string) []packageView {
	now := store.Now()
	if errRenew := db.KeyPackages().RenewDue(keyID, now); errRenew != nil {
		return nil
	}
	if errMark := db.KeyPackages().MarkStates(keyID, now); errMark != nil {
		return nil
	}
	packages, errList := db.KeyPackages().ListByKey(keyID)
	if errList != nil {
		return nil
	}
	out := make([]packageView, 0, len(packages))
	for _, pkg := range packages {
		if pkg.Status == store.PackageRemoved {
			continue // retired packages are admin history, not user-facing
		}
		out = append(out, toPortalPackageView(pkg))
	}
	return out
}

func toPortalPackageView(pkg store.KeyPackage) packageView {
	view := packageView{
		Mode: pkg.QuotaMode, ModeLabel: portalModeLabel(pkg.QuotaMode),
		Dimension: pkg.Dimension, Total: pkg.TotalAmount, Used: pkg.UsedAmount,
		Unlimited: pkg.IsUnlimited(), WindowHours: pkg.WindowHours,
		CycleEnd: pkg.CycleEnd, NextRenewal: pkg.NextRenewal, ValidUntil: pkg.ValidUntil,
		Status: pkg.Status, StatusLabel: portalStatusLabel(pkg), Priority: pkg.Priority,
		GroupID: pkg.GroupID, GroupLabel: pkg.GroupLabel,
	}
	view.StatusTone = portalStateTone(view.StatusLabel)
	if !pkg.IsUnlimited() {
		remaining := pkg.Remaining()
		view.Remaining = &remaining
		if total := *pkg.TotalAmount; total > 0 {
			percent := int(pkg.UsedAmount * 100 / total)
			if percent > 100 {
				percent = 100
			}
			view.UsedPercent = percent
		} else {
			view.UsedPercent = 100
		}
	}
	return view
}

func portalModeLabel(mode string) string {
	switch mode {
	case store.QuotaModeRolling:
		return "Tự gia hạn"
	case store.QuotaModeLifetime:
		return "Dùng lần + thời hạn"
	default:
		return mode
	}
}

func portalStatusLabel(pkg store.KeyPackage) string {
	switch pkg.Status {
	case store.PackageActive:
		if pkg.IsBlocked() {
			return "Bị chặn (hạn mức 0)"
		}
		return "Đang dùng"
	case store.PackageExhausted:
		return "Hết hạn mức"
	case store.PackageExpired:
		return "Hết thời hạn"
	case store.PackageAwaitingRenewal:
		return "Chờ gia hạn"
	case store.PackageDisabled:
		return "Đã tắt"
	default:
		return pkg.Status
	}
}

// keyStateLabel is the single label describing a key, matching the admin side.
// portalStateTone mirrors the admin stateTone mapping so both UIs badge the
// same label with the same color without matching on label text.
func portalStateTone(label string) string {
	switch label {
	case "Đang dùng":
		return "success"
	case "Chờ gia hạn", "Tạm ngưng", "Chưa có gói":
		return "warn"
	case "Đã thu hồi", "Key hết hạn", "Hết hạn mức", "Gán gói không hợp lệ":
		return "danger"
	default:
		return "muted"
	}
}

func keyStateLabel(key store.Key, packages []packageView, now int64) string {
	// Mirrors the admin mapping: the keys CHECK constraint uses banned/disabled.
	switch key.Status {
	case "banned", "revoked":
		return "Đã thu hồi"
	case "disabled", "suspended":
		return "Tạm ngưng"
	case "expired":
		return "Key hết hạn"
	}
	if key.ExpiresAt > 0 && key.ExpiresAt <= now {
		return "Key hết hạn"
	}
	if len(packages) == 0 {
		return "Chưa có gói"
	}
	// AND-gate theo nhóm cửa sổ: nhóm chỉ "đang dùng" khi MỌI cửa sổ còn chỗ.
	if hasServingGroup(packages) {
		return "Đang dùng"
	}
	for _, pkg := range packages {
		if pkg.Status == store.PackageAwaitingRenewal {
			return "Chờ gia hạn"
		}
	}
	return "Hết hạn mức"
}

// hasServingGroup reports whether any group has EVERY member window with room.
func hasServingGroup(packages []packageView) bool {
	byGroup := make(map[string][]packageView, 2)
	for _, pkg := range packages {
		byGroup[pkg.GroupID] = append(byGroup[pkg.GroupID], pkg)
	}
	for _, members := range byGroup {
		allRoom := true
		for _, pkg := range members {
			if pkg.Status != store.PackageActive || pkg.UsedPercent >= 100 && !pkg.Unlimited {
				allRoom = false
				break
			}
		}
		if allRoom && len(members) > 0 {
			return true
		}
	}
	return false
}
