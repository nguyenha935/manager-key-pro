package store

import "testing"

// TestEnsureRelabelStandardResetsOnNewVersion: con trỏ chỉ nói "đã đi hết bảng",
// không nói "đi hết bằng LUẬT NÀO". Không có cổng này thì mỗi lần sửa
// ClassifyFinal phải thêm một migration chỉ để ghi số 0 — và quên một lần là hàng
// cũ đứng nguyên với nhãn của luật cũ, đúng chỗ 16 hàng model_disabled đã lọt.
func TestEnsureRelabelStandardResetsOnNewVersion(t *testing.T) {
	db := raTestDB(t)
	if errCursor := db.Settings().SetInt(SettingRelabelCursor, 12345); errCursor != nil {
		t.Fatalf("seed cursor: %v", errCursor)
	}

	// Lần đầu (chưa có số nào lưu): phải đặt lại con trỏ và ghi số.
	if !db.EnsureRelabelStandard(2) {
		t.Fatalf("luật mới mà không đặt lại con trỏ")
	}
	if got := db.Settings().GetInt(SettingRelabelCursor, -1); got != 0 {
		t.Errorf("con trỏ = %d, muốn 0", got)
	}
	if got := db.Settings().GetInt(SettingRelabelStandard, -1); got != 2 {
		t.Errorf("số phiên bản đã lưu = %d, muốn 2", got)
	}

	// Cùng phiên bản: KHÔNG đặt lại — nếu không janitor quét lại cả bảng mỗi 5 phút.
	if errCursor := db.Settings().SetInt(SettingRelabelCursor, 777); errCursor != nil {
		t.Fatalf("seed cursor 2: %v", errCursor)
	}
	if db.EnsureRelabelStandard(2) {
		t.Errorf("cùng phiên bản mà vẫn đặt lại con trỏ")
	}
	if got := db.Settings().GetInt(SettingRelabelCursor, -1); got != 777 {
		t.Errorf("con trỏ bị xoá mất chỗ dừng: %d", got)
	}

	// Phiên bản sau: đặt lại tiếp.
	if !db.EnsureRelabelStandard(3) {
		t.Errorf("phiên bản 3 mà không đặt lại con trỏ")
	}
	if got := db.Settings().GetInt(SettingRelabelCursor, -1); got != 0 {
		t.Errorf("con trỏ = %d sau khi lên bản 3, muốn 0", got)
	}
}
