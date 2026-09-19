package keys

import (
	"strings"
	"testing"
)

// TestKhoaDungThiKiemKhoaImLang và ba phép sau canh phép tự kiểm lúc khởi động.
//
// Phép gác duy nhất trước đây là độ dài khoá, và nó KHÔNG bắt được ca đã xảy ra
// thật: khoá đúng 32 byte nhưng không phải khoá đã bọc dữ liệu.
func TestKhoaDungThiKiemKhoaImLang(t *testing.T) {
	db, userID := newDB(t)
	if _, _, err := Create(db, secret, CreateInput{ID: "k_thu", UserID: userID}); err != nil {
		t.Fatalf("tạo key: %v", err)
	}
	if err := KiemKhoa(db, secret); err != nil {
		t.Fatalf("khoá đúng mà báo lỗi: %v", err)
	}
}

// TestKhoaDungDoDaiSaiGiaTriThiBiBat là chính hình dạng của lỗi ngày
// 2026-09-19: cấu hình mang một khoá hợp lệ mà không khớp dữ liệu.
func TestKhoaDungDoDaiSaiGiaTriThiBiBat(t *testing.T) {
	db, userID := newDB(t)
	if _, _, err := Create(db, secret, CreateInput{ID: "k_thu", UserID: userID}); err != nil {
		t.Fatalf("tạo key: %v", err)
	}
	khac := []byte("fedcba9876543210fedcba9876543210")
	if len(khac) != len(secret) {
		t.Fatalf("khoá thử phải cùng độ dài, có %d và %d", len(khac), len(secret))
	}
	err := KiemKhoa(db, khac)
	if err == nil {
		t.Fatal("khoá sai mà phép kiểm im lặng")
	}
	if !strings.Contains(err.Error(), "không giải được") {
		t.Fatalf("thông điệp không nói rõ lý do: %v", err)
	}
}

// TestKiemKhoaKhongLoBanRo canh thông điệp lỗi: nó đi vào journal và đi ra
// /health, nên không được mang bản rõ hay khoá.
func TestKiemKhoaKhongLoBanRo(t *testing.T) {
	db, userID := newDB(t)
	_, plaintext, err := Create(db, secret, CreateInput{ID: "k_thu", UserID: userID})
	if err != nil {
		t.Fatalf("tạo key: %v", err)
	}
	errKiem := KiemKhoa(db, []byte("fedcba9876543210fedcba9876543210"))
	if errKiem == nil {
		t.Fatal("khoá sai mà phép kiểm im lặng")
	}
	if strings.Contains(errKiem.Error(), plaintext) {
		t.Fatal("thông điệp lỗi mang nguyên chuỗi key")
	}
	if strings.Contains(errKiem.Error(), string(secret)) {
		t.Fatal("thông điệp lỗi mang nguyên khoá mã hoá")
	}
}

// TestKhongCoKeyThiKhongPhaiLoi: bản mới dựng chưa có key nào, và đó không
// phải trạng thái hỏng. Thiếu nhánh này thì mọi lần khởi động đầu tiên đều
// treo một cảnh báo đỏ sai.
func TestKhongCoKeyThiKhongPhaiLoi(t *testing.T) {
	db, _ := newDB(t)
	if err := KiemKhoa(db, secret); err != nil {
		t.Fatalf("bảng rỗng mà báo lỗi: %v", err)
	}
}

// TestBanMaGiaiDuocMaBamLechThiBiBat đi vào nhánh so key_hash.
//
// Khoá SAI không tới được nhánh đó: GCM trượt trước, ở phép giải. Nhánh này
// canh một lỗi khác - một hàng mà bản mã và băm không cùng một chuỗi, tức dữ
// liệu tự mâu thuẫn. Thiếu phép kiểm này thì phép so key_hash chưa từng chạy
// một lần nào, và đột biến chứng minh đúng điều đó.
func TestBanMaGiaiDuocMaBamLechThiBiBat(t *testing.T) {
	db, userID := newDB(t)
	if _, _, err := Create(db, secret, CreateInput{ID: "k_thu", UserID: userID}); err != nil {
		t.Fatalf("tạo key: %v", err)
	}
	if _, err := db.SQL().Exec(
		`UPDATE keys SET key_hash = ? WHERE id = ?`, strings.Repeat("0", 64), "k_thu"); err != nil {
		t.Fatalf("làm lệch key_hash: %v", err)
	}
	err := KiemKhoa(db, secret)
	if err == nil {
		t.Fatal("băm lệch mà phép kiểm im lặng")
	}
	if !strings.Contains(err.Error(), "không khớp key_hash") {
		t.Fatalf("thông điệp không nói rõ lý do: %v", err)
	}
}
