package store

import (
	"database/sql"
	"os"
	"testing"
)

// TestNangCapTrenBanSaoProd chạy bậc nâng cấp 1→2 trên một BẢN SAO của tệp dữ
// liệu thật, do biến môi trường MKP_UPGRADE_DB trỏ tới. Không có biến thì bỏ
// qua: phép kiểm này là bước bắt buộc trước khi triển khai, không phải phép
// kiểm chạy mọi lúc.
//
// Nó canh ba thứ: số hàng từng bảng không đổi, không hàng nào vi phạm khoá
// ngoại, và bản chụp tên đã được điền cho mọi request có key còn tồn tại.
func TestNangCapTrenBanSaoProd(t *testing.T) {
	path := os.Getenv("MKP_UPGRADE_DB")
	if path == "" {
		t.Skip("đặt MKP_UPGRADE_DB=<bản sao mkp.db> để chạy")
	}
	raw, errOpen := sql.Open("sqlite", path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	count := func(table string) int {
		var n int
		if err := raw.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
			t.Fatalf("đếm %s: %v", table, err)
		}
		return n
	}
	tables := []string{"requests", "keys", "key_packages", "orders", "credit_ledger", "hold_lines", "settlements", "attempts", "holds"}
	before := map[string]int{}
	for _, tb := range tables {
		before[tb] = count(tb)
	}
	_ = raw.Close()

	db, errDB := Open(path)
	if errDB != nil {
		t.Fatalf("mở và nâng cấp: %v", errDB)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.SQL().QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("phiên bản sau nâng cấp = %d (%v), mong %d", version, err, SchemaVersion)
	}
	for _, tb := range tables {
		var n int
		if err := db.SQL().QueryRow(`SELECT COUNT(*) FROM ` + tb).Scan(&n); err != nil {
			t.Fatalf("đếm %s sau nâng cấp: %v", tb, err)
		}
		if n != before[tb] {
			t.Errorf("%s: %d hàng trước, %d hàng sau", tb, before[tb], n)
		}
	}
	rows, errFK := db.SQL().Query(`PRAGMA foreign_key_check`)
	if errFK != nil {
		t.Fatal(errFK)
	}
	bad := 0
	for rows.Next() {
		bad++
	}
	_ = rows.Close()
	if bad != 0 {
		t.Errorf("%d hàng vi phạm khoá ngoại sau nâng cấp", bad)
	}
	var missing int
	if err := db.SQL().QueryRow(`
		SELECT COUNT(*) FROM requests r
		 WHERE r.key_name = '' AND r.key_last4 = ''
		   AND EXISTS (SELECT 1 FROM keys k WHERE k.id = r.key_id)`).Scan(&missing); err != nil {
		t.Fatal(err)
	}
	if missing != 0 {
		t.Errorf("%d request có key còn tồn tại mà không được chụp tên", missing)
	}
	var withAuth, labeled int
	_ = db.SQL().QueryRow(`SELECT COUNT(*), SUM(auth_label <> '' OR auth_base_url <> '') FROM requests WHERE selected_auth_id <> ''`).Scan(&withAuth, &labeled)
	t.Logf("request có credential: %d, đã chụp nhãn/địa chỉ: %d", withAuth, labeled)
}

// TestNangCapV3LenV4 dựng một tệp v3 từ tệp v4 rồi mở lại: ba cột trạng thái
// phải xuất hiện, giá mồi và hai cài đặt cũ phải biến mất, giá admin đặt phải
// còn nguyên.
func TestNangCapV3LenV4(t *testing.T) {
	path := t.TempDir() + "/v3.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	for _, step := range []string{
		// Lùi cả các cột của bậc sau, vì tệp mẫu dựng từ lược đồ mới nhất và
		// thang nâng cấp sẽ chạy tiếp qua mọi bậc còn lại.
		`ALTER TABLE pricing_alias DROP COLUMN origin`,
		`ALTER TABLE pricing_alias DROP COLUMN auto_reason`,
		`DROP VIEW IF EXISTS request_view`,
		`ALTER TABLE requests DROP COLUMN model_cloaked`,
		`ALTER TABLE upstream_accounts DROP COLUMN status_message`,
		`ALTER TABLE upstream_accounts DROP COLUMN unavailable`,
		`ALTER TABLE upstream_accounts DROP COLUMN retry_after`,
		`INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok, cache_read_per_mtok, cache_write_per_mtok, hold_multiplier, origin, updated_at) VALUES ('moi', 1, 2, 2, 1, 1, 1.5, 'seed', 1)`,
		`INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok, cache_read_per_mtok, cache_write_per_mtok, hold_multiplier, origin, updated_at) VALUES ('admin-dat', 1, 2, 2, 1, 1, 1.5, 'admin', 1)`,
		`INSERT INTO settings (key, value) VALUES ('pricing_seeded', '1'), ('pricing_sync_hours', '24'), ('portal_path', '/user')`,
		`ALTER TABLE key_packages DROP COLUMN used_cycle`,
		`ALTER TABLE settlements DROP COLUMN token_note`,
		`UPDATE schema_meta SET version = 3 WHERE id = 1`,
	} {
		if _, err := db.SQL().Exec(step); err != nil {
			t.Fatalf("dựng tệp v3: %v\n%s", err, step)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("mở và nâng cấp v3→v4: %v", errOpen)
	}
	defer func() { _ = db.Close() }()
	// Mở một tệp cũ chạy TRỌN thang nâng cấp, không dừng ở bậc đang kiểm, nên
	// con số mong đợi là phiên bản hiện hành chứ không phải bậc kế tiếp.
	var version int
	if err := db.SQL().QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("phiên bản = %d (%v), muốn %d", version, err, SchemaVersion)
	}
	if _, err := db.SQL().Exec(`INSERT INTO upstream_accounts (id, provider, status, unavailable, retry_after, status_message, first_seen, last_seen) VALUES ('x', 'claude', 'active', 1, 5, 'cooldown', 1, 1)`); err != nil {
		t.Fatalf("ba cột mới phải ghi được: %v", err)
	}
	var origins string
	if err := db.SQL().QueryRow(`SELECT COALESCE(GROUP_CONCAT(origin), '') FROM pricing`).Scan(&origins); err != nil {
		t.Fatal(err)
	}
	if origins != "admin" {
		t.Fatalf("bảng giá sau nâng cấp còn %q, muốn chỉ admin", origins)
	}
	var keys string
	if err := db.SQL().QueryRow(`SELECT GROUP_CONCAT(key) FROM settings WHERE key IN ('pricing_seeded', 'pricing_sync_hours', 'portal_path')`).Scan(&keys); err != nil {
		t.Fatal(err)
	}
	if keys != "portal_path" {
		t.Fatalf("cài đặt còn lại %q, muốn chỉ portal_path", keys)
	}
}

// TestNangCapV4LenV5 dựng một tệp v4 từ tệp v5 rồi mở lại: ba cột mới phải xuất
// hiện đúng mặc định, hàng tên gọi khác cũ phải được coi là của người vận hành,
// và khung nhìn phải lộ ra cột mới mà không cần ai dựng lại nó bằng tay.
func TestNangCapV4LenV5(t *testing.T) {
	path := t.TempDir() + "/v4.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	for _, step := range []string{
		`INSERT INTO pricing_alias (alias, target, note, origin, updated_at) VALUES ('ten-cu', 'dich', 'ghi chu', 'admin', 1)`,
		`ALTER TABLE pricing_alias DROP COLUMN origin`,
		`ALTER TABLE pricing_alias DROP COLUMN auto_reason`,
		`DROP VIEW IF EXISTS request_view`,
		`ALTER TABLE requests DROP COLUMN model_cloaked`,
		`ALTER TABLE key_packages DROP COLUMN used_cycle`,
		`ALTER TABLE settlements DROP COLUMN token_note`,
		`UPDATE schema_meta SET version = 4 WHERE id = 1`,
	} {
		if _, err := db.SQL().Exec(step); err != nil {
			t.Fatalf("dựng tệp v4: %v\n%s", err, step)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("mở và nâng cấp v4→v5: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.SQL().QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("phiên bản = %d (%v), muốn %d", version, err, SchemaVersion)
	}
	var origin, reason string
	if err := db.SQL().QueryRow(
		`SELECT origin, auto_reason FROM pricing_alias WHERE alias = 'ten-cu'`).
		Scan(&origin, &reason); err != nil {
		t.Fatalf("đọc hàng tên gọi khác cũ: %v", err)
	}
	if origin != "admin" || reason != "" {
		t.Fatalf("hàng cũ có xuất xứ %q lý do %q, muốn admin và rỗng", origin, reason)
	}
	if _, err := db.SQL().Exec(
		`INSERT INTO pricing_alias (alias, target, origin, auto_reason, updated_at) VALUES ('tu-map', 'dich', 'auto', '{}', 1)`); err != nil {
		t.Fatalf("hai cột mới phải ghi được: %v", err)
	}
	// Khung nhìn phải tự dựng lại và lộ cột mới.
	var cloaked string
	if err := db.SQL().QueryRow(`SELECT COALESCE(MAX(model_cloaked), '') FROM request_view`).Scan(&cloaked); err != nil {
		t.Fatalf("khung nhìn không lộ cột mới: %v", err)
	}
}

// TestNangCapV5LenV6 canh bậc thêm bảng ảnh giao diện.
//
// Bậc này chỉ gồm CREATE TABLE IF NOT EXISTS, nên phép kiểm hỏi đúng hai điều:
// bảng có mặt sau khi nâng cấp, và không hàng dữ liệu nào bị đụng tới.
func TestNangCapV5LenV6(t *testing.T) {
	path := t.TempDir() + "/v5.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	for _, step := range []string{
		`INSERT INTO settings (key, value) VALUES ('ui_background', 'dots')`,
		`DROP TABLE ui_assets`,
		`ALTER TABLE key_packages DROP COLUMN used_cycle`,
		`ALTER TABLE settlements DROP COLUMN token_note`,
		`UPDATE schema_meta SET version = 5 WHERE id = 1`,
	} {
		if _, err := db.SQL().Exec(step); err != nil {
			t.Fatalf("dựng tệp v5: %v\n%s", err, step)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("mở và nâng cấp v5 lên v6: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.SQL().QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("phiên bản = %d (%v), muốn %d", version, err, SchemaVersion)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO ui_assets (id, content_type, bytes, size, uploaded_at)
		VALUES ('background', 'image/png', x'89504e47', 4, 1)`); err != nil {
		t.Fatalf("bảng mới phải ghi được: %v", err)
	}
	var value string
	if err := db.SQL().QueryRow(
		`SELECT value FROM settings WHERE key = 'ui_background'`).Scan(&value); err != nil || value != "dots" {
		t.Fatalf("cài đặt cũ = %q (%v), muốn dots", value, err)
	}
}

// TestNangCapV11LenV12 canh bậc nới cột hệ số hold của bảng giá.
//
// Hai điều, và điều thứ hai mới là điều dễ làm hỏng nhất: cột phải NHẬN được
// NULL sau khi nâng cấp, và hàng đã có phải còn NGUYÊN con số cũ. Bậc này viết
// lại cả bảng nên một chữ sai ở câu chép là mất sạch bảng giá của người vận
// hành, mà mất im lặng chứ không báo gì.
func TestNangCapV11LenV12(t *testing.T) {
	path := t.TempDir() + "/v11.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	// Dựng lại đúng hình dạng cột cũ: NOT NULL DEFAULT 1.5, tức "chưa đặt" và
	// "đặt đúng 1,5" là cùng một giá trị.
	for _, step := range []string{
		`DROP TABLE pricing`,
		`CREATE TABLE pricing (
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
		`INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
			cache_read_per_mtok, cache_write_per_mtok, per_call_credit, hold_multiplier,
			origin, updated_at)
		 VALUES ('cu', 2000000, 13000000, 13000000, 4000000, 2000000, NULL, 2.5, 'admin', 7)`,
		`UPDATE schema_meta SET version = 11 WHERE id = 1`,
	} {
		if _, err := db.SQL().Exec(step); err != nil {
			t.Fatalf("dựng tệp v11: %v\n%s", err, step)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("mở và nâng cấp v11→v12: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.SQL().QueryRow(
		`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("phiên bản = %d (%v), muốn %d", version, err, SchemaVersion)
	}

	// Cột nhận được NULL: đó là cả lý do của bậc này.
	if _, err := db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
			hold_multiplier, origin, updated_at)
		 VALUES ('moi', 1, 2, 2, NULL, 'admin', 8)`); err != nil {
		t.Fatalf("cột hệ số hold vẫn không nhận NULL: %v", err)
	}

	// Hàng cũ còn nguyên. Bậc này KHÔNG viết lại dữ liệu: đổi 1,5 thành NULL
	// gọn hơn nhưng là tự quyết thay người vận hành.
	var hold sql.NullFloat64
	var input float64
	if err := db.SQL().QueryRow(
		`SELECT hold_multiplier, input_per_mtok FROM pricing WHERE model = 'cu'`).
		Scan(&hold, &input); err != nil {
		t.Fatalf("hàng giá cũ biến mất sau khi nâng cấp: %v", err)
	}
	if !hold.Valid || hold.Float64 != 2.5 {
		t.Fatalf("hệ số hold của hàng cũ = %v (có: %v), muốn 2,5", hold.Float64, hold.Valid)
	}
	if input != 2000000 {
		t.Fatalf("giá token vào của hàng cũ = %v, muốn 2000000", input)
	}
}

// TestNangCapV12LenV13 canh bậc của tập credential gói.
//
// Bậc này làm ba việc khác nhau và mỗi việc có một cách sai riêng: thêm cột
// vào bốn bảng, thêm một bảng mới, và ĐIỀN mã đơn cho đơn cũ. Phép kiểm dựng
// lại một tệp v12 có dữ liệu thật rồi hỏi cả ba.
//
// Tệp "v12" dựng bằng cách mở tệp MỚI rồi gỡ đúng những thứ bậc 13 thêm vào,
// đúng khuôn các phép kiểm nâng bậc khác. Vì thế mọi ALTER trong bậc này phải
// đi qua columnExists: chạy thẳng sẽ gặp cột đã có và báo trùng tên.
func TestNangCapV12LenV13(t *testing.T) {
	path := t.TempDir() + "/v12.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO packages (id, name, description, price_credit, duration_days,
			allowed_models, rpm, visible, created_at)
		VALUES ('pkg1', 'gói cũ', '', 1000, 30, '[]', 60, 1, 1)`); err != nil {
		t.Fatalf("gieo gói: %v", err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO users (id, username, referral_code, created_at)
		VALUES ('u1', 'nguoimua', 'ref-u1', 1)`); err != nil {
		t.Fatalf("gieo người dùng: %v", err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO orders (id, user_id, package_id, kind, price_credit, status, created_at)
		VALUES ('ord1', 'u1', 'pkg1', 'new_key', 1000, 'paid', 1),
		       ('ord2', 'u1', 'pkg1', 'topup', 1000, 'paid', 2)`); err != nil {
		t.Fatalf("gieo đơn: %v", err)
	}
	for _, step := range []string{
		`DROP TABLE package_credentials`,
		`ALTER TABLE packages DROP COLUMN log_mode`,
		`ALTER TABLE packages DROP COLUMN binding_mode`,
		`ALTER TABLE packages DROP COLUMN binding_strategy`,
		`ALTER TABLE packages DROP COLUMN overflow_to_wallet`,
		`ALTER TABLE packages DROP COLUMN ip_allowlist`,
		`ALTER TABLE packages DROP COLUMN max_per_user`,
		`ALTER TABLE packages DROP COLUMN stock_total`,
		`ALTER TABLE packages DROP COLUMN sell_until`,
		`ALTER TABLE packages DROP COLUMN retired_at`,
		`ALTER TABLE packages DROP COLUMN purge_at`,
		`ALTER TABLE packages DROP COLUMN replaces_id`,
		`ALTER TABLE key_packages DROP COLUMN pkg_models`,
		`ALTER TABLE key_packages DROP COLUMN pkg_rpm`,
		`ALTER TABLE key_packages DROP COLUMN purge_on_exhaust`,
		// Chỉ mục phải rời trước cột nó đọc: SQLite từ chối gỡ một cột còn
		// chỉ mục trỏ vào.
		`DROP INDEX IF EXISTS idx_settle_group`,
		`ALTER TABLE settlements DROP COLUMN group_id`,
		`ALTER TABLE orders DROP COLUMN ref_id`,
		`UPDATE schema_meta SET version = 12 WHERE id = 1`,
	} {
		if _, err := db.SQL().Exec(step); err != nil {
			t.Fatalf("dựng tệp v12: %v\n%s", err, step)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("mở và nâng cấp v12 lên v13: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.SQL().QueryRow(
		`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("phiên bản = %d (%v), muốn %d", version, err, SchemaVersion)
	}

	// Bảng mới phải ghi được, kèm cả ràng buộc trần lớn hơn 0.
	if _, err := db.SQL().Exec(`
		INSERT INTO package_credentials (package_id, account_ref, cap_dimension,
			cap_amount, cap_window_hours, created_at)
		VALUES ('pkg1', 'claude:claude:apikey:fd74e9378020', 'token', 5000, 24, 1)`); err != nil {
		t.Fatalf("bảng mới phải ghi được: %v", err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO package_credentials (package_id, account_ref, cap_dimension,
			cap_amount, cap_window_hours, created_at)
		VALUES ('pkg1', 'codex', 'token', 0, 0, 1)`); err == nil {
		t.Error("trần bằng 0 phải bị ràng buộc của bảng chặn")
	}

	// Cột NULL được phải NULL, không phải 0: NULL là vô hạn, 0 là ngừng bán, và
	// một cột NOT NULL DEFAULT 0 sẽ biến mọi gói cũ thành gói ngừng bán.
	var maxPerUser, stockTotal *int64
	if err := db.SQL().QueryRow(
		`SELECT max_per_user, stock_total FROM packages WHERE id = 'pkg1'`).Scan(
		&maxPerUser, &stockTotal); err != nil {
		t.Fatalf("đọc điều kiện bán: %v", err)
	}
	if maxPerUser != nil || stockTotal != nil {
		t.Errorf("gói cũ có max_per_user=%v stock_total=%v, muốn cả hai NULL",
			maxPerUser, stockTotal)
	}

	// Mã đơn phải được ĐIỀN, và điền thành giá trị KHÁC NHAU cho từng đơn của
	// cùng một người: đó là điều kiện để chỉ mục duy nhất (user_id, ref_id) của
	// đợt sau dựng được.
	mã := map[string]string{}
	rows, errRows := db.SQL().Query(`SELECT id, ref_id FROM orders ORDER BY id`)
	if errRows != nil {
		t.Fatalf("đọc đơn: %v", errRows)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, ref string
		if err := rows.Scan(&id, &ref); err != nil {
			t.Fatalf("đọc hàng đơn: %v", err)
		}
		mã[id] = ref
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("duyệt đơn: %v", err)
	}
	if mã["ord1"] != "legacy:ord1" || mã["ord2"] != "legacy:ord2" {
		t.Errorf("mã đơn sau nâng cấp = %v, muốn legacy:<id> cho từng đơn", mã)
	}

	// Và dữ liệu cũ không bị đụng tới.
	var tên string
	if err := db.SQL().QueryRow(
		`SELECT name FROM packages WHERE id = 'pkg1'`).Scan(&tên); err != nil || tên != "gói cũ" {
		t.Fatalf("tên gói cũ = %q (%v), muốn gói cũ", tên, err)
	}
}

// TestNangCapV13LenV14 canh bậc mở trần CHUNG CHO CẢ ĐỢT BÁN.
//
// Phép kiểm quan trọng nhất ở đây KHÔNG phải "cột có mặt": nó là "dòng đã khai
// trước bậc này vẫn đếm riêng từng người mua". Một bậc lược đồ được thêm nghĩa,
// nhưng không được đổi nghĩa của dữ liệu đã có, và ở đây đổi nghĩa là biến mọi
// trần riêng của mọi gói đang bán thành trần chung, tức bán ít hơn đã hứa.
func TestNangCapV13LenV14(t *testing.T) {
	path := t.TempDir() + "/v13.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO packages (id, name, description, price_credit, duration_days,
			allowed_models, rpm, visible, created_at)
		VALUES ('pkg1', 'gói bậc 13', '', 1000, 30, '[]', 60, 1, 1)`); err != nil {
		t.Fatalf("gieo gói: %v", err)
	}
	// Dòng credential gieo TRƯỚC khi hạ bậc, để nó là một hàng thật của bậc 13.
	if _, err := db.SQL().Exec(`
		INSERT INTO package_credentials (package_id, account_ref, cap_dimension,
			cap_amount, cap_window_hours, created_at)
		VALUES ('pkg1', 'claude:claude:apikey:abc123', 'token', 1000000, 0, 1)`); err != nil {
		t.Fatalf("gieo dòng credential: %v", err)
	}
	for _, step := range []string{
		// Chỉ mục rời trước cột, đúng thứ tự mà SQLite đòi.
		`DROP INDEX IF EXISTS idx_kp_package`,
		`ALTER TABLE package_credentials DROP COLUMN cap_scope`,
		`UPDATE schema_meta SET version = 13 WHERE id = 1`,
	} {
		if _, err := db.SQL().Exec(step); err != nil {
			t.Fatalf("dựng tệp v13: %v\n%s", err, step)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("mở và nâng cấp v13 lên v14: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.SQL().QueryRow(
		`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("phiên bản = %d (%v), muốn %d", version, err, SchemaVersion)
	}

	// NGHĨA CŨ GIỮ NGUYÊN: hàng của bậc 13 phải đếm riêng từng người mua.
	var phạmVi string
	if err := db.SQL().QueryRow(
		`SELECT cap_scope FROM package_credentials WHERE package_id = 'pkg1'`).Scan(&phạmVi); err != nil {
		t.Fatalf("đọc phạm vi trần: %v", err)
	}
	if phạmVi != "per_buyer" {
		t.Fatalf("phạm vi của hàng bậc 13 = %q, muốn per_buyer", phạmVi)
	}

	// Phạm vi chung ghi được.
	if _, err := db.SQL().Exec(`
		INSERT INTO package_credentials (package_id, account_ref, cap_dimension,
			cap_amount, cap_window_hours, cap_scope, created_at)
		VALUES ('pkg1', 'codex', 'request', 500, 24, 'shared', 1)`); err != nil {
		t.Fatalf("ghi dòng phạm vi chung: %v", err)
	}

	// Chỉ mục của đường đọc chung phải có mặt: thiếu nó thì mỗi lượt qua cổng
	// gói là một lần quét trọn bảng grant, và đó là một lỗi chỉ đo được bằng
	// thời gian chứ không bằng một câu trả lời sai.
	//
	// PHÉP NÀY CANH SỰ CÓ MẶT, KHÔNG CANH AI TẠO RA NÓ — nói rõ để không ai đọc
	// quá. Chỉ mục do tệp lược đồ dựng, và tệp lược đồ chạy sau chuỗi nâng cấp,
	// nên một câu tạo chỉ mục đặt trong hàm nâng cấp KHÔNG làm phép này đỏ khi
	// bị gỡ (đã thử: xanh) — vì thế câu ấy đã được bỏ khỏi bậc 14. Phép này đỏ
	// khi chỉ mục vắng khỏi TỆP LƯỢC ĐỒ (đã thử: đỏ), tức khi một bản dọn dẹp
	// về sau gỡ nó mà không ai nhận ra cổng gói đang đọc qua đó.
	var sốChỉMục int
	if err := db.SQL().QueryRow(`SELECT COUNT(*) FROM sqlite_master
		WHERE type = 'index' AND name = 'idx_kp_package'`).Scan(&sốChỉMục); err != nil {
		t.Fatalf("đếm chỉ mục: %v", err)
	}
	if sốChỉMục != 1 {
		t.Fatalf("chỉ mục idx_kp_package đếm được %d, muốn 1", sốChỉMục)
	}
}
