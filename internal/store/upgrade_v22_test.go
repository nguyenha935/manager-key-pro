package store

import (
	"path/filepath"
	"testing"
)

func TestNangCapV21LenV22VaOwnServedModelsRerank(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v21.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Hạ ngược về v21 và xoá bốn bảng rerank để thử đường nâng cấp.
	for _, stmt := range []string{
		`DROP TABLE IF EXISTS rerank_targets`,
		`DROP TABLE IF EXISTS rerank_protocols`,
		`DROP TABLE IF EXISTS rerank_marks`,
		`DROP TABLE IF EXISTS rerank_providers`,
		`UPDATE schema_meta SET version = 21 WHERE id = 1`,
	} {
		if _, err := db.SQL().Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db2, err := Open(path)
	if err != nil {
		t.Fatalf("mở lại để nâng cấp v21 lên v22: %v", err)
	}

	var v int
	if err := db2.SQL().QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&v); err != nil || v != SchemaVersion {
		t.Fatalf("phiên bản sau nâng cấp = %d (%v), muốn %d", v, err, SchemaVersion)
	}
	for _, tbl := range []string{
		"rerank_targets", "rerank_protocols", "rerank_marks", "rerank_providers",
		"extra_sources", "extra_source_keys", "extra_targets", "extra_protocols", "extra_marks",
	} {
		var name string
		if err := db2.SQL().QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, tbl).Scan(&name); err != nil {
			t.Fatalf("thiếu bảng %s sau nâng cấp v22: %v", tbl, err)
		}
	}
	now := Now()
	if _, err := db2.SQL().Exec(`
		INSERT INTO rerank_providers (id, name, dialect, base_url, models, created_at, updated_at)
		VALUES ('mkp-rerank:r1', 'Cohere', 'cohere', 'https://api.cohere.com', '[{"name":"rerank-v3.5","alias":"cohere-rerank"}]', ?, ?)`,
		now, now); err != nil {
		t.Fatal(err)
	}
	// Xoá cờ extra_v1_migrated rồi mở lại để kiểm luồng di trú 4C sang extra_sources.
	if _, err := db2.SQL().Exec(`DELETE FROM settings WHERE key = ?`, ExtraV1MigratedKey); err != nil {
		t.Fatal(err)
	}
	if err := db2.Close(); err != nil {
		t.Fatal(err)
	}

	db3, err := Open(path)
	if err != nil {
		t.Fatalf("mở lại để chạy migrateExtraV1: %v", err)
	}
	defer func() { _ = db3.Close() }()

	ms, err := OwnServedModels(db3)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range ms {
		if m.Model == "cohere-rerank" && m.Provider == "mkp-rerank-r1" {
			found = true
		}
	}
	if !found {
		t.Fatalf("OwnServedModels thiếu model của rerank_providers sau di trú 4C: %+v", ms)
	}
}
