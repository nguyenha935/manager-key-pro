package store

import "testing"

// TestNangCapV20LenV21 canh bậc thêm cột per_call_credit vào pricing_base.
func TestNangCapV20LenV21(t *testing.T) {
	path := t.TempDir() + "/v20.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	for _, step := range []string{
		`INSERT INTO pricing_base (source, model, input_per_mtok, output_per_mtok, is_publisher, synced_at)
		 VALUES ('litellm', 'gpt-5', 1.0, 2.0, 1, 1)`,
		`ALTER TABLE pricing_base DROP COLUMN per_call_credit`,
		`UPDATE schema_meta SET version = 20 WHERE id = 1`,
	} {
		if _, err := db.SQL().Exec(step); err != nil {
			t.Fatalf("dựng tệp v20 (%s): %v", step, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("mở và nâng cấp v20 lên v21: %v", errOpen)
	}
	defer func() { _ = db.Close() }()
	var version int
	if err := db.SQL().QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("phiên bản sau nâng cấp = %d (%v), muốn %d", version, err, SchemaVersion)
	}
	if _, err := db.SQL().Exec(`INSERT INTO pricing_base (source, model, per_call_credit, is_publisher, synced_at)
		VALUES ('litellm', 'rerank-v3.5', 0.002, 1, 1)`); err != nil {
		t.Fatalf("ghi hàng per_call_credit sau nâng cấp v21: %v", err)
	}
}
