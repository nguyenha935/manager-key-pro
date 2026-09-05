// Package issue is the single key-issuing + package-purchase path shared by the
// admin dashboard and the user portal (design §2.3: one issueKey() for both).
package issue

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Spec describes the quota to apply to a new or renewed key.
type Spec struct {
	Name        string
	QuotaKind   string
	QuotaScope  string
	QuotaAmount int64
	PlanType    string // lifetime | windowed
	WindowHours int64  // >0 custom window (5h / 10d presets)
	ExpiresAt   int64  // -1 = never
	RPM         int
	Models      []string
	PackageID   string

	// Windows là các dòng hạn mức người gọi khai TRỰC TIẾP (form tạo key của
	// admin). Có nó thì key được gắn đúng nhóm đó ngay từ đầu; bốn cột kind/
	// scope/amount/plan_type phía trên chỉ còn là bản ghi cho các cột cũ.
	//
	// Trước bản này management dựng key với một gói mặc định, rồi gọi
	// dropDefaultIssueGroup đánh dấu 'removed' và mới dựng nhóm thật. Mỗi key tạo
	// bằng form vì thế để lại một hàng key_packages rác, và ba cột keys.quota_*
	// giữ đúng con số mặc định management bịa ra thay vì con số admin khai — con số
	// đó đi luôn vào audit log và vào response tạo key.
	Windows   []store.GroupWindow
	QuotaMode string // lifetime | rolling, bắt buộc khi có Windows
}

// Key creates one key for userID applying spec. Returns the key row and the
// plaintext (the only moment plaintext exists outside cipher storage).
func Key(db *store.DB, secretKey []byte, userID string, spec Spec, actor string) (store.Key, string, error) {
	if _, errUser := db.Users().ByID(userID); errUser != nil {
		return store.Key{}, "", fmt.Errorf("user not found")
	}
	plain, errGen := crypto.GenerateKey()
	if errGen != nil {
		return store.Key{}, "", errGen
	}
	cipher, nonce, errEnc := crypto.EncryptKey(plain, secretKey)
	if errEnc != nil {
		return store.Key{}, "", errEnc
	}
	k, errCreate := db.Keys().Create(store.CreateKeyInput{
		UserID:        userID,
		KeyHash:       crypto.HashKey(plain),
		KeyCipher:     cipher,
		KeyNonce:      nonce,
		Prefix:        crypto.Prefix(plain),
		Last4:         crypto.Last4(plain),
		Name:          spec.Name,
		QuotaKind:     spec.QuotaKind,
		QuotaScope:    spec.QuotaScope,
		QuotaAmount:   spec.QuotaAmount,
		PlanType:      spec.PlanType,
		WindowHours:   spec.WindowHours,
		ExpiresAt:     spec.ExpiresAt,
		PackageID:     spec.PackageID,
		AllowedModels: spec.Models,
		RPM:           spec.RPM,
	})
	if errCreate != nil {
		return store.Key{}, "", errCreate
	}

	// Attach the quota package(s). Quota lives in key_packages, so a key issued
	// without one would be admitted nowhere: the gate answers 402 for a key with
	// no eligible package. The legacy columns above are written for continuity but
	// nothing reads them.
	if errAttach := attachQuota(db, k, spec); errAttach != nil {
		return store.Key{}, "", fmt.Errorf("attach quota: %w", errAttach)
	}

	audit(db, actor, "key.create", k.ID, userID, auditDetailFor(spec))
	return k, plain, nil
}

// auditDetailFor mô tả hạn mức THẬT của key vừa tạo.
//
// Bản cũ luôn in {"name","quota_kind","quota_amount"} lấy từ ba cột cũ, nên một
// key tạo bằng form nhiều dòng để lại vết "token/1000" — đúng con số mặc định mà
// management bịa ra, không phải con số admin khai. Một vết sai còn tệ hơn không
// có vết: nó là bằng chứng cho việc chưa từng xảy ra.
func auditDetailFor(spec Spec) string {
	if len(spec.Windows) == 0 {
		return fmt.Sprintf(`{"name":%q,"quota_kind":%q,"quota_amount":%d}`,
			spec.Name, spec.QuotaKind, spec.QuotaAmount)
	}
	lines := make([]string, 0, len(spec.Windows))
	for _, w := range spec.Windows {
		total := "null" // null = dòng không giới hạn, khác hẳn 0 = chặn tất
		if w.TotalAmount != nil {
			total = strconv.FormatInt(*w.TotalAmount, 10)
		}
		lines = append(lines, fmt.Sprintf(`{"dimension":%q,"total_amount":%s,"period_hours":%d}`,
			w.Dimension, total, w.WindowHours))
	}
	return fmt.Sprintf(`{"name":%q,"quota_mode":%q,"lines":[%s]}`,
		spec.Name, spec.QuotaMode, strings.Join(lines, ","))
}

// packageInputFor translates a legacy Spec into the package model.
//
// The mapping mirrors migration v3 so a key issued today and a key migrated from
// v2 describe their quota the same way: a windowed plan or a cyclic scope becomes
// a self-renewing package, everything else a use-count package bounded by the
// key's own expiry.
func packageInputFor(key store.Key, spec Spec) store.CreateKeyPackageInput {
	in := store.CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, PackageID: spec.PackageID,
		Dimension: spec.QuotaKind, Priority: 100, CreatedBy: "issue",
	}

	// 'unlimited' is not a dimension; it is a credit package with no ceiling.
	if spec.QuotaKind == "unlimited" || spec.QuotaKind == "" {
		in.Dimension = store.DimensionCredit
	}
	if spec.QuotaKind != "unlimited" {
		amount := spec.QuotaAmount
		in.TotalAmount = &amount
	}

	hours := spec.WindowHours
	if hours <= 0 {
		hours = scopeHours(spec.QuotaScope)
	}
	if spec.PlanType == "windowed" || hours > 0 {
		in.QuotaMode = store.QuotaModeRolling
		in.WindowHours = hours
		if in.WindowHours <= 0 {
			// A windowed plan with no resolvable length cannot renew; fall back to a
			// use-count package rather than inventing a cycle.
			in.QuotaMode = store.QuotaModeLifetime
			in.WindowHours = 0
		}
		return in
	}

	in.QuotaMode = store.QuotaModeLifetime
	if spec.ExpiresAt > 0 {
		in.ValidUntil = spec.ExpiresAt
	}
	return in
}

// attachQuota applies spec to a key: a plan declaring several sub-quota lines
// becomes one AND-gated group; anything else stays the single-package shape.
func attachQuota(db *store.DB, key store.Key, spec Spec) error {
	// Dòng người gọi khai thắng mọi suy diễn: không tra gói, không đoán loại tổng,
	// không dựng gói mặc định để xoá đi ngay sau đó.
	if len(spec.Windows) > 0 {
		if spec.QuotaMode != store.QuotaModeLifetime && spec.QuotaMode != store.QuotaModeRolling {
			return fmt.Errorf("khai dòng hạn mức thì phải khai loại tổng (lifetime|rolling), nhận %q", spec.QuotaMode)
		}
		_, errDeclared := db.PackageGroups().CreateGroup(store.CreateGroupInput{
			KeyID: key.ID, UserID: key.UserID, PackageID: spec.PackageID,
			Label: spec.Name, QuotaMode: spec.QuotaMode,
			Windows: spec.Windows, CreatedBy: "issue"})
		return errDeclared
	}
	windows, errWindows := windowsOfSpec(db, spec)
	if errWindows != nil {
		return errWindows
	}
	if len(windows) == 0 {
		_, errSingle := db.KeyPackages().Create(packageInputFor(key, spec))
		return errSingle
	}
	// The plan owns the total kind; every line inherits it. Reading it from the
	// plan row rather than assuming rolling is what lets a lifetime plan carry
	// several sub-quota lines.
	mode := store.QuotaModeRolling
	if plan, errPlan := db.Packages().ByID(spec.PackageID); errPlan == nil && plan.QuotaMode != "" {
		mode = plan.QuotaMode
	}
	_, errGroup := db.PackageGroups().CreateGroup(store.CreateGroupInput{
		KeyID: key.ID, UserID: key.UserID, PackageID: spec.PackageID,
		Label: spec.Name, QuotaMode: mode, Windows: windows, CreatedBy: "issue"})
	return errGroup
}

// windowsOfSpec loads the plan's declared windows, translating them into group
// members. An ad-hoc spec (no package windows) returns nil.
func windowsOfSpec(db *store.DB, spec Spec) ([]store.GroupWindow, error) {
	if spec.PackageID == "" {
		return nil, nil
	}
	declared, errList := db.PackageWindows().ListByPackage(spec.PackageID)
	if errList != nil {
		return nil, errList
	}
	if len(declared) == 0 {
		return nil, nil
	}
	windows := make([]store.GroupWindow, 0, len(declared))
	for _, w := range declared {
		// QuotaMode is deliberately left empty: the caller fills it in from the
		// plan so every line of one plan agrees on the total kind. A nil
		// TotalAmount stays nil — that line is unlimited and never blocks.
		windows = append(windows, store.GroupWindow{
			Dimension:   w.Dimension,
			TotalAmount: w.TotalAmount,
			WindowHours: w.WindowHours,
			Priority:    w.Priority,
		})
	}
	return windows, nil
}

// scopeHours maps a legacy quota_scope onto a window length in hours.
func scopeHours(scope string) int64 {
	switch scope {
	case "hour":
		return 1
	case "day":
		return 24
	case "week":
		return 168
	case "month":
		return 24 * 30
	default:
		return 0
	}
}

// BuyPackage debits the user wallet and either issues a fresh key or renews an
// existing one, all in one transaction-safe sequence (design §2.3 / §4).
// kind: "new_key" | "renew". renewKeyID is required when kind=renew.
func BuyPackage(db *store.DB, secretKey []byte, userID, packageID, kind, renewKeyID string) (orderID, keyID, plain string, err error) {
	pkg, errPkg := db.Packages().ByID(packageID)
	if errPkg != nil {
		return "", "", "", fmt.Errorf("package not found")
	}
	if kind != "new_key" && kind != "renew" {
		return "", "", "", fmt.Errorf("kind must be new_key or renew")
	}
	if kind == "renew" && renewKeyID == "" {
		return "", "", "", fmt.Errorf("key_id required for renew")
	}
	if kind == "renew" {
		k, errKey := db.Keys().ByID(renewKeyID)
		if errKey != nil || k.UserID != userID {
			return "", "", "", fmt.Errorf("key not found or not owned by you")
		}
	}

	// Debit wallet first (refuses to go below zero for prepaid).
	refID := fmt.Sprintf("order:%s:%d", packageID, store.Now())
	if _, errAdj := db.Users().AdjustBalance(userID, -pkg.PriceCredit, store.ReasonPurchase, refID, "portal", ""); errAdj != nil {
		return "", "", "", errAdj
	}

	// Compute expiry from package duration.
	expires := int64(-1)
	if pkg.DurationDays > 0 {
		expires = store.Now() + pkg.DurationDays*24*60*60*1000
	}
	var models []string
	if len(pkg.ModelsJSON) > 2 {
		_ = jsonUnmarshalList(pkg.ModelsJSON, &models)
	}
	scope := pkg.QuotaScope
	if pkg.WindowHours > 0 && scope == "lifetime" {
		// A custom window (5h / 10d) needs a cyclic scope so EnsurePeriod runs.
		scope = "day"
	}

	if kind == "renew" {
		// Extend the old key: add quota, extend expiry, reactivate.
		k, _ := db.Keys().ByID(renewKeyID)
		newAmount := k.QuotaAmount + pkg.QuotaAmount
		newExpires := expires
		if expires > 0 && k.ExpiresAt > store.Now() {
			newExpires = k.ExpiresAt + pkg.DurationDays*24*60*60*1000
		}
		if _, errExec := db.SQL().Exec(
			`UPDATE keys SET quota_amount = ?, expires_at = ?, status = 'active', updated_at = ? WHERE id = ?`,
			newAmount, newExpires, store.Now(), renewKeyID); errExec != nil {
			return "", "", "", fmt.Errorf("renew key: %w", errExec)
		}
		// Top up the quota that is actually enforced. Writing only the frozen
		// keys.quota_amount above would take the user's money and grant nothing.
		if errTopUp := topUpPackages(db, renewKeyID, pkg, newExpires); errTopUp != nil {
			return "", "", "", errTopUp
		}
		quotaHistory(db, renewKeyID, "renew",
			fmt.Sprintf(`{"quota_amount":%d,"expires_at":%d}`, k.QuotaAmount, k.ExpiresAt),
			fmt.Sprintf(`{"quota_amount":%d,"expires_at":%d}`, newAmount, newExpires), "user:"+userID)
		ord, errOrder := db.Orders().Create(userID, packageID, renewKeyID, "renew", pkg.PriceCredit, "paid")
		if errOrder != nil {
			return "", "", "", errOrder
		}
		return ord.ID, renewKeyID, "", nil
	}

	spec := Spec{
		Name: pkg.Name, QuotaKind: pkg.QuotaKind, QuotaScope: scope,
		QuotaAmount: pkg.QuotaAmount,
		PlanType:    pkg.PlanType, WindowHours: pkg.WindowHours,
		ExpiresAt: expires, RPM: pkg.RPM,
		Models: models, PackageID: pkg.ID,
	}
	k, plainKey, errKey := Key(db, secretKey, userID, spec, "user:"+userID)
	if errKey != nil {
		return "", "", "", compensatePurchase(db, userID, pkg, refID, "issue failed: "+errKey.Error())
	}
	ord, errOrder := db.Orders().Create(userID, packageID, k.ID, "new_key", pkg.PriceCredit, "paid")
	if errOrder != nil {
		return "", k.ID, "", compensatePurchase(db, userID, pkg, refID, "order record failed")
	}
	return ord.ID, k.ID, plainKey, nil
}

// compensatePurchase refunds a wallet debit whose purchase could not complete
// and records a failed order, so money and grant never diverge silently.
func compensatePurchase(db *store.DB, userID string, pkg store.Package, refID, reason string) error {
	undoRef := "order-undo:" + refID
	if _, errRefund := db.Users().AdjustBalance(userID, pkg.PriceCredit, store.ReasonRefund,
		undoRef, "portal", ""); errRefund != nil {
		return fmt.Errorf("purchase failed (%s) AND refund failed: %v", reason, errRefund)
	}
	_, _ = db.Orders().Create(userID, pkg.ID, "", "new_key", pkg.PriceCredit, "failed")
	return fmt.Errorf("purchase failed, wallet refunded: %s", reason)
}

// topUpPackages adds a renewal's allowance to the key's quota. It tops up the
// first live package of the matching dimension, and attaches a new package when
// the key has none to extend — either way the user gets what they paid for.
// RenewIntoPackages nạp lại hạn mức THẬT cho một key theo khai báo của một gói.
//
// Vì sao export: đường gia hạn của admin (mgmtRenewKey) trước đây chỉ ghi
// keys.quota_amount — cột ĐÓNG BĂNG không ai đọc — nên API trả 200, lịch sử ghi
// "renew", mà cổng chặn request không hề đổi. Đúng cái bẫy mà BuyPackage đã tự
// ghi chú: "Writing only the frozen keys.quota_amount would take the user's money
// and grant nothing." Hai đường gia hạn phải dùng CHUNG một thân, nên thân đó
// được mở ra thay vì nhân bản.
//
// newExpires <= 0 nghĩa là không đổi hạn của gói.
func RenewIntoPackages(db *store.DB, keyID string, pkg store.Package, newExpires int64) error {
	return topUpPackages(db, keyID, pkg, newExpires)
}

func topUpPackages(db *store.DB, keyID string, pkg store.Package, newExpires int64) error {
	packages, errList := db.KeyPackages().ListByKey(keyID)
	if errList != nil {
		return fmt.Errorf("list packages for renew: %w", errList)
	}
	dimension := pkg.QuotaKind
	if dimension == "unlimited" || dimension == "" {
		dimension = store.DimensionCredit
	}

	// A plan declaring several windows renews as a whole group: every member
	// window is replenished by its own declared amount.
	if windows, errWindows := db.PackageWindows().ListByPackage(pkg.ID); errWindows == nil && len(windows) > 0 {
		return topUpGroup(db, keyID, pkg, windows, newExpires)
	}

	for _, existing := range packages {
		if existing.Status == store.PackageRemoved || existing.Status == store.PackageDisabled {
			continue
		}
		if existing.Dimension != dimension || existing.WindowHours != pkg.WindowHours {
			continue
		}
		if pkg.QuotaAmount > 0 && !existing.IsUnlimited() {
			if errReplenish := db.KeyPackages().Replenish(existing.ID, pkg.QuotaAmount); errReplenish != nil {
				return fmt.Errorf("replenish package: %w", errReplenish)
			}
		}
		if existing.QuotaMode == store.QuotaModeLifetime && newExpires > 0 {
			if errExtend := db.KeyPackages().ExtendDeadline(existing.ID, newExpires); errExtend != nil {
				return fmt.Errorf("extend package: %w", errExtend)
			}
		}
		return nil
	}

	// Nothing to extend: give the renewal its own package.
	key, errKey := db.Keys().ByID(keyID)
	if errKey != nil {
		return fmt.Errorf("load key for renew: %w", errKey)
	}
	scope := pkg.QuotaScope
	if pkg.WindowHours > 0 && scope == "lifetime" {
		scope = "day"
	}
	spec := Spec{
		QuotaKind: pkg.QuotaKind, QuotaScope: scope, QuotaAmount: pkg.QuotaAmount,
		PlanType: pkg.PlanType, WindowHours: pkg.WindowHours,
		ExpiresAt: newExpires, PackageID: pkg.ID,
	}
	if _, errCreate := db.KeyPackages().Create(packageInputFor(key, spec)); errCreate != nil {
		return fmt.Errorf("attach renewal package: %w", errCreate)
	}
	return nil
}

// topUpGroup replenishes every member window of a group renewal, each by its
// own declared amount, and attaches a fresh group when the key has none.
func topUpGroup(db *store.DB, keyID string, pkg store.Package,
	windows []store.PackageWindow, newExpires int64) error {
	packages, errList := db.KeyPackages().ListByKey(keyID)
	if errList != nil {
		return errList
	}
	byWindow := make(map[int64]store.KeyPackage, len(windows))
	for _, existing := range packages {
		if existing.Status == store.PackageRemoved || existing.Status == store.PackageDisabled {
			continue
		}
		for _, w := range windows {
			if existing.WindowHours == w.WindowHours && existing.PackageID == pkg.ID {
				byWindow[w.WindowHours] = existing
			}
		}
	}
	if len(byWindow) == len(windows) {
		for _, w := range windows {
			existing := byWindow[w.WindowHours]
			if w.TotalAmount == nil {
				continue // unlimited window needs no replenish
			}
			if errReplenish := db.KeyPackages().Replenish(existing.ID, *w.TotalAmount); errReplenish != nil {
				return fmt.Errorf("replenish window %dh: %w", w.WindowHours, errReplenish)
			}
		}
		return nil
	}
	// No matching group on the key: attach a fresh one.
	key, errKey := db.Keys().ByID(keyID)
	if errKey != nil {
		return errKey
	}
	gws := make([]store.GroupWindow, 0, len(windows))
	for _, w := range windows {
		gws = append(gws, store.GroupWindow{
			Dimension: w.Dimension, TotalAmount: w.TotalAmount,
			WindowHours: w.WindowHours, Priority: w.Priority,
		})
	}
	mode := pkg.QuotaMode
	if mode == "" {
		mode = store.QuotaModeRolling
	}
	_, errGroup := db.PackageGroups().CreateGroup(store.CreateGroupInput{
		KeyID: keyID, UserID: key.UserID, PackageID: pkg.ID, Label: pkg.Name,
		QuotaMode: mode, Windows: gws, CreatedBy: "renew"})
	return errGroup
}

func audit(db *store.DB, actor, action, keyID, userID, detail string) {
	_, _ = db.SQL().Exec(
		`INSERT INTO audit_log (user_id, key_id, actor, action, detail, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		nullStr(userID), nullStr(keyID), actor, action, detail, store.Now())
}

func quotaHistory(db *store.DB, keyID, action, beforeJSON, afterJSON, actor string) {
	_, _ = db.SQL().Exec(
		`INSERT INTO key_quota_history (key_id, action, before_json, after_json, actor, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`, keyID, action, beforeJSON, afterJSON, actor, store.Now())
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func jsonUnmarshalList(raw string, dest *[]string) error {
	return json.Unmarshal([]byte(raw), dest)
}

var _ = sql.ErrNoRows
