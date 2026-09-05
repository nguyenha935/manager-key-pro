package store

import (
	"database/sql"
	"fmt"
)

// Quota modes. Mode 1 (lifetime) is bounded by BOTH an allowance and a deadline,
// whichever runs out first, and never renews itself. Mode 2 (rolling) renews on a
// fixed cycle and keeps per-cycle state.
const (
	QuotaModeLifetime = "lifetime"
	QuotaModeRolling  = "rolling"
)

// defaultPackagePriority is the priority a caller gets when it does not ask for
// one. Every package sharing it means the tie-break falls to creation order,
// which is what an admin attaching packages one by one expects.
const defaultPackagePriority = 100

// Quota dimensions.
const (
	DimensionCredit  = "credit"
	DimensionToken   = "token"
	DimensionRequest = "request"
)

// Package statuses. Only 'active' can serve a request; the rest are terminal
// until an admin intervenes, except awaiting_renewal which clears on its own
// when the cycle rolls over.
const (
	PackageActive          = "active"
	PackageExhausted       = "exhausted"
	PackageExpired         = "expired"
	PackageAwaitingRenewal = "awaiting_renewal"
	PackageDisabled        = "disabled"
	PackageRemoved         = "removed"
)

// KeyPackage is one quota package attached to a key. A key may hold several at
// once; they are consumed in priority order.
//
// TotalAmount is nullable in SQL: NULL means unlimited, 0 means block. That
// distinction comes from the 9Router design and must survive round-tripping, so
// it is modelled as a pointer rather than a sentinel int.
type KeyPackage struct {
	ID          string
	KeyID       string
	UserID      string
	PackageID   string // template it came from; empty for ad-hoc
	QuotaMode   string
	Dimension   string
	TotalAmount *int64 // nil = unlimited
	UsedAmount  int64
	WindowHours int64 // rolling only
	CycleStart  int64
	CycleEnd    int64
	NextRenewal int64
	ValidFrom   int64
	ValidUntil  int64 // 0 = no deadline
	Priority    int
	Status      string
	GroupID     string // sub-quota lines of one plan share a group; AND-gated together
	GroupLabel  string
	// GroupPriority orders the plan (group) in the key's fallback chain, lowest
	// first; every member of a group carries the same value. Zero means the row
	// predates v5, and callers fall back to Priority.
	GroupPriority int
	CreatedAt     int64
	UpdatedAt     int64
	CreatedBy     string
}

// IsUnlimited reports whether the package has no ceiling.
func (p KeyPackage) IsUnlimited() bool { return p.TotalAmount == nil }

// IsBlocked reports a package that exists purely to deny (total = 0).
func (p KeyPackage) IsBlocked() bool { return p.TotalAmount != nil && *p.TotalAmount == 0 }

// Remaining returns what is left in the current window. Unlimited packages
// report -1 so callers can distinguish "no ceiling" from "nothing left".
func (p KeyPackage) Remaining() int64 {
	if p.IsUnlimited() {
		return -1
	}
	remaining := *p.TotalAmount - p.UsedAmount
	if remaining < 0 {
		return 0
	}
	return remaining
}

// HasRoom reports whether the package can still serve a request right now. It
// deliberately ignores deadlines and cycles: Eligible applies those.
func (p KeyPackage) HasRoom() bool {
	if p.IsUnlimited() {
		return true
	}
	return p.UsedAmount < *p.TotalAmount
}

// KeyPackagesRepo reads and writes quota packages.
type KeyPackagesRepo struct{ db *DB }

// KeyPackages returns the repository handle.
func (d *DB) KeyPackages() *KeyPackagesRepo { return &KeyPackagesRepo{db: d} }

const keyPackageColumns = `id, key_id, user_id, COALESCE(package_id,''), quota_mode, dimension,
	total_amount, used_amount, COALESCE(window_hours,0), COALESCE(cycle_start,0),
	COALESCE(cycle_end,0), COALESCE(next_renewal,0), COALESCE(valid_from,0),
	COALESCE(valid_until,0), priority, status,
	COALESCE(group_id,''), COALESCE(group_label,''), COALESCE(group_priority,0),
	created_at, updated_at, COALESCE(created_by,'')`

func scanKeyPackage(row interface{ Scan(...any) error }) (KeyPackage, error) {
	var p KeyPackage
	var total sql.NullInt64
	if errScan := row.Scan(&p.ID, &p.KeyID, &p.UserID, &p.PackageID, &p.QuotaMode, &p.Dimension,
		&total, &p.UsedAmount, &p.WindowHours, &p.CycleStart, &p.CycleEnd, &p.NextRenewal,
		&p.ValidFrom, &p.ValidUntil, &p.Priority, &p.Status, &p.GroupID, &p.GroupLabel,
		&p.GroupPriority, &p.CreatedAt, &p.UpdatedAt, &p.CreatedBy); errScan != nil {
		return KeyPackage{}, errScan
	}
	if total.Valid {
		amount := total.Int64
		p.TotalAmount = &amount
	}
	return p, nil
}

// CreateKeyPackageInput describes a package to attach to a key.
type CreateKeyPackageInput struct {
	KeyID       string
	UserID      string
	PackageID   string
	QuotaMode   string
	Dimension   string
	TotalAmount *int64 // nil = unlimited
	WindowHours int64  // required for rolling
	ValidUntil  int64  // 0 = no deadline (lifetime only)
	Priority    int
	GroupID     string // empty = fresh single-member group
	GroupLabel  string
	// GroupPriority orders the plan among the key's other plans; zero falls back
	// to Priority so callers that only know about lines keep working.
	GroupPriority int
	CreatedBy     string
}

// Create attaches a new package to a key. For rolling packages it opens the
// first cycle immediately so the package is usable without a separate renew.
func (r *KeyPackagesRepo) Create(input CreateKeyPackageInput) (KeyPackage, error) {
	if input.QuotaMode != QuotaModeLifetime && input.QuotaMode != QuotaModeRolling {
		return KeyPackage{}, fmt.Errorf("invalid quota_mode %q", input.QuotaMode)
	}
	switch input.Dimension {
	case DimensionCredit, DimensionToken, DimensionRequest:
	default:
		return KeyPackage{}, fmt.Errorf("invalid dimension %q", input.Dimension)
	}
	if input.QuotaMode == QuotaModeRolling && input.WindowHours <= 0 {
		return KeyPackage{}, fmt.Errorf("rolling package needs window_hours > 0")
	}
	if input.Priority <= 0 {
		input.Priority = defaultPackagePriority
	}
	if input.GroupPriority <= 0 {
		input.GroupPriority = input.Priority
	}

	id := newID("kpkg")
	now := Now()

	var (
		windowHours any
		cycleStart  any
		cycleEnd    any
		nextRenewal any
		validFrom   any = now
		validUntil  any
	)
	if input.QuotaMode == QuotaModeRolling {
		end := now + input.WindowHours*3600*1000
		windowHours, cycleStart, cycleEnd, nextRenewal = input.WindowHours, now, end, end
	} else if input.ValidUntil > 0 {
		validUntil = input.ValidUntil
	}

	var total any
	if input.TotalAmount != nil {
		total = *input.TotalAmount
	}

	groupID := input.GroupID
	if groupID == "" {
		// Same convention as the migrateV4 backfill: a package without an
		// explicit group forms a single-member group of its own.
		groupID = "grp-" + id
	}
	if _, errExec := r.db.sql.Exec(`
		INSERT INTO key_packages (id, key_id, user_id, package_id, quota_mode, dimension,
			total_amount, used_amount, window_hours, cycle_start, cycle_end, next_renewal,
			valid_from, valid_until, priority, status, group_id, group_label, group_priority,
			created_at, updated_at, created_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, ?, ?, ?, 'active', ?, ?, ?, ?, ?, ?)`,
		id, input.KeyID, input.UserID, nullIfEmpty(input.PackageID), input.QuotaMode,
		input.Dimension, total, windowHours, cycleStart, cycleEnd, nextRenewal,
		validFrom, validUntil, input.Priority, groupID, nullIfEmpty(input.GroupLabel),
		input.GroupPriority, now, now, nullIfEmpty(input.CreatedBy)); errExec != nil {
		return KeyPackage{}, fmt.Errorf("insert key package: %w", errExec)
	}
	return r.ByID(id)
}

// ByID loads one package.
func (r *KeyPackagesRepo) ByID(id string) (KeyPackage, error) {
	pkg, errScan := scanKeyPackage(r.db.sql.QueryRow(
		`SELECT `+keyPackageColumns+` FROM key_packages WHERE id = ?`, id))
	if errScan != nil {
		if errScan == sql.ErrNoRows {
			return KeyPackage{}, ErrNotFound
		}
		return KeyPackage{}, fmt.Errorf("load key package %s: %w", id, errScan)
	}
	return pkg, nil
}

// keyPackageOwnedClause loại các hàng key_packages trỏ tới một key không còn tồn
// tại.
//
// Vì sao cần dù FK đã có ON DELETE CASCADE: cascade chỉ chạy khi hàng key bị xoá
// QUA một kết nối bật foreign_keys. Đo trên DB thật 2026-09-04 — một hàng
// (kpkg_dmjr22jpse6kdf5c, tạo 21/8) trỏ tới key_qv2bkk7r4uuh3whn đã biến mất,
// audit_log KHÔNG có key.delete cho nó dù 6 lần xoá key khác đều được ghi, tức
// key đó mất NGOÀI đường plugin. PRAGMA foreign_key_check thấy vi phạm; cascade
// thì không, vì nó đã không có cơ hội chạy.
//
// Cạnh sắc thật: hàng đó status='active', và hai truy vấn này lọc theo key_id
// chứ không nối bảng keys — nên nó là một hạn mức CÒN SỐNG của một key không tồn
// tại. Eligible là đường cổng chặn đọc để quyết định request có đi được không.
//
// EXISTS chứ không JOIN: giữ nguyên hình dạng cột (keyPackageColumns) nên
// scanKeyPackage không phải đổi, và SQLite dùng ngay khoá chính của keys.
const keyPackageOwnedClause = `EXISTS (SELECT 1 FROM keys k WHERE k.id = key_packages.key_id)`

// ListByKey returns every package on a key, newest state first in consumption
// order, including removed ones so the UI can show history.
//
// Hàng nào trỏ tới key KHÔNG CÒN TỒN TẠI thì không trả về. Xem
// keyPackageOwnedClause để biết vì sao lọc ở đây thay vì tin vào cascade.
func (r *KeyPackagesRepo) ListByKey(keyID string) ([]KeyPackage, error) {
	rows, errQuery := r.db.sql.Query(`
		SELECT `+keyPackageColumns+` FROM key_packages
		WHERE key_id = ? AND `+keyPackageOwnedClause+`
		ORDER BY priority ASC, COALESCE(valid_until, cycle_end, 9223372036854775807) ASC, created_at ASC`,
		keyID)
	if errQuery != nil {
		return nil, fmt.Errorf("list key packages: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]KeyPackage, 0, 4)
	for rows.Next() {
		pkg, errScan := scanKeyPackage(rows)
		if errScan != nil {
			return nil, fmt.Errorf("scan key package: %w", errScan)
		}
		out = append(out, pkg)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate key packages: %w", errRows)
	}
	return out, nil
}

// Eligible returns the packages that may serve a request right now, in the exact
// order they must be consumed:
//
//	priority ASC, then earliest deadline, then oldest.
//
// Deadline uses valid_until for lifetime packages and cycle_end for rolling ones;
// packages with neither sort last. Callers must run RenewDue first so rolling
// cycles are current — this query does not advance them.
func (r *KeyPackagesRepo) Eligible(keyID string, now int64) ([]KeyPackage, error) {
	rows, errQuery := r.db.sql.Query(`
		SELECT `+keyPackageColumns+` FROM key_packages
		WHERE key_id = ? AND `+keyPackageOwnedClause+`
		  AND status = 'active'
		  AND (total_amount IS NULL OR used_amount < total_amount)
		  AND (quota_mode <> 'lifetime' OR valid_until IS NULL OR valid_until > ?)
		  AND (quota_mode <> 'rolling'  OR cycle_end IS NULL OR cycle_end > ?)
		ORDER BY priority ASC,
			COALESCE(valid_until, cycle_end, 9223372036854775807) ASC,
			created_at ASC`,
		keyID, now, now)
	if errQuery != nil {
		return nil, fmt.Errorf("list eligible packages: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]KeyPackage, 0, 4)
	for rows.Next() {
		pkg, errScan := scanKeyPackage(rows)
		if errScan != nil {
			return nil, fmt.Errorf("scan eligible package: %w", errScan)
		}
		// total_amount = 0 exists to deny, and SQL cannot express that alongside
		// the unlimited case, so filter it here.
		if pkg.IsBlocked() {
			continue
		}
		out = append(out, pkg)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate eligible packages: %w", errRows)
	}
	return out, nil
}

// Consume charges amount against one package atomically and reports how much it
// actually took. It is a convenience wrapper over ConsumeTx for callers that
// are not already inside a transaction; PlaceHold must use ConsumeTx directly
// so the whole multi-window group commits or rolls back as one.
func (r *KeyPackagesRepo) Consume(packageID string, amount int64) (taken int64, err error) {
	errTx := r.db.Tx(func(tx *sql.Tx) error {
		var errConsume error
		taken, errConsume = r.ConsumeTx(tx, packageID, amount)
		return errConsume
	})
	if errTx != nil {
		return 0, errTx
	}
	return taken, nil
}

// ConsumeTx is Consume inside a caller-owned transaction. The guarded UPDATE
// re-checks the ceiling inside the same statement, so two concurrent requests
// can never push used_amount past total_amount — the outer transaction only
// makes the multi-window hold all-or-nothing on top of that guarantee.
func (r *KeyPackagesRepo) ConsumeTx(tx *sql.Tx, packageID string, amount int64) (taken int64, err error) {
	if amount <= 0 {
		return 0, nil
	}
	var total sql.NullInt64
	var used int64
	var status string
	if errRow := tx.QueryRow(
		`SELECT total_amount, used_amount, status FROM key_packages WHERE id = ?`,
		packageID).Scan(&total, &used, &status); errRow != nil {
		if errRow == sql.ErrNoRows {
			return 0, ErrNotFound
		}
		return 0, fmt.Errorf("read package for consume: %w", errRow)
	}
	if status != PackageActive {
		return 0, nil // not active: take nothing, caller moves on
	}

	if !total.Valid { // unlimited: record the spend, no ceiling to check
		if _, errExec := tx.Exec(
			`UPDATE key_packages SET used_amount = used_amount + ?, updated_at = ? WHERE id = ?`,
			amount, Now(), packageID); errExec != nil {
			return 0, fmt.Errorf("consume unlimited package: %w", errExec)
		}
		return amount, nil
	}

	room := total.Int64 - used
	if room <= 0 {
		return 0, nil
	}
	want := amount
	if want > room {
		want = room
	}
	result, errExec := tx.Exec(`
		UPDATE key_packages SET used_amount = used_amount + ?, updated_at = ?
		WHERE id = ? AND used_amount + ? <= total_amount`,
		want, Now(), packageID, want)
	if errExec != nil {
		return 0, fmt.Errorf("consume package: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return 0, fmt.Errorf("consume rows affected: %w", errRows)
	}
	if affected == 0 {
		// Someone else consumed the room between the read and the write.
		return 0, nil
	}
	return want, nil
}

// refundSQL trả lại phần hold không dùng, và MỞ LẠI gói khi chỗ đã có lại.
//
// Vế status là phần thiếu suốt từ đầu. ConsumeTx cắt hold xuống bằng ĐÚNG chỗ
// còn lại (want > room → want = room), nên một request có estimate lớn hơn chỗ
// còn sẽ đẩy used_amount chạm trần, và MarkStates đóng dấu 'exhausted'. Settle
// trả lại phần không dùng — gói còn chỗ thật — nhưng dấu vẫn nằm đó, và Eligible
// lọc status = 'active', nên một gói còn 2180/3000 chết vĩnh viễn: mọi request
// sau đó là 402 quota_exhausted trên một gói chưa dùng hết. Đo trên DB thật
// 2026-09-05: kpkg_4ikxnqx4mmyte333 đứng đúng ở thế đó, và trang key hiện
// "Hết hạn mức" ngay cạnh thanh 27%.
//
// 'exhausted' và 'awaiting_renewal' là trạng thái DẪN XUẤT từ used >= total, nên
// khi vế đó không còn đúng thì bỏ dấu mới là đúng — Replenish và Reset vốn đã làm
// thế. 'disabled', 'removed', 'expired' là quyết định của admin hoặc của hạn chót,
// không bao giờ bị chạm ở đây.
//
// Hạn chót KHÔNG cần kiểm trong câu này: Eligible vẫn lọc valid_until/cycle_end,
// và MarkStates hồi sinh trước rồi mới đóng dấu expired trong cùng một lần chạy,
// nên không có đường nào để một gói quá hạn được phục vụ.
//
// MAX(used_amount - ?, 0) giữ CHECK (used_amount >= 0) an toàn kể cả khi một
// refund về hai lần.
const refundSQL = `
	UPDATE key_packages
	SET used_amount = MAX(used_amount - ?, 0),
		status = CASE
			WHEN status IN ('exhausted','awaiting_renewal')
			 AND total_amount IS NOT NULL
			 AND MAX(used_amount - ?, 0) < total_amount THEN 'active'
			ELSE status END,
		updated_at = ?
	WHERE id = ?`

// RefundTx is Refund inside a caller-owned transaction, so a multi-window
// settle refunds every member window atomically.
func (r *KeyPackagesRepo) RefundTx(tx *sql.Tx, packageID string, amount int64) error {
	if amount <= 0 {
		return nil
	}
	if _, errExec := tx.Exec(refundSQL, amount, amount, Now(), packageID); errExec != nil {
		return fmt.Errorf("refund package: %w", errExec)
	}
	return nil
}

// Refund gives amount back to a package, never below zero, and lifts a dry flag
// the refund just made false. Used when a hold is released or settled for less
// than it reserved.
func (r *KeyPackagesRepo) Refund(packageID string, amount int64) error {
	if amount <= 0 {
		return nil
	}
	if _, errExec := r.db.sql.Exec(refundSQL, amount, amount, Now(), packageID); errExec != nil {
		return fmt.Errorf("refund package: %w", errExec)
	}
	return nil
}

// RenewCAS advances a rolling package to its next cycle, but only if the caller
// still sees the cycle_end it read. The guard is what makes concurrent renewals
// safe: many goroutines may try, exactly one wins, and the losers re-read.
//
// Cycles are anchored to the previous cycle_end rather than to now, so a series
// of windows stays contiguous even if nobody touched the key for a while.
// Returns false when the CAS lost or the package was not due.
func (r *KeyPackagesRepo) RenewCAS(packageID string, expectedCycleEnd int64) (renewed bool, err error) {
	var windowHours sql.NullInt64
	var mode string
	if errRow := r.db.sql.QueryRow(
		`SELECT quota_mode, window_hours FROM key_packages WHERE id = ?`,
		packageID).Scan(&mode, &windowHours); errRow != nil {
		if errRow == sql.ErrNoRows {
			return false, ErrNotFound
		}
		return false, fmt.Errorf("read package for renew: %w", errRow)
	}
	if mode != QuotaModeRolling || !windowHours.Valid || windowHours.Int64 <= 0 {
		return false, nil // lifetime packages never renew themselves
	}

	span := windowHours.Int64 * 3600 * 1000
	newEnd := expectedCycleEnd + span
	result, errExec := r.db.sql.Exec(`
		UPDATE key_packages
		SET cycle_start = ?, cycle_end = ?, next_renewal = ?, used_amount = 0,
			status = CASE WHEN status IN ('exhausted','awaiting_renewal') THEN 'active' ELSE status END,
			updated_at = ?
		WHERE id = ? AND cycle_end = ? AND quota_mode = 'rolling'`,
		expectedCycleEnd, newEnd, newEnd, Now(), packageID, expectedCycleEnd)
	if errExec != nil {
		return false, fmt.Errorf("renew package: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return false, fmt.Errorf("renew rows affected: %w", errRows)
	}
	return affected == 1, nil
}

// RenewDue advances every rolling package on a key whose cycle has ended. A
// cycle that lapsed several windows ago is advanced repeatedly until it covers
// now, so a dormant key does not come back with a stale window.
func (r *KeyPackagesRepo) RenewDue(keyID string, now int64) error {
	rows, errQuery := r.db.sql.Query(`
		SELECT id, COALESCE(cycle_end,0) FROM key_packages
		WHERE key_id = ? AND quota_mode = 'rolling'
		  AND status IN ('active','exhausted','awaiting_renewal')
		  AND cycle_end IS NOT NULL AND cycle_end <= ?`, keyID, now)
	if errQuery != nil {
		return fmt.Errorf("list due packages: %w", errQuery)
	}
	type due struct {
		id       string
		cycleEnd int64
	}
	pending := make([]due, 0, 4)
	for rows.Next() {
		var d due
		if errScan := rows.Scan(&d.id, &d.cycleEnd); errScan != nil {
			_ = rows.Close()
			return fmt.Errorf("scan due package: %w", errScan)
		}
		pending = append(pending, d)
	}
	if errRows := rows.Err(); errRows != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate due packages: %w", errRows)
	}
	if errClose := rows.Close(); errClose != nil {
		return fmt.Errorf("close due packages: %w", errClose)
	}

	for _, d := range pending {
		cycleEnd := d.cycleEnd
		// Bound the catch-up loop: a package idle for years must not spin here.
		for i := 0; i < maxRenewCatchUp && cycleEnd > 0 && cycleEnd <= now; i++ {
			renewed, errRenew := r.RenewCAS(d.id, cycleEnd)
			if errRenew != nil {
				return errRenew
			}
			if !renewed {
				break // lost the race or not rolling; whoever won moved it forward
			}
			pkg, errLoad := r.ByID(d.id)
			if errLoad != nil {
				return errLoad
			}
			cycleEnd = pkg.CycleEnd
		}
	}
	return nil
}

// maxRenewCatchUp caps how many windows a single RenewDue call will advance. At
// the 5h preset this covers a package left untouched for two months.
const maxRenewCatchUp = 300

// MarkStates recomputes the derived status of every package on a key: a lifetime
// package past its deadline becomes expired, a drained one exhausted, and a
// drained rolling one waits for its renewal. It never revives a package an admin
// disabled or removed, and never resurrects quota on its own.
func (r *KeyPackagesRepo) MarkStates(keyID string, now int64) error {
	stmts := []struct {
		query string
		args  []any
	}{
		{
			// Chỗ đã có lại thì bỏ dấu cạn. Chạy ĐẦU TIÊN có chủ ý: hai câu dưới
			// xét lại ngay hàng vừa hồi sinh trong cùng một lần chạy, nên một gói
			// quá hạn chót ra khỏi hàm này là 'expired', không phải 'active'.
			//
			// Câu này cũng là đường TỰ CHỮA cho những hàng đã mắc từ trước: refund
			// cũ không mở dấu, nên trước bản này chúng nằm 'exhausted' vĩnh viễn dù
			// còn chỗ. Lần đầu mở trang key là chúng sống lại, không cần sửa tay DB.
			`UPDATE key_packages SET status = 'active', updated_at = ?
			 WHERE key_id = ? AND status IN ('exhausted','awaiting_renewal')
			   AND total_amount IS NOT NULL AND used_amount < total_amount`,
			[]any{now, keyID},
		},
		{
			// Deadline passed: expired, regardless of remaining allowance.
			`UPDATE key_packages SET status = 'expired', updated_at = ?
			 WHERE key_id = ? AND quota_mode = 'lifetime' AND status = 'active'
			   AND valid_until IS NOT NULL AND valid_until <= ?`,
			[]any{now, keyID, now},
		},
		{
			// Allowance gone on a lifetime package: exhausted until an admin acts.
			`UPDATE key_packages SET status = 'exhausted', updated_at = ?
			 WHERE key_id = ? AND quota_mode = 'lifetime' AND status = 'active'
			   AND total_amount IS NOT NULL AND used_amount >= total_amount`,
			[]any{now, keyID},
		},
		{
			// Allowance gone mid-cycle: wait for the cycle to roll over. The cycle
			// is NOT opened early just because the package ran dry.
			`UPDATE key_packages SET status = 'awaiting_renewal', updated_at = ?
			 WHERE key_id = ? AND quota_mode = 'rolling' AND status = 'active'
			   AND total_amount IS NOT NULL AND used_amount >= total_amount`,
			[]any{now, keyID},
		},
	}
	for _, s := range stmts {
		if _, errExec := r.db.sql.Exec(s.query, s.args...); errExec != nil {
			return fmt.Errorf("mark package states: %w", errExec)
		}
	}
	return nil
}

// Replenish adds allowance to a package and reactivates it if it was exhausted.
// This is the admin recovery path for Mode 1, which never recovers on its own.
func (r *KeyPackagesRepo) Replenish(packageID string, extra int64) error {
	if extra <= 0 {
		return fmt.Errorf("replenish amount must be positive, got %d", extra)
	}
	result, errExec := r.db.sql.Exec(`
		UPDATE key_packages
		SET total_amount = COALESCE(total_amount, 0) + ?,
			status = CASE WHEN status IN ('exhausted','awaiting_renewal') THEN 'active' ELSE status END,
			updated_at = ?
		WHERE id = ? AND total_amount IS NOT NULL`, extra, Now(), packageID)
	if errExec != nil {
		return fmt.Errorf("replenish package: %w", errExec)
	}
	return requireOneRow(result)
}

// Reset zeroes the used amount, reactivating an exhausted package. Deadlines are
// untouched: an expired package stays expired until its window is extended.
func (r *KeyPackagesRepo) Reset(packageID string) error {
	result, errExec := r.db.sql.Exec(`
		UPDATE key_packages
		SET used_amount = 0,
			status = CASE WHEN status IN ('exhausted','awaiting_renewal') THEN 'active' ELSE status END,
			updated_at = ?
		WHERE id = ?`, Now(), packageID)
	if errExec != nil {
		return fmt.Errorf("reset package: %w", errExec)
	}
	return requireOneRow(result)
}

// SetStatus forces a status, used by admin disable/remove. Removal keeps the row
// so history and attribution survive.
func (r *KeyPackagesRepo) SetStatus(packageID string, status string) error {
	switch status {
	case PackageActive, PackageExhausted, PackageExpired, PackageAwaitingRenewal,
		PackageDisabled, PackageRemoved:
	default:
		return fmt.Errorf("invalid package status %q", status)
	}
	result, errExec := r.db.sql.Exec(
		`UPDATE key_packages SET status = ?, updated_at = ? WHERE id = ?`,
		status, Now(), packageID)
	if errExec != nil {
		return fmt.Errorf("set package status: %w", errExec)
	}
	return requireOneRow(result)
}

// SetPriority changes consumption order.
func (r *KeyPackagesRepo) SetPriority(packageID string, priority int) error {
	if priority <= 0 {
		return fmt.Errorf("priority must be positive, got %d", priority)
	}
	result, errExec := r.db.sql.Exec(
		`UPDATE key_packages SET priority = ?, updated_at = ? WHERE id = ?`,
		priority, Now(), packageID)
	if errExec != nil {
		return fmt.Errorf("set package priority: %w", errExec)
	}
	return requireOneRow(result)
}

// SetGroupPriority reorders one plan in the key's fallback chain. Every member
// of the group is written, because the group's priority is stored per member row
// (v5 added the column additively rather than a groups table), and a group whose
// members disagreed would sort unpredictably. One transaction, so a partial
// reorder is never visible.
//
// keyID is required: group IDs are unique in practice but the chain is per key,
// and scoping the UPDATE keeps a wrong group ID from touching another key's rows.
func (r *KeyPackagesRepo) SetGroupPriority(keyID, groupID string, priority int) error {
	if priority <= 0 {
		return fmt.Errorf("priority must be positive, got %d", priority)
	}
	if keyID == "" || groupID == "" {
		return fmt.Errorf("set group priority: key_id and group_id are required")
	}
	tx, errTx := r.db.sql.Begin()
	if errTx != nil {
		return fmt.Errorf("set group priority: begin: %w", errTx)
	}
	defer func() { _ = tx.Rollback() }()

	result, errExec := tx.Exec(`
		UPDATE key_packages
		SET group_priority = ?, updated_at = ?
		WHERE key_id = ? AND group_id = ? AND status NOT IN ('removed')`,
		priority, Now(), keyID, groupID)
	if errExec != nil {
		return fmt.Errorf("set group priority: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return fmt.Errorf("set group priority: rows affected: %w", errRows)
	}
	if affected == 0 {
		return ErrNotFound
	}
	if errCommit := tx.Commit(); errCommit != nil {
		return fmt.Errorf("set group priority: commit: %w", errCommit)
	}
	return nil
}

// ExtendDeadline pushes a lifetime package's valid_until out and clears an
// expired status when the new deadline is in the future.
func (r *KeyPackagesRepo) ExtendDeadline(packageID string, validUntil int64) error {
	result, errExec := r.db.sql.Exec(`
		UPDATE key_packages
		SET valid_until = ?,
			status = CASE WHEN status = 'expired' AND ? > ? THEN 'active' ELSE status END,
			updated_at = ?
		WHERE id = ? AND quota_mode = 'lifetime'`,
		nullIfZero(validUntil), validUntil, Now(), Now(), packageID)
	if errExec != nil {
		return fmt.Errorf("extend package deadline: %w", errExec)
	}
	return requireOneRow(result)
}

// TransferOwner repoints every package on a key at a new owner. Historical usage
// rows keep their original user snapshot on purpose.
func (r *KeyPackagesRepo) TransferOwner(keyID, newUserID string) error {
	if _, errExec := r.db.sql.Exec(
		`UPDATE key_packages SET user_id = ?, updated_at = ? WHERE key_id = ?`,
		newUserID, Now(), keyID); errExec != nil {
		return fmt.Errorf("transfer package owner: %w", errExec)
	}
	return nil
}
