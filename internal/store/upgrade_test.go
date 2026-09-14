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
		`ALTER TABLE upstream_accounts DROP COLUMN status_message`,
		`ALTER TABLE upstream_accounts DROP COLUMN unavailable`,
		`ALTER TABLE upstream_accounts DROP COLUMN retry_after`,
		`INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok, cache_read_per_mtok, cache_write_per_mtok, hold_multiplier, origin, updated_at) VALUES ('moi', 1, 2, 2, 1, 1, 1.5, 'seed', 1)`,
		`INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok, cache_read_per_mtok, cache_write_per_mtok, hold_multiplier, origin, updated_at) VALUES ('admin-dat', 1, 2, 2, 1, 1, 1.5, 'admin', 1)`,
		`INSERT INTO settings (key, value) VALUES ('pricing_seeded', '1'), ('pricing_sync_hours', '24'), ('portal_path', '/user')`,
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
	var version int
	if err := db.SQL().QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != 4 {
		t.Fatalf("phiên bản = %d (%v), muốn 4", version, err)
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
