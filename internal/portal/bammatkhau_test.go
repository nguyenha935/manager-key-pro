package portal

import (
	"net/http"
	"testing"
)

// TestDoiMatKhauChiuTranTanSuat: mỗi lần đổi mật khẩu là một phép băm 64 MiB,
// kể cả khi mật khẩu cũ sai, nên nó chịu cùng trần với đăng nhập. Bản trước để
// tuyến này trần trụi: 40 lượt song song đo được 2,3 GB bộ nhớ.
func TestDoiMatKhauChiuTranTanSuat(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "true")
	c := h.register("doimatkhau", "mat-khau-du-dai")
	h.set(settingPublicAuthRPM, "5")
	chặn := 0
	for i := 0; i < 8; i++ {
		code, _ := h.call(c, "POST", "/me/set-password",
			map[string]string{"current_password": "sai", "new_password": "mat-khau-moi-dai"}, nil)
		if code == http.StatusTooManyRequests {
			chặn++
		}
	}
	if chặn == 0 {
		t.Error("đổi mật khẩu dồn dập không bị chặn tần suất")
	}
}
