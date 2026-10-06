package portal

import (
	"net/http"
	"strings"
	"testing"
)

// MÃ GIỚI THIỆU BẮT BUỘC Ở CẢ ĐƯỜNG TELEGRAM (Cậu báo 2026-10-06).
//
// Bật "chỉ nhận đăng ký qua liên kết giới thiệu" thì đường mật khẩu chặn đúng,
// còn đường Telegram vẫn tạo tài khoản không cần mã: đo trên bản thật ngày
// 2026-10-05 có một tài khoản chờ duyệt tạo bằng Telegram, không mã giới thiệu,
// trong lúc cờ đang bật. Người dùng bấm lại nút thì thấy chữ đỏ "tài khoản đang
// bị khoá hoặc chờ duyệt".

// mãGiớiThiệuCủa tạo một người giới thiệu qua tuyến công khai và trả mã của họ.
func mãGiớiThiệuCủa(t *testing.T, h *harness, tên string) (mã, id string) {
	t.Helper()
	c := h.register(tên, "matkhaurat-dai")
	id = h.userID(c)
	if err := h.db.SQL().QueryRow(`SELECT referral_code FROM users WHERE id = ?`, id).Scan(&mã); err != nil || mã == "" {
		t.Fatalf("đọc mã giới thiệu của %s: %q %v", tên, mã, err)
	}
	return mã, id
}

func đếmTàiKhoảnTelegram(t *testing.T, h *harness, telegramID int64) int {
	t.Helper()
	var n int
	if err := h.db.SQL().QueryRow(`SELECT COUNT(*) FROM users WHERE telegram_id = ?`, telegramID).Scan(&n); err != nil {
		t.Fatalf("đếm tài khoản Telegram: %v", err)
	}
	return n
}

// TestTelegramMoiKhongMaKhiBatBuocKhongTaoTaiKhoan: đúng đường đã lọt trên bản
// thật — vé đăng nhập, Telegram chưa có tài khoản, không mã nào. Không được tạo
// tài khoản, và câu trả lời nói rõ phải sang Tạo tài khoản nhập mã.
func TestTelegramMoiKhongMaKhiBatBuocKhongTaoTaiKhoan(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)
	h.set(settingRegistrationRequireInvite, "1")

	c := h.client()
	nonce, status := xinVé(t, h, c, map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("vé đăng nhập trả %d", status)
	}
	bấmStart(h, nonce, 940001, "khongma")
	code, body := h.call(c, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil)
	if code != http.StatusForbidden || body["status"] != "invite_required" {
		t.Fatalf("Telegram mới không mã trả %d %v, muốn 403 invite_required", code, body)
	}
	if n := đếmTàiKhoảnTelegram(t, h, 940001); n != 0 {
		t.Fatalf("bắt buộc mã giới thiệu mà Telegram không mã vẫn tạo %d tài khoản", n)
	}
	if n, _ := đếmSổ(t, h, "portal.register.rejected"); n != 1 {
		t.Fatalf("lần đăng ký bị chặn để lại %d dòng sổ, muốn 1", n)
	}
}

// TestXinVeDangKyChanMaThieuHaySai: vé từ trang Đăng ký bị từ chối NGAY khi mã
// thiếu hay sai, trước khi người dùng phải mở Telegram bấm Start.
func TestXinVeDangKyChanMaThieuHaySai(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)
	h.set(settingRegistrationRequireInvite, "1")

	for _, ca := range []struct {
		ref, muốn string
	}{{"", "nhập mã giới thiệu"}, {"MAKHONGCO", "mã giới thiệu không đúng"}} {
		code, body := h.call(h.client(), "POST", "/auth/telegram/start",
			map[string]any{"mode": "register", "ref": ca.ref}, nil)
		lỗi, _ := body["error"].(string)
		if code != http.StatusBadRequest || !strings.Contains(lỗi, ca.muốn) || body["nonce"] != nil {
			t.Errorf("vé đăng ký với mã %q trả %d %v, muốn 400 chứa %q", ca.ref, code, body, ca.muốn)
		}
	}
	h.set(settingRegistrationOpen, "false")
	if code, _ := h.call(h.client(), "POST", "/auth/telegram/start",
		map[string]any{"mode": "register", "ref": "BATKY"}, nil); code != http.StatusForbidden {
		t.Errorf("cửa đăng ký đóng mà vé đăng ký trả %d, muốn 403", code)
	}
}

// TestTelegramDangKyCoMaTaoTaiKhoanVaGhiCong: có mã đúng trên vé thì tạo tài
// khoản, ghi công cho người giới thiệu, và để lại dòng sổ đăng ký.
func TestTelegramDangKyCoMaTaoTaiKhoanVaGhiCong(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)
	mã, ngườiGiớiThiệu := mãGiớiThiệuCủa(t, h, "nguoimoi1")
	h.set(settingRegistrationRequireInvite, "1")

	c := h.client()
	nonce, status := xinVé(t, h, c, map[string]any{"mode": "register", "ref": strings.ToLower(mã)})
	if status != http.StatusOK {
		t.Fatalf("vé đăng ký có mã đúng trả %d", status)
	}
	bấmStart(h, nonce, 940002, "coma")
	if code, body := h.call(c, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil); code != http.StatusOK || body["user"] == nil {
		t.Fatalf("đăng ký Telegram có mã trả %d %v, muốn 200 kèm phiên", code, body)
	}
	var bởi string
	if err := h.db.SQL().QueryRow(`SELECT COALESCE(referred_by,'') FROM users WHERE telegram_id = ?`,
		int64(940002)).Scan(&bởi); err != nil {
		t.Fatalf("đọc tài khoản vừa tạo: %v", err)
	}
	if bởi != ngườiGiớiThiệu {
		t.Fatalf("người giới thiệu ghi %q, muốn %q", bởi, ngườiGiớiThiệu)
	}
	if n, _ := đếmSổ(t, h, "portal.register.telegram"); n != 1 {
		t.Fatalf("đăng ký Telegram để lại %d dòng sổ, muốn 1", n)
	}
}

// TestTelegramMaTuCookieGioiThieu: vé không mang mã thì mã của liên kết giới
// thiệu (cookie) vẫn được tính, đúng như đường mật khẩu.
func TestTelegramMaTuCookieGioiThieu(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)
	mã, ngườiGiớiThiệu := mãGiớiThiệuCủa(t, h, "nguoimoi2")
	h.set(settingRegistrationRequireInvite, "1")

	c := h.client()
	nonce, _ := xinVé(t, h, c, map[string]any{})
	bấmStart(h, nonce, 940003, "quacookie")
	if code, body := h.call(c, "GET", "/auth/telegram/poll?nonce="+nonce, nil,
		map[string]string{"Cookie": referralCookie + "=" + mã}); code != http.StatusOK {
		t.Fatalf("Telegram mới mang cookie giới thiệu trả %d %v, muốn 200", code, body)
	}
	var bởi string
	if err := h.db.SQL().QueryRow(`SELECT COALESCE(referred_by,'') FROM users WHERE telegram_id = ?`,
		int64(940003)).Scan(&bởi); err != nil || bởi != ngườiGiớiThiệu {
		t.Fatalf("người giới thiệu ghi %q (%v), muốn %q", bởi, err, ngườiGiớiThiệu)
	}
}

// TestTelegramChoDuyetLaTrangThaiKhongPhaiLoi: đăng ký bằng Telegram khi phải
// duyệt tay trả tên đăng nhập, và bấm lại nút thì nhận trạng thái chờ duyệt kèm
// tên, không phải câu lỗi gộp "khoá hoặc chờ duyệt".
func TestTelegramChoDuyetLaTrangThaiKhongPhaiLoi(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)
	h.set(settingRequireApproval, "1")

	c := h.client()
	nonce, _ := xinVé(t, h, c, map[string]any{})
	bấmStart(h, nonce, 940004, "choduyet")
	code, body := h.call(c, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil)
	if code != http.StatusOK || body["status"] != "pending" || body["username"] != "choduyet" {
		t.Fatalf("đăng ký phải duyệt trả %d %v, muốn 200 pending kèm tên", code, body)
	}

	nonce2, _ := xinVé(t, h, c, map[string]any{})
	bấmStart(h, nonce2, 940004, "choduyet")
	code, body = h.call(c, "GET", "/auth/telegram/poll?nonce="+nonce2, nil, nil)
	if code != http.StatusForbidden || body["status"] != "pending" || body["username"] != "choduyet" {
		t.Fatalf("bấm lại khi đang chờ duyệt trả %d %v, muốn 403 pending kèm tên", code, body)
	}
}

// TestDangKyMatKhauNoiRoMaThieuHaySai và cấu hình công khai mang cờ mã giới
// thiệu, để trang đặt ô mã lên đầu và khoá nút đúng lúc.
func TestDangKyMatKhauNoiRoMaThieuHaySai(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "true")
	if _, body := h.call(h.client(), "GET", "/config", nil, nil); body["require_invite"] != false {
		t.Fatalf("cờ tắt mà cấu hình công khai nói require_invite = %v", body["require_invite"])
	}
	h.set(settingRegistrationRequireInvite, "1")
	if _, body := h.call(h.client(), "GET", "/config", nil, nil); body["require_invite"] != true {
		t.Fatalf("cờ bật mà cấu hình công khai nói require_invite = %v", body["require_invite"])
	}
	for ref, muốn := range map[string]string{"": "nhập mã giới thiệu", "MAKHONGCO": "mã giới thiệu không đúng"} {
		code, body := h.call(h.client(), "POST", "/auth/register",
			map[string]string{"username": "u" + strings.ToLower(ref), "password": "matkhaurat-dai", "ref": ref}, nil)
		lỗi, _ := body["error"].(string)
		if code != http.StatusForbidden || !strings.Contains(lỗi, muốn) {
			t.Errorf("đăng ký mật khẩu với mã %q trả %d %q, muốn 403 chứa %q", ref, code, lỗi, muốn)
		}
	}
}
