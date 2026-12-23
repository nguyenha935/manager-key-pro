package api

import (
	"net/http"
	"strings"
	"testing"
)

// SỔ settings.set NÓI KHOÁ NÀO ĐÃ ĐỔI (người vận hành yêu cầu 2026-10-06).
//
// Bản trước ghi mỗi "POST /settings": đo trên bản thật thì sáu dòng sổ không
// dòng nào nói được cờ chỉ nhận người có mã giới thiệu bật lúc nào.

func gieoCàiĐặt(t *testing.T, app *App, kv map[string]string) {
	t.Helper()
	for k, v := range kv {
		if _, err := app.DB.SQL().Exec(`INSERT INTO settings (key, value) VALUES (?, ?)`, k, v); err != nil {
			t.Fatalf("gieo cài đặt %s: %v", k, err)
		}
	}
}

// lưuCàiĐặt gọi POST /settings và trả dòng sổ settings.set mới nhất.
func lưuCàiĐặt(t *testing.T, app *App, thân string) string {
	t.Helper()
	if status, body := call(t, app, "POST", "/settings", []byte(thân)); status != http.StatusOK {
		t.Fatalf("POST /settings trả %d %s", status, body)
	}
	var detail string
	if err := app.DB.SQL().QueryRow(`SELECT detail FROM audit_log WHERE action = 'settings.set'
		ORDER BY id DESC LIMIT 1`).Scan(&detail); err != nil {
		t.Fatalf("đọc dòng sổ settings.set: %v", err)
	}
	return detail
}

// TestSoSettingsGhiKhoaDaDoi: trang gửi cả lô khoá, sổ chỉ ghi khoá có giá trị
// khác đi, kèm cũ → mới, xếp theo tên.
func TestSoSettingsGhiKhoaDaDoi(t *testing.T) {
	app := newTestApp(t)
	gieoCàiĐặt(t, app, map[string]string{
		"registration_open": "true", "registration_require_invite": "false", "trusted_ip_header": "",
	})
	got := lưuCàiĐặt(t, app, `{"registration_open":"true","registration_require_invite":"true",
		"min_password_len":"10","trusted_ip_header":"CF-Connecting-IP"}`)
	want := "POST /settings: min_password_len (chưa có) → 10; " +
		"registration_require_invite false → true; trusted_ip_header (trống) → CF-Connecting-IP"
	if got != want {
		t.Fatalf("dòng sổ\n  được %q\n  muốn %q", got, want)
	}
}

// TestSoSettingsKhongGhiGiaTriBiMat: khoá bí mật và khoá chưa khai chỉ ghi tên,
// không bao giờ ghi giá trị, cả cũ lẫn mới.
func TestSoSettingsKhongGhiGiaTriBiMat(t *testing.T) {
	app := newTestApp(t)
	gieoCàiĐặt(t, app, map[string]string{"telegram_bot_token": "CU-123:TOKENCUBIMAT"})
	got := lưuCàiĐặt(t, app, `{"telegram_bot_token":"MOI-456:TOKENMOIBIMAT",
		"telegram_webhook_secret":"WEBHOOKBIMAT","telegram_login_secret":"DANGNHAPBIMAT",
		"khoa_chua_khai":"GIATRILA"}`)
	want := "POST /settings: khoa_chua_khai (đã đổi); telegram_bot_token (đã đổi); " +
		"telegram_login_secret (đã đổi); telegram_webhook_secret (đã đổi)"
	if got != want {
		t.Fatalf("dòng sổ\n  được %q\n  muốn %q", got, want)
	}
	// Xoá một bí mật là đóng cả tuyến dùng nó, nên sổ nói được đó là xoá chứ không phải thay.
	if got, want := lưuCàiĐặt(t, app, `{"telegram_webhook_secret":""}`), "POST /settings: telegram_webhook_secret (đã xoá)"; got != want {
		t.Fatalf("dòng sổ được %q, muốn %q", got, want)
	}
	for _, bíMật := range []string{"TOKENCUBIMAT", "TOKENMOIBIMAT", "WEBHOOKBIMAT", "DANGNHAPBIMAT", "GIATRILA"} {
		if strings.Contains(got, bíMật) {
			t.Fatalf("sổ lộ giá trị %q: %q", bíMật, got)
		}
	}
	for _, k := range []string{"telegram_bot_token", "telegram_webhook_secret", "telegram_login_secret"} {
		if settingAuditValues[k] {
			t.Fatalf("khoá bí mật %s nằm trong danh sách được ghi giá trị", k)
		}
	}
}

// TestSoSettingsKhongDoiGi: bấm Lưu mà không đổi gì vẫn để lại dòng sổ, và
// dòng ấy nói thẳng là không khoá nào đổi.
func TestSoSettingsKhongDoiGi(t *testing.T) {
	app := newTestApp(t)
	gieoCàiĐặt(t, app, map[string]string{"registration_open": "true", "telegram_bot_token": "x"})
	got := lưuCàiĐặt(t, app, `{"registration_open":"true","telegram_bot_token":"x"}`)
	if want := "POST /settings: không khoá nào đổi giá trị"; got != want {
		t.Fatalf("dòng sổ được %q, muốn %q", got, want)
	}
}

// TestSoSettingsCatGiaTriDai: một giá trị dài bị cắt, để một lần dán nhầm
// không biến dòng sổ thành một khối chữ.
func TestSoSettingsCatGiaTriDai(t *testing.T) {
	app := newTestApp(t)
	dài := "https://" + strings.Repeat("a", 300) + ".example"
	got := lưuCàiĐặt(t, app, `{"portal_public_url":"`+dài+`"}`)
	want := "POST /settings: portal_public_url (chưa có) → " + dài[:auditTextMax] + "…"
	if got != want {
		t.Fatalf("dòng sổ\n  được %q\n  muốn %q", got, want)
	}
}
