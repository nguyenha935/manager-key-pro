package plugin

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/billing"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/keyview"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// The label vocabulary lives in internal/keyview, which both this page and the user
// page read from. These aliases keep the call sites here short; they are not a second
// copy — that copy is exactly what let the two pages describe the same key
// differently, down to calling the same quota mode by two different names.
const (
	stateActive            = keyview.StateActive
	stateSuspended         = keyview.StateSuspended
	stateRevoked           = keyview.StateRevoked
	stateExpired           = keyview.StateExpired
	stateQuotaExhausted    = keyview.StateQuotaExhausted
	stateWaitingRenewal    = keyview.StateWaitingRenewal
	stateNoPackage         = keyview.StateNoPackage
	stateInvalidAssignment = keyview.StateInvalidAssignment
)

func stateTone(label string) string { return keyview.Tone(label) }

// packageView is one quota package, already reduced to what a screen needs.
type packageView struct {
	ID          string `json:"id"`
	PackageID   string `json:"package_id,omitempty"`
	Mode        string `json:"mode"`
	ModeLabel   string `json:"mode_label"`
	Dimension   string `json:"dimension"`
	Total       *int64 `json:"total_amount"`
	Used        int64  `json:"used_amount"`
	Remaining   *int64 `json:"remaining"`
	Unlimited   bool   `json:"unlimited"`
	WindowHours int64  `json:"window_hours,omitempty"`
	CycleStart  int64  `json:"cycle_start,omitempty"`
	CycleEnd    int64  `json:"cycle_end,omitempty"`
	NextRenewal int64  `json:"next_renewal,omitempty"`
	ValidFrom   int64  `json:"valid_from,omitempty"`
	ValidUntil  int64  `json:"valid_until,omitempty"`
	Priority    int    `json:"priority"`
	Status      string `json:"status"`
	StatusLabel string `json:"status_label"`
	StatusTone  string `json:"status_tone"`
	GroupID     string `json:"group_id,omitempty"`
	GroupLabel  string `json:"group_label,omitempty"`
	UsedPercent int    `json:"used_percent"`
	CreatedAt   int64  `json:"created_at"`
	UpdatedAt   int64  `json:"updated_at"`
	CreatedBy   string `json:"created_by,omitempty"`
}

// toPackageView derives every display field on the server. The UI used to compute
// percentages itself in four places, which is how the admin page and the portal
// ended up disagreeing.
func toPackageView(pkg store.KeyPackage) packageView {
	view := packageView{
		ID: pkg.ID, PackageID: pkg.PackageID,
		Mode: pkg.QuotaMode, ModeLabel: modeLabel(pkg.QuotaMode),
		Dimension: pkg.Dimension, Total: pkg.TotalAmount, Used: pkg.UsedAmount,
		Unlimited: pkg.IsUnlimited(), WindowHours: pkg.WindowHours,
		CycleStart: pkg.CycleStart, CycleEnd: pkg.CycleEnd, NextRenewal: pkg.NextRenewal,
		ValidFrom: pkg.ValidFrom, ValidUntil: pkg.ValidUntil,
		Priority: pkg.Priority, Status: pkg.Status,
		StatusLabel: packageStatusLabel(pkg),
		CreatedAt:   pkg.CreatedAt, UpdatedAt: pkg.UpdatedAt, CreatedBy: pkg.CreatedBy,
		GroupID: pkg.GroupID, GroupLabel: pkg.GroupLabel,
	}
	view.StatusTone = stateTone(view.StatusLabel)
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
			// total = 0 is the "block everything" convention, which reads as full.
			view.UsedPercent = 100
		}
	}
	return view
}

func modeLabel(mode string) string { return keyview.ModeLabel(mode) }

func packageStatusLabel(pkg store.KeyPackage) string { return keyview.LineStatusLabel(pkg) }

// keyState derives the single label that describes a key right now.
//
// It delegates to keyview so the admin page and the user page cannot disagree about
// the same key. This used to be a second implementation of the same gate, and it read
// a multi-package key wrong: it returned the first group with room, so a key whose
// FIRST plan was drained but whose second was healthy looked exhausted on one page and
// active on the other.
func keyState(key store.Key, packages []store.KeyPackage, now int64) string {
	plans := keyview.PlansAt(keyview.GroupsFromPackages(packages), now)
	return keyview.KeyState(key, plans, now)
}

// mgmtKeyDetail returns everything the per-key admin page shows, already normalized.
// The UI renders these fields as they arrive; it does not recompute quota.
//
// The public counterpart that used to sit here is gone: it answered the same question
// on a GET-only, unauthenticated route, so the page built on it could never log anyone
// in. GET /v1/key/check on the portal replaces it, with the same proof (the key itself).
func mgmtKeyDetail(id string) ([]byte, error) {
	if id == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "id is required"})
	}
	key, errKey := app.db.Keys().ByID(id)
	if errKey != nil {
		if store.IsNotFound(errKey) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "key not found"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errKey.Error()})
	}
	now := store.Now()

	// Advance due cycles and refresh derived states before reporting, so the page
	// never shows a package as exhausted when its window has already rolled over.
	if errRenew := app.db.KeyPackages().RenewDue(key.ID, now); errRenew != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errRenew.Error()})
	}
	if errMark := app.db.KeyPackages().MarkStates(key.ID, now); errMark != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errMark.Error()})
	}

	packages, errPackages := app.db.KeyPackages().ListByKey(key.ID)
	if errPackages != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errPackages.Error()})
	}
	views := make([]packageView, 0, len(packages))
	for _, pkg := range packages {
		views = append(views, toPackageView(pkg))
	}

	logs, errLogs := app.db.RequestLogs().ListByKey(key.ID, 50)
	if errLogs != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errLogs.Error()})
	}
	// CÙNG hình dạng hàng log với trang Log tổng và Tổng quan: store.LogView.
	//
	// Trang này từng trả store.RequestLog TRẦN — PascalCase, và không có cờ billed
	// nào cả, nên UI map `billed: l.Billed` vào một field KHÔNG TỒN TẠI và nhãn
	// "chưa thu được" chưa bao giờ hiện ở đây. Nó cũng dùng một resolver credential
	// riêng chỉ đọc request_logs.upstream_account, nên 219 hàng có credential nằm ở
	// usage_records hiện "—".
	logViews := app.db.RequestLogs().BuildLogViews(logs)
	bindings, _ := scheduler.ListBindings(app.db, key.ID)

	var user any
	if owner, errUser := app.db.Users().ByID(key.UserID); errUser == nil {
		user = map[string]any{
			"id": owner.ID, "username": owner.Username,
			"balance": owner.Balance, "status": owner.Status,
		}
	}

	// plans is the same fallback chain the user page renders: ordered, with a serving
	// plan, standby plans behind it, and the line that blocked any drained one. packages
	// stays alongside it because the admin actions (replenish, reset, extend) address one
	// line at a time.
	plans := keyview.PlansAt(keyview.GroupsFromPackages(packages), now)
	state := keyview.KeyState(key, plans, now)

	masked := crypto.Mask(key.Prefix, key.Last4)
	return mgmtJSON(http.StatusOK, map[string]any{
		"id": key.ID, "prefix": key.Prefix, "masked": masked, "name": key.Name,
		"user_id": key.UserID, "user": user,
		"status": key.Status, "state": state,
		"state_tone": keyview.Tone(state),
		"plans":      plans,
		"expires_at": key.ExpiresAt, "overflow_to_wallet": key.OverflowToWallet,
		"rpm": key.RPM, "allowed_models": key.AllowedModels,
		"allowed_providers": key.AllowedProviders, "ip_allowlist": key.IPAllowlist,
		"log_mode":   key.LogMode,
		"created_at": key.CreatedAt, "last_used_at": key.LastUsedAt,
		"packages":      views,
		"bindings":      bindings,
		"logs":          logViews,
		"quota_history": keyQuotaHistory(key.ID),
		"audit":         keyAudit(key.ID),
	})
}

// keyQuotaHistory returns the recorded quota changes for a key.
func keyQuotaHistory(keyID string) []map[string]any {
	rows, errQuery := app.db.SQL().Query(`
		SELECT action, COALESCE(before_json,''), COALESCE(after_json,''),
			COALESCE(actor,''), created_at
		FROM key_quota_history WHERE key_id = ? ORDER BY created_at DESC LIMIT 100`, keyID)
	if errQuery != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	out := make([]map[string]any, 0, 8)
	for rows.Next() {
		var action, before, after, actor string
		var createdAt int64
		if errScan := rows.Scan(&action, &before, &after, &actor, &createdAt); errScan != nil {
			return out
		}
		out = append(out, map[string]any{
			"action": action, "before": before, "after": after,
			"actor": actor, "created_at": createdAt,
		})
	}
	return out
}

// keyAudit returns the audit trail for a key.
func keyAudit(keyID string) []map[string]any {
	rows, errQuery := app.db.SQL().Query(`
		SELECT action, COALESCE(actor,''), COALESCE(detail,''), created_at
		FROM audit_log WHERE key_id = ? ORDER BY created_at DESC LIMIT 100`, keyID)
	if errQuery != nil {
		return nil
	}
	defer func() { _ = rows.Close() }()
	out := make([]map[string]any, 0, 8)
	for rows.Next() {
		var action, actor, detail string
		var createdAt int64
		if errScan := rows.Scan(&action, &actor, &detail, &createdAt); errScan != nil {
			return out
		}
		out = append(out, map[string]any{
			"action": action, "actor": actor, "detail": detail, "created_at": createdAt,
		})
	}
	return out
}

// createPackageBody is the request shape for attaching a package to a key.
type createPackageBody struct {
	KeyID       string `json:"key_id"`
	PackageID   string `json:"package_id"`
	GroupLabel  string `json:"group_label"`
	Mode        string `json:"mode"`      // lifetime | rolling
	Dimension   string `json:"dimension"` // credit | token | request
	TotalAmount *int64 `json:"total_amount"`
	WindowHours int64  `json:"window_hours"`
	ValidUntil  int64  `json:"valid_until"`
	Priority    int    `json:"priority"`
	// GroupPriority places the whole plan in this key's fallback chain (lowest
	// first). Priority above still orders the lines inside one plan.
	GroupPriority int  `json:"group_priority"`
	Unlimited     bool `json:"unlimited"`
	// Lines are the plan's sub-quota lines, declared together. When present they
	// replace the single Dimension/TotalAmount/WindowHours triple above: the plan
	// picks ONE total kind (Mode) and every line is an allowance in one unit over
	// one period inside it. Whichever line runs out first stops the request; a line
	// with no amount is unlimited.
	Lines []lineBody `json:"lines"`
}

// lineBody is one sub-quota line of an ad-hoc plan.
type lineBody struct {
	Dimension   string `json:"dimension"`
	TotalAmount *int64 `json:"total_amount"`
	PeriodHours int64  `json:"period_hours"`
	Unlimited   bool   `json:"unlimited"`
	Priority    int    `json:"priority"`
}

// mgmtCreateKeyPackage attaches a quota package to a key.
//
// Validation is server-side on purpose: a rolling package without a window can
// never renew, and a package on a revoked key would be invisible quota.
func mgmtCreateKeyPackage(req managementRequest) ([]byte, error) {
	var in createPackageBody
	if errUnmarshal := json.Unmarshal(req.Body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if in.KeyID == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "key_id is required"})
	}
	key, errKey := app.db.Keys().ByID(in.KeyID)
	if errKey != nil {
		if store.IsNotFound(errKey) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "key not found"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errKey.Error()})
	}
	if key.Status == "banned" || key.Status == "revoked" {
		return mgmtJSON(http.StatusConflict, map[string]string{
			"error": "cannot assign a package to a revoked key",
		})
	}
	// A multi-line plan validates its own lines and skips the single-line checks
	// below, which describe a shape it is not using.
	if in.PackageID == "" && len(in.Lines) > 0 {
		return createAdHocPlan(key, in)
	}
	if in.Mode == store.QuotaModeRolling && in.WindowHours <= 0 {
		return mgmtJSON(http.StatusBadRequest, map[string]string{
			"error": "gói hồi theo thời gian phải có chu kỳ (period_hours > 0)",
		})
	}
	if in.Unlimited {
		in.TotalAmount = nil
	} else if in.TotalAmount == nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{
			"error": "total_amount is required unless the package is unlimited",
		})
	}

	// Assigning a catalog plan hydrates its declared windows (multi-window
	// groups AND-gate on the key); the manual body stays the ad-hoc path.
	if in.PackageID != "" {
		plan, errPlan := app.db.Packages().ByID(in.PackageID)
		if errPlan != nil {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "package (plan) not found"})
		}
		windows, errWindows := app.db.PackageWindows().ListByPackage(plan.ID)
		if errWindows != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errWindows.Error()})
		}
		if len(windows) > 0 {
			gws := make([]store.GroupWindow, 0, len(windows))
			for _, w := range windows {
				gws = append(gws, store.GroupWindow{
					Dimension: w.Dimension, TotalAmount: w.TotalAmount,
					WindowHours: w.WindowHours, Priority: w.Priority,
				})
			}
			group, errGroup := app.db.PackageGroups().CreateGroup(store.CreateGroupInput{
				KeyID: key.ID, UserID: key.UserID, PackageID: plan.ID, Label: plan.Name,
				QuotaMode: plan.QuotaMode, GroupPriority: in.GroupPriority,
				Windows: gws, CreatedBy: "admin"})
			if errGroup != nil {
				return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errGroup.Error()})
			}
			recordQuotaChange(key.ID, "package_assigned", "", group.ID)
			audit("admin", "package_assigned", key.ID, key.UserID, group.ID)
			views := make([]packageView, 0, len(group.Members))
			for _, m := range group.Members {
				views = append(views, toPackageView(m))
			}
			return mgmtJSON(http.StatusOK, map[string]any{"group_id": group.ID, "members": views})
		}
		// Single-window plan: hydrate from the catalog row.
		dimension := plan.QuotaKind
		if dimension == "unlimited" || dimension == "" {
			dimension = store.DimensionCredit
		}
		var total *int64
		if plan.QuotaKind != "unlimited" {
			amt := plan.QuotaAmount
			total = &amt
		}
		hours := plan.WindowHours
		mode := store.QuotaModeLifetime
		if hours > 0 {
			mode = store.QuotaModeRolling
		}
		in.Mode = mode
		in.Dimension = dimension
		in.TotalAmount = total
		in.WindowHours = hours
	}

	pkg, errCreate := app.db.KeyPackages().Create(store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, PackageID: in.PackageID,
		QuotaMode: in.Mode, Dimension: in.Dimension, TotalAmount: in.TotalAmount,
		WindowHours: in.WindowHours, ValidUntil: in.ValidUntil,
		Priority: in.Priority, CreatedBy: "admin",
	})
	if errCreate != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errCreate.Error()})
	}
	recordQuotaChange(key.ID, "package_assigned", "", pkg.ID)
	audit("admin", "package_assigned", key.ID, key.UserID, pkg.ID)
	return mgmtJSON(http.StatusOK, toPackageView(pkg))
}

// createAdHocPlan attaches a plan the admin typed out line by line, rather than one
// taken from the catalog.
//
// Every line goes in as one group, which is what makes them AND-gate each other: the
// plan serves only while all of its lines have room. Rejecting the whole request when
// any line is malformed matters more here than elsewhere — a plan that silently lost
// its 5-hour line would look configured and enforce nothing.
func createAdHocPlan(key store.Key, in createPackageBody) ([]byte, error) {
	if in.Mode != store.QuotaModeLifetime && in.Mode != store.QuotaModeRolling {
		return mgmtJSON(http.StatusBadRequest, map[string]string{
			"error": "chọn một loại tổng: trọn đời hoặc hồi theo thời gian",
		})
	}
	lines := make([]store.GroupWindow, 0, len(in.Lines))
	for i, line := range in.Lines {
		switch line.Dimension {
		case store.DimensionCredit, store.DimensionToken, store.DimensionRequest:
		default:
			return mgmtJSON(http.StatusBadRequest, map[string]string{
				"error": fmt.Sprintf("dòng %d: đơn vị %q không hợp lệ", i+1, line.Dimension),
			})
		}
		if in.Mode == store.QuotaModeRolling && line.PeriodHours <= 0 {
			return mgmtJSON(http.StatusBadRequest, map[string]string{
				"error": fmt.Sprintf("dòng %d: gói hồi theo thời gian thì mỗi dòng phải có chu kỳ", i+1),
			})
		}
		total := line.TotalAmount
		if line.Unlimited {
			total = nil
		} else if total == nil {
			return mgmtJSON(http.StatusBadRequest, map[string]string{
				"error": fmt.Sprintf("dòng %d: nhập hạn mức, hoặc đánh dấu không giới hạn", i+1),
			})
		}
		period := line.PeriodHours
		if in.Mode == store.QuotaModeLifetime {
			// A lifetime plan has no periods; carrying one over would look like a
			// window that renews and never would.
			period = 0
		}
		lines = append(lines, store.GroupWindow{
			Dimension: line.Dimension, TotalAmount: total,
			WindowHours: period, ValidUntil: in.ValidUntil, Priority: line.Priority,
		})
	}

	group, errGroup := app.db.PackageGroups().CreateGroup(store.CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, Label: in.Label(),
		QuotaMode: in.Mode, GroupPriority: in.GroupPriority,
		Windows: lines, CreatedBy: "admin",
	})
	if errGroup != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errGroup.Error()})
	}
	recordQuotaChange(key.ID, "package_assigned", "", group.ID)
	audit("admin", "package_assigned", key.ID, key.UserID, group.ID)
	views := make([]packageView, 0, len(group.Members))
	for _, m := range group.Members {
		views = append(views, toPackageView(m))
	}
	return mgmtJSON(http.StatusOK, map[string]any{"group_id": group.ID, "members": views})
}

// Label names an ad-hoc plan. A plan with no name is indistinguishable from the others
// on a key that has three of them, so one is derived rather than left blank.
func (b createPackageBody) Label() string {
	if label := strings.TrimSpace(b.GroupLabel); label != "" {
		return label
	}
	if b.Mode == store.QuotaModeRolling {
		return "Gói hồi theo thời gian"
	}
	return "Gói trọn đời"
}

// mgmtSetGroupPriority reorders one key's fallback chain from the admin side.
//
// The whole order arrives at once, like the portal's version: moving a plan to the top
// changes every position, and applying those one at a time would leave the chain in
// orders nobody asked for if a later write failed.
func mgmtSetGroupPriority(req managementRequest) ([]byte, error) {
	var in struct {
		KeyID string   `json:"key_id"`
		Order []string `json:"order"`
	}
	if errUnmarshal := json.Unmarshal(req.Body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if in.KeyID == "" || len(in.Order) == 0 {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "key_id and order are required"})
	}
	groups, errGroups := app.db.PackageGroups().ListGroups(in.KeyID)
	if errGroups != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errGroups.Error()})
	}
	known := make(map[string]bool, len(groups))
	for _, group := range groups {
		known[group.ID] = true
	}
	// The whole list is checked before anything is written, so a wrong id in the last
	// position cannot leave the first few plans already moved.
	for _, groupID := range in.Order {
		if !known[groupID] {
			return mgmtJSON(http.StatusBadRequest, map[string]string{
				"error": "gói " + groupID + " không thuộc key này",
			})
		}
	}
	// Spaced by 10 so a later single move can be slotted between two plans without
	// renumbering the rest.
	for i, groupID := range in.Order {
		if errSet := app.db.KeyPackages().SetGroupPriority(in.KeyID, groupID, (i+1)*10); errSet != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errSet.Error()})
		}
	}
	audit("admin", "package.reorder", in.KeyID, "", strings.Join(in.Order, ","))
	return mgmtKeyDetail(in.KeyID)
}

// updatePackageBody carries one package mutation.
type updatePackageBody struct {
	ID         string `json:"id"`
	Action     string `json:"action"` // priority | replenish | reset | disable | enable | extend
	Priority   int    `json:"priority"`
	Amount     int64  `json:"amount"`
	ValidUntil int64  `json:"valid_until"`
}

// mgmtUpdateKeyPackage applies one admin action to a package.
//
// Replenish and reset exist because Mode 1 never recovers on its own: an
// exhausted use-count package stays exhausted until an admin tops it up.
func mgmtUpdateKeyPackage(req managementRequest) ([]byte, error) {
	var in updatePackageBody
	if errUnmarshal := json.Unmarshal(req.Body, &in); errUnmarshal != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "invalid body"})
	}
	if in.ID == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "id is required"})
	}
	pkg, errPkg := app.db.KeyPackages().ByID(in.ID)
	if errPkg != nil {
		if store.IsNotFound(errPkg) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "package not found"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errPkg.Error()})
	}

	repo := app.db.KeyPackages()
	var errAction error
	switch in.Action {
	case "priority":
		errAction = repo.SetPriority(in.ID, in.Priority)
	case "replenish":
		errAction = repo.Replenish(in.ID, in.Amount)
	case "reset":
		errAction = repo.Reset(in.ID)
	case "disable":
		errAction = repo.SetStatus(in.ID, store.PackageDisabled)
	case "enable":
		errAction = repo.SetStatus(in.ID, store.PackageActive)
	case "extend":
		if pkg.QuotaMode != store.QuotaModeLifetime {
			return mgmtJSON(http.StatusBadRequest, map[string]string{
				"error": "only a use-count package has a deadline to extend",
			})
		}
		errAction = repo.ExtendDeadline(in.ID, in.ValidUntil)
	default:
		return mgmtJSON(http.StatusBadRequest, map[string]string{
			"error": "unknown action: " + in.Action,
		})
	}
	if errAction != nil {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": errAction.Error()})
	}

	updated, errReload := repo.ByID(in.ID)
	if errReload != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errReload.Error()})
	}
	recordQuotaChange(pkg.KeyID, "package_"+in.Action, pkg.Status, updated.Status)
	audit("admin", "package_"+in.Action, pkg.KeyID, pkg.UserID, in.ID)
	return mgmtJSON(http.StatusOK, toPackageView(updated))
}

// mgmtDeleteKeyPackage retires a package without erasing it: attribution rows
// point at these ids, so the row stays and the status becomes 'removed'.
func mgmtDeleteKeyPackage(req managementRequest) ([]byte, error) {
	id := queryVal(req, "id")
	if id == "" {
		id = bodyStr(req, "id")
	}
	if id == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "id is required"})
	}
	pkg, errPkg := app.db.KeyPackages().ByID(id)
	if errPkg != nil {
		if store.IsNotFound(errPkg) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "package not found"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errPkg.Error()})
	}
	if errStatus := app.db.KeyPackages().SetStatus(id, store.PackageRemoved); errStatus != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errStatus.Error()})
	}
	recordQuotaChange(pkg.KeyID, "package_removed", pkg.Status, store.PackageRemoved)
	audit("admin", "package_removed", pkg.KeyID, pkg.UserID, id)
	return mgmtJSON(http.StatusOK, map[string]string{"status": "removed", "id": id})
}

// mgmtListKeyPackages returns the packages of one key.
func mgmtListKeyPackages(req managementRequest) ([]byte, error) {
	keyID := queryVal(req, "key_id")
	if keyID == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "key_id is required"})
	}
	packages, errList := app.db.KeyPackages().ListByKey(keyID)
	if errList != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errList.Error()})
	}
	views := make([]packageView, 0, len(packages))
	for _, pkg := range packages {
		views = append(views, toPackageView(pkg))
	}
	return mgmtJSON(http.StatusOK, map[string]any{"packages": views})
}

// mgmtLogDetailWithAttempts returns one logical call plus its attempt chain.
//
// Two modes share this endpoint. With request_id it returns that one log row,
// its attempts and trace siblings — the detail modal's shape. With request_ids
// (comma-separated, capped) it returns a chains map for MANY requests so the
// log page can group each row's retries underneath it in one query; the page
// then knows which credentials failed and which one served, per attempt.
func mgmtLogDetailWithAttempts(req managementRequest) ([]byte, error) {
	requestID := queryVal(req, "request_id")
	// Chế độ batch: request_ids=a,b,… trả chuỗi attempt của NHIỀU request trong
	// một phản hồi, để trang log nhóm các lượt retry ngay dưới từng dòng mà không
	// phải gọi lại từng dòng một. Tối đa 100 id — một trang log không bao giờ
	// vượt, phần thừa bỏ qua thay vì trả lỗi cả trang.
	if idsParam := queryVal(req, "request_ids"); requestID == "" && idsParam != "" {
		ids := strings.Split(idsParam, ",")
		if len(ids) > 100 {
			ids = ids[:100]
		}
		clean := make([]string, 0, len(ids))
		for _, id := range ids {
			if id = strings.TrimSpace(id); id != "" {
				clean = append(clean, id)
			}
		}
		chains, errChains := app.db.RequestAttempts().ListByRequests(clean)
		if errChains != nil {
			return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errChains.Error()})
		}
		for _, chain := range chains {
			app.db.RequestAttempts().AttachCredentialMeta(chain)
		}
		return mgmtJSON(http.StatusOK, map[string]any{"chains": chains})
	}
	if requestID == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "request_id is required"})
	}
	logRow, errLog := app.db.RequestLogs().ByRequestID(requestID)
	if errLog != nil {
		if store.IsNotFound(errLog) {
			return mgmtJSON(http.StatusNotFound, map[string]string{"error": "log not found"})
		}
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errLog.Error()})
	}
	attempts, errAttempts := app.db.RequestAttempts().ListByRequest(requestID)
	if errAttempts != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errAttempts.Error()})
	}
	// Bảng attempt trong modal phải gọi credential bằng nhãn/đuôi key như trang
	// Log — không phải băm đã che.
	app.db.RequestAttempts().AttachCredentialMeta(attempts)
	// Sibling executions of the same inbound HTTP call, when CPA minted several.
	// Cùng hình dạng LogView với hàng chính: modal không phải đọc hai lối viết.
	var siblings []store.LogView
	if logRow.TraceID != "" {
		if rows, errTrace := app.db.RequestLogs().ListByTrace(logRow.TraceID); errTrace == nil {
			siblings = app.db.RequestLogs().BuildLogViews(rows)
		}
	}
	// `log` là store.LogView — CÙNG hình dạng snake_case mà trang Log và trang key
	// nhận. Trước bản này chỗ này trả store.RequestLog TRẦN (PascalCase), nên modal
	// phải mang một helper đọc cả hai lối viết cho từng field, và cờ "đã thu" của
	// nó không có nên nó đọc quota_charged — thứ chỉ đếm phần tiêu VƯỢT hold.
	return mgmtJSON(http.StatusOK, map[string]any{
		"log":      app.db.RequestLogs().LogViewDetail(logRow),
		"attempts": attempts, "trace_group": siblings,
		// Attempts we observed can be fewer than the upstream calls CPA actually
		// made: some retry paths never reach intercept_after.
		"attempts_are_partial": true,
	})
}

// mgmtListOrphanUsage exposes usage records that could not be correlated, for
// reconciliation. They are never dropped, so someone has to be able to see them.
func mgmtListOrphanUsage(req managementRequest) ([]byte, error) {
	orphans, errList := app.db.RequestAttempts().ListOrphans(100)
	if errList != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": errList.Error()})
	}
	return mgmtJSON(http.StatusOK, map[string]any{"orphans": orphans})
}

// recordQuotaChange appends to the key's quota history.
func recordQuotaChange(keyID, action, before, after string) {
	if _, errExec := app.db.SQL().Exec(`
		INSERT INTO key_quota_history (key_id, action, before_json, after_json, actor, created_at)
		VALUES (?, ?, ?, ?, 'admin', ?)`,
		keyID, action, before, after, store.Now()); errExec != nil {
		return
	}
}

// dimensionsAndModes describes the choices the UI offers, so the form cannot
// invent a combination the store would reject.
// windowPresetOptions lists the period shortcuts the form offers, labelled by keyview
// so a period reads the same in the panel and on the user page.
func windowPresetOptions() []map[string]any {
	out := make([]map[string]any, 0, len(store.WindowPresets))
	for _, hours := range store.WindowPresets {
		out = append(out, map[string]any{"hours": hours, "label": keyview.PeriodLabel(hours)})
	}
	return out
}

func mgmtPackageOptions() ([]byte, error) {
	return mgmtJSON(http.StatusOK, map[string]any{
		"modes": []map[string]any{
			{"value": store.QuotaModeLifetime, "label": modeLabel(store.QuotaModeLifetime),
				"needs_window": false, "supports_deadline": true},
			{"value": store.QuotaModeRolling, "label": modeLabel(store.QuotaModeRolling),
				"needs_window": true, "supports_deadline": false},
		},
		"dimensions": []map[string]string{
			{"value": store.DimensionCredit, "label": "Credit"},
			{"value": store.DimensionToken, "label": "Token"},
			{"value": store.DimensionRequest, "label": "Request"},
		},
		// Shortcuts, not a whitelist: the store accepts any period up to ten years, so
		// the form offers these and still lets an admin type their own.
		"window_presets": windowPresetOptions(),
		"denial_codes":   []string{billing.CodeQuotaExhausted, billing.CodeInsufficientBalance},
	})
}
