package main

import (
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"sort"
	"strconv"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/keys"

	_ "modernc.org/sqlite" // tệp này tự mở tệp cũ nên nó tự khai trình điều khiển
)

// importLegacy chép dữ liệu còn giá trị từ tệp của bản cũ sang lược đồ mới.
//
// CHÉP GÌ: tài khoản, key (giữ NGUYÊN băm và bản mã, nên key của khách vẫn gọi
// được), số dư ví gộp thành MỘT dòng sổ cái, danh mục gói, hạn mức đã gắn vào
// key, ràng buộc credential, giá do người vận hành đặt, và cài đặt.
//
// KHÔNG CHÉP: log, sổ cái cũ, bản ghi mức dùng. Chúng là số liệu của một lược
// đồ mà bản mới đã bỏ, và chép chúng sang sẽ dựng lại đúng những con số mâu
// thuẫn mà bản viết lại này sinh ra để loại bỏ.
//
// Cột nào lược đồ mới không có thì bỏ; cột nào lược đồ mới có mà tệp cũ không
// có thì để mặc định.
func importLegacy(args []string) error {
	fs := flag.NewFlagSet("import-legacy", flag.ExitOnError)
	dbPath := fs.String("db", "", "tệp dữ liệu mới")
	from := fs.String("from", "", "tệp dữ liệu cũ")
	if errParse := fs.Parse(args); errParse != nil {
		return errParse
	}
	if *from == "" {
		return errors.New("thiếu --from")
	}
	// Tệp cũ mở ở chế độ CHỈ ĐỌC, cả bằng cờ mở lẫn bằng pragma: nó vẫn đang
	// phục vụ bản đang chạy, và một lần ghi nhầm vào đó là hỏng thật.
	old, errOpen := sql.Open("sqlite",
		"file:"+*from+"?mode=ro&_pragma=query_only(true)&_pragma=busy_timeout(5000)")
	if errOpen != nil {
		return fmt.Errorf("mở tệp cũ: %w", errOpen)
	}
	defer func() { _ = old.Close() }()
	if errPing := old.Ping(); errPing != nil {
		return fmt.Errorf("đọc tệp cũ: %w", errPing)
	}

	db, errNew := openDB(*dbPath)
	if errNew != nil {
		return errNew
	}
	defer func() { _ = db.Close() }()

	counts := map[string]int{}
	notes := make([]string, 0, 4)
	errTx := db.Tx(func(tx *sql.Tx) error {
		users, errUsers := importUsers(old, tx, counts)
		if errUsers != nil {
			return errUsers
		}
		packageIDs, errPackages := importPackages(old, tx, counts)
		if errPackages != nil {
			return errPackages
		}
		if errWindows := importWindows(old, tx, packageIDs, counts); errWindows != nil {
			return errWindows
		}
		keyIDs, errKeys := importKeys(old, tx, users, counts, &notes)
		if errKeys != nil {
			return errKeys
		}
		if errPlans := importKeyPackages(old, tx, keyIDs, users, packageIDs, counts, &notes); errPlans != nil {
			return errPlans
		}
		if errBindings := importBindings(old, tx, keyIDs, counts, &notes); errBindings != nil {
			return errBindings
		}
		if errPricing := importPricing(old, tx, counts); errPricing != nil {
			return errPricing
		}
		if errBase := importPricingBase(old, tx, counts); errBase != nil {
			return errBase
		}
		return importSettings(old, tx, counts)
	})
	if errTx != nil {
		return errTx
	}

	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Printf("%-22s %d hàng\n", name, counts[name])
	}
	for _, note := range notes {
		fmt.Printf("ghi chú: %s\n", note)
	}
	return nil
}

// set là tập mã đã chép được, dùng để bỏ những hàng trỏ vào chỗ không còn.
type set map[string]bool

func importUsers(old *sql.DB, tx *sql.Tx, counts map[string]int) (set, error) {
	rows, errQuery := old.Query(`
		SELECT id, username, COALESCE(password_hash, ''), telegram_id, role, status,
			balance, wallet_mode, credit_limit, referral_code, referred_by,
			failed_logins, COALESCE(locked_until, 0), created_at, COALESCE(last_login_at, 0)
		  FROM users`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc users cũ: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	type upline struct{ user, referrer string }
	uplines := make([]upline, 0, 16)
	balances := make(map[string]int64, 16)
	imported := set{}

	for rows.Next() {
		var (
			id, username, passwordHash, role, status string
			walletMode, referralCode                 string
			telegram, referredBy                     sql.NullString
			balance, creditLimit                     int64
			failedLogins                             int
			lockedUntil, createdAt, lastLoginAt      int64
		)
		if errScan := rows.Scan(&id, &username, &passwordHash, &telegram, &role, &status,
			&balance, &walletMode, &creditLimit, &referralCode, &referredBy,
			&failedLogins, &lockedUntil, &createdAt, &lastLoginAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng users cũ: %w", errScan)
		}
		// telegram_id là chuỗi ở lược đồ cũ và số ở lược đồ mới. Chuỗi không đổi
		// được thành số thì bỏ trống chứ không đoán: một mã Telegram sai còn tệ
		// hơn không có mã nào.
		var telegramID any
		if telegram.Valid {
			if n, errParse := strconv.ParseInt(telegram.String, 10, 64); errParse == nil {
				telegramID = n
			}
		}
		if _, errExec := tx.Exec(`
			INSERT INTO users (id, username, password_hash, telegram_id, role, status,
				balance, wallet_mode, credit_limit, referral_code, referred_by,
				failed_logins, locked_until, created_at, last_login_at)
			VALUES (?,?,?,?,?,?,0,?,?,?,NULL,?,?,?,?)`,
			id, username, passwordHash, telegramID, role, status,
			walletMode, creditLimit, referralCode,
			failedLogins, lockedUntil, createdAt, lastLoginAt); errExec != nil {
			return nil, fmt.Errorf("ghi tài khoản %s: %w", id, errExec)
		}
		imported[id] = true
		if referredBy.Valid && referredBy.String != "" {
			uplines = append(uplines, upline{user: id, referrer: referredBy.String})
		}
		if balance != 0 {
			balances[id] = balance
		}
		counts["users"]++
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt users cũ: %w", errRows)
	}

	// Người giới thiệu nối lại SAU khi mọi tài khoản đã có mặt: khoá ngoại trỏ
	// vào chính bảng này, nên thứ tự đọc của tệp cũ không bảo đảm gì.
	for _, u := range uplines {
		if !imported[u.referrer] {
			continue
		}
		if _, errExec := tx.Exec(
			`UPDATE users SET referred_by = ? WHERE id = ?`, u.referrer, u.user); errExec != nil {
			return nil, fmt.Errorf("nối người giới thiệu của %s: %w", u.user, errExec)
		}
	}

	// Số dư vào bằng MỘT dòng sổ cái lý do 'adjust', qua đúng hàm được phép sửa
	// cột balance. Bất biến "số dư bằng tổng cột delta" giữ nguyên ngay từ hàng
	// đầu tiên của tệp mới.
	for id, balance := range balances {
		if _, errAdjust := account.AdjustBalance(tx, id, balance,
			account.ReasonAdjust, "import-legacy", "import", ""); errAdjust != nil {
			return nil, fmt.Errorf("chuyển số dư của %s: %w", id, errAdjust)
		}
		counts["credit_ledger"]++
	}
	return imported, nil
}

func importPackages(old *sql.DB, tx *sql.Tx, counts map[string]int) (set, error) {
	rows, errQuery := old.Query(`
		SELECT id, name, COALESCE(description, ''), price_credit, duration_days,
			allowed_models, rpm, visible, created_at
		  FROM packages`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc packages cũ: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	imported := set{}
	for rows.Next() {
		var (
			id, name, description, allowedModels string
			priceCredit, durationDays, createdAt int64
			rpm, visible                         int
		)
		if errScan := rows.Scan(&id, &name, &description, &priceCredit, &durationDays,
			&allowedModels, &rpm, &visible, &createdAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng packages cũ: %w", errScan)
		}
		if _, errExec := tx.Exec(`
			INSERT INTO packages (id, name, description, price_credit, duration_days,
				allowed_models, rpm, visible, created_at)
			VALUES (?,?,?,?,?,?,?,?,?)`,
			id, name, description, priceCredit, durationDays,
			allowedModels, rpm, visible, createdAt); errExec != nil {
			return nil, fmt.Errorf("ghi gói %s: %w", id, errExec)
		}
		imported[id] = true
		counts["packages"]++
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt packages cũ: %w", errRows)
	}
	return imported, nil
}

func importWindows(old *sql.DB, tx *sql.Tx, packageIDs set, counts map[string]int) error {
	rows, errQuery := old.Query(`
		SELECT id, package_id, window_hours, dimension, total_amount, priority, created_at
		  FROM package_windows`)
	if errQuery != nil {
		return fmt.Errorf("đọc package_windows cũ: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			id, packageID, dimension string
			windowHours, createdAt   int64
			priority                 int
			totalAmount              sql.NullInt64
		)
		if errScan := rows.Scan(&id, &packageID, &windowHours, &dimension,
			&totalAmount, &priority, &createdAt); errScan != nil {
			return fmt.Errorf("đọc hàng package_windows cũ: %w", errScan)
		}
		if !packageIDs[packageID] {
			continue
		}
		var total any
		if totalAmount.Valid {
			total = totalAmount.Int64
		}
		if _, errExec := tx.Exec(`
			INSERT INTO package_windows (id, package_id, window_hours, dimension,
				total_amount, priority, created_at)
			VALUES (?,?,?,?,?,?,?)`,
			id, packageID, windowHours, dimension, total, priority, createdAt); errExec != nil {
			return fmt.Errorf("ghi dòng hạn mức gói %s: %w", id, errExec)
		}
		counts["package_windows"]++
	}
	if errRows := rows.Err(); errRows != nil {
		return fmt.Errorf("duyệt package_windows cũ: %w", errRows)
	}
	return nil
}

func importKeys(old *sql.DB, tx *sql.Tx, users set, counts map[string]int, notes *[]string) (set, error) {
	rows, errQuery := old.Query(`
		SELECT id, user_id, key_hash, key_cipher, key_nonce, prefix, COALESCE(last4, ''),
			name, status, expires_at, overflow_to_wallet, allowed_models,
			allowed_providers, ip_allowlist, rpm, COALESCE(log_mode, ''),
			created_at, updated_at, COALESCE(last_used_at, 0)
		  FROM keys`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc keys cũ: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	imported := set{}
	exhausted, orphans := 0, 0
	for rows.Next() {
		var (
			id, userID, keyHash, prefix, last4, name, status string
			allowedModels, allowedProviders, ipAllowlist     string
			logMode                                          string
			cipher, nonce                                    []byte
			expiresAt, createdAt, updatedAt, lastUsedAt      int64
			overflow, rpm                                    int
		)
		if errScan := rows.Scan(&id, &userID, &keyHash, &cipher, &nonce, &prefix, &last4,
			&name, &status, &expiresAt, &overflow, &allowedModels, &allowedProviders,
			&ipAllowlist, &rpm, &logMode, &createdAt, &updatedAt, &lastUsedAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng keys cũ: %w", errScan)
		}
		if !users[userID] {
			orphans++
			continue
		}
		// Lược đồ cũ có trạng thái 'exhausted' trên chính hàng key. Lược đồ mới
		// không có: hết hạn mức là điều SUY RA từ các gói gắn vào key, và đóng
		// dấu nó lên hàng key là cách một key nạp thêm hạn mức vẫn nằm chết.
		if status == "exhausted" {
			status = keys.StatusActive
			exhausted++
		}
		if _, errExec := tx.Exec(`
			INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce, prefix, last4,
				name, status, expires_at, overflow_to_wallet, allowed_models,
				allowed_providers, ip_allowlist, rpm, log_mode, created_at, updated_at,
				last_used_at)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, userID, keyHash, cipher, nonce, prefix, last4, name, status,
			expiresAt, overflow, allowedModels, allowedProviders, ipAllowlist,
			rpm, logMode, createdAt, updatedAt, lastUsedAt); errExec != nil {
			return nil, fmt.Errorf("ghi key %s: %w", id, errExec)
		}
		imported[id] = true
		counts["keys"]++
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt keys cũ: %w", errRows)
	}
	if exhausted > 0 {
		*notes = append(*notes, fmt.Sprintf(
			"%d key mang trạng thái cũ 'exhausted' đã chuyển về 'active'; hết hạn mức nay suy từ gói", exhausted))
	}
	if orphans > 0 {
		*notes = append(*notes, fmt.Sprintf("%d key bị bỏ vì chủ key không còn trong bảng users", orphans))
	}
	return imported, nil
}

func importKeyPackages(old *sql.DB, tx *sql.Tx, keyIDs, users, packageIDs set,
	counts map[string]int, notes *[]string) error {
	rows, errQuery := old.Query(`
		SELECT id, key_id, user_id, package_id, quota_mode, dimension, total_amount,
			used_amount, COALESCE(window_hours, 0), COALESCE(cycle_start, 0),
			COALESCE(cycle_end, 0), valid_until, COALESCE(group_id, ''),
			COALESCE(group_priority, priority), status, created_at, updated_at,
			COALESCE(created_by, '')
		  FROM key_packages`)
	if errQuery != nil {
		return fmt.Errorf("đọc key_packages cũ: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	orphans, detached := 0, 0
	for rows.Next() {
		var (
			id, keyID, userID, quotaMode, dimension, groupID, status, createdBy string
			packageID                                                           sql.NullString
			totalAmount, validUntil                                             sql.NullInt64
			usedAmount, windowHours, cycleStart, cycleEnd                       int64
			createdAt, updatedAt                                                int64
			groupPriority                                                       int
		)
		if errScan := rows.Scan(&id, &keyID, &userID, &packageID, &quotaMode, &dimension,
			&totalAmount, &usedAmount, &windowHours, &cycleStart, &cycleEnd, &validUntil,
			&groupID, &groupPriority, &status, &createdAt, &updatedAt, &createdBy); errScan != nil {
			return fmt.Errorf("đọc hàng key_packages cũ: %w", errScan)
		}
		if !keyIDs[keyID] || !users[userID] {
			orphans++
			continue
		}
		// Hàng không có nhóm thành nhóm CỦA RIÊNG NÓ, không gộp chung: các dòng
		// cùng nhóm bị canh theo phép VÀ, nên gộp hai dòng chưa bao giờ định
		// canh lẫn nhau sẽ chặn key bằng một hạn mức chưa ai bán.
		if groupID == "" {
			groupID = id
		}
		// package_id trỏ vào một gói không còn thì bỏ liên kết chứ không bỏ hạn
		// mức: gỡ gói khỏi quầy không phải là cắt hạn mức của người đã mua.
		var linked any
		if packageID.Valid && packageIDs[packageID.String] {
			linked = packageID.String
		} else if packageID.Valid {
			detached++
		}
		var total any
		if totalAmount.Valid {
			total = totalAmount.Int64
		}
		// Lược đồ cũ dùng NULL cho "không có hạn chót", lược đồ mới dùng -1,
		// cùng quy ước với keys.expires_at.
		deadline := int64(-1)
		if validUntil.Valid {
			deadline = validUntil.Int64
		}
		if _, errExec := tx.Exec(`
			INSERT INTO key_packages (id, key_id, user_id, package_id, group_id,
				group_priority, quota_mode, dimension, total_amount, used_amount,
				window_hours, cycle_start, cycle_end, valid_until, status,
				created_at, updated_at, created_by)
			VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			id, keyID, userID, linked, groupID, groupPriority, quotaMode, dimension,
			total, usedAmount, windowHours, cycleStart, cycleEnd, deadline, status,
			createdAt, updatedAt, createdBy); errExec != nil {
			return fmt.Errorf("ghi hạn mức %s: %w", id, errExec)
		}
		// Dòng mở sổ hạn mức.
		//
		// Lược đồ mới giữ một bất biến: hạn mức đã dùng của một gói phải bằng
		// tổng các dòng sổ của gói đó. Chép thẳng used_amount sang mà không mở
		// sổ sẽ phá bất biến ngay từ hàng đầu tiên, và phép kiểm chứng trên máy
		// thật sẽ báo đỏ mãi mãi cho những hàng mang từ bản cũ sang.
		//
		// Dòng này nói đúng sự thật: chừng này hạn mức đã dùng trước khi có sổ,
		// và không ai dựng lại được nó đã đi đâu vì bản cũ không ghi.
		if usedAmount > 0 {
			if _, errLedger := tx.Exec(`
				INSERT INTO quota_ledger (key_package_id, key_id, request_id, action,
					delta, used_after, actor, created_at)
				VALUES (?,?,'','import',?,?,'import-legacy',?)`,
				id, keyID, usedAmount, usedAmount, updatedAt); errLedger != nil {
				return fmt.Errorf("mở sổ hạn mức cho %s: %w", id, errLedger)
			}
		}
		counts["key_packages"]++
	}
	if errRows := rows.Err(); errRows != nil {
		return fmt.Errorf("duyệt key_packages cũ: %w", errRows)
	}
	if orphans > 0 {
		*notes = append(*notes, fmt.Sprintf("%d dòng hạn mức bị bỏ vì key hoặc chủ key không còn", orphans))
	}
	if detached > 0 {
		*notes = append(*notes, fmt.Sprintf("%d dòng hạn mức mất liên kết gói vì gói không còn trong danh mục", detached))
	}
	return nil
}

func importBindings(old *sql.DB, tx *sql.Tx, keyIDs set, counts map[string]int, notes *[]string) error {
	rows, errQuery := old.Query(`
		SELECT key_id, account_ref, share_percent, priority, enabled, created_at
		  FROM key_account_bindings`)
	if errQuery != nil {
		return fmt.Errorf("đọc key_account_bindings cũ: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	orphans := 0
	for rows.Next() {
		var (
			keyID, accountRef               string
			sharePercent, priority, enabled int
			createdAt                       int64
		)
		if errScan := rows.Scan(&keyID, &accountRef, &sharePercent, &priority,
			&enabled, &createdAt); errScan != nil {
			return fmt.Errorf("đọc hàng ràng buộc cũ: %w", errScan)
		}
		if !keyIDs[keyID] {
			orphans++
			continue
		}
		if _, errExec := tx.Exec(`
			INSERT INTO key_account_bindings (key_id, account_ref, share_percent,
				priority, enabled, created_at)
			VALUES (?,?,?,?,?,?)`,
			keyID, accountRef, sharePercent, priority, enabled, createdAt); errExec != nil {
			return fmt.Errorf("ghi ràng buộc của key %s: %w", keyID, errExec)
		}
		counts["key_account_bindings"]++
	}
	if errRows := rows.Err(); errRows != nil {
		return fmt.Errorf("duyệt ràng buộc cũ: %w", errRows)
	}
	if orphans > 0 {
		*notes = append(*notes, fmt.Sprintf("%d ràng buộc credential bị bỏ vì key không còn", orphans))
	}
	return nil
}

func importPricing(old *sql.DB, tx *sql.Tx, counts map[string]int) error {
	rows, errQuery := old.Query(`
		SELECT model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
			cache_read_per_mtok, cache_write_per_mtok, per_call_credit,
			hold_multiplier, updated_at
		  FROM pricing`)
	if errQuery != nil {
		return fmt.Errorf("đọc pricing cũ: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			model                                           string
			input, output, reasoning, cacheRead, cacheWrite float64
			holdMultiplier                                  float64
			perCall                                         sql.NullFloat64
			updatedAt                                       int64
		)
		if errScan := rows.Scan(&model, &input, &output, &reasoning, &cacheRead,
			&cacheWrite, &perCall, &holdMultiplier, &updatedAt); errScan != nil {
			return fmt.Errorf("đọc hàng pricing cũ: %w", errScan)
		}
		var perCallValue any
		if perCall.Valid {
			perCallValue = perCall.Float64
		}
		// origin = 'admin': đây là giá người vận hành đã đặt. Lược đồ cũ không
		// có cột này, và coi chúng là giá mồi sẽ cho phép một lần nạp giá mồi
		// về sau đè lên quyết định của họ.
		if _, errExec := tx.Exec(`
			INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
				cache_read_per_mtok, cache_write_per_mtok, per_call_credit,
				hold_multiplier, origin, updated_at)
			VALUES (?,?,?,?,?,?,?,?,'admin',?)`,
			model, input, output, reasoning, cacheRead, cacheWrite,
			perCallValue, holdMultiplier, updatedAt); errExec != nil {
			return fmt.Errorf("ghi giá %s: %w", model, errExec)
		}
		counts["pricing"]++
	}
	if errRows := rows.Err(); errRows != nil {
		return fmt.Errorf("duyệt pricing cũ: %w", errRows)
	}
	return nil
}

func importSettings(old *sql.DB, tx *sql.Tx, counts map[string]int) error {
	rows, errQuery := old.Query(`SELECT key, value FROM settings`)
	if errQuery != nil {
		return fmt.Errorf("đọc settings cũ: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var key, value string
		if errScan := rows.Scan(&key, &value); errScan != nil {
			return fmt.Errorf("đọc hàng settings cũ: %w", errScan)
		}
		if _, errExec := tx.Exec(`
			INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value); errExec != nil {
			return fmt.Errorf("ghi cài đặt %q: %w", key, errExec)
		}
		counts["settings"]++
	}
	if errRows := rows.Err(); errRows != nil {
		return fmt.Errorf("duyệt settings cũ: %w", errRows)
	}
	return nil
}

// importPricingBase chép bảng giá ĐÃ ĐỒNG BỘ từ các nguồn công khai.
//
// Bản kế hoạch đầu không chép bảng này, vì nó là dữ liệu sinh ra chứ không phải
// dữ liệu chủ, và một vòng đồng bộ sẽ dựng lại nó. Nhưng vòng đồng bộ thuộc bậc
// sau, nên giữa hai bậc thì bảng giá chỉ còn giá mồi và những gì người vận hành
// tự đặt. Đo ngay sau lần chuyển đổi đầu: bảng giá có đúng một hàng, và request
// thật đầu tiên bị từ chối vì model chưa có giá.
//
// Chép nó sang là chép một bản chụp, và bản chụp đó sẽ bị vòng đồng bộ ghi đè
// khi bậc sau tới. Trong lúc chờ, nó là thứ giữ cho hệ phục vụ được.
func importPricingBase(old *sql.DB, tx *sql.Tx, counts map[string]int) error {
	rows, errQuery := old.Query(`
		SELECT source, model, input_per_mtok, output_per_mtok,
			cached_per_mtok, cache_creation_per_mtok, is_publisher, synced_at
		  FROM pricing_base`)
	if errQuery != nil {
		// Tệp cũ không có bảng này là chuyện bình thường, không phải lỗi.
		return nil
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var (
			source, model                  string
			input, output, cached, created sql.NullFloat64
			isPublisher                    int
			syncedAt                       int64
		)
		if errScan := rows.Scan(&source, &model, &input, &output, &cached,
			&created, &isPublisher, &syncedAt); errScan != nil {
			return fmt.Errorf("đọc hàng pricing_base cũ: %w", errScan)
		}
		if _, errExec := tx.Exec(`
			INSERT INTO pricing_base (source, model, input_per_mtok, output_per_mtok,
				cached_per_mtok, cache_creation_per_mtok, is_publisher, synced_at)
			VALUES (?,?,?,?,?,?,?,?)
			ON CONFLICT(source, model) DO NOTHING`,
			source, model, nullFloat(input), nullFloat(output), nullFloat(cached),
			nullFloat(created), isPublisher, syncedAt); errExec != nil {
			return fmt.Errorf("ghi giá đã đồng bộ %s/%s: %w", source, model, errExec)
		}
		counts["pricing_base"]++
	}
	if errRows := rows.Err(); errRows != nil {
		return fmt.Errorf("duyệt pricing_base cũ: %w", errRows)
	}
	return nil
}

// nullFloat giữ nguyên NULL thay vì biến nó thành 0. Nguồn không nêu giá một
// chiều là chuyện khác hẳn với nêu giá bằng 0, và lớp giải giá đọc đúng sự
// khác đó.
func nullFloat(v sql.NullFloat64) any {
	if !v.Valid {
		return nil
	}
	return v.Float64
}
