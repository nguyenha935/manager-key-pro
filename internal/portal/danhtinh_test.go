package portal

import (
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
)

// DANH TÍNH TELEGRAM: tên hiện và @username của tài khoản đã gắn, để màn hình
// nói được "đây là ai". Username Telegram đổi được bất kỳ lúc nào, nên bộ kiểm
// này canh cả ba đường cập nhật: đăng nhập, tin nhắn, và lượt hỏi lại getChat.

func danhTínhCủa(t *testing.T, h *harness, id int64) (account.TelegramProfile, bool) {
	t.Helper()
	m, err := account.TelegramProfiles(h.db, []int64{id})
	if err != nil {
		t.Fatalf("đọc danh tính %d: %v", id, err)
	}
	p, có := m[id]
	return p, có
}

// TestDangNhapTelegramGhiDanhTinh: vào bằng Telegram là ghi ngay @username và
// tên hiện có sẵn trong tin /start.
func TestDangNhapTelegramGhiDanhTinh(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)

	c := h.client()
	nonce, _ := xinVé(t, h, c, map[string]any{})
	update := tin("/start "+nonce, 930001, "bao_an", "private")
	update["message"].(map[string]any)["from"].(map[string]any)["last_name"] = "Nguyễn"
	gửiTin(h, update)
	if code, body := h.call(c, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil); code != http.StatusOK {
		t.Fatalf("đăng nhập trả %d %v", code, body)
	}
	p, có := danhTínhCủa(t, h, 930001)
	if !có || p.Username != "bao_an" || p.Name() != "bao_an Nguyễn" {
		t.Fatalf("danh tính sau đăng nhập = %+v (thấy %v)", p, có)
	}
	_, body := h.call(c, "GET", "/me", nil, nil)
	hồSơ, _ := body["user"].(map[string]any)
	if hồSơ["telegram_username"] != "bao_an" || hồSơ["telegram_name"] != "bao_an Nguyễn" {
		t.Fatalf("/me không mang danh tính Telegram: %v", hồSơ)
	}
}

// TestTinNhanCapNhatUsernameDaDoi: người đã gắn đổi username trên Telegram rồi
// nhắn bot thì danh tính đổi theo ngay. Người lạ nhắn bot thì hệ không giữ tên.
func TestTinNhanCapNhatUsernameDaDoi(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)
	id := int64(930002)
	if _, err := account.Create(h.db, account.CreateUserInput{Username: "dagan", TelegramID: &id}); err != nil {
		t.Fatal(err)
	}
	if err := account.SaveTelegramProfile(h.db, account.TelegramProfile{TelegramID: id, Username: "ten_cu"}); err != nil {
		t.Fatal(err)
	}
	if code, _ := gửiTin(h, tin("xin chào", id, "ten_moi", "private")); code != http.StatusOK {
		t.Fatalf("tin thường trả %d", code)
	}
	if p, _ := danhTínhCủa(t, h, id); p.Username != "ten_moi" {
		t.Fatalf("đổi username rồi nhắn bot mà danh tính vẫn là %q", p.Username)
	}

	gửiTin(h, tin("/start", 930099, "nguoi_la", "private"))
	if _, có := danhTínhCủa(t, h, 930099); có {
		t.Fatal("người lạ nhắn bot mà hệ giữ lại tên họ")
	}
}

// TestBamStartMaKhongVaoDuocThiKhongGhiDanhTinh: cửa đăng ký đóng thì mã ấy
// không thuộc tài khoản nào, nên không có danh tính nào được ghi.
func TestBamStartMaKhongVaoDuocThiKhongGhiDanhTinh(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)
	h.set(settingRegistrationOpen, "false")

	c := h.client()
	nonce, _ := xinVé(t, h, c, map[string]any{})
	bấmStart(h, nonce, 930003, "khongvao")
	if code, _ := h.call(c, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil); code != http.StatusForbidden {
		t.Fatalf("cửa đăng ký đóng mà đăng nhập trả %d", code)
	}
	if _, có := danhTínhCủa(t, h, 930003); có {
		t.Fatal("không vào được tài khoản nào mà danh tính vẫn được ghi")
	}
}

// TestLuotSoatHoiLaiDanhTinhCu: người đổi username mà không quay lại thì lượt
// soát định kỳ hỏi lại Telegram (getChat) và ghi username mới. Telegram không
// trả lời được về ai thì vẫn đánh dấu đã hỏi, để lượt sau không hỏi lại ngay.
func TestLuotSoatHoiLaiDanhTinhCu(t *testing.T) {
	h := newHarness(t)
	g := bậtTelegram(t, h)
	cũ, mất := int64(930004), int64(930005)
	for tên, id := range map[string]int64{"ucu": cũ, "umat": mất} {
		if _, err := account.Create(h.db, account.CreateUserInput{Username: tên, TelegramID: &[]int64{id}[0]}); err != nil {
			t.Fatal(err)
		}
	}
	g.mu.Lock()
	g.chats = map[int64]map[string]any{cũ: {"id": cũ, "type": "private", "username": "da_doi", "first_name": "Đã", "last_name": "Đổi"}}
	g.mu.Unlock()

	h.server.làmMớiDanhTínhCũ()
	if p, _ := danhTínhCủa(t, h, cũ); p.Username != "da_doi" || p.Name() != "Đã Đổi" {
		t.Fatalf("lượt soát không ghi username mới: %+v", p)
	}
	if p, có := danhTínhCủa(t, h, mất); !có || p.CheckedAt == 0 || p.Username != "" {
		t.Fatalf("Telegram không trả lời mà không đánh dấu đã hỏi: %+v (thấy %v)", p, có)
	}
	trước := g.số("getChat")
	h.server.làmMớiDanhTínhCũ()
	if sau := g.số("getChat"); sau != trước {
		t.Fatalf("danh tính vừa soát mà lượt sau vẫn hỏi lại, %d lời gọi getChat", sau-trước)
	}
}

// TestLamMoiTelegramKhongChayKhiBotGia: mkpdev chạy bot giả trên bản sao mang
// token thật, nên nút làm mới của trang quản lý không được gọi ra Telegram.
func TestLamMoiTelegramKhongChayKhiBotGia(t *testing.T) {
	h := newHarness(t)
	g := bậtTelegram(t, h)
	h.server.chếĐộBot = BotGiả
	if _, err := h.server.LàmMớiTelegram(930006); err == nil {
		t.Fatal("bot giả mà vẫn hỏi Telegram")
	}
	if n := g.số("getChat"); n != 0 {
		t.Fatalf("bot giả gọi getChat %d lần", n)
	}
}
