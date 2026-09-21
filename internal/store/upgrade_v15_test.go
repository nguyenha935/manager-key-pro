package store

import "testing"

// NÂNG CẤP V14 LÊN V15: chỗ ghi số ký tự thân xin đệm.
//
// Cột này là thứ cho đường tự đếm nói được phần đệm bằng bao nhiêu. Thiếu nó
// thì đường ấy chỉ so được với lời khai theo TỔNG, và một lời khai cộng phần
// đệm hai lần lệch đúng bằng phần đệm ấy nên phép so theo tổng không bao giờ
// chỉ ra được nó: đo trên bản đang phục vụ, 5 lượt khai tổng 100.256 bị chốt
// thành 195.601 và cả 5 lượt tính ra không đồng nào.
func TestNangCapV14LenV15(t *testing.T) {
	path := t.TempDir() + "/v14.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	// Hàng gieo TRƯỚC khi hạ bậc, để nó là một hàng thật của bậc 14.
	if _, err := db.SQL().Exec(`
		INSERT INTO requests (request_id, key_id, user_id, kind, source_format,
			model_requested, model_resolved, request_chars, started_at)
		VALUES ('r-cu', 'k1', 'u1', 'served', 'claude', 'm', 'm', 1234, 1)`); err != nil {
		t.Fatalf("gieo hàng request: %v", err)
	}
	for _, step := range []string{
		`ALTER TABLE requests DROP COLUMN request_cached_chars`,
		`UPDATE schema_meta SET version = 14 WHERE id = 1`,
	} {
		if _, err := db.SQL().Exec(step); err != nil {
			t.Fatalf("dựng tệp v14: %v\n%s", err, step)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("mở và nâng cấp v14 lên v15: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.SQL().QueryRow(
		`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("phiên bản = %d (%v), muốn %d", version, err, SchemaVersion)
	}

	// HÀNG CŨ ĐỂ 0, VÀ ĐÓ LÀ NÓI THẬT. Con số này chỉ đo được lúc thân đi qua,
	// nên điền một giá trị suy ra cho hàng cũ là bịa ra một phép đo chưa từng
	// xảy ra.
	var cu int64
	if err := db.SQL().QueryRow(
		`SELECT request_cached_chars FROM requests WHERE request_id = 'r-cu'`).Scan(&cu); err != nil {
		t.Fatalf("đọc cột mới trên hàng cũ: %v", err)
	}
	if cu != 0 {
		t.Fatalf("hàng cũ mang %d ký tự đệm, muốn 0", cu)
	}

	// Hàng mới ghi được con số thật.
	if _, err := db.SQL().Exec(`
		INSERT INTO requests (request_id, key_id, user_id, kind, source_format,
			model_requested, model_resolved, request_chars, request_cached_chars, started_at)
		VALUES ('r-moi', 'k1', 'u1', 'served', 'claude', 'm', 'm', 5000, 4800, 2)`); err != nil {
		t.Fatalf("hàng mới phải ghi được số ký tự đệm: %v", err)
	}
	var moi int64
	if err := db.SQL().QueryRow(
		`SELECT request_cached_chars FROM requests WHERE request_id = 'r-moi'`).Scan(&moi); err != nil {
		t.Fatalf("đọc hàng mới: %v", err)
	}
	if moi != 4800 {
		t.Fatalf("hàng mới mang %d ký tự đệm, muốn 4800", moi)
	}
}

// TestBac15DongDauDuPhienBanKhiCotDaCo: bậc này phải đóng dấu phiên bản KỂ CẢ
// khi không có gì để làm.
//
// Bản đầu của nó thoát ngay khi cột đã có, nên một tệp đã có cột mắc ở bậc 14
// mãi và mọi lần mở đều chết ở phép kiểm phiên bản.
func TestBac15DongDauDuPhienBanKhiCotDaCo(t *testing.T) {
	path := t.TempDir() + "/v14-co-cot.db"
	db, errOpen := Open(path)
	if errOpen != nil {
		t.Fatal(errOpen)
	}
	// Hạ bậc mà GIỮ cột: đúng hình dạng tệp mà bản đầu bỏ sót.
	if _, err := db.SQL().Exec(`UPDATE schema_meta SET version = 14 WHERE id = 1`); err != nil {
		t.Fatalf("hạ bậc: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, errOpen = Open(path)
	if errOpen != nil {
		t.Fatalf("mở tệp bậc 14 đã có cột: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	var version int
	if err := db.SQL().QueryRow(
		`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); err != nil || version != SchemaVersion {
		t.Fatalf("phiên bản = %d (%v), muốn %d", version, err, SchemaVersion)
	}
}
