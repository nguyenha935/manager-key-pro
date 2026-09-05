package store

import "testing"

// Đo trực tiếp: một biểu thức so sánh của SQLite trả 0/1, và mgmtListUsers scan nó
// vào *bool. Nếu driver không đổi được thì CẢ trang user trắng, nên phải đo chứ
// không đoán.
func TestScanComparisonIntoBool(t *testing.T) {
	db := udTestDB(t)
	if _, errCreate := db.Users().Create("co-mat-khau", "hash", "", "user"); errCreate != nil {
		t.Fatalf("tạo user: %v", errCreate)
	}
	if _, errTg := db.Users().Create("chi-telegram", "", "tg1", "user"); errTg != nil {
		t.Fatalf("tạo user telegram: %v", errTg)
	}
	rows, errQuery := db.SQL().Query(
		`SELECT username, COALESCE(password_hash,'') <> '' FROM users ORDER BY username`)
	if errQuery != nil {
		t.Fatalf("truy vấn: %v", errQuery)
	}
	defer rows.Close()
	got := map[string]bool{}
	for rows.Next() {
		var name string
		var has bool
		if errScan := rows.Scan(&name, &has); errScan != nil {
			t.Fatalf("scan vào *bool thất bại: %v", errScan)
		}
		got[name] = has
	}
	if !got["co-mat-khau"] {
		t.Error("user có mật khẩu đọc ra false")
	}
	if got["chi-telegram"] {
		t.Error("user không mật khẩu đọc ra true")
	}
}
