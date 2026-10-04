package portal

import (
	"testing"
)

// TUYẾN /config NÓI ĐÚNG CỬA NÀO ĐANG MỞ.
//
// Bản trước không có tuyến này, và hậu quả đo được trên trang đang phục vụ
// thật: chuỗi "registration_open" xuất hiện 0 lần trong trang. Nên lối vào đăng
// ký hiện hay ẩn không theo cấu hình gì cả, và người bấm vào lúc cửa đóng nhận
// một câu lỗi từ máy chủ thay vì thấy trước là không mở.
func TestTuyenCauHinhCongKhaiNoiDungCuaDangMo(t *testing.T) {
	h := newHarness(t)

	// Chưa đặt gì: mọi cửa đóng, và tuyến vẫn phải trả lời được.
	status, body := h.call(h.client(), "GET", "/config", nil, nil)
	if status != 200 {
		t.Fatalf("/config trả %d, muốn 200: tuyến này KHÔNG được đòi đăng nhập", status)
	}
	for _, khoá := range []string{"registration_open", "require_approval", "telegram_enabled"} {
		if _, có := body[khoá]; !có {
			t.Errorf("/config thiếu khoá %q", khoá)
		}
	}
	if body["registration_open"] != false {
		t.Errorf("chưa đặt gì mà báo cửa đăng ký mở: %v", body["registration_open"])
	}

	h.set("registration_open", "1")
	h.set("require_approval", "1")
	_, body = h.call(h.client(), "GET", "/config", nil, nil)
	if body["registration_open"] != true || body["require_approval"] != true {
		t.Errorf("bật hai cờ mà /config nói %v và %v",
			body["registration_open"], body["require_approval"])
	}

	// NÚT TELEGRAM CHỈ HIỆN KHI BOT ĐÃ NỐI. Có token và tên bot thôi chưa đủ:
	// đó đúng là cấu hình máy thật lúc Cậu báo lỗi 2026-10-04, trang hiện nút
	// mà không gì nhận /start. Phần bot đã nối thì nút hiện nằm ở
	// TestBotDatWebhookVeDungTrang.
	h.set("telegram_bot_username", "con_bot")
	h.set("telegram_bot_token", "123:abc")
	_, body = h.call(h.client(), "GET", "/config", nil, nil)
	if body["telegram_enabled"] != false {
		t.Error("có token và tên bot mà bot chưa nối đã báo Telegram dùng được")
	}
	if _, có := body["telegram_deeplink"]; có {
		t.Error("/config còn trả cờ telegram_deeplink: hai cờ cho một nút là hai thứ để lệch nhau")
	}
}

// ĐĂNG NHẬP KHI ĐANG CHỜ DUYỆT PHẢI NÓI RÕ LÀ CHỜ DUYỆT.
//
// Bản trước gộp hai trạng thái khác hẳn nhau vào một câu: "tài khoản đang bị
// khoá hoặc chờ duyệt". Người vừa đăng ký không biết mình đang chờ người vận
// hành hay bị chặn. Trên máy thật require_approval đang bật, nên chờ duyệt là
// đường đi của MỌI người mới.
func TestDangNhapKhiChoDuyetNoiRoLaChoDuyet(t *testing.T) {
	h := newHarness(t)
	h.set("registration_open", "1")
	h.set("require_approval", "1")

	status, body := h.call(h.client(), "POST", "/auth/register",
		map[string]any{"username": "nguoimoi", "password": "matkhaurat-dai"}, nil)
	if status != 200 {
		t.Fatalf("đăng ký trả %d: %v", status, body)
	}
	if body["status"] != "pending" {
		t.Fatalf("duyệt tay đang bật mà đăng ký trả trạng thái %v", body["status"])
	}

	status, body = h.call(h.client(), "POST", "/auth/login",
		map[string]any{"username": "nguoimoi", "password": "matkhaurat-dai"}, nil)
	if status != 403 {
		t.Fatalf("đăng nhập khi chờ duyệt trả %d, muốn 403: %v", status, body)
	}
	if body["status"] != "pending" {
		t.Errorf("câu trả lời không nói rõ đang chờ duyệt: %v", body)
	}
}

// Tên đăng nhập Telegram TRÙNG thì lùi về tên chắc chắn riêng.
//
// Bản trước chỉ lùi khi tên Telegram RỖNG, không lùi khi tên ấy đã có người
// dùng — đúng trường hợp mà chú thích ngay trên hàm chọn tên tuyên bố đã lo.
func TestTenTelegramTrungThiLuiVeTenRieng(t *testing.T) {
	tên, dựPhòng := telegramUsername(map[string]string{"username": "trungten"}, 777)
	if tên != "trungten" {
		t.Errorf("tên đầu = %q, muốn trungten", tên)
	}
	if dựPhòng != "tg777" {
		t.Errorf("tên dự phòng = %q, muốn tg777", dựPhòng)
	}
	tên, dựPhòng = telegramUsername(map[string]string{}, 777)
	if tên != "tg777" || dựPhòng != "tg777" {
		t.Errorf("tên Telegram rỗng phải cho cả hai bằng tg777, nhận %q và %q", tên, dựPhòng)
	}
}
