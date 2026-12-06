package store

import "testing"

// TestNangCapV19LenV20 canh bậc thêm phạm vi nguồn: bốn cột mới có mặt, bảng
// trần trên nguồn có sẵn, và chỉ mục duy nhất của dòng gói có thêm phạm vi
// nguồn.
func TestNangCapV19LenV20(t *testing.T) {
	path := t.TempDir() + "/v19.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	for _, step := range []string{
		`INSERT INTO packages (id, name, price_credit, created_at) VALUES ('p1', 'Pro', 0, 1)`,
		`INSERT INTO package_windows (id, package_id, window_hours, dimension, total_amount, created_at)
		 VALUES ('w1', 'p1', 24, 'token', 1000, 1)`,
		`DROP INDEX idx_pkgwin_unique`,
		`ALTER TABLE package_windows DROP COLUMN scope_refs`,
		`ALTER TABLE key_packages DROP COLUMN scope_refs`,
		`ALTER TABLE key_packages DROP COLUMN pkg_refs`,
		`ALTER TABLE packages DROP COLUMN allowed_refs`,
		`DROP TABLE source_caps`,
		`CREATE UNIQUE INDEX idx_pkgwin_unique ON package_windows(package_id, window_hours, dimension, scope_models)`,
		`UPDATE schema_meta SET version = 19 WHERE id = 1`,
	} {
		if _, err := db.SQL().Exec(step); err != nil {
			t.Fatalf("dựng tệp v19 (%s): %v", step, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("mở và nâng cấp v19 lên v20: %v", errOpen)
	}
	defer func() { _ = db.Close() }()
	var version int
	if err := db.SQL().QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("phiên bản sau nâng cấp = %d (%v), muốn %d", version, err, SchemaVersion)
	}
	for _, q := range []string{
		`SELECT scope_refs FROM package_windows LIMIT 1`,
		`SELECT scope_refs, pkg_refs FROM key_packages LIMIT 1`,
		`SELECT allowed_refs FROM packages LIMIT 1`,
		`SELECT ref, dimension, amount, window_hours FROM source_caps LIMIT 1`,
	} {
		if _, err := db.SQL().Exec(q); err != nil {
			t.Fatalf("thiếu cột hoặc bảng sau nâng cấp (%s): %v", q, err)
		}
	}
	if _, err := db.SQL().Exec(`INSERT INTO package_windows (id, package_id, window_hours, dimension, total_amount, created_at, scope_refs)
		VALUES ('w2', 'p1', 24, 'token', 200, 1, '["kiro"]')`); err != nil {
		t.Fatalf("dòng cùng đơn vị, cùng chu kỳ, khác phạm vi nguồn bị từ chối: %v", err)
	}
}
