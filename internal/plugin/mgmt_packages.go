package plugin

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/nguyenha935/manager-key-pro/internal/billing"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Key state labels the UI renders verbatim. The server owns this vocabulary so
// the admin page and the portal cannot drift apart, and so nothing is recomputed
// from raw columns in JavaScript. stateTone maps each label to a badge tone
// (success|warn|danger|muted) so the UI never matches on label text — i18n on
// this side cannot break badge colors on the other.
const (
	stateActive            = "Đang dùng"
	stateSuspended         = "Tạm ngưng"
	stateRevoked           = "Đã thu hồi"
	stateExpired           = "Hết hạn"
	stateQuotaExhausted    = "Hết hạn mức"
	stateWaitingRenewal    = "Chờ gia hạn"
	stateNoPackage         = "Chưa có gói"
	stateInvalidAssignment = "Gán gói không hợp lệ"
)

func stateTone(label string) string {
	switch label {
	case stateActive:
		return "success"
	case stateWaitingRenewal, stateSuspended, stateNoPackage:
		return "warn"
	case stateRevoked, stateExpired, stateQuotaExhausted, stateInvalidAssignment:
		return "danger"
	default:
		return "muted"
	}
}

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

func modeLabel(mode string) string {
	switch mode {
	case store.QuotaModeRolling:
		return "Tự gia hạn"
	case store.QuotaModeLifetime:
		return "Dùng lần + thời hạn"
	default:
		return mode
	}
}

func packageStatusLabel(pkg store.KeyPackage) string {
	switch pkg.Status {
	case store.PackageActive:
		if pkg.IsBlocked() {
			return "Bị chặn (hạn mức 0)"
		}
		return stateActive
	case store.PackageExhausted:
		return stateQuotaExhausted
	case store.PackageExpired:
		return stateExpired
	case store.PackageAwaitingRenewal:
		return stateWaitingRenewal
	case store.PackageDisabled:
		return "Đã tắt"
	case store.PackageRemoved:
		return "Đã bỏ"
	default:
		return pkg.Status
	}
}

// keyState derives the single label that describes a key right now, in priority
// order: lifecycle first, then quota.
func keyState(key store.Key, packages []store.KeyPackage, now int64) string {
	// The keys table CHECK allows active | disabled | banned | expired | exhausted.
	// 'banned' is the permanent withdrawal and 'disabled' the reversible pause, so
	// they map onto Revoked and Suspended. The extra names are accepted too in case
	// the constraint is ever widened.
	switch key.Status {
	case "banned", "revoked":
		return stateRevoked
	case "disabled", "suspended":
		return stateSuspended
	case "expired":
		return stateExpired
	}
	if key.ExpiresAt > 0 && key.ExpiresAt <= now {
		return stateExpired
	}

	live := make([]store.KeyPackage, 0, len(packages))
	for _, pkg := range packages {
		if pkg.Status != store.PackageRemoved {
			live = append(live, pkg)
		}
	}
	if len(live) == 0 {
		return stateNoPackage
	}

	// Group-aware state: a group serves only when EVERY member window has room
	// (AND-gate). A drained short window with a healthy long one is "waiting
	// for renewal", not active — and not exhausted either.
	byGroup := make(map[string][]store.KeyPackage, 2)
	var order []string
	for i, pkg := range live {
		gid := pkg.GroupID
		if gid == "" {
			// Defensive: DB rows always carry a group after v4. In-memory views
			// that lack one (tests, old snapshots) fall back to per-package
			// groups keyed by position, never collapsing two packages together.
			gid = fmt.Sprintf("pkg-%d", i)
		}
		if _, seen := byGroup[gid]; !seen {
			order = append(order, gid)
		}
		byGroup[gid] = append(byGroup[gid], pkg)
	}
	hasWaiting := false
	hasInvalid := false
	for _, gid := range order {
		members := byGroup[gid]
		allRoom := true
		anyWaiting := false
		for _, pkg := range members {
			switch {
			case pkg.Status == store.PackageAwaitingRenewal:
				anyWaiting = true
				allRoom = false
			case pkg.Status == store.PackageActive && !pkg.IsBlocked() && pkg.HasRoom():
				// room in this window
			case pkg.QuotaMode == store.QuotaModeRolling && pkg.WindowHours <= 0:
				hasInvalid = true
				allRoom = false
			default:
				allRoom = false
			}
		}
		if allRoom {
			return stateActive
		}
		if anyWaiting {
			hasWaiting = true
		}
	}
	if hasWaiting {
		return stateWaitingRenewal
	}
	if hasInvalid {
		return stateInvalidAssignment
	}
	return stateQuotaExhausted
}

// mgmtKeyDetail returns everything the per-key page shows, already normalized.
// The UI renders these fields as they arrive; it does not recompute quota.
// mgmtPublicCheck answers the public key-status page. It is reachable without a
// management key because the caller authenticates with the API key itself: the
// key is hashed and looked up, so presenting it is the proof of ownership. The
// response is deliberately narrower than mgmtKeyDetail — no logs, no audit, no
// user record, no bindings — because this endpoint is world-reachable.
func mgmtPublicCheck(req managementRequest) ([]byte, error) {
	plaintext := extractKey(req.Headers, req.Query)
	if plaintext == "" {
		return mgmtJSON(http.StatusBadRequest, map[string]string{"error": "thiếu key"})
	}
	key, errKey := app.db.Keys().ByHash(crypto.HashKey(plaintext))
	if errKey != nil {
		// Same answer for "no such key" and a lookup failure: this endpoint must
		// not become an oracle telling a stranger which keys exist.
		return mgmtJSON(http.StatusUnauthorized, map[string]string{"error": "key không hợp lệ"})
	}
	now := store.Now()
	if errRenew := app.db.KeyPackages().RenewDue(key.ID, now); errRenew != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": "không đọc được hạn mức"})
	}
	if errMark := app.db.KeyPackages().MarkStates(key.ID, now); errMark != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": "không đọc được hạn mức"})
	}
	packages, errPackages := app.db.KeyPackages().ListByKey(key.ID)
	if errPackages != nil {
		return mgmtJSON(http.StatusInternalServerError, map[string]string{"error": "không đọc được hạn mức"})
	}
	views := make([]packageView, 0, len(packages))
	for _, pkg := range packages {
		if pkg.Status == store.PackageRemoved {
			continue // retired packages are admin history, not user-facing
		}
		views = append(views, toPackageView(pkg))
	}
	state := keyState(key, packages, now)
	return mgmtJSON(http.StatusOK, map[string]any{
		"masked": crypto.Mask(key.Prefix, key.Last4), "name": key.Name,
		"state": state, "state_tone": stateTone(state),
		"expires_at": key.ExpiresAt, "rpm": key.RPM,
		"packages": views,
	})
}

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
	bindings, _ := scheduler.ListBindings(app.db, key.ID)

	var user any
	if owner, errUser := app.db.Users().ByID(key.UserID); errUser == nil {
		user = map[string]any{
			"id": owner.ID, "username": owner.Username,
			"balance": owner.Balance, "status": owner.Status,
		}
	}

	masked := crypto.Mask(key.Prefix, key.Last4)
	_ = masked
	return mgmtJSON(http.StatusOK, map[string]any{
		"id": key.ID, "prefix": key.Prefix, "masked": masked, "name": key.Name,
		"user_id": key.UserID, "user": user,
		"status": key.Status, "state": keyState(key, packages, now),
		"state_tone": stateTone(keyState(key, packages, now)),
		"expires_at": key.ExpiresAt, "overflow_to_wallet": key.OverflowToWallet,
		"rpm": key.RPM, "allowed_models": key.AllowedModels,
		"allowed_providers": key.AllowedProviders, "ip_allowlist": key.IPAllowlist,
		"log_mode":   key.LogMode,
		"created_at": key.CreatedAt, "last_used_at": key.LastUsedAt,
		"packages":      views,
		"bindings":      bindings,
		"logs":          logs,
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
	if in.Mode == store.QuotaModeRolling && in.WindowHours <= 0 {
		return mgmtJSON(http.StatusBadRequest, map[string]string{
			"error": "a self-renewing package needs window_hours (5, 168 or 720)",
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
// The list view never shows attempts; they belong to this detail view, where the
// fallback order is what the operator is looking for.
func mgmtLogDetailWithAttempts(req managementRequest) ([]byte, error) {
	requestID := queryVal(req, "request_id")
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
	// Sibling executions of the same inbound HTTP call, when CPA minted several.
	var siblings []store.RequestLog
	if logRow.TraceID != "" {
		siblings, _ = app.db.RequestLogs().ListByTrace(logRow.TraceID)
	}
	return mgmtJSON(http.StatusOK, map[string]any{
		"log": logRow, "attempts": attempts, "trace_group": siblings,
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
		"window_presets": []map[string]any{
			{"hours": 5, "label": "5 giờ"},
			{"hours": 168, "label": "7 ngày"},
			{"hours": 240, "label": "10 ngày"},
			{"hours": 720, "label": "30 ngày"},
		},
		"denial_codes": []string{billing.CodeQuotaExhausted, billing.CodeInsufficientBalance},
	})
}
