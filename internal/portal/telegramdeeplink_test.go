package portal

import (
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
)

// ĐĂNG NHẬP TELEGRAM BẰNG DEEP LINK.
//
// Đây là một đường ĐĂNG NHẬP, nên bộ kiểm này canh phép chặn trước khi canh
// tiện lợi: một vé đổi được thành phiên bởi trình duyệt KHÁC là một lỗ đăng
// nhập, và nonce đi qua một URL t.me mà người dùng thấy được.

func bậtTelegram(h *harness) {
	h.set(settingTelegramBotUsername, "bot_thu")
	h.set(settingTelegramBotToken, "123456:token-thu")
	h.set(settingTelegramLoginSecret, "bi-mat-cua-bot")
	h.set(settingRegistrationOpen, "true")
}

func xinVé(t *testing.T, h *harness, c *http.Client) (string, int) {
	t.Helper()
	status, body := h.call(c, "POST", "/auth/telegram/start", map[string]any{}, nil)
	if status != http.StatusOK {
		return "", status
	}
	nonce, _ := body["nonce"].(string)
	return nonce, status
}

func bấmStart(h *harness, nonce string, telegramID int64, tên string) (int, map[string]any) {
	return h.call(h.client(), "POST", "/webhook/telegram-login",
		map[string]any{"nonce": nonce, "telegram_id": telegramID, "username": tên},
		map[string]string{"X-Webhook-Secret": "bi-mat-cua-bot"})
}

// TestDeepLinkTraLinkMoApp: vé phải kèm CẢ HAI dạng link.
//
// t.me là đường chính vì nó chạy trên mọi trình duyệt và tự giao cho app khi
// máy có app; tg:// là đường vào thẳng app. Thiếu t.me thì máy chưa cài app chỉ
// thấy một cú bấm im lặng.
func TestDeepLinkTraLinkMoApp(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(h)

	status, body := h.call(h.client(), "POST", "/auth/telegram/start", map[string]any{}, nil)
	if status != http.StatusOK {
		t.Fatalf("xin vé trả %d: %v", status, body)
	}
	nonce, _ := body["nonce"].(string)
	link, _ := body["link"].(string)
	appLink, _ := body["app_link"].(string)
	if len(nonce) < 16 {
		t.Fatalf("nonce quá ngắn để không đoán được: %q", nonce)
	}
	if link != "https://t.me/bot_thu?start="+nonce {
		t.Fatalf("link t.me sai: %q", link)
	}
	if appLink != "tg://resolve?domain=bot_thu&start="+nonce {
		t.Fatalf("link app sai: %q", appLink)
	}
}

// TestDeepLinkThieuBiMatWebhookThiNoiNgay: thiếu bí mật thì bot không có cách
// nào báo về, nên vé sinh ra sẽ chờ tới hết hạn. Nói ngay còn hơn để người dùng
// đứng nhìn một ô xoay.
func TestDeepLinkThieuBiMatWebhookThiNoiNgay(t *testing.T) {
	h := newHarness(t)
	h.set(settingTelegramBotUsername, "bot_thu")
	h.set(settingTelegramBotToken, "123456:token-thu")

	status, body := h.call(h.client(), "POST", "/auth/telegram/start", map[string]any{}, nil)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("thiếu bí mật webhook mà trả %d: %v", status, body)
	}
}

// TestDeepLinkTrinhDuyetKHACKhongDoiDuocVe là phép chặn TRUNG TÂM.
//
// Nonce đi qua một URL t.me mà người dùng thấy được và có thể chia sẻ. Thiếu vế
// cookie thì ai đọc được URL ấy cũng đổi nó thành phiên của chủ tài khoản.
func TestDeepLinkTrinhDuyetKHACKhongDoiDuocVe(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(h)

	người := h.client()
	nonce, status := xinVé(t, h, người)
	if status != http.StatusOK {
		t.Fatalf("xin vé trả %d", status)
	}
	if code, body := bấmStart(h, nonce, 555001, "ainao"); code != http.StatusOK {
		t.Fatalf("bot báo về trả %d: %v", code, body)
	}

	// Trình duyệt KHÁC, cũng đang dùng trang nên nó CÓ cookie của lần mở RIÊNG
	// của nó, và nó cầm nonce của người kia.
	//
	// Phải là cookie SAI, không phải THIẾU cookie: bản đầu của phép kiểm này
	// dùng một client chưa xin vé, nên nó bị chặn ở nhánh thiếu cookie và đột
	// biến bỏ hẳn vế so cookie vẫn đi qua được.
	kẻKhác := h.client()
	if _, st := xinVé(t, h, kẻKhác); st != http.StatusOK {
		t.Fatalf("kẻ khác xin vé riêng trả %d", st)
	}
	code, body := h.call(kẻKhác, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("trình duyệt khác đổi được vé thành phiên: %d %v", code, body)
	}

	// Và THIẾU cookie cũng phải bị chặn — hai nhánh, hai lần đo.
	trắng := h.client()
	code, body = h.call(trắng, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil)
	if code != http.StatusUnauthorized {
		t.Fatalf("trình duyệt không có cookie đổi được vé: %d %v", code, body)
	}

	// Và trình duyệt ĐÚNG vẫn vào được.
	code, body = h.call(người, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil)
	if code != http.StatusOK {
		t.Fatalf("trình duyệt đúng không vào được: %d %v", code, body)
	}
	if body["user"] == nil {
		t.Fatalf("vào được mà không trả hồ sơ: %v", body)
	}
}

// TestDeepLinkVeDungDungMotLan: một nonce bị đọc lại không cấp thêm phiên nào.
func TestDeepLinkVeDungDungMotLan(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(h)

	c := h.client()
	nonce, _ := xinVé(t, h, c)
	bấmStart(h, nonce, 555002, "motlan")

	if code, _ := h.call(c, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil); code != http.StatusOK {
		t.Fatalf("lần đổi đầu phải được, nhận %d", code)
	}
	code, body := h.call(c, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil)
	if code != http.StatusOK || body["status"] != "expired" {
		t.Fatalf("vé dùng lần hai vẫn còn hiệu lực: %d %v", code, body)
	}
}

// TestDeepLinkChuaBamStartThiCho: trang phải biết phân biệt "chờ" với "hết hạn",
// vì hai trạng thái ấy dẫn tới hai câu khác nhau trên màn hình.
func TestDeepLinkChuaBamStartThiCho(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(h)

	c := h.client()
	nonce, _ := xinVé(t, h, c)
	code, body := h.call(c, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil)
	if code != http.StatusOK || body["status"] != "waiting" {
		t.Fatalf("chưa ai bấm Start mà trả %d %v", code, body)
	}
}

// TestDeepLinkBiMatWebhookSaiThiChan: bot giả không đổi được vé của ai.
func TestDeepLinkBiMatWebhookSaiThiChan(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(h)

	c := h.client()
	nonce, _ := xinVé(t, h, c)
	code, body := h.call(h.client(), "POST", "/webhook/telegram-login",
		map[string]any{"nonce": nonce, "telegram_id": 555003},
		map[string]string{"X-Webhook-Secret": "bi-mat-sai"})
	if code != http.StatusUnauthorized {
		t.Fatalf("bí mật sai mà trả %d: %v", code, body)
	}

	// Và vé vẫn đang chờ, không bị đánh dấu.
	code, body = h.call(c, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil)
	if body["status"] != "waiting" {
		t.Fatalf("vé bị đánh dấu bởi một lời gọi sai bí mật: %d %v", code, body)
	}
}

// TestDeepLinkNonceLaThiBotKhongNhanLoi4xx: bot thử lại một nonce đã hết hạn là
// chuyện thường, và một con bot nhận 4xx thường sẽ thử lại mãi.
func TestDeepLinkNonceLaThiBotKhongNhanLoi4xx(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(h)

	code, body := bấmStart(h, "khong-ton-tai", 555004, "la")
	if code != http.StatusOK {
		t.Fatalf("nonce lạ mà trả %d: %v", code, body)
	}
	if body["matched"] != false {
		t.Fatalf("nonce lạ mà báo khớp: %v", body)
	}
}

// TestDeepLinkDungCungLuongVoiWidget: hai đường vào phải cùng một luồng
// tìm-hoặc-tạo-tài-khoản, nên một mã Telegram đã có tài khoản thì deep link
// đăng nhập vào ĐÚNG tài khoản ấy, không tạo cái thứ hai.
func TestDeepLinkDungCungLuongVoiWidget(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(h)

	const tgID int64 = 555005
	cũ, errCreate := account.Create(h.db, account.CreateUserInput{
		Username: "nguoicu", TelegramID: &[]int64{tgID}[0],
	})
	if errCreate != nil {
		t.Fatalf("tạo tài khoản sẵn: %v", errCreate)
	}

	c := h.client()
	nonce, _ := xinVé(t, h, c)
	bấmStart(h, nonce, tgID, "tênkhác")
	code, body := h.call(c, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil)
	if code != http.StatusOK {
		t.Fatalf("đăng nhập trả %d: %v", code, body)
	}
	hồSơ, _ := body["user"].(map[string]any)
	if hồSơ == nil || hồSơ["username"] != cũ.Username {
		t.Fatalf("deep link không vào đúng tài khoản sẵn có: %v", body)
	}

	var đếm int
	if err := h.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM users WHERE telegram_id = ?`, tgID).Scan(&đếm); err != nil {
		t.Fatalf("đếm tài khoản: %v", err)
	}
	if đếm != 1 {
		t.Fatalf("có %d tài khoản gắn cùng mã Telegram, muốn 1", đếm)
	}
}

// TestDeepLinkBiMatNapViKhongBatDuocTuyenDangNhap: bí mật nạp ví KHÔNG bật được
// tuyến đăng nhập.
//
// Hai tuyến cấp hai thứ quyền khác hẳn nhau. Nếu tuyến này lùi về khoá nạp ví
// khi khoá riêng còn trống thì người vận hành đặt một chuỗi cho việc cộng tiền
// và vô tình mở luôn đường cấp phiên, mà không một dòng nào trên màn hình nói
// ra điều đó.
func TestDeepLinkBiMatNapViKhongBatDuocTuyenDangNhap(t *testing.T) {
	h := newHarness(t)
	h.set(settingTelegramBotUsername, "bot_thu")
	h.set(settingTelegramBotToken, "123456:token-thu")
	h.set(settingTelegramWebhookSecret, "bi-mat-nap-vi")

	status, body := h.call(h.client(), "POST", "/auth/telegram/start", map[string]any{}, nil)
	if status != http.StatusServiceUnavailable {
		t.Fatalf("chỉ có bí mật nạp ví mà tuyến đăng nhập đã mở: %d %v", status, body)
	}
}

// TestDeepLinkBiMatNapViKhongClaimDuoc: cầm bí mật nạp ví thì không đổi được vé.
//
// Đây là hình dạng thật của việc leo thang: bí mật nạp ví nằm trong con bot, và
// ai đọc được nó thì tự xin một vé bằng trình duyệt của mình rồi khai id
// Telegram của người khác. Chặn ở đây thì quyền cộng tiền dừng ở cộng tiền.
func TestDeepLinkBiMatNapViKhongClaimDuoc(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(h)
	h.set(settingTelegramWebhookSecret, "bi-mat-nap-vi")

	c := h.client()
	nonce, _ := xinVé(t, h, c)
	code, body := h.call(h.client(), "POST", "/webhook/telegram-login",
		map[string]any{"nonce": nonce, "telegram_id": 555009},
		map[string]string{"X-Webhook-Secret": "bi-mat-nap-vi"})
	if code != http.StatusUnauthorized {
		t.Fatalf("bí mật nạp ví đổi được vé đăng nhập: %d %v", code, body)
	}

	code, body = h.call(c, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil)
	if body["status"] != "waiting" {
		t.Fatalf("vé bị đánh dấu bởi bí mật nạp ví: %d %v", code, body)
	}
}
