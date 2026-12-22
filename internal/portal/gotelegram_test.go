package portal

import (
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
)

// GẮN VÀ GỠ TELEGRAM ĐÒI MẬT KHẨU. Telegram là một đường đăng nhập sống qua lần
// đổi mật khẩu, nên ai mượn được phiên vài phút mà gắn được Telegram của mình là
// giữ luôn tài khoản.

const mậtKhẩuThử = "mat-khau-du-dai"

func gắnThử(t *testing.T, h *harness, c *http.Client, telegramID int64) {
	t.Helper()
	nonce, status := xinVé(t, h, c, map[string]any{"mode": "link", "current_password": mậtKhẩuThử})
	if status != http.StatusOK {
		t.Fatalf("xin vé gắn kèm mật khẩu đúng trả %d", status)
	}
	if code, body := gõMã(h, c, nonce, startLấyMã(t, h, nonce, telegramID, "ai_do")); code != http.StatusOK || body["linked"] != true {
		t.Fatalf("gắn Telegram trả %d %v", code, body)
	}
}

func TestGanTelegramDoiMatKhau(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)
	h.set(settingPublicAuthRPM, "0")
	c := h.register("nguoigan", mậtKhẩuThử)
	userID := h.userID(c)

	khôngĐược := func(lúc string) {
		t.Helper()
		for _, thân := range []map[string]any{
			{"mode": "link"},
			{"mode": "link", "current_password": "doan-bua-thu-xem"},
		} {
			if _, status := xinVé(t, h, c, thân); status != http.StatusUnauthorized {
				t.Errorf("%s: xin vé gắn không có mật khẩu đúng trả %d, muốn 401", lúc, status)
			}
		}
	}
	khôngĐược("chưa gắn")
	gắnThử(t, h, c, 556001)
	khôngĐược("đã gắn")
	// Có mật khẩu thì thay được, và tên của Telegram cũ không ở lại hệ.
	gắnThử(t, h, c, 556002)
	if got := telegramCủa(t, h, userID); got != 556002 {
		t.Errorf("tài khoản mang mã Telegram %d, muốn 556002", got)
	}
	if _, có := danhTínhCủa(t, h, 556001); có {
		t.Error("Telegram cũ không còn gắn với ai mà hệ còn giữ tên")
	}
}

func TestGoTelegram(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)
	h.set(settingPublicAuthRPM, "0")
	c := h.register("nguoigo", mậtKhẩuThử)
	userID := h.userID(c)
	gắnThử(t, h, c, 556010)
	// Người giữ Telegram ấy đã vào bằng nút Telegram trên máy khác.
	lạ := h.client()
	nonce, _ := xinVé(t, h, lạ, map[string]any{})
	if code, body := gõMã(h, lạ, nonce, startLấyMã(t, h, nonce, 556010, "ai_do")); code != http.StatusOK {
		t.Fatalf("vào bằng Telegram trả %d %v", code, body)
	}

	for _, sai := range []string{"", "doan-bua-thu-xem"} {
		if code, _ := h.call(c, "POST", "/me/telegram/unlink", map[string]any{"current_password": sai}, nil); code != http.StatusUnauthorized {
			t.Errorf("gỡ với mật khẩu %q trả %d, muốn 401", sai, code)
		}
	}
	if got := telegramCủa(t, h, userID); got != 556010 {
		t.Fatalf("sai mật khẩu mà Telegram đã bị gỡ (còn %d)", got)
	}
	if code, body := h.call(c, "POST", "/me/telegram/unlink", map[string]any{"current_password": mậtKhẩuThử}, nil); code != http.StatusOK {
		t.Fatalf("gỡ Telegram trả %d %v", code, body)
	}
	if got := telegramCủa(t, h, userID); got != 0 {
		t.Errorf("đã gỡ mà tài khoản còn mang mã %d", got)
	}
	if _, có := danhTínhCủa(t, h, 556010); có {
		t.Error("đã gỡ mà hệ còn giữ tên Telegram")
	}
	if code, _ := h.call(lạ, "GET", "/me", nil, nil); code != http.StatusUnauthorized {
		t.Errorf("phiên mở bằng Telegram vừa gỡ vẫn vào được: %d", code)
	}
	if code, _ := h.call(c, "GET", "/me", nil, nil); code != http.StatusOK {
		t.Errorf("người vừa gỡ bị đuổi khỏi chính trang mình: %d", code)
	}
	if n := h.đếm(`SELECT COUNT(*) FROM audit_log WHERE user_id = ? AND action = 'portal.unlink.telegram'`, userID); n != 1 {
		t.Errorf("sổ thao tác có %d dòng gỡ Telegram, muốn 1", n)
	}
	if code, _ := h.call(c, "POST", "/me/telegram/unlink", map[string]any{"current_password": mậtKhẩuThử}, nil); code != http.StatusConflict {
		t.Errorf("chưa gắn gì mà gỡ trả %d, muốn 409", code)
	}
}

// TestTaiKhoanKhongMatKhauGiuTelegram: Telegram là đường vào duy nhất của tài
// khoản này. Gỡ là tự khoá mình ở ngoài; đổi thì không có gì chứng minh người bấm
// là chủ, nên cả hai đòi đặt mật khẩu trước.
func TestTaiKhoanKhongMatKhauGiuTelegram(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)
	h.set(settingPublicAuthRPM, "0")
	const tgID int64 = 556020
	u, err := account.Create(h.db, account.CreateUserInput{Username: "chitelegram", TelegramID: &[]int64{tgID}[0]})
	if err != nil {
		t.Fatal(err)
	}
	c := h.client()
	nonce, _ := xinVé(t, h, c, map[string]any{})
	if code, body := gõMã(h, c, nonce, startLấyMã(t, h, nonce, tgID, "chinh_chu")); code != http.StatusOK {
		t.Fatalf("vào bằng Telegram trả %d %v", code, body)
	}
	if _, status := xinVé(t, h, c, map[string]any{"mode": "link"}); status != http.StatusConflict {
		t.Errorf("đổi Telegram khi chưa có mật khẩu trả %d, muốn 409", status)
	}
	if code, _ := h.call(c, "POST", "/me/telegram/unlink", map[string]any{}, nil); code != http.StatusConflict {
		t.Errorf("gỡ Telegram khi chưa có mật khẩu trả %d, muốn 409", code)
	}
	if got := telegramCủa(t, h, u.ID); got != tgID {
		t.Errorf("tài khoản mang mã %d, muốn nguyên %d", got, tgID)
	}
}
