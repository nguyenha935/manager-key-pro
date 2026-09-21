package store

import "testing"

// BẬC 15 RỒI BẬC 16: thêm một cột rồi bỏ chính cột ấy.
//
// Bậc 15 thêm requests.request_cached_chars để lưu số ký tự nằm trước điểm cắt
// đệm trong thân, rồi suy phần đệm từ VỊ TRÍ điểm cắt. Phép suy đó sai: đo trên
// thân thật, điểm cắt cuối nằm ở 84 tới 87 phần trăm, nên nó đọc ra gần hết
// thân là đệm và một lượt 1,88 triệu ký tự hiện ra token vào tươi bằng 86. Phần
// đệm thật nằm ở khung usage.
//
// Hai bậc vẫn ở lại trong chuỗi vì tệp đang phục vụ đã đi qua bậc 15. Bộ kiểm
// này neo cả hai đầu: một tệp bậc 14 lên tới bậc hiện hành, và một tệp bậc 15
// ĐANG CÓ cột thì mất cột.

// TestNangCapV14LenBacHienHanh: tệp bậc 14 đi trọn chuỗi, và cột của bậc 15
// không còn ở cuối đường.
func TestNangCapV14LenBacHienHanh(t *testing.T) {
	path := t.TempDir() + "/v14.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO requests (request_id, key_id, user_id, kind, source_format,
			model_requested, model_resolved, request_chars, started_at)
		VALUES ('r-cu', 'k1', 'u1', 'served', 'claude', 'm', 'm', 1234, 1)`); err != nil {
		t.Fatalf("gieo hàng request: %v", err)
	}
	if _, err := db.SQL().Exec(`UPDATE schema_meta SET version = 14 WHERE id = 1`); err != nil {
		t.Fatalf("hạ bậc: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("mở và nâng cấp từ bậc 14: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.SQL().QueryRow(
		`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("phiên bản = %d (%v), muốn %d", version, err, SchemaVersion)
	}
	var đếm int
	if err := db.SQL().QueryRow(`
		SELECT COUNT(*) FROM pragma_table_info('requests')
		 WHERE name = 'request_cached_chars'`).Scan(&đếm); err != nil {
		t.Fatalf("hỏi cột: %v", err)
	}
	if đếm != 0 {
		t.Errorf("cột request_cached_chars vẫn còn sau khi đi trọn chuỗi")
	}
	// Hàng cũ còn nguyên: hai bậc này không được làm mất dữ liệu nào.
	var chars int64
	if err := db.SQL().QueryRow(
		`SELECT request_chars FROM requests WHERE request_id = 'r-cu'`).Scan(&chars); err != nil {
		t.Fatalf("đọc hàng cũ: %v", err)
	}
	if chars != 1234 {
		t.Errorf("hàng cũ mang %d ký tự, muốn 1234", chars)
	}
}

// TestNangCapV15BoCotDaThem dựng đúng hình dạng tệp đang phục vụ: bậc 15, CÓ
// cột. Đây là ca duy nhất bậc 16 thật sự phải làm việc.
func TestNangCapV15BoCotDaThem(t *testing.T) {
	path := t.TempDir() + "/v15.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	for _, step := range []string{
		`ALTER TABLE requests ADD COLUMN request_cached_chars INTEGER NOT NULL DEFAULT 0`,
		`INSERT INTO requests (request_id, key_id, user_id, kind, source_format,
			model_requested, model_resolved, request_chars, request_cached_chars, started_at)
		 VALUES ('r15', 'k1', 'u1', 'served', 'claude', 'm', 'm', 5000, 4800, 2)`,
		`UPDATE schema_meta SET version = 15 WHERE id = 1`,
	} {
		if _, err := db.SQL().Exec(step); err != nil {
			t.Fatalf("dựng tệp v15: %v\n%s", err, step)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("mở và nâng cấp v15 lên v16: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.SQL().QueryRow(
		`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("phiên bản = %d (%v), muốn %d", version, err, SchemaVersion)
	}
	var đếm int
	if err := db.SQL().QueryRow(`
		SELECT COUNT(*) FROM pragma_table_info('requests')
		 WHERE name = 'request_cached_chars'`).Scan(&đếm); err != nil {
		t.Fatalf("hỏi cột: %v", err)
	}
	if đếm != 0 {
		t.Fatalf("cột request_cached_chars vẫn còn sau bậc 16")
	}
	// HÀNG KHÔNG ĐƯỢC MẤT. DROP COLUMN của SQLite dựng lại bảng, nên đây là
	// chốt đáng giá nhất của bậc này.
	var chars int64
	if err := db.SQL().QueryRow(
		`SELECT request_chars FROM requests WHERE request_id = 'r15'`).Scan(&chars); err != nil {
		t.Fatalf("đọc hàng của bậc 15: %v", err)
	}
	if chars != 5000 {
		t.Errorf("hàng bậc 15 mang %d ký tự, muốn 5000", chars)
	}
}
