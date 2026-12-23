package portal

import (
	"net/http"
	"testing"
)

// đếmSổ đếm số dòng của một hành động, và trả về mã người dùng lớn nhất đã ghi.
func đếmSổ(t *testing.T, h *harness, action string) (int, string) {
	t.Helper()
	var số int
	var user string
	if err := h.db.SQL().QueryRow(
		`SELECT COUNT(*), COALESCE(MAX(user_id), '') FROM audit_log WHERE action = ?`,
		action).Scan(&số, &user); err != nil {
		t.Fatalf("đọc sổ thao tác: %v", err)
	}
	return số, user
}

// TestDuongXacThucGhiSoThaoTac canh một lỗ quan sát, không phải một tính năng.
//
// Trước bản này cả internal/portal/auth.go không ghi MỘT dòng sổ nào: đăng ký,
// đăng nhập, đăng nhập sai, đăng xuất đều không để lại dấu vết. Trên máy thật
// tài khoản Admin tạo lúc 21:16 ngày 2026-09-19 không có hàng user.create nào;
// dấu vết duy nhất là lượt người vận hành tự duyệt nó. Tức một vòng lặp dò tên
// qua cửa đăng ký chạy xong mà không ai biết.
func TestDuongXacThucGhiSoThaoTac(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	// Tắt trần để phép kiểm này nói về SỔ, không lẫn với chuyện bị chặn.
	h.set(settingPublicAuthRPM, "0")

	client := h.register("nguoimoi", "matkhaurat-dai")
	userID := h.userID(client)
	if số, ghi := đếmSổ(t, h, "portal.register"); số != 1 || ghi != userID {
		t.Errorf("đăng ký ghi %d dòng, mã %q; muốn 1 dòng của %q", số, ghi, userID)
	}

	// Tên đã tồn tại: đây là lối liệt kê tên duy nhất còn lại, phải thấy được.
	if status, _ := h.call(h.client(), "POST", "/auth/register",
		map[string]string{"username": "nguoimoi", "password": "matkhaurat-dai"},
		nil); status != http.StatusConflict {
		t.Fatalf("đăng ký trùng tên trả %d, muốn 409", status)
	}
	if số, ghi := đếmSổ(t, h, "portal.register.rejected"); số != 1 || ghi != "" {
		t.Errorf("đăng ký trùng ghi %d dòng, mã %q; muốn 1 dòng với mã RỖNG", số, ghi)
	}

	// HAI đường thất bại - tên có thật và tên không có - phải ghi GIỐNG NHAU.
	// Ghi mã người dùng chỉ ở nhánh tên có thật thì chính bảng sổ thành oracle.
	for _, tên := range []string{"nguoimoi", "khong-ton-tai"} {
		if status, _ := h.call(h.client(), "POST", "/auth/login",
			map[string]string{"username": tên, "password": "sai-mat-khau-dai"},
			nil); status != http.StatusUnauthorized {
			t.Fatalf("đăng nhập sai với %q trả %d, muốn 401", tên, status)
		}
	}
	if số, ghi := đếmSổ(t, h, "portal.login.failed"); số != 2 || ghi != "" {
		t.Errorf("đăng nhập sai ghi %d dòng, mã %q; muốn 2 dòng với mã RỖNG", số, ghi)
	}

	// Đăng nhập được và đăng xuất: hai dòng này dựng lại được dòng thời gian
	// của một phiên khi cần điều tra.
	c2 := h.client()
	if status, _ := h.call(c2, "POST", "/auth/login",
		map[string]string{"username": "nguoimoi", "password": "matkhaurat-dai"},
		nil); status != http.StatusOK {
		t.Fatalf("đăng nhập đúng không vào được: %d", status)
	}
	if số, ghi := đếmSổ(t, h, "portal.login"); số != 1 || ghi != userID {
		t.Errorf("đăng nhập ghi %d dòng, mã %q; muốn 1 dòng của %q", số, ghi, userID)
	}
	if status, _ := h.call(c2, "POST", "/auth/logout", nil, nil); status != http.StatusOK {
		t.Fatalf("đăng xuất trả %d", status)
	}
	if số, ghi := đếmSổ(t, h, "portal.logout"); số != 1 || ghi != userID {
		t.Errorf("đăng xuất ghi %d dòng, mã %q; muốn 1 dòng của %q", số, ghi, userID)
	}
}

// TestChiNhanNguoiDuocMoiLaMotCaiDat: mặc định TẮT, bật thì đòi mã hợp lệ.
//
// Người vận hành chốt 2026-09-20: đây là một công tắc trong cài đặt, không phải hành vi
// mặc định - mở đăng ký tự do vẫn là lựa chọn của người vận hành.
func TestChiNhanNguoiDuocMoiLaMotCaiDat(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	h.set(settingPublicAuthRPM, "0")

	// Mặc định tắt: không mã vẫn đăng ký được.
	client := h.register("nguoigioithieu", "matkhaurat-dai")
	người := h.userID(client)
	var mã string
	if err := h.db.SQL().QueryRow(
		`SELECT referral_code FROM users WHERE id = ?`, người).Scan(&mã); err != nil {
		t.Fatalf("đọc mã giới thiệu: %v", err)
	}
	if mã == "" {
		t.Fatal("người dùng không có mã giới thiệu nào")
	}

	h.set(settingRegistrationRequireInvite, "1")
	if status, _ := h.call(h.client(), "POST", "/auth/register",
		map[string]string{"username": "khongmoi", "password": "matkhaurat-dai"},
		nil); status != http.StatusForbidden {
		t.Errorf("bật cài đặt mà đăng ký không mã trả %d, muốn 403", status)
	}
	if status, _ := h.call(h.client(), "POST", "/auth/register",
		map[string]string{"username": "comoi", "password": "matkhaurat-dai", "ref": mã},
		nil); status != http.StatusOK {
		t.Errorf("đăng ký có mã hợp lệ trả %d, muốn 200", status)
	}
	var giớiThiệuBởi string
	if err := h.db.SQL().QueryRow(
		`SELECT referred_by FROM users WHERE username = ?`, "comoi").Scan(&giớiThiệuBởi); err != nil {
		t.Fatalf("đọc người giới thiệu: %v", err)
	}
	if giớiThiệuBởi != người {
		t.Errorf("người giới thiệu ghi %q, muốn %q", giớiThiệuBởi, người)
	}

	// Mã sai không được coi là có mời: nếu không thì gõ bừa là đi qua.
	if status, _ := h.call(h.client(), "POST", "/auth/register",
		map[string]string{"username": "mabua", "password": "matkhaurat-dai", "ref": "MAKHONGCO"},
		nil); status != http.StatusForbidden {
		t.Errorf("mã giới thiệu sai trả %d, muốn 403", status)
	}
}
