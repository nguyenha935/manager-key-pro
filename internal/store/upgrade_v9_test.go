package store

import "testing"

// TestNangCapV8LenV9 canh bậc dọn khoá cài đặt đã chết.
//
// Phép dọn nguy hiểm hơn phép thêm: nó xoá, và xoá nhầm thì không lấy lại được.
// Nên phép kiểm này canh CẢ HAI chiều, và vế thứ hai mới là vế quan trọng: thứ
// phải ở lại có ở lại không.
func TestNangCapV8LenV9(t *testing.T) {
	path := t.TempDir() + "/v8.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}

	phaiXoa := []string{
		"q61_bytes_per_token:claude",
		"q61_bytes_per_token:openai-compatible-relay box",
		"q64_bytes_per_token_model:claude-opus-5",
		"upstream_tail.claude:apikey:a9a9a9a9a9a9",
		"upstream_tail.openai-compatibility:relaya:eaeaeaeaeaea",
		"q49_backfill_cursor",
		"q49_backfill_final_done",
		"q51_relabel_cursor",
		"q51_relabel_standard",
		"q59_host_error_cursor",
		"pricing_last_sync",
	}
	// Bốn nhóm phải ở lại: khoá đang dùng, cài đặt của người vận hành, khoá tỷ
	// giá cũ mà phép di trú còn cần, và một khoá CHỈ GIỐNG tiền tố bị xoá.
	phaiGiu := map[string]string{
		"fx_usd_vnd":        "25876.38",
		"token_ratio_state": `{"global":{"input":5.13}}`,
		"backup_dir":        "/root/sao-luu",
		"backup_warn_days":  "7",
		"vnd_per_usd":       "25876.38",
		// Không phải khoá q61: tiền tố giống nhưng không có dấu hai chấm.
		"q61_bytes_per_token_tong": "4.2",
		// Không phải upstream_tail: thiếu dấu chấm.
		"upstream_tails": "x",
	}

	for _, key := range phaiXoa {
		if _, err := db.SQL().Exec(
			`INSERT INTO settings (key, value) VALUES (?, '1')`, key); err != nil {
			t.Fatalf("dựng khoá %s: %v", key, err)
		}
	}
	for key, value := range phaiGiu {
		if _, err := db.SQL().Exec(
			`INSERT INTO settings (key, value) VALUES (?, ?)`, key, value); err != nil {
			t.Fatalf("dựng khoá %s: %v", key, err)
		}
	}
	if _, err := db.SQL().Exec(`UPDATE schema_meta SET version = 8 WHERE id = 1`); err != nil {
		t.Fatalf("hạ về v8: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("mở và nâng cấp v8 lên v9: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.SQL().QueryRow(
		`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("phiên bản = %d (%v), muốn %d", version, err, SchemaVersion)
	}

	for _, key := range phaiXoa {
		var n int
		if err := db.SQL().QueryRow(
			`SELECT COUNT(*) FROM settings WHERE key = ?`, key).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("khoá chết %q còn lại", key)
		}
	}
	for key, muon := range phaiGiu {
		var got string
		if err := db.SQL().QueryRow(
			`SELECT value FROM settings WHERE key = ?`, key).Scan(&got); err != nil {
			t.Errorf("khoá %q bị xoá oan: %v", key, err)
			continue
		}
		if got != muon {
			t.Errorf("khoá %q = %q, muốn %q", key, got, muon)
		}
	}
}

// TestNangCapV8LenV9KhongXoaKhoaTyGiaCu canh đúng thứ tự đã trả giá để hiểu:
// bậc nâng chạy TRƯỚC phép di trú tỷ giá, nên nó không được phép xoá khoá mà
// phép di trú còn cần đọc.
func TestNangCapV8LenV9KhongXoaKhoaTyGiaCu(t *testing.T) {
	path := t.TempDir() + "/v8-fx.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	if _, err := db.SQL().Exec(
		`INSERT INTO settings (key, value) VALUES ('vnd_per_usd', '25876.38')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().Exec(`UPDATE schema_meta SET version = 8 WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("nâng cấp: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	var value string
	if err := db.SQL().QueryRow(
		`SELECT value FROM settings WHERE key = 'vnd_per_usd'`).Scan(&value); err != nil {
		t.Fatalf("bậc nâng đã xoá tỷ giá cũ TRƯỚC khi di trú, tức mất tỷ giá: %v", err)
	}
	if value != "25876.38" {
		t.Fatalf("tỷ giá cũ = %q", value)
	}
}
