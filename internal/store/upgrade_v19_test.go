package store

import "testing"

// TestNangCapV18LenV19 canh bậc thêm phạm vi model: hai cột mới có mặt, dữ liệu
// cũ mang phạm vi rỗng (mọi model), và chỉ mục duy nhất của dòng gói được dựng
// lại có thêm phạm vi — hai dòng cùng đơn vị, cùng chu kỳ khác phạm vi thì hợp
// lệ, cùng phạm vi thì vẫn bị chặn.
func TestNangCapV18LenV19(t *testing.T) {
	path := t.TempDir() + "/v18.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	for _, step := range []string{
		`INSERT INTO packages (id, name, price_credit, created_at) VALUES ('p1', 'Pro', 0, 1)`,
		`INSERT INTO package_windows (id, package_id, window_hours, dimension, total_amount, created_at)
		 VALUES ('w1', 'p1', 24, 'token', 1000, 1)`,
		`DROP INDEX idx_pkgwin_unique`,
		`ALTER TABLE package_windows DROP COLUMN scope_models`,
		`ALTER TABLE key_packages DROP COLUMN scope_models`,
		`CREATE UNIQUE INDEX idx_pkgwin_unique ON package_windows(package_id, window_hours, dimension)`,
		`UPDATE schema_meta SET version = 18 WHERE id = 1`,
	} {
		if _, err := db.SQL().Exec(step); err != nil {
			t.Fatalf("dựng tệp v18 (%s): %v", step, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("mở và nâng cấp v18 lên v19: %v", errOpen)
	}
	defer func() { _ = db.Close() }()
	var version int
	if err := db.SQL().QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("phiên bản sau nâng cấp = %d (%v), muốn %d", version, err, SchemaVersion)
	}
	var scope string
	if err := db.SQL().QueryRow(`SELECT scope_models FROM package_windows WHERE id = 'w1'`).Scan(&scope); err != nil || scope != "" {
		t.Fatalf("dòng cũ mang phạm vi %q (%v), muốn rỗng", scope, err)
	}
	if _, err := db.SQL().Exec(`SELECT scope_models FROM key_packages LIMIT 1`); err != nil {
		t.Fatalf("key_packages thiếu cột scope_models: %v", err)
	}
	if _, err := db.SQL().Exec(`INSERT INTO package_windows (id, package_id, window_hours, dimension, total_amount, created_at, scope_models)
		VALUES ('w2', 'p1', 24, 'token', 200, 1, '["claude-opus-*"]')`); err != nil {
		t.Fatalf("dòng cùng đơn vị, cùng chu kỳ, khác phạm vi bị từ chối: %v", err)
	}
	if _, err := db.SQL().Exec(`INSERT INTO package_windows (id, package_id, window_hours, dimension, total_amount, created_at, scope_models)
		VALUES ('w3', 'p1', 24, 'token', 300, 1, '["claude-opus-*"]')`); err == nil {
		t.Fatal("dòng trùng cả phạm vi mà vẫn ghi được: chỉ mục duy nhất không có cột phạm vi")
	}
}
