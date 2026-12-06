package store

import (
	"context"
	"database/sql"
	"fmt"
)

// upgradeV1ToV2 dựng lại sáu bảng để hàng log TỰ ĐỦ và để key, người dùng xoá
// được theo ý người vận hành.
//
// Hai thay đổi, và chúng là một cặp:
//
//  1. requests thôi tham chiếu keys và users bằng khoá ngoại, và mang thêm bản
//     chụp tên key, đuôi key, tên người dùng, nhãn và địa chỉ credential, nhà
//     cung cấp — ghi NGAY lúc request được ghi. Một dòng log đọc được mà không
//     cần bảng sống nào còn hàng: xoá credential ở máy chủ, xoá key, xoá người
//     dùng, dòng log vẫn nói đúng những gì đã xảy ra.
//  2. Vì log đã tự đủ, mọi ràng buộc "chặn xoá vì còn lịch sử" mất lý do tồn
//     tại: xoá người dùng kéo theo key, gói, đơn hàng, phiên của họ; xoá key kéo
//     theo gói và ràng buộc credential. Sổ cái ví và sổ hạn mức là bằng chứng
//     nên không tham chiếu ai cả — chúng ở lại.
//
// SQLite không sửa được khoá ngoại tại chỗ, nên mỗi bảng được tạo lại rồi đổ
// dữ liệu sang. Toàn bộ chạy trong MỘT giao dịch trên MỘT kết nối với kiểm tra
// khoá ngoại tạm tắt, và kết thúc bằng foreign_key_check: hỏng ở đâu là lùi cả.
func upgradeV1ToV2(ctx context.Context, db *sql.DB) error {
	conn, errConn := db.Conn(ctx)
	if errConn != nil {
		return fmt.Errorf("mở kết nối nâng cấp: %w", errConn)
	}
	defer func() { _ = conn.Close() }()

	// Tắt khoá ngoại phải nằm NGOÀI giao dịch: SQLite bỏ qua lệnh này khi một
	// giao dịch đang mở.
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return fmt.Errorf("tắt kiểm khoá ngoại: %w", err)
	}
	defer func() { _, _ = conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`) }()

	tx, errBegin := conn.BeginTx(ctx, nil)
	if errBegin != nil {
		return fmt.Errorf("mở giao dịch nâng cấp: %w", errBegin)
	}
	defer func() { _ = tx.Rollback() }()

	steps := []string{
		`DROP VIEW IF EXISTS request_view`,

		// requests: bỏ khoá ngoại, thêm sáu cột chụp.
		`CREATE TABLE requests_v2 (
		    request_id       TEXT PRIMARY KEY,
		    trace_id         TEXT NOT NULL DEFAULT '',
		    key_id           TEXT NOT NULL,
		    user_id          TEXT NOT NULL,
		    key_name         TEXT NOT NULL DEFAULT '',
		    key_last4        TEXT NOT NULL DEFAULT '',
		    user_name        TEXT NOT NULL DEFAULT '',
		    kind             TEXT NOT NULL DEFAULT 'chat',
		    source_format    TEXT NOT NULL DEFAULT '',
		    stream           INTEGER NOT NULL DEFAULT 0,
		    model_requested  TEXT NOT NULL DEFAULT '',
		    model_resolved   TEXT NOT NULL DEFAULT '',
		    client_ip        TEXT NOT NULL DEFAULT '',
		    request_path     TEXT NOT NULL DEFAULT '',
		    request_bytes    INTEGER NOT NULL DEFAULT 0,
		    request_chars    INTEGER NOT NULL DEFAULT 0,
		    has_cache_control INTEGER NOT NULL DEFAULT 0,
		    log_mode         TEXT NOT NULL DEFAULT '',
		    selected_auth_id TEXT NOT NULL DEFAULT '',
		    auth_label       TEXT NOT NULL DEFAULT '',
		    auth_base_url    TEXT NOT NULL DEFAULT '',
		    auth_provider    TEXT NOT NULL DEFAULT '',
		    started_at       INTEGER NOT NULL,
		    first_chunk_at   INTEGER NOT NULL DEFAULT 0,
		    finalized_at     INTEGER,
		    finalized_by     TEXT NOT NULL DEFAULT '',
		    outcome          TEXT NOT NULL DEFAULT '',
		    error_code       TEXT NOT NULL DEFAULT '',
		    error_detail     TEXT NOT NULL DEFAULT '',
		    http_status      INTEGER NOT NULL DEFAULT 0
		)`,
		// Bản chụp cho hàng CŨ lấy từ bảng sống một lần duy nhất, ở đây: đây là
		// lần cuối các bảng đó còn được hỏi thay cho log.
		`INSERT INTO requests_v2 (request_id, trace_id, key_id, user_id,
		    key_name, key_last4, user_name,
		    kind, source_format, stream, model_requested, model_resolved, client_ip,
		    request_path, request_bytes, request_chars, has_cache_control, log_mode,
		    selected_auth_id, auth_label, auth_base_url, auth_provider,
		    started_at, first_chunk_at, finalized_at, finalized_by,
		    outcome, error_code, error_detail, http_status)
		 SELECT r.request_id, r.trace_id, r.key_id, r.user_id,
		    COALESCE(k.name, ''), COALESCE(k.last4, ''), COALESCE(u.username, ''),
		    r.kind, r.source_format, r.stream, r.model_requested, r.model_resolved, r.client_ip,
		    r.request_path, r.request_bytes, r.request_chars, r.has_cache_control, r.log_mode,
		    r.selected_auth_id, COALESCE(a.label, ''), COALESCE(a.base_url, ''), COALESCE(a.provider, ''),
		    r.started_at, r.first_chunk_at, r.finalized_at, r.finalized_by,
		    r.outcome, r.error_code, r.error_detail, r.http_status
		   FROM requests r
		   LEFT JOIN keys k ON k.id = r.key_id
		   LEFT JOIN users u ON u.id = r.user_id
		   LEFT JOIN upstream_accounts a ON a.id = r.selected_auth_id`,
		`DROP TABLE requests`,
		`ALTER TABLE requests_v2 RENAME TO requests`,

		// keys: xoá người dùng kéo theo key.
		`CREATE TABLE keys_v2 (
		    id                 TEXT PRIMARY KEY,
		    user_id            TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		    key_hash           TEXT NOT NULL UNIQUE,
		    key_cipher         BLOB NOT NULL,
		    key_nonce          BLOB NOT NULL,
		    prefix             TEXT NOT NULL DEFAULT '',
		    last4              TEXT NOT NULL DEFAULT '',
		    name               TEXT NOT NULL DEFAULT '',
		    status             TEXT NOT NULL DEFAULT 'active',
		    expires_at         INTEGER NOT NULL DEFAULT -1,
		    overflow_to_wallet INTEGER NOT NULL DEFAULT 0,
		    allowed_models     TEXT NOT NULL DEFAULT '[]',
		    allowed_providers  TEXT NOT NULL DEFAULT '[]',
		    ip_allowlist       TEXT NOT NULL DEFAULT '[]',
		    rpm                INTEGER NOT NULL DEFAULT 0 CHECK (rpm >= 0),
		    log_mode           TEXT NOT NULL DEFAULT '',
		    created_at         INTEGER NOT NULL,
		    updated_at         INTEGER NOT NULL,
		    last_used_at       INTEGER NOT NULL DEFAULT 0
		)`,
		`INSERT INTO keys_v2 SELECT id, user_id, key_hash, key_cipher, key_nonce, prefix, last4, name,
		    status, expires_at, overflow_to_wallet, allowed_models, allowed_providers, ip_allowlist,
		    rpm, log_mode, created_at, updated_at, last_used_at FROM keys`,
		`DROP TABLE keys`,
		`ALTER TABLE keys_v2 RENAME TO keys`,

		// key_packages: xoá người dùng kéo theo gói của họ.
		`CREATE TABLE key_packages_v2 (
		    id             TEXT PRIMARY KEY,
		    key_id         TEXT NOT NULL REFERENCES keys(id) ON DELETE CASCADE,
		    user_id        TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		    package_id     TEXT REFERENCES packages(id) ON DELETE SET NULL,
		    group_id       TEXT NOT NULL,
		    group_priority INTEGER NOT NULL DEFAULT 0,
		    quota_mode     TEXT NOT NULL DEFAULT 'lifetime',
		    dimension      TEXT NOT NULL,
		    total_amount   INTEGER,
		    used_amount    INTEGER NOT NULL DEFAULT 0 CHECK (used_amount >= 0),
		    window_hours   INTEGER NOT NULL DEFAULT 0 CHECK (window_hours >= 0),
		    cycle_start    INTEGER NOT NULL DEFAULT 0,
		    cycle_end      INTEGER NOT NULL DEFAULT 0,
		    valid_until    INTEGER NOT NULL DEFAULT -1,
		    status         TEXT NOT NULL DEFAULT 'active',
		    created_at     INTEGER NOT NULL,
		    updated_at     INTEGER NOT NULL,
		    created_by     TEXT NOT NULL DEFAULT ''
		)`,
		`INSERT INTO key_packages_v2 SELECT id, key_id, user_id, package_id, group_id, group_priority,
		    quota_mode, dimension, total_amount, used_amount, window_hours, cycle_start, cycle_end,
		    valid_until, status, created_at, updated_at, created_by FROM key_packages`,
		`DROP TABLE key_packages`,
		`ALTER TABLE key_packages_v2 RENAME TO key_packages`,

		// orders: xoá người dùng kéo theo đơn; xoá gói trong danh mục thì đơn
		// mất liên kết chứ không chặn.
		`CREATE TABLE orders_v2 (
		    id           TEXT PRIMARY KEY,
		    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		    package_id   TEXT REFERENCES packages(id) ON DELETE SET NULL,
		    key_id       TEXT REFERENCES keys(id) ON DELETE SET NULL,
		    kind         TEXT NOT NULL,
		    price_credit INTEGER NOT NULL,
		    status       TEXT NOT NULL,
		    created_at   INTEGER NOT NULL
		)`,
		`INSERT INTO orders_v2 SELECT id, user_id, package_id, key_id, kind, price_credit, status, created_at FROM orders`,
		`DROP TABLE orders`,
		`ALTER TABLE orders_v2 RENAME TO orders`,

		// credit_ledger: sổ cái là bằng chứng, không tham chiếu ai.
		`CREATE TABLE credit_ledger_v2 (
		    id            INTEGER PRIMARY KEY AUTOINCREMENT,
		    user_id       TEXT NOT NULL,
		    key_id        TEXT NOT NULL DEFAULT '',
		    delta         INTEGER NOT NULL,
		    reason        TEXT NOT NULL,
		    ref_id        TEXT NOT NULL DEFAULT '',
		    channel       TEXT NOT NULL DEFAULT '',
		    balance_after INTEGER NOT NULL,
		    created_at    INTEGER NOT NULL
		)`,
		`INSERT INTO credit_ledger_v2 SELECT id, user_id, key_id, delta, reason, ref_id, channel,
		    balance_after, created_at FROM credit_ledger`,
		`DROP TABLE credit_ledger`,
		`ALTER TABLE credit_ledger_v2 RENAME TO credit_ledger`,

		// hold_lines: gói bị xoá kéo theo dòng giữ chỗ của nó.
		`CREATE TABLE hold_lines_v2 (
		    request_id     TEXT NOT NULL REFERENCES holds(request_id) ON DELETE CASCADE,
		    key_package_id TEXT NOT NULL REFERENCES key_packages(id) ON DELETE CASCADE,
		    dimension      TEXT NOT NULL,
		    amount         INTEGER NOT NULL,
		    PRIMARY KEY (request_id, key_package_id)
		)`,
		`INSERT INTO hold_lines_v2 SELECT request_id, key_package_id, dimension, amount FROM hold_lines`,
		`DROP TABLE hold_lines`,
		`ALTER TABLE hold_lines_v2 RENAME TO hold_lines`,

		`UPDATE schema_meta SET version = 2 WHERE id = 1`,
	}
	for _, step := range steps {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp lược đồ 1→2 (%.60s): %w", step, err)
		}
	}

	// Kiểm khoá ngoại TRƯỚC khi cam kết: một hàng mồ côi lọt qua bước đổ dữ
	// liệu là một hàng sẽ làm phép xoá theo tầng dừng giữa chừng về sau.
	rows, errCheck := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if errCheck != nil {
		return fmt.Errorf("kiểm khoá ngoại sau nâng cấp: %w", errCheck)
	}
	var violations int
	for rows.Next() {
		violations++
	}
	_ = rows.Close()
	if violations > 0 {
		return fmt.Errorf("nâng cấp lược đồ 1→2: %d hàng vi phạm khoá ngoại, lùi lại", violations)
	}
	return tx.Commit()
}

// upgradeV2ToV3 thêm cột cho cách chọn credential và trần theo credential.
//
// Chỉ thêm cột có giá trị mặc định: không chép bảng, không quét hàng, nên chạy
// xong trong một nhịp trên tệp dữ liệu lớn. Khung nhìn bị bỏ để lược đồ v3 dựng
// lại với hai cột tiền đã thu tách theo nơi thu.
func upgradeV2ToV3(ctx context.Context, db *sql.DB) error {
	tx, errBegin := db.BeginTx(ctx, nil)
	if errBegin != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v3: %w", errBegin)
	}
	defer func() { _ = tx.Rollback() }()
	for _, step := range []string{
		`DROP VIEW IF EXISTS request_view`,
		`ALTER TABLE keys ADD COLUMN binding_mode TEXT NOT NULL DEFAULT 'cpa'`,
		`ALTER TABLE keys ADD COLUMN binding_strategy TEXT NOT NULL DEFAULT 'priority'`,
		`ALTER TABLE key_account_bindings ADD COLUMN cap_kind TEXT NOT NULL DEFAULT 'none'`,
		`ALTER TABLE key_account_bindings ADD COLUMN cap_dimension TEXT NOT NULL DEFAULT 'token'`,
		`ALTER TABLE key_account_bindings ADD COLUMN cap_amount INTEGER NOT NULL DEFAULT 0 CHECK (cap_amount >= 0)`,
		`ALTER TABLE key_account_bindings ADD COLUMN cap_window_hours INTEGER NOT NULL DEFAULT 24 CHECK (cap_window_hours >= 0)`,
		`UPDATE schema_meta SET version = 3 WHERE id = 1`,
	} {
		if _, errExec := tx.ExecContext(ctx, step); errExec != nil {
			return fmt.Errorf("nâng cấp v3: %w\n%s", errExec, step)
		}
	}
	if errCommit := tx.Commit(); errCommit != nil {
		return fmt.Errorf("ghi nâng cấp v3: %w", errCommit)
	}
	return nil
}

// upgradeV3ToV4 mang hai thay đổi.
//
// Một: danh mục credential ghi thêm ba cột trạng thái sống mà máy chủ khai qua
// host.auth.list: câu trạng thái, cờ tạm không dùng được (cooldown, hết quota)
// và mốc thử lại. Bản trước chỉ giữ một chữ status nên một credential đang
// cooldown vẫn hiện "sẵn sàng".
//
// Hai: bỏ giá mồi. Bảng pricing từ đây CHỈ giữ giá người vận hành đặt; giá
// mồi nhúng sẵn từng che mất giá đồng bộ của 21 model (đo trên máy thật: 15
// model đang phục vụ hiện "giá dựng sẵn" và không đồng bộ lại được). Cài đặt
// chu kỳ đồng bộ theo giờ cũng bỏ: đồng bộ chạy theo sự kiện, không theo
// đồng hồ.
func upgradeV3ToV4(ctx context.Context, db *sql.DB) error {
	tx, errBegin := db.BeginTx(ctx, nil)
	if errBegin != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v4: %w", errBegin)
	}
	defer func() { _ = tx.Rollback() }()
	for _, step := range []string{
		`ALTER TABLE upstream_accounts ADD COLUMN status_message TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE upstream_accounts ADD COLUMN unavailable INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE upstream_accounts ADD COLUMN retry_after INTEGER NOT NULL DEFAULT 0`,
		`DELETE FROM pricing WHERE origin = 'seed'`,
		`DELETE FROM settings WHERE key IN ('pricing_seeded', 'pricing_sync_hours')`,
		`UPDATE schema_meta SET version = 4 WHERE id = 1`,
	} {
		if _, errExec := tx.ExecContext(ctx, step); errExec != nil {
			return fmt.Errorf("nâng cấp v4: %w\n%s", errExec, step)
		}
	}
	if errCommit := tx.Commit(); errCommit != nil {
		return fmt.Errorf("ghi nâng cấp v4: %w", errCommit)
	}
	return nil
}

// upgradeV4ToV5 mở đường cho phép tự map giá và cho phép giải mã tên model.
//
// Ba cột, đều có mặc định nên không hàng nào phải chép lại. Và KHÔNG cần dựng
// lại khung nhìn: schema.sql tự xoá rồi dựng lại request_view ở mỗi lần khởi
// động, nên cột mới trên bảng request tự chảy qua. Bậc v2 lên v3 phải tự xoá
// khung nhìn vì nó đổi một bảng mà khung nhìn gọi tên cột.
func upgradeV4ToV5(ctx context.Context, db *sql.DB) error {
	tx, errBegin := db.BeginTx(ctx, nil)
	if errBegin != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v5: %w", errBegin)
	}
	defer func() { _ = tx.Rollback() }()
	for _, step := range []string{
		`ALTER TABLE pricing_alias ADD COLUMN origin      TEXT NOT NULL DEFAULT 'admin'`,
		`ALTER TABLE pricing_alias ADD COLUMN auto_reason TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE requests      ADD COLUMN model_cloaked TEXT NOT NULL DEFAULT ''`,
		`UPDATE schema_meta SET version = 5 WHERE id = 1`,
	} {
		if _, errExec := tx.ExecContext(ctx, step); errExec != nil {
			return fmt.Errorf("nâng cấp v5: %w\n%s", errExec, step)
		}
	}
	if errCommit := tx.Commit(); errCommit != nil {
		return fmt.Errorf("ghi nâng cấp v5: %w", errCommit)
	}
	return nil
}

// upgradeV5LenV6 thêm bảng ảnh giao diện.
//
// Một bậc chỉ gồm CREATE TABLE IF NOT EXISTS, nên nó chạy lại được và không
// đụng tới một hàng dữ liệu nào đang có.
func upgradeV5ToV6(ctx context.Context, db *sql.DB) error {
	tx, errBegin := db.BeginTx(ctx, nil)
	if errBegin != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v5 lên v6: %w", errBegin)
	}
	defer func() { _ = tx.Rollback() }()

	for _, step := range []string{
		`CREATE TABLE IF NOT EXISTS ui_assets (
			id           TEXT PRIMARY KEY,
			content_type TEXT NOT NULL,
			bytes        BLOB NOT NULL,
			size         INTEGER NOT NULL,
			uploaded_at  INTEGER NOT NULL
		)`,
		`UPDATE schema_meta SET version = 6 WHERE id = 1`,
	} {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v5 lên v6 (%s): %w", step, err)
		}
	}
	return tx.Commit()
}

// upgradeV6LenV7 gắn NHÃN CHU KỲ cho phần đã dùng.
//
// Hàng đang có được gán nhãn bằng chính cycle_start của nó: con số đã dùng hôm
// nay đúng là con số của cửa sổ đang lưu, nên nhãn ấy là nhãn thật.
func upgradeV6ToV7(ctx context.Context, db *sql.DB) error {
	tx, errBegin := db.BeginTx(ctx, nil)
	if errBegin != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v6 lên v7: %w", errBegin)
	}
	defer func() { _ = tx.Rollback() }()

	for _, step := range []string{
		`ALTER TABLE key_packages ADD COLUMN used_cycle INTEGER NOT NULL DEFAULT 0`,
		`UPDATE key_packages SET used_cycle = cycle_start WHERE quota_mode = 'rolling'`,
		`UPDATE schema_meta SET version = 7 WHERE id = 1`,
	} {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v6 lên v7 (%s): %w", step, err)
		}
	}
	return tx.Commit()
}

// upgradeV7LenV8 tách "chưa đặt" khỏi "cố ý miễn phí" ở hai ô giá cache, và mở
// chỗ ghi lý do ước lượng token.
//
// SQLite không sửa được tính NULL-được của một cột tại chỗ, nên bảng giá admin
// phải dựng lại rồi đổ dữ liệu sang.
//
// Số 0 đang có được chuyển thành NULL. Dưới lược đồ cũ KHÔNG CÓ cách nào khai
// "chưa đặt", nên mọi số 0 trong đó đều là giá trị mặc định của một ô người vận
// hành chưa từng điền chứ không phải một quyết định. Bảng này rỗng trên hệ đang
// chạy, nên phép đổi không đụng hàng nào; nó chỉ quan trọng với các bản sao.
func upgradeV7ToV8(ctx context.Context, db *sql.DB) error {
	tx, errBegin := db.BeginTx(ctx, nil)
	if errBegin != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v7 lên v8: %w", errBegin)
	}
	defer func() { _ = tx.Rollback() }()

	for _, step := range []string{
		`CREATE TABLE pricing_v8 (
		    model                TEXT PRIMARY KEY,
		    input_per_mtok       REAL NOT NULL DEFAULT 0,
		    output_per_mtok      REAL NOT NULL DEFAULT 0,
		    reasoning_per_mtok   REAL NOT NULL DEFAULT 0,
		    cache_read_per_mtok  REAL,
		    cache_write_per_mtok REAL,
		    per_call_credit      REAL,
		    hold_multiplier      REAL NOT NULL DEFAULT 1.5,
		    origin               TEXT NOT NULL DEFAULT 'admin',
		    updated_at           INTEGER NOT NULL
		)`,
		`INSERT INTO pricing_v8
		 SELECT model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
		        NULLIF(cache_read_per_mtok, 0), NULLIF(cache_write_per_mtok, 0),
		        per_call_credit, hold_multiplier, origin, updated_at
		   FROM pricing`,
		`DROP TABLE pricing`,
		`ALTER TABLE pricing_v8 RENAME TO pricing`,
		`ALTER TABLE settlements ADD COLUMN token_note TEXT NOT NULL DEFAULT ''`,
		`UPDATE schema_meta SET version = 8 WHERE id = 1`,
	} {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v7 lên v8 (%s): %w", step, err)
		}
	}
	return tx.Commit()
}

// upgradeV8ToV9 dọn các khoá settings không còn dòng mã nào đọc.
//
// Bảng settings không có bậc dọn nào, nên nó tích lại rác của mọi bản trước:
// con trỏ di trú đã chạy xong, khoá đã đổi tên mà không xoá bản cũ, và một
// bộ số đo chưa bao giờ được đọc. Chúng không làm sai cái gì, nhưng cổng cài
// đặt trả NGUYÊN bảng ra màn hình quản trị, nên mỗi khoá rác là một dòng rác
// đi ra dây.
//
// Bốn nhóm, và mỗi nhóm đã được đối chiếu với toàn cây mã nguồn:
//
//   - q61_bytes_per_token:* và q64_bytes_per_token_model:* là tỷ lệ ký tự trên
//     token đo từ bản cũ. Không dòng mã nào đọc chúng, kể cả trước đợt tỷ lệ
//     token: bản mới đo lại và lưu ở token_ratio_state.
//   - q49_*, q51_*, q59_* là con trỏ của ba lần di trú đã chạy xong.
//   - pricing_last_sync là khoá cũ đã được thay bằng pricing_sync_state.
//   - upstream_tail.* là đuôi api-key của nhà cung cấp, ghi bởi một hàm không
//     nơi nào đọc. Hàm ấy đã bị xoá cùng đợt này.
//
// Hai khoá KHÔNG bị dọn ở đây, và mỗi cái một lý do khác nhau:
//
// vnd_per_usd là tỷ giá của bản trước, và pricing.MigrateFXLegacy còn đọc nó.
// Bậc nâng chạy TRƯỚC phép di trú ấy, nên xoá ở đây sẽ làm một bản sao chưa di
// trú mất luôn tỷ giá cũ. Phép di trú tự xoá nó sau khi đã chuyển giá trị sang.
//
// backup_dir và backup_warn_days cũng không nơi nào đọc, nhưng chúng là cài
// đặt do NGƯỜI VẬN HÀNH đặt chứ không phải số máy sinh ra, nên chúng ở lại:
// xoá một lựa chọn của người dùng vì mã chưa dùng tới là chuyện khác hẳn.
func upgradeV8ToV9(ctx context.Context, db *sql.DB) error {
	tx, errBegin := db.BeginTx(ctx, nil)
	if errBegin != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v8 lên v9: %w", errBegin)
	}
	defer func() { _ = tx.Rollback() }()

	for _, step := range []string{
		`DELETE FROM settings WHERE key LIKE 'q61_bytes_per_token:%'`,
		`DELETE FROM settings WHERE key LIKE 'q64_bytes_per_token_model:%'`,
		`DELETE FROM settings WHERE key LIKE 'upstream_tail.%'`,
		`DELETE FROM settings WHERE key IN (
		    'q49_backfill_cursor', 'q49_backfill_final_done',
		    'q51_relabel_cursor', 'q51_relabel_standard',
		    'q59_host_error_cursor', 'pricing_last_sync')`,
		`UPDATE schema_meta SET version = 9 WHERE id = 1`,
	} {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v8 lên v9 (%s): %w", step, err)
		}
	}
	return tx.Commit()
}

// upgradeV9ToV10 cho ba cột giá của bảng admin phép để trống.
//
// SQLite không sửa được tính NULL-được của một cột tại chỗ, nên bảng phải dựng
// lại rồi đổ dữ liệu sang, đúng cách bậc v7 lên v8 đã làm với hai cột cache.
//
// Số 0 đang có KHÔNG bị đổi thành NULL. Khác với bậc v8: ở đó cột cache mới
// thêm và mọi số 0 trong đó đều là giá trị mặc định của một ô chưa ai điền, còn
// ở đây số 0 có thể là một model người vận hành cố ý đặt miễn phí. Đổi nó thành
// NULL sẽ làm model ấy tụt xuống bảng giá nền và bắt đầu thu tiền.
func upgradeV9ToV10(ctx context.Context, db *sql.DB) error {
	tx, errBegin := db.BeginTx(ctx, nil)
	if errBegin != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v9 lên v10: %w", errBegin)
	}
	defer func() { _ = tx.Rollback() }()

	for _, step := range []string{
		`CREATE TABLE pricing_v10 (
		    model                TEXT PRIMARY KEY,
		    input_per_mtok       REAL,
		    output_per_mtok      REAL,
		    reasoning_per_mtok   REAL,
		    cache_read_per_mtok  REAL,
		    cache_write_per_mtok REAL,
		    per_call_credit      REAL,
		    hold_multiplier      REAL NOT NULL DEFAULT 1.5,
		    origin               TEXT NOT NULL DEFAULT 'admin',
		    updated_at           INTEGER NOT NULL
		)`,
		`INSERT INTO pricing_v10 SELECT * FROM pricing`,
		`DROP TABLE pricing`,
		`ALTER TABLE pricing_v10 RENAME TO pricing`,
		`UPDATE schema_meta SET version = 10 WHERE id = 1`,
	} {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v9 lên v10 (%s): %w", step, err)
		}
	}
	return tx.Commit()
}

// upgradeV10ToV11 thêm cột auth_index cho bảng danh mục credential.
//
// Bảng credential_quota là bảng MỚI nên không cần bậc nào: schema.sql dựng nó
// bằng CREATE TABLE IF NOT EXISTS ngay sau mọi bậc nâng cấp. Cột auth_index thì
// cần, vì ALTER TABLE không nằm trong schema.sql.
//
// Cột này để lấy được tệp xác thực từ máy chủ. Máy chủ khớp CHỈ theo auth.Index
// nên hỏi bằng id trả về "auth not found for auth_index"; trường ấy đã có sẵn
// trong câu trả lời host.auth.list từ đầu, bản trước đọc được rồi bỏ đi.
//
// Cột để rỗng sau khi nâng cấp, và lần làm tươi danh mục kế tiếp rót vào. Để
// rỗng KHÔNG gây hại: lời gọi lấy tệp xác thực bị bỏ qua cho tới khi có giá
// trị, còn mọi đường khác không đọc cột này.
func upgradeV10ToV11(ctx context.Context, db *sql.DB) error {
	// Thêm cột chỉ khi nó chưa có.
	//
	// SQLite không có ADD COLUMN IF NOT EXISTS, và một bậc nâng cấp đòi cột
	// phải vắng mặt là một bậc chỉ chạy được đúng một lần trên đúng một hình
	// dạng tệp. Nó đã đỏ ngay: phép kiểm nâng cấp dựng tệp cũ bằng cách mở một
	// tệp MỚI rồi xoá bớt cột, nên tệp ấy có sẵn mọi cột mới thêm sau này.
	có, errCheck := columnExists(ctx, db, "upstream_accounts", "auth_index")
	if errCheck != nil {
		return fmt.Errorf("nâng cấp v10 lên v11: %w", errCheck)
	}
	steps := make([]string, 0, 2)
	if !có {
		steps = append(steps,
			`ALTER TABLE upstream_accounts ADD COLUMN auth_index TEXT NOT NULL DEFAULT ''`)
	}
	steps = append(steps, `UPDATE schema_meta SET version = 11 WHERE id = 1`)
	for _, step := range steps {
		if _, err := db.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v10 lên v11 (%s): %w", step, err)
		}
	}
	return nil
}

// upgradeV11ToV12 cho cột hold_multiplier của bảng giá nhận NULL.
//
// NULL nghĩa "theo hệ số hold mặc định của cả hệ". Bản trước khai cột là
// NOT NULL DEFAULT 1.5, nên "chưa đặt" và "đặt đúng 1,5" là CÙNG một giá trị:
// mọi model từng lưu giá qua form đều mang 1.5 mà không ai gõ con số ấy, và
// đổi hệ số mặc định không chạm được tới chúng.
//
// DỮ LIỆU GIỮ NGUYÊN, không viết lại hàng nào. Đo trên bản chạy thật lúc nâng
// cấp: bảng có đúng một hàng, codex-auto-review, hold 1.5 — bằng đúng mặc định
// mới, nên không một con số hold nào đổi. Đổi 1.5 thành NULL thì gọn hơn nhưng
// là tự quyết thay người vận hành; họ bỏ được trong một cú bấm trên màn hình.
//
// SQLite không nới được ràng buộc NOT NULL bằng ALTER, nên phải dựng bảng mới
// rồi chép sang, đúng khuôn mà bậc v9 lên v10 đã dùng cho chính bảng này.
func upgradeV11ToV12(ctx context.Context, db *sql.DB) error {
	tx, errTx := db.BeginTx(ctx, nil)
	if errTx != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v11 lên v12: %w", errTx)
	}
	defer func() { _ = tx.Rollback() }()

	for _, step := range []string{
		`CREATE TABLE pricing_v12 (
		    model                TEXT PRIMARY KEY,
		    input_per_mtok       REAL,
		    output_per_mtok      REAL,
		    reasoning_per_mtok   REAL,
		    cache_read_per_mtok  REAL,
		    cache_write_per_mtok REAL,
		    per_call_credit      REAL,
		    hold_multiplier      REAL,
		    origin               TEXT NOT NULL DEFAULT 'admin',
		    updated_at           INTEGER NOT NULL
		)`,
		`INSERT INTO pricing_v12 SELECT * FROM pricing`,
		`DROP TABLE pricing`,
		`ALTER TABLE pricing_v12 RENAME TO pricing`,
		`UPDATE schema_meta SET version = 12 WHERE id = 1`,
	} {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v11 lên v12 (%s): %w", step, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("chốt nâng cấp v11 lên v12: %w", err)
	}
	return nil
}

// upgradeV12ToV13 mở tầng gói: gói mang tập credential và preset của key, và
// mỗi grant mang gate của chính nó.
//
// MỘT GIAO DỊCH cho tất cả. Hỏng ở bất cứ bước nào thì tệp dữ liệu về đúng bậc
// 12, và điều đó quan trọng hơn bình thường ở đây: bậc lược đồ là một chiều, và
// scripts/rollback-plugin chỉ phục hồi tệp .so chứ không phục hồi tệp dữ liệu.
//
// MỖI CỘT ĐỀU HỎI TRƯỚC, cùng lý do đã ghi ở upgradeV10ToV11: SQLite không có
// ADD COLUMN IF NOT EXISTS, và phép kiểm nâng cấp dựng tệp cũ bằng cách mở một
// tệp MỚI rồi hạ số phiên bản, nên tệp ấy đã có sẵn mọi cột thêm về sau. Một
// bậc đòi cột phải vắng mặt là một bậc chỉ chạy được trên đúng một hình dạng
// tệp.
//
// KHÔNG điền settlements.group_id cho dòng chốt cũ, dù cột mới thêm. Phép điền
// ấy vô dụng: nội dung gói là bất biến nên mọi gói có tập credential đều là gói
// sinh ra SAU bậc này, và trần của gói trên một credential vì thế không có lịch
// sử nào để đọc. Nó cũng sẽ là câu UPDATE thứ hai vào bảng chốt tiền từ ngoài
// gói money, thứ mà phép canh kiến trúc của gói ấy cấm đúng chỗ.
func upgradeV12ToV13(ctx context.Context, db *sql.DB) error {
	// Bảng, cột, và câu lệnh thêm cột. Thứ tự giữ nguyên cho dễ đọc; phép hỏi
	// cột làm từng cái một nên thứ tự không mang nghĩa nào khác.
	cột := []struct {
		bảng, cột, câu string
	}{
		// Preset của gói: những gì admin vốn cài tay cho từng key.
		{"packages", "log_mode", `ALTER TABLE packages ADD COLUMN log_mode TEXT NOT NULL DEFAULT ''`},
		{"packages", "binding_mode", `ALTER TABLE packages ADD COLUMN binding_mode TEXT NOT NULL DEFAULT ''`},
		{"packages", "binding_strategy", `ALTER TABLE packages ADD COLUMN binding_strategy TEXT NOT NULL DEFAULT ''`},
		{"packages", "overflow_to_wallet", `ALTER TABLE packages ADD COLUMN overflow_to_wallet INTEGER NOT NULL DEFAULT 0`},
		{"packages", "ip_allowlist", `ALTER TABLE packages ADD COLUMN ip_allowlist TEXT NOT NULL DEFAULT '[]'`},
		// Điều kiện bán. Hai cột đầu KHÔNG có NOT NULL: NULL là vô hạn, 0 là
		// ngừng bán, và một con số không diễn đạt được cả hai.
		{"packages", "max_per_user", `ALTER TABLE packages ADD COLUMN max_per_user INTEGER`},
		{"packages", "stock_total", `ALTER TABLE packages ADD COLUMN stock_total INTEGER`},
		{"packages", "sell_until", `ALTER TABLE packages ADD COLUMN sell_until INTEGER NOT NULL DEFAULT 0`},
		// Vòng đời gói.
		{"packages", "retired_at", `ALTER TABLE packages ADD COLUMN retired_at INTEGER NOT NULL DEFAULT 0`},
		{"packages", "purge_at", `ALTER TABLE packages ADD COLUMN purge_at INTEGER NOT NULL DEFAULT 0`},
		// Cột có REFERENCES thêm được vì mặc định là NULL; SQLite chỉ từ chối
		// khi cột mới có khoá ngoại VÀ một giá trị mặc định khác NULL.
		{"packages", "replaces_id", `ALTER TABLE packages ADD COLUMN replaces_id TEXT REFERENCES packages(id) ON DELETE SET NULL`},
		// Gate của gói, trên grant.
		{"key_packages", "pkg_models", `ALTER TABLE key_packages ADD COLUMN pkg_models TEXT NOT NULL DEFAULT ''`},
		{"key_packages", "pkg_rpm", `ALTER TABLE key_packages ADD COLUMN pkg_rpm INTEGER NOT NULL DEFAULT 0`},
		{"key_packages", "purge_on_exhaust", `ALTER TABLE key_packages ADD COLUMN purge_on_exhaust INTEGER NOT NULL DEFAULT 0`},
		// Nhóm gói trên dòng chốt, để canh trần của gói trên từng credential.
		{"settlements", "group_id", `ALTER TABLE settlements ADD COLUMN group_id TEXT NOT NULL DEFAULT ''`},
		// Mã chống gửi lại của đơn hàng.
		{"orders", "ref_id", `ALTER TABLE orders ADD COLUMN ref_id TEXT NOT NULL DEFAULT ''`},
	}

	steps := make([]string, 0, len(cột)+2)
	for _, c := range cột {
		có, errCheck := columnExists(ctx, db, c.bảng, c.cột)
		if errCheck != nil {
			return fmt.Errorf("nâng cấp v12 lên v13: %w", errCheck)
		}
		if !có {
			steps = append(steps, c.câu)
		}
	}
	// Mỗi đơn CŨ nhận một mã riêng lấy từ chính khoá chính của nó. Đơn cũ không
	// có khái niệm "lần gửi lại", nên một giá trị duy nhất là đúng nghĩa: nó
	// không bao giờ khớp một lần gửi mới nào.
	steps = append(steps, `UPDATE orders SET ref_id = 'legacy:' || id WHERE ref_id = ''`)

	tx, errTx := db.BeginTx(ctx, nil)
	if errTx != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v12 lên v13: %w", errTx)
	}
	defer func() { _ = tx.Rollback() }()

	for _, step := range steps {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v12 lên v13 (%s): %w", step, err)
		}
	}

	// Kiểm trùng NGAY SAU khi điền, chứ không để tới lúc ai đó tạo chỉ mục duy
	// nhất trên (user_id, ref_id). Backfill theo khoá chính thì không thể trùng,
	// nhưng phép kiểm này là thứ biến điều đó từ một lập luận thành một số đo,
	// và nó rẻ.
	var trùng int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM (
	    SELECT user_id, ref_id FROM orders GROUP BY user_id, ref_id HAVING COUNT(*) > 1)`,
	).Scan(&trùng); err != nil {
		return fmt.Errorf("nâng cấp v12 lên v13 (kiểm trùng mã đơn): %w", err)
	}
	if trùng != 0 {
		return fmt.Errorf("nâng cấp v12 lên v13: %d cặp (người dùng, mã đơn) trùng nhau", trùng)
	}

	if _, err := tx.ExecContext(ctx, `UPDATE schema_meta SET version = 13 WHERE id = 1`); err != nil {
		return fmt.Errorf("nâng cấp v12 lên v13 (đóng dấu phiên bản): %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("chốt nâng cấp v12 lên v13: %w", err)
	}
	return nil
}

// upgradeV13ToV14 mở trần CHUNG CHO CẢ ĐỢT BÁN trên một credential.
//
// Vì sao bậc này nhẹ, trong khi bản thiết kế trước đòi tách bộ đếm khỏi
// key_packages: mục đích của tính năng là một tài khoản bên thứ ba mua dùng
// không hết đem bán cho nhiều người, nên thứ phải dùng chung là QUOTA CỦA CÁI
// TÀI KHOẢN ẤY, không phải hạn mức bán của gói. Trần trên credential đã có từ
// bậc 13 và đã đo theo sổ chốt, nên "chung cho cả đợt bán" chỉ là ĐỔI TRỤC ĐO
// từ một nhóm gói sang mọi nhóm gói của cùng một gói. Không bảng nào phải tách,
// không khoá ngoại nào đổi đích, và hold_lines không bị chạm tới.
//
// MỘT GIAO DỊCH, và cột hỏi trước, đúng lý do đã ghi ở upgradeV12ToV13.
//
// Mặc định là 'per_buyer' vì đó là hành vi của bậc 13: mọi trần đã khai đều
// đang đếm riêng từng người mua, và một bậc lược đồ không được đổi nghĩa của
// dữ liệu đã có.
func upgradeV13ToV14(ctx context.Context, db *sql.DB) error {
	// MỘT bước, không hai. Chỉ mục idx_kp_package — đường đọc của phép đo chung
	// — KHÔNG đứng ở đây: nó nằm trong tệp lược đồ, và tệp lược đồ chạy sau
	// trọn chuỗi nâng cấp ở MỌI lần mở tệp dữ liệu. Đo được: bỏ câu tạo chỉ mục
	// khỏi bậc này thì phép kiểm nâng cấp vẫn XANH, còn bỏ nó khỏi tệp lược đồ
	// thì ĐỎ. Một câu lệnh không lần nào là câu duy nhất tạo ra kết quả là một
	// câu dư.
	steps := make([]string, 0, 1)

	// HỎI BẢNG TRƯỚC, KHÔNG CHỈ HỎI CỘT. package_credentials do tệp lược đồ
	// dựng, và tệp lược đồ chạy SAU trọn chuỗi nâng cấp; nên một tệp còn ở bậc
	// 12 đi lên hôm nay sẽ qua đây khi bảng ấy chưa tồn tại. Đo được: phép kiểm
	// nâng cấp v12 lên v13 chết ngay ở câu thêm cột.
	//
	// Bảng chưa có thì KHÔNG cần làm gì: tệp lược đồ chạy ngay sau sẽ dựng nó
	// kèm sẵn cột phạm vi, với đúng mặc định ấy.
	cóBảng, errTable := tableExists(ctx, db, "package_credentials")
	if errTable != nil {
		return fmt.Errorf("nâng cấp v13 lên v14: %w", errTable)
	}
	if cóBảng {
		có, errCheck := columnExists(ctx, db, "package_credentials", "cap_scope")
		if errCheck != nil {
			return fmt.Errorf("nâng cấp v13 lên v14: %w", errCheck)
		}
		if !có {
			steps = append(steps,
				`ALTER TABLE package_credentials ADD COLUMN cap_scope TEXT NOT NULL DEFAULT 'per_buyer'`)
		}
	}
	tx, errTx := db.BeginTx(ctx, nil)
	if errTx != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v13 lên v14: %w", errTx)
	}
	defer func() { _ = tx.Rollback() }()

	for _, step := range steps {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v13 lên v14 (%s): %w", step, err)
		}
	}

	// Phạm vi lạ PHẢI rỗng trước khi bậc này chốt. Cột vừa thêm mang mặc định
	// nên nó không thể lạ; phép kiểm có mặt vì bậc chạy lại được trên tệp đã
	// có cột, và lúc đó giá trị là thứ người khác đã ghi.
	if cóBảng {
		var lạ int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM package_credentials WHERE cap_scope NOT IN ('per_buyer', 'shared')`,
		).Scan(&lạ); err != nil {
			return fmt.Errorf("nâng cấp v13 lên v14 (kiểm phạm vi trần): %w", err)
		}
		if lạ != 0 {
			return fmt.Errorf("nâng cấp v13 lên v14: %d dòng credential có phạm vi trần lạ", lạ)
		}
	}

	if _, err := tx.ExecContext(ctx, `UPDATE schema_meta SET version = 14 WHERE id = 1`); err != nil {
		return fmt.Errorf("nâng cấp v13 lên v14 (đóng dấu phiên bản): %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("chốt nâng cấp v13 lên v14: %w", err)
	}
	return nil
}

// tableExists hỏi SQLite một bảng đã tồn tại chưa.
//
// Cần thiết vì tệp lược đồ chạy SAU chuỗi nâng cấp: một bậc chạm tới bảng do
// tệp lược đồ dựng phải chịu được ca bảng ấy chưa có mặt.
func tableExists(ctx context.Context, db *sql.DB, table string) (bool, error) {
	var đếm int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`,
		table).Scan(&đếm); err != nil {
		return false, fmt.Errorf("hỏi bảng %s có tồn tại: %w", table, err)
	}
	return đếm > 0, nil
}

// columnExists hỏi SQLite một bảng đã có cột nào chưa.
func columnExists(ctx context.Context, db *sql.DB, table, column string) (bool, error) {
	rows, errQuery := db.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, table)
	if errQuery != nil {
		return false, fmt.Errorf("đọc cột của bảng %s: %w", table, errQuery)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return false, fmt.Errorf("đọc tên cột bảng %s: %w", table, err)
		}
		if name == column {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("duyệt cột bảng %s: %w", table, err)
	}
	return false, nil
}

// upgradeV14ToV15 cho đường TỰ ĐẾM nói được phần đệm bằng bao nhiêu.
//
// VÌ SAO CẦN MỘT CỘT. Trước bậc này, phép đếm thân chỉ trả một cục tổng ký tự,
// nên đường tự đếm không có khoản đệm nào và chỉ so được với lời khai theo
// TỔNG. Một lời khai cộng phần đệm hai lần lệch đúng bằng phần đệm ấy, nên phép
// so theo tổng không bao giờ chỉ ra được nó: đo trên bản đang phục vụ, 5 lượt
// khai tổng 100.256 mà bị chốt thành 195.601, và cả 5 lượt ấy tính ra không
// đồng nào.
//
// Con số này đo được ở CỬA VÀO và chỉ ở đó: cache_control là một điểm cắt trong
// thân, và thân không được giữ lại sau khi lượt xong. Nên nó phải có chỗ trong
// hàng request, không tính lại được về sau.
//
// HỎI BẢNG TRƯỚC, KHÔNG CHỈ HỎI CỘT, đúng lý do đã ghi ở upgradeV13ToV14: bảng
// requests do tệp lược đồ dựng, và tệp lược đồ chạy SAU trọn chuỗi nâng cấp.
// Bảng chưa có thì không cần làm gì, vì tệp lược đồ dựng nó kèm sẵn cột.
//
// Mặc định 0 và KHÔNG backfill: con số này chỉ đo được lúc thân đi qua, nên mọi
// hàng cũ để 0 là nói thật "không đo". Điền một con số suy ra cho hàng cũ là
// bịa ra một phép đo chưa từng xảy ra.
//
// KHÔNG return sớm khi không có gì phải làm, và đó là chỗ bản đầu của bậc này
// sai: nó thoát ngay khi cột đã có, nên KHÔNG đóng dấu phiên bản, và một tệp
// đã có cột sẽ mắc ở bậc 14 mãi. Phép kiểm nâng cấp bắt đúng điều đó, với
// "phiên bản = 14, muốn 15".
func upgradeV14ToV15(ctx context.Context, db *sql.DB) error {
	steps := make([]string, 0, 1)

	cóBảng, errTable := tableExists(ctx, db, "requests")
	if errTable != nil {
		return fmt.Errorf("nâng cấp v14 lên v15: %w", errTable)
	}
	if cóBảng {
		có, errCheck := columnExists(ctx, db, "requests", "request_cached_chars")
		if errCheck != nil {
			return fmt.Errorf("nâng cấp v14 lên v15: %w", errCheck)
		}
		if !có {
			steps = append(steps,
				`ALTER TABLE requests ADD COLUMN request_cached_chars INTEGER NOT NULL DEFAULT 0`)
		}
	}

	tx, errTx := db.BeginTx(ctx, nil)
	if errTx != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v14 lên v15: %w", errTx)
	}
	defer func() { _ = tx.Rollback() }()

	for _, step := range steps {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v14 lên v15 (%s): %w", step, err)
		}
	}

	if _, err := tx.ExecContext(ctx, `UPDATE schema_meta SET version = 15 WHERE id = 1`); err != nil {
		return fmt.Errorf("nâng cấp v14 lên v15 (đóng dấu phiên bản): %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("chốt nâng cấp v14 lên v15: %w", err)
	}
	return nil
}

// upgradeV15ToV16 BỎ cột request_cached_chars mà bậc 15 vừa thêm.
//
// VÌ SAO THÊM RỒI BỎ. Bậc 15 thêm cột ấy để lưu số ký tự nằm trước điểm cắt
// đệm trong thân, rồi suy ra phần đệm từ VỊ TRÍ điểm cắt. Phép suy đó sai: đo
// trên thân thật, điểm cắt cuối nằm ở 84 tới 87 phần trăm, nên nó đọc ra "gần
// hết thân là đệm" và một lượt 1,88 triệu ký tự hiện ra token vào tươi bằng 86.
// Phần đệm thật nằm ở khung usage, và bộ đọc usage nay nhận đủ mọi tên đã quét
// thấy trên toàn bộ log.
//
// Bậc 15 vẫn ở lại trong chuỗi: tệp dữ liệu đang phục vụ đã đi qua nó, nên bỏ
// nó khỏi mã sẽ làm một tệp bậc 14 không lên được. Hai bậc nối nhau thành thêm
// rồi bỏ, và đó là cái giá đọc được của một bản vá sai hướng.
//
// DROP COLUMN cần SQLite 3.35 trở lên; máy này chạy 3.45.
func upgradeV15ToV16(ctx context.Context, db *sql.DB) error {
	steps := make([]string, 0, 1)

	cóBảng, errTable := tableExists(ctx, db, "requests")
	if errTable != nil {
		return fmt.Errorf("nâng cấp v15 lên v16: %w", errTable)
	}
	if cóBảng {
		có, errCheck := columnExists(ctx, db, "requests", "request_cached_chars")
		if errCheck != nil {
			return fmt.Errorf("nâng cấp v15 lên v16: %w", errCheck)
		}
		if có {
			steps = append(steps, `ALTER TABLE requests DROP COLUMN request_cached_chars`)
		}
	}

	tx, errTx := db.BeginTx(ctx, nil)
	if errTx != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v15 lên v16: %w", errTx)
	}
	defer func() { _ = tx.Rollback() }()

	for _, step := range steps {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v15 lên v16 (%s): %w", step, err)
		}
	}

	if _, err := tx.ExecContext(ctx, `UPDATE schema_meta SET version = 16 WHERE id = 1`); err != nil {
		return fmt.Errorf("nâng cấp v15 lên v16 (đóng dấu phiên bản): %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("chốt nâng cấp v15 lên v16: %w", err)
	}
	return nil
}

// upgradeV16ToV17 thêm hai cột billed_tokens và billed_requests vào bảng chốt
// tiền, rồi điền lại mọi hàng cũ theo đúng luật của lần tính trong money.
//
// VÌ SAO: mỗi request chỉ tính một lần, và mọi gói trừ theo lần tính đó. Trước
// bậc này chỉ tiền mới nhân hệ số; gói token trừ token thô, còn trần credential
// và trần gán trên key tự cộng lại total_tokens và COUNT(*). Hai cột này là kết
// quả của chính lần tính, để mọi nơi đọc lại thay vì tự tính.
//
// Luật điền lại chép đúng money.chargeOf:
//   - billed_tokens = làm tròn(total_tokens × hệ số), hệ số không dương tính
//     như 1; dòng hoàn nguyên mang 0.
//   - billed_requests = 1 cho dòng tính tiền đầu tiên của mỗi request (theo
//     settled_at rồi rowid), 0 cho mọi dòng khác. Dòng tính tiền là dòng không
//     hoàn nguyên có phần token tính được giá lớn hơn 0.
//
// Đây là chỗ DUY NHẤT ngoài money được ghi bảng chốt tiền, và chỉ chạy một lần
// lúc mở tệp dữ liệu, trước mọi đường nhận request.
func upgradeV16ToV17(ctx context.Context, db *sql.DB) error {
	steps := make([]string, 0, 4)

	cóBảng, errTable := tableExists(ctx, db, "settlements")
	if errTable != nil {
		return fmt.Errorf("nâng cấp v16 lên v17: %w", errTable)
	}
	if cóBảng {
		for _, cột := range []string{"billed_tokens", "billed_requests"} {
			có, errCheck := columnExists(ctx, db, "settlements", cột)
			if errCheck != nil {
				return fmt.Errorf("nâng cấp v16 lên v17: %w", errCheck)
			}
			if !có {
				steps = append(steps,
					`ALTER TABLE settlements ADD COLUMN `+cột+` INTEGER NOT NULL DEFAULT 0`)
			}
		}
		steps = append(steps, `
			UPDATE settlements
			   SET billed_tokens = CASE WHEN kind = 'released' THEN 0
			       ELSE CAST(total_tokens * (CASE WHEN multiplier > 0 THEN multiplier ELSE 1 END) + 0.5 AS INTEGER) END`,
			`
			UPDATE settlements
			   SET billed_requests = CASE WHEN rowid = (
			       SELECT s2.rowid FROM settlements s2
			        WHERE s2.request_id = settlements.request_id
			          AND s2.kind <> 'released'
			          AND s2.uncached_input + s2.cache_read + s2.cache_write + s2.output + s2.reasoning > 0
			        ORDER BY s2.settled_at, s2.rowid LIMIT 1) THEN 1 ELSE 0 END`)
	}

	tx, errTx := db.BeginTx(ctx, nil)
	if errTx != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v16 lên v17: %w", errTx)
	}
	defer func() { _ = tx.Rollback() }()

	for _, step := range steps {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v16 lên v17 (%s): %w", step, err)
		}
	}

	if _, err := tx.ExecContext(ctx, `UPDATE schema_meta SET version = 17 WHERE id = 1`); err != nil {
		return fmt.Errorf("nâng cấp v16 lên v17 (đóng dấu phiên bản): %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("chốt nâng cấp v16 lên v17: %w", err)
	}
	return nil
}

// upgradeV17ToV18 thêm cột package_name vào bảng đơn hàng: tên gói chụp lúc
// mua.
//
// VÌ SAO: orders.package_id là ON DELETE SET NULL, vì đơn là bằng chứng đã thu
// tiền và phải sống tiếp khi gói bị xoá. Nhưng tên gói chỉ nằm trên hàng
// packages, nên xoá gói là đơn mất luôn việc khách đã mua gói nào: ngày
// 2026-10-19 trang đơn hàng chỉ còn ghi được "Gói đã xoá".
//
// Điền lại: đơn còn trỏ về một gói lấy tên HIỆN TẠI của gói ấy, nguồn gần nhất
// còn lại. Đơn đã mất liên kết thì không còn nguồn nào (sổ kiểm toán ghi lượt
// mua mà không ghi gói), nên để rỗng.
func upgradeV17ToV18(ctx context.Context, db *sql.DB) error {
	steps := make([]string, 0, 2)

	cóBảng, errTable := tableExists(ctx, db, "orders")
	if errTable != nil {
		return fmt.Errorf("nâng cấp v17 lên v18: %w", errTable)
	}
	if cóBảng {
		có, errCheck := columnExists(ctx, db, "orders", "package_name")
		if errCheck != nil {
			return fmt.Errorf("nâng cấp v17 lên v18: %w", errCheck)
		}
		if !có {
			steps = append(steps, `ALTER TABLE orders ADD COLUMN package_name TEXT NOT NULL DEFAULT ''`)
		}
		steps = append(steps, `
			UPDATE orders
			   SET package_name = (SELECT p.name FROM packages p WHERE p.id = orders.package_id)
			 WHERE package_name = '' AND package_id IS NOT NULL
			   AND EXISTS (SELECT 1 FROM packages p WHERE p.id = orders.package_id)`)
	}

	tx, errTx := db.BeginTx(ctx, nil)
	if errTx != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v17 lên v18: %w", errTx)
	}
	defer func() { _ = tx.Rollback() }()

	for _, step := range steps {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v17 lên v18 (%s): %w", step, err)
		}
	}

	if _, err := tx.ExecContext(ctx, `UPDATE schema_meta SET version = 18 WHERE id = 1`); err != nil {
		return fmt.Errorf("nâng cấp v17 lên v18 (đóng dấu phiên bản): %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("chốt nâng cấp v17 lên v18: %w", err)
	}
	return nil
}

// upgradeV18ToV19 thêm PHẠM VI MODEL cho dòng hạn mức: cột scope_models trên
// package_windows (dòng của gói) và key_packages (dòng đã gắn vào key).
//
// Chỉ mục duy nhất của package_windows phải dựng lại có thêm cột này: hai dòng
// cùng đơn vị, cùng chu kỳ giờ hợp lệ nếu khác phạm vi ("100M token tổng" và
// "20M token cho opus"). Bỏ chỉ mục cũ ở đây; lược đồ dựng lại bản mới ngay
// sau bước nâng bậc.
//
// Dữ liệu cũ mang phạm vi rỗng, tức mọi model: đúng nghĩa của chúng trước bậc
// này, nên không điền lại gì.
func upgradeV18ToV19(ctx context.Context, db *sql.DB) error {
	steps := make([]string, 0, 3)
	for _, c := range []struct{ bảng, câu string }{
		{"package_windows", `ALTER TABLE package_windows ADD COLUMN scope_models TEXT NOT NULL DEFAULT ''`},
		{"key_packages", `ALTER TABLE key_packages ADD COLUMN scope_models TEXT NOT NULL DEFAULT ''`},
	} {
		cóBảng, errTable := tableExists(ctx, db, c.bảng)
		if errTable != nil {
			return fmt.Errorf("nâng cấp v18 lên v19: %w", errTable)
		}
		if !cóBảng {
			continue
		}
		có, errCheck := columnExists(ctx, db, c.bảng, "scope_models")
		if errCheck != nil {
			return fmt.Errorf("nâng cấp v18 lên v19: %w", errCheck)
		}
		if !có {
			steps = append(steps, c.câu)
		}
	}
	steps = append(steps, `DROP INDEX IF EXISTS idx_pkgwin_unique`)

	tx, errTx := db.BeginTx(ctx, nil)
	if errTx != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v18 lên v19: %w", errTx)
	}
	defer func() { _ = tx.Rollback() }()
	for _, step := range steps {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v18 lên v19 (%s): %w", step, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE schema_meta SET version = 19 WHERE id = 1`); err != nil {
		return fmt.Errorf("nâng cấp v18 lên v19 (đóng dấu phiên bản): %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("chốt nâng cấp v18 lên v19: %w", err)
	}
	return nil
}

// upgradeV19ToV20 thêm PHẠM VI NGUỒN: cột scope_refs trên dòng gói và dòng đã
// gắn, pkg_refs (nguồn được dùng của grant) trên key_packages, allowed_refs
// trên packages. Bảng source_caps (trần trên nguồn) và hai chỉ mục sổ chốt do
// lược đồ tạo ngay sau bước này.
//
// Chỉ mục duy nhất của dòng gói dựng lại có thêm scope_refs. Dữ liệu cũ mang
// phạm vi rỗng (mọi nguồn), đúng nghĩa của chúng trước bậc này.
func upgradeV19ToV20(ctx context.Context, db *sql.DB) error {
	steps := make([]string, 0, 5)
	for _, c := range []struct{ bảng, cột, câu string }{
		{"package_windows", "scope_refs", `ALTER TABLE package_windows ADD COLUMN scope_refs TEXT NOT NULL DEFAULT ''`},
		{"key_packages", "scope_refs", `ALTER TABLE key_packages ADD COLUMN scope_refs TEXT NOT NULL DEFAULT ''`},
		{"key_packages", "pkg_refs", `ALTER TABLE key_packages ADD COLUMN pkg_refs TEXT NOT NULL DEFAULT ''`},
		{"packages", "allowed_refs", `ALTER TABLE packages ADD COLUMN allowed_refs TEXT NOT NULL DEFAULT ''`},
	} {
		cóBảng, errTable := tableExists(ctx, db, c.bảng)
		if errTable != nil {
			return fmt.Errorf("nâng cấp v19 lên v20: %w", errTable)
		}
		if !cóBảng {
			continue
		}
		có, errCheck := columnExists(ctx, db, c.bảng, c.cột)
		if errCheck != nil {
			return fmt.Errorf("nâng cấp v19 lên v20: %w", errCheck)
		}
		if !có {
			steps = append(steps, c.câu)
		}
	}
	steps = append(steps, `DROP INDEX IF EXISTS idx_pkgwin_unique`)

	tx, errTx := db.BeginTx(ctx, nil)
	if errTx != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v19 lên v20: %w", errTx)
	}
	defer func() { _ = tx.Rollback() }()
	for _, step := range steps {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v19 lên v20 (%s): %w", step, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE schema_meta SET version = 20 WHERE id = 1`); err != nil {
		return fmt.Errorf("nâng cấp v19 lên v20 (đóng dấu phiên bản): %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("chốt nâng cấp v19 lên v20: %w", err)
	}
	return nil
}

// upgradeV20ToV21 thêm cột per_call_credit (giá cố định theo lượt, đơn vị USD)
// vào pricing_base để các nguồn công khai như LiteLLM lưu được model tính theo
// lượt (ví dụ Cohere Rerank input_cost_per_query).
func upgradeV20ToV21(ctx context.Context, db *sql.DB) error {
	steps := make([]string, 0, 2)
	cóBảng, errTable := tableExists(ctx, db, "pricing_base")
	if errTable != nil {
		return fmt.Errorf("nâng cấp v20 lên v21: %w", errTable)
	}
	if cóBảng {
		có, errCheck := columnExists(ctx, db, "pricing_base", "per_call_credit")
		if errCheck != nil {
			return fmt.Errorf("nâng cấp v20 lên v21: %w", errCheck)
		}
		if !có {
			steps = append(steps, `ALTER TABLE pricing_base ADD COLUMN per_call_credit REAL`)
		}
	}
	tx, errTx := db.BeginTx(ctx, nil)
	if errTx != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v20 lên v21: %w", errTx)
	}
	defer func() { _ = tx.Rollback() }()
	for _, step := range steps {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v20 lên v21 (%s): %w", step, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE schema_meta SET version = 21 WHERE id = 1`); err != nil {
		return fmt.Errorf("nâng cấp v20 lên v21 (đóng dấu phiên bản): %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("chốt nâng cấp v20 lên v21: %w", err)
	}
	return nil
}

// upgradeV21ToV22 thêm bốn bảng cho đường Rerank chính thức (/v1/rerank và
// /v2/rerank): rerank_targets, rerank_protocols, rerank_marks và rerank_providers.
func upgradeV21ToV22(ctx context.Context, db *sql.DB) error {
	steps := []string{
		`CREATE TABLE IF NOT EXISTS rerank_targets (
			credential_id  TEXT NOT NULL,
			model          TEXT NOT NULL,
			upstream       TEXT NOT NULL,
			provider       TEXT NOT NULL,
			dialect        TEXT NOT NULL,
			detected_by    TEXT NOT NULL,
			state          TEXT NOT NULL DEFAULT 'pending',
			state_at       INTEGER NOT NULL DEFAULT 0,
			http_status    INTEGER NOT NULL DEFAULT 0,
			detail         TEXT NOT NULL DEFAULT '',
			usage_reported INTEGER NOT NULL DEFAULT 0,
			enabled        INTEGER NOT NULL DEFAULT 1,
			seen_at        INTEGER NOT NULL,
			PRIMARY KEY (credential_id, model)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_rerank_targets_model ON rerank_targets(model)`,
		`CREATE TABLE IF NOT EXISTS rerank_protocols (
			credential_id TEXT NOT NULL,
			model         TEXT NOT NULL,
			protocol      TEXT NOT NULL,
			state         TEXT NOT NULL,
			http_status   INTEGER NOT NULL DEFAULT 0,
			detail        TEXT NOT NULL DEFAULT '',
			state_at      INTEGER NOT NULL,
			PRIMARY KEY (credential_id, model, protocol)
		)`,
		`CREATE TABLE IF NOT EXISTS rerank_marks (
			model     TEXT PRIMARY KEY,
			marked_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS rerank_providers (
			id         TEXT PRIMARY KEY,
			name       TEXT NOT NULL,
			dialect    TEXT NOT NULL,
			base_url   TEXT NOT NULL DEFAULT '',
			key_from   TEXT NOT NULL DEFAULT '',
			key_cipher BLOB,
			key_nonce  BLOB,
			key_last4  TEXT NOT NULL DEFAULT '',
			proxy_url  TEXT NOT NULL DEFAULT '',
			models     TEXT NOT NULL DEFAULT '[]',
			priority   INTEGER NOT NULL DEFAULT 0,
			disabled   INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
	}
	tx, errTx := db.BeginTx(ctx, nil)
	if errTx != nil {
		return fmt.Errorf("mở giao dịch nâng cấp v21 lên v22: %w", errTx)
	}
	defer func() { _ = tx.Rollback() }()
	for _, step := range steps {
		if _, err := tx.ExecContext(ctx, step); err != nil {
			return fmt.Errorf("nâng cấp v21 lên v22: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE schema_meta SET version = 22 WHERE id = 1`); err != nil {
		return fmt.Errorf("nâng cấp v21 lên v22 (đóng dấu phiên bản): %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("chốt nâng cấp v21 lên v22: %w", err)
	}
	return nil
}
