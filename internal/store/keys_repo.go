package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Key mirrors one row of the keys table. Quota lives on the key, not the user.
type Key struct {
	ID               string
	UserID           string
	KeyHash          string
	KeyCipher        []byte
	KeyNonce         []byte
	Prefix           string
	Last4            string
	Name             string
	Status           string
	QuotaKind        string
	QuotaScope       string
	QuotaAmount      int64
	QuotaUsed        int64
	PeriodStart      int64
	PeriodEnd        int64
	PlanType         string
	WindowHours      int64
	ExpiresAt        int64
	OverflowToWallet bool
	PackageID        string
	AllowedModels    []string
	AllowedProviders []string
	IPAllowlist      []string
	RPM              int
	LogMode          string
	CreatedAt        int64
	UpdatedAt        int64
	LastUsedAt       int64
}

// IsActive reports whether the key can authenticate and spend.
func (k Key) IsActive() bool { return k.Status == "active" }

// PricingOverrides từng là một field ở đây, đọc cột keys.pricing_overrides. Cột
// ấy CHƯA BAO GIỜ được ghi bởi bất cứ đường nào — đo trên DB thật 2026-09-05: cả
// 3 key đều NULL — và không tầng tính giá nào đọc nó (giá riêng của key đi qua
// price_multipliers, xem pricing.EffectiveMultiplier). Giữ một field luôn rỗng
// nhưng có tên nghe như "giá riêng của key" chỉ tạo ra một câu trả lời sai cho
// người đọc code sau này. Cột vẫn nằm trong DB: xoá cột trong SQLite phải dựng lại
// bảng, và không có lợi ích nào xứng với rủi ro đó.

// Quota accessors used to live here (HasQuota, QuotaRemaining). They read the
// frozen quota_kind/quota_amount/quota_used columns, which nothing enforces any
// more — see store.KeyPackage for the live model. They are gone rather than kept
// as deprecated helpers precisely because they would still compile and still look
// authoritative.

// KeysRepo reads and writes key rows.
type KeysRepo struct{ db *DB }

// Keys returns the key repository.
func (d *DB) Keys() *KeysRepo { return &KeysRepo{db: d} }

const keyColumns = `id, user_id, key_hash, key_cipher, key_nonce, prefix, COALESCE(last4,''), name, status,
	quota_kind, quota_scope, quota_amount, quota_used,
	COALESCE(period_start,0), COALESCE(period_end,0), plan_type, COALESCE(window_hours,0), expires_at, overflow_to_wallet,
	COALESCE(package_id,''), COALESCE(allowed_models,'[]'), COALESCE(allowed_providers,'[]'),
	COALESCE(ip_allowlist,'[]'), rpm, COALESCE(log_mode,''),
	created_at, updated_at, COALESCE(last_used_at,0)`

func scanKey(row interface{ Scan(...any) error }) (Key, error) {
	var k Key
	var allowedModelsJSON, allowedProvidersJSON, ipAllowlistJSON string
	var overflow int
	errScan := row.Scan(&k.ID, &k.UserID, &k.KeyHash, &k.KeyCipher, &k.KeyNonce, &k.Prefix, &k.Last4, &k.Name, &k.Status,
		&k.QuotaKind, &k.QuotaScope, &k.QuotaAmount, &k.QuotaUsed,
		&k.PeriodStart, &k.PeriodEnd, &k.PlanType, &k.WindowHours, &k.ExpiresAt, &overflow,
		&k.PackageID, &allowedModelsJSON, &allowedProvidersJSON,
		&ipAllowlistJSON, &k.RPM, &k.LogMode,
		&k.CreatedAt, &k.UpdatedAt, &k.LastUsedAt)
	if errors.Is(errScan, sql.ErrNoRows) {
		return Key{}, ErrNotFound
	}
	if errScan != nil {
		return Key{}, fmt.Errorf("scan key: %w", errScan)
	}
	k.OverflowToWallet = overflow != 0
	k.AllowedModels = decodeJSONList(allowedModelsJSON)
	k.AllowedProviders = decodeJSONList(allowedProvidersJSON)
	k.IPAllowlist = decodeJSONList(ipAllowlistJSON)
	return k, nil
}

// CreateKeyInput bundles the parameters for creating a key.
type CreateKeyInput struct {
	UserID           string
	KeyHash          string
	KeyCipher        []byte
	KeyNonce         []byte
	Prefix           string
	Last4            string // display suffix for the masked form; never the key
	Name             string
	QuotaKind        string
	QuotaScope       string
	QuotaAmount      int64
	PlanType         string // lifetime | windowed
	WindowHours      int64  // >0 overrides scope length (5h / 10d presets); 0 = scope default
	ExpiresAt        int64  // -1 = never
	PackageID        string // empty when admin-created without a package
	AllowedModels    []string
	AllowedProviders []string
	IPAllowlist      []string
	RPM              int
}

// Create inserts a key with the supplied quota and cipher. The caller must hash
// and encrypt the plaintext key before calling this.
func (r *KeysRepo) Create(input CreateKeyInput) (Key, error) {
	if input.Name == "" {
		input.Name = "Unnamed key"
	}
	if input.QuotaKind == "" {
		input.QuotaKind = "credit"
	}
	if input.QuotaScope == "" {
		input.QuotaScope = "lifetime"
	}
	if input.RPM <= 0 {
		input.RPM = 60
	}
	id := newID("key")
	now := Now()
	_, errExec := r.db.sql.Exec(`
		INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce, prefix, last4, name, status,
			quota_kind, quota_scope, quota_amount, quota_used, plan_type, window_hours, expires_at, overflow_to_wallet,
			package_id, allowed_models, allowed_providers, ip_allowlist, rpm,
			created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'active',
			?, ?, ?, 0, ?, ?, ?, 0,
			?, ?, ?, ?, ?,
			?, ?)`,
		id, input.UserID, input.KeyHash, input.KeyCipher, input.KeyNonce, input.Prefix,
		nullIfEmpty(input.Last4), input.Name,
		input.QuotaKind, input.QuotaScope, input.QuotaAmount,
		derivePlanType(input.PlanType, input.QuotaScope), nullWindowHours(input.WindowHours), input.ExpiresAt,
		nullIfEmpty(input.PackageID), encodeJSONList(input.AllowedModels),
		encodeJSONList(input.AllowedProviders), encodeJSONList(input.IPAllowlist), input.RPM,
		now, now)
	if errExec != nil {
		if isUniqueViolation(errExec) {
			return Key{}, ErrDuplicate
		}
		return Key{}, fmt.Errorf("insert key: %w", errExec)
	}
	return r.ByID(id)
}

// ByID loads one key.
func (r *KeysRepo) ByID(id string) (Key, error) {
	return scanKey(r.db.sql.QueryRow(`SELECT `+keyColumns+` FROM keys WHERE id = ?`, id))
}

// ByHash loads a key for authentication. The hash is sha256(plaintext key).
func (r *KeysRepo) ByHash(keyHash string) (Key, error) {
	return scanKey(r.db.sql.QueryRow(`SELECT `+keyColumns+` FROM keys WHERE key_hash = ?`, keyHash))
}

// ListByUser returns all keys owned by the user, newest first.
func (r *KeysRepo) ListByUser(userID string, limit int) ([]Key, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, errQuery := r.db.sql.Query(
		`SELECT `+keyColumns+` FROM keys WHERE user_id = ? ORDER BY created_at DESC LIMIT ?`,
		userID, limit)
	if errQuery != nil {
		return nil, fmt.Errorf("query keys: %w", errQuery)
	}
	defer rows.Close()
	var keys []Key
	for rows.Next() {
		k, errScan := scanKey(rows)
		if errScan != nil {
			return nil, errScan
		}
		keys = append(keys, k)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate keys: %w", errRows)
	}
	return keys, nil
}

// List returns the newest keys across every owner, for the admin key list.
//
// Vì sao có hàm này thay vì SQL thô trong handler: handler cũ tự SELECT 19 cột
// rồi trả nguyên si ra JSON, trong đó 8 cột là quota ĐÓNG BĂNG (quota_kind,
// quota_scope, quota_amount, quota_used, plan_type, window_hours, period_start,
// period_end) — không đường nào đọc chúng để chặn request nữa. Trang key vì thế
// không có cách nào hiện hạn mức thật. Trả về store.Key để handler dựng
// keyview.Key, đúng hình dạng trang người dùng đang dùng.
func (r *KeysRepo) List(limit int) ([]Key, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, errQuery := r.db.sql.Query(
		`SELECT `+keyColumns+` FROM keys ORDER BY created_at DESC LIMIT ?`, limit)
	if errQuery != nil {
		return nil, fmt.Errorf("query keys: %w", errQuery)
	}
	defer rows.Close()
	keys := make([]Key, 0, 16)
	for rows.Next() {
		k, errScan := scanKey(rows)
		if errScan != nil {
			return nil, errScan
		}
		keys = append(keys, k)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate keys: %w", errRows)
	}
	return keys, nil
}

// KeyStatus* là toàn bộ trạng thái admin được đặt cho một key.
//
// Chỉ ba giá trị, vì đó là ba việc khác nhau thật:
//
//	active   — dùng bình thường
//	disabled — TẠM tắt, bật lại được, không mất gì
//	banned   — thu hồi vĩnh viễn, giữ lại key và log để còn đối chiếu
//
// Tên trạng thái thu hồi là 'banned' chứ không phải 'revoked' vì CHECK của bảng
// keys chỉ nhận active|disabled|banned|expired|exhausted; keyview đã dịch sẵn cả
// ba giá trị admin đặt được (disabled → "Tạm ngưng", banned → "Đã thu hồi"), và
// cổng admission chặn mọi trạng thái khác 'active' bằng Key.IsActive.
//
// expired và exhausted KHÔNG có ở đây: chúng là kết luận suy ra từ hạn dùng và
// hạn mức, không phải quyết định của admin.
const (
	KeyStatusActive   = "active"
	KeyStatusDisabled = "disabled"
	KeyStatusBanned   = "banned"
)

// SetStatus bật, tạm tắt hoặc thu hồi một key.
//
// Danh sách được kiểm ở ĐÂY chứ không chỉ ở tầng HTTP: câu UPDATE trần nhận mọi
// chuỗi, nên một lỗi chính tả ("Disabled", "revoke") vẫn ghi được vào DB, và vì
// IsActive so đúng chữ 'active' thì key ấy bị chặn im lặng bằng một trạng thái
// không màn hình nào dịch nổi.
func (r *KeysRepo) SetStatus(keyID, status string) error {
	status = strings.TrimSpace(status)
	switch status {
	case KeyStatusActive, KeyStatusDisabled, KeyStatusBanned:
	default:
		return fmt.Errorf("trạng thái key không hợp lệ: %q (chỉ active|disabled|banned)", status)
	}
	result, errExec := r.db.sql.Exec(`UPDATE keys SET status = ?, updated_at = ? WHERE id = ?`, status, Now(), keyID)
	if errExec != nil {
		return fmt.Errorf("set status: %w", errExec)
	}
	return requireOneRow(result)
}

// ConsumeQuota and ResetPeriod were removed with the same reasoning. ConsumeQuota
// was a bare UPDATE with no ceiling check (its own doc said "callers must check
// HasQuota first"), which is how a live key reached quota_used=509 against a limit
// of 500. ResetPeriod had no guard on the period it was replacing, so two
// concurrent resets both zeroed the counter and handed out free quota.
// KeyPackagesRepo.Consume and RenewCAS replace them, each with the guard the old
// pair lacked.

// SetOverflow controls whether spending beyond the key's quota flows to the wallet.
func (r *KeysRepo) SetOverflow(keyID string, enabled bool) error {
	val := 0
	if enabled {
		val = 1
	}
	result, errExec := r.db.sql.Exec(`UPDATE keys SET overflow_to_wallet = ?, updated_at = ? WHERE id = ?`, val, Now(), keyID)
	if errExec != nil {
		return fmt.Errorf("set overflow: %w", errExec)
	}
	return requireOneRow(result)
}

// SetLogMode pins a key's logging mode, overriding the global setting.
func (r *KeysRepo) SetLogMode(keyID, mode string) error {
	mode = strings.TrimSpace(mode)
	if mode != "" && mode != "full" && mode != "standard" && mode != "error_only" {
		return errors.New("invalid log mode")
	}
	result, errExec := r.db.sql.Exec(`UPDATE keys SET log_mode = ?, updated_at = ? WHERE id = ?`, nullIfEmpty(mode), Now(), keyID)
	if errExec != nil {
		return fmt.Errorf("set log mode: %w", errExec)
	}
	return requireOneRow(result)
}

// Rename changes a key's display name.
func (r *KeysRepo) Rename(keyID, name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Unnamed key"
	}
	result, errExec := r.db.sql.Exec(`UPDATE keys SET name = ?, updated_at = ? WHERE id = ?`, name, Now(), keyID)
	if errExec != nil {
		return fmt.Errorf("rename key: %w", errExec)
	}
	return requireOneRow(result)
}

// Delete removes a key permanently. Usage records remain for audit.
//
// DEPRECATED for callers: orders.key_id REFERENCES keys(id) KHÔNG có ON DELETE
// hành vi gì (schema.sql-comment ghi "key created, or key renewed" — định giữ
// đơn làm lịch sử) nên SQLite mặc định RESTRICT và Delete này nổ FOREIGN KEY
// constraint trên MỌI key từng có đơn hàng. Đo trên DB thật 2026-09-04: đúng 2
// key có đơn là 2 key admin không xoá được từ 19/8. Dùng DeleteWithOrderHistory.
func (r *KeysRepo) Delete(keyID string) error {
	result, errExec := r.db.sql.Exec(`DELETE FROM keys WHERE id = ?`, keyID)
	if errExec != nil {
		return fmt.Errorf("delete key: %w", errExec)
	}
	return requireOneRow(result)
}

// DeleteWithOrderHistory xoá key NHƯNG GIỮ LẠI đơn hàng đã trả tiền, trong
// MỘT transaction.
//
// Vì sao phải có phương thức riêng thay vì sửa Delete: orders.key_id là FK trần
// (không cascade, không SET NULL) — schema muốn đơn sống lâu hơn key để tính
// doanh thu, nhưng không khai hành vi cho FK nên SQLite RESTRICT, và xóa key
// từng có đơn là phạm rào. Ngắt liên kết TRƯỚC khi xoá key, cùng transaction,
// là cách duy nhất giữ được cả hai ý định đó.
//
// Đã chứng minh trên bản copy DB thật 2026-09-04: chỉ orders chặn; key_packages
// và reservations đều ON DELETE CASCADE nên tự theo; đơn vẫn nguyên, key_id
// thành NULL. usage_records/request_logs không có FK tới keys nên lịch sử gọi
// của key vẫn nguyên (chỉ còn key_id dạng chuỗi).
func (r *KeysRepo) DeleteWithOrderHistory(keyID string) error {
	tx, errBegin := r.db.sql.Begin()
	if errBegin != nil {
		return fmt.Errorf("begin delete key: %w", errBegin)
	}
	defer func() { _ = tx.Rollback() }()

	if _, errNull := tx.Exec(
		`UPDATE orders SET key_id = NULL WHERE key_id = ?`, keyID); errNull != nil {
		return fmt.Errorf("detach key from orders: %w", errNull)
	}
	result, errExec := tx.Exec(`DELETE FROM keys WHERE id = ?`, keyID)
	if errExec != nil {
		return fmt.Errorf("delete key: %w", errExec)
	}
	if affected, errRows := result.RowsAffected(); errRows == nil && affected == 0 {
		return ErrNotFound
	}
	if errCommit := tx.Commit(); errCommit != nil {
		return fmt.Errorf("commit delete key: %w", errCommit)
	}
	return nil
}

// derivePlanType falls back to deriving the plan form from the scope when the
// caller did not set it explicitly.
func derivePlanType(planType, scope string) string {
	if planType == "windowed" || planType == "lifetime" {
		return planType
	}
	switch scope {
	case "hour", "day", "week", "month":
		return "windowed"
	default:
		return "lifetime"
	}
}

// nullWindowHours stores NULL for 0 so custom windows read clearly in SQL.
func nullWindowHours(h int64) any {
	if h <= 0 {
		return nil
	}
	return h
}

// SetAccess updates the provider and IP allowlists in one call.
func (r *KeysRepo) SetAccess(keyID string, providers, ips []string) error {
	result, errExec := r.db.sql.Exec(
		`UPDATE keys SET allowed_providers = ?, ip_allowlist = ?, updated_at = ? WHERE id = ?`,
		encodeJSONList(providers), encodeJSONList(ips), Now(), keyID)
	if errExec != nil {
		return fmt.Errorf("set access: %w", errExec)
	}
	return requireOneRow(result)
}

// SetModels và SetRPM đã bị XOÁ cùng lúc với việc mgmtUpdateKey chuyển sang
// UpdateFields: chúng không còn người gọi nào, và mỗi cái là một câu UPDATE tự
// commit — đúng loại hàm mà lần sau ai đó sẽ gọi thêm vào giữa một chuỗi ghi và
// dựng lại nguyên vẹn cái lỗi vừa vá (đổi được nửa số cột rồi báo lỗi).

// Transfer moves a key to another user (admin action, audited by the caller).
// SetExpiry changes when the key itself stops working. This is the key's
// lifetime, separate from any package deadline: -1 means never expire.
func (r *KeysRepo) SetExpiry(keyID string, expiresAt int64) error {
	result, errExec := r.db.sql.Exec(
		`UPDATE keys SET expires_at = ?, updated_at = ? WHERE id = ?`,
		expiresAt, Now(), keyID)
	if errExec != nil {
		return fmt.Errorf("set expiry: %w", errExec)
	}
	return requireOneRow(result)
}

// UpdateFields ghi nhiều cột của một key trong MỘT câu lệnh, trong MỘT transaction.
//
// Bản trước ở mgmt_extra.go gọi TÁM phương thức Set* nối nhau, mỗi cái một câu
// UPDATE đã commit riêng: Rename, Transfer, SetExpiry, SetModels, SetAccess,
// SetRPM, SetLogMode, SetOverflow. Chỉ cần một cái giữa chuỗi trả lỗi — SetLogMode
// từ chối mode lạ là đường có thật — là admin nhận "lỗi" trong khi các cột phía
// trước ĐÃ đổi. Không có cách nào nhìn vào form mà biết đã đổi được đến đâu.
//
// cols phải là tên cột do người gọi chốt cứng, không lấy từ input người dùng.
// Cùng khuôn với UsersRepo.UpdateFields, cùng một lý do.
func (r *KeysRepo) UpdateFields(keyID string, cols []string, vals []any) error {
	if len(cols) == 0 {
		return nil
	}
	if len(cols) != len(vals) {
		return fmt.Errorf("số cột (%d) khác số giá trị (%d)", len(cols), len(vals))
	}
	set := ""
	for i, col := range cols {
		if i > 0 {
			set += ", "
		}
		set += col + " = ?"
	}
	set += ", updated_at = ?"
	args := append(append([]any{}, vals...), Now(), keyID)
	return r.db.Tx(func(tx *sql.Tx) error {
		result, errExec := tx.Exec(`UPDATE keys SET `+set+` WHERE id = ?`, args...)
		if errExec != nil {
			return fmt.Errorf("cập nhật key: %w", errExec)
		}
		return requireOneRow(result)
	})
}

// TransferWithPackages chuyển key sang user khác VÀ dời chủ của các gói hạn mức
// trong cùng một transaction.
//
// Hai câu này không được rời nhau: key_packages giữ một bản chụp user_id để tính
// tiền, nên nếu câu thứ hai hỏng thì key thuộc người mới mà gói vẫn ghi người cũ,
// và mọi lượt trừ tiền sau đó trừ vào ví sai người. Bản trước gọi Keys().Transfer
// rồi KeyPackages().TransferOwner như hai lần commit độc lập.
//
// usage_records CỐ Ý không đổi: chúng là lịch sử đã thu tiền của chủ cũ.
func (r *KeysRepo) TransferWithPackages(keyID, userID string) error {
	return r.db.Tx(func(tx *sql.Tx) error {
		result, errKey := tx.Exec(
			`UPDATE keys SET user_id = ?, updated_at = ? WHERE id = ?`, userID, Now(), keyID)
		if errKey != nil {
			return fmt.Errorf("chuyển key: %w", errKey)
		}
		if errRow := requireOneRow(result); errRow != nil {
			return errRow
		}
		if _, errPkg := tx.Exec(
			`UPDATE key_packages SET user_id = ?, updated_at = ? WHERE key_id = ?`,
			userID, Now(), keyID); errPkg != nil {
			return fmt.Errorf("dời chủ gói của key: %w", errPkg)
		}
		return nil
	})
}

// Transfer trần cũng đã bị xoá: nó đổi keys.user_id mà KHÔNG kéo key_packages
// theo, nên mọi người gọi đều phải nhớ gọi thêm một câu thứ hai — và nếu quên,
// hoặc câu thứ hai hỏng, thì key thuộc người mới trong khi gói vẫn ghi người cũ và
// tiền bị trừ sai ví. TransferWithPackages làm cả hai trong một transaction.
