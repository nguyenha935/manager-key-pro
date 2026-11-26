package store

import "testing"

// TestNangCapV17LenV18 canh phép điền lại tên gói cho đơn cũ: đơn còn trỏ về
// gói lấy tên hiện tại của gói, đơn đã mất liên kết để rỗng vì không còn nguồn
// nào cho tên, và đơn đã có tên thì giữ nguyên.
func TestNangCapV17LenV18(t *testing.T) {
	path := t.TempDir() + "/v17.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	for _, step := range []string{
		`INSERT INTO users (id, username, referral_code, created_at) VALUES ('u', 'nguoimua', 'REF', 1)`,
		`INSERT INTO packages (id, name, price_credit, created_at) VALUES ('p1', 'Pro tháng', 100, 1)`,
		`INSERT INTO orders (id, user_id, package_id, kind, price_credit, status, created_at)
		 VALUES ('con', 'u', 'p1', 'new_key', 100, 'paid', 1)`,
		`INSERT INTO orders (id, user_id, package_id, kind, price_credit, status, created_at)
		 VALUES ('mat', 'u', NULL, 'new_key', 100, 'paid', 2)`,
		`ALTER TABLE orders DROP COLUMN package_name`,
		`UPDATE schema_meta SET version = 17 WHERE id = 1`,
	} {
		if _, err := db.SQL().Exec(step); err != nil {
			t.Fatalf("dựng tệp v17 (%s): %v", step, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("mở và nâng cấp v17 lên v18: %v", errOpen)
	}
	defer func() { _ = db.Close() }()
	var version int
	if err := db.SQL().QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("phiên bản sau nâng cấp = %d (%v), muốn %d", version, err, SchemaVersion)
	}
	want := map[string]string{"con": "Pro tháng", "mat": ""}
	for id, w := range want {
		var got string
		if err := db.SQL().QueryRow(`SELECT package_name FROM orders WHERE id = ?`, id).Scan(&got); err != nil || got != w {
			t.Errorf("đơn %s: tên gói %q (%v), muốn %q", id, got, err, w)
		}
	}
	// Gói đổi tên SAU bậc 18 thì đơn giữ tên lúc điền lại: bậc này chỉ chạy
	// một lần, không bám theo tên của gói.
	if _, err := db.SQL().Exec(`UPDATE packages SET name = 'Pro tháng (mới)' WHERE id = 'p1'`); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.SQL().QueryRow(`SELECT package_name FROM orders WHERE id = 'con'`).Scan(&got); err != nil || got != "Pro tháng" {
		t.Errorf("đơn đổi theo tên mới của gói: %q (%v)", got, err)
	}
}
