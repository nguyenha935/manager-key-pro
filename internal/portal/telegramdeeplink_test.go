package portal

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/account"
)

// ĐĂNG NHẬP, ĐĂNG KÝ VÀ GẮN TELEGRAM BẰNG MỘT NÚT.
//
// Đây là một đường ĐĂNG NHẬP, nên bộ kiểm này canh phép chặn trước khi canh
// tiện lợi: một vé đổi được thành phiên bởi trình duyệt KHÁC là một lỗ đăng
// nhập, và nonce đi qua một URL t.me mà người dùng thấy được.

const tokenThử = "123456:token-thu"

// telegramGiả là Bot API giả: getMe trả tên đặt sẵn, setWebhook được nhớ lại,
// và mỗi phương thức đếm số lần bị gọi.
type telegramGiả struct {
	mu      sync.Mutex
	tênBot  string
	webhook string
	secret  string
	loại    []any
	gọi     map[string]int
	// chậmLầnĐầu giữ lượt getMe đầu tiên lại chừng ấy.
	chậmLầnĐầu time.Duration
	// chats là những người getChat trả lời được; mã khác nhận "chat not found".
	chats map[int64]map[string]any
}

func dựngTelegramGiả(t *testing.T, tênBot string) *telegramGiả {
	t.Helper()
	g := &telegramGiả{tênBot: tênBot, gọi: map[string]int{}}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		phần := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/bot"), "/", 2)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		g.mu.Lock()
		defer g.mu.Unlock()
		g.gọi[phần[1]]++
		if chậm := g.chậmLầnĐầu; phần[1] == "getMe" && chậm > 0 {
			g.chậmLầnĐầu = 0
			g.mu.Unlock()
			time.Sleep(chậm)
			g.mu.Lock()
		}
		var result any
		switch phần[1] {
		case "getMe":
			result = map[string]any{"id": 123456, "is_bot": true, "username": g.tênBot}
		case "getWebhookInfo":
			result = map[string]any{"url": g.webhook}
		case "getChat":
			id, _ := body["chat_id"].(float64)
			c, có := g.chats[int64(id)]
			if !có {
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "description": "Bad Request: chat not found"})
				return
			}
			result = c
		case "setWebhook":
			g.webhook, _ = body["url"].(string)
			g.secret, _ = body["secret_token"].(string)
			g.loại, _ = body["allowed_updates"].([]any)
			result = true
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "description": "Not Found"})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
	}))
	t.Cleanup(ts.Close)
	cũ := telegramAPI
	telegramAPI = ts.URL
	t.Cleanup(func() { telegramAPI = cũ })
	return g
}

func (g *telegramGiả) số(method string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.gọi[method]
}

// càiBot đặt đúng cấu hình máy thật đang chạy: token, tên bot, tên miền công
// khai https, cửa đăng ký mở.
func càiBot(h *harness, tênBot string) {
	h.set(settingTelegramBotUsername, tênBot)
	h.set(settingTelegramBotToken, tokenThử)
	h.set(settingTunnelMode, TunnelNamed)
	h.set(settingPortalPublicURL, "https://vi-du.test")
	h.set(settingRegistrationOpen, "true")
	h.server.chếĐộBot = BotThật
}

// bậtTelegram cài bot rồi soát một lần trên Bot API giả, như lượt soát lúc
// cổng khởi động.
func bậtTelegram(t *testing.T, h *harness) *telegramGiả {
	t.Helper()
	g := dựngTelegramGiả(t, "bot_thu")
	càiBot(h, "bot_thu")
	h.server.SoátBot()
	if sẵn, lỗi := h.server.botSẵnSàng(); !sẵn {
		t.Fatalf("bot chưa sẵn sàng sau lượt soát: %s", lỗi)
	}
	return g
}

func xinVé(t *testing.T, h *harness, c *http.Client, body map[string]any) (string, int) {
	t.Helper()
	status, out := h.call(c, "POST", "/auth/telegram/start", body, nil)
	if status != http.StatusOK {
		return "", status
	}
	nonce, _ := out["nonce"].(string)
	return nonce, status
}

// tin dựng một update Telegram như Bot API gửi tới webhook.
func tin(text string, telegramID int64, tên, loạiChat string) map[string]any {
	return map[string]any{"update_id": 1, "message": map[string]any{
		"message_id": 1,
		"text":       text,
		"chat":       map[string]any{"id": telegramID, "type": loạiChat},
		"from":       map[string]any{"id": telegramID, "is_bot": false, "username": tên, "first_name": tên},
	}}
}

// gửiTin là Telegram gọi webhook, kèm đúng secret_token đã đặt.
func gửiTin(h *harness, update map[string]any) (int, map[string]any) {
	return h.call(h.client(), "POST", đườngWebhookBot, update,
		map[string]string{"X-Telegram-Bot-Api-Secret-Token": bíMậtWebhook(tokenThử)})
}

func bấmStart(h *harness, nonce string, telegramID int64, tên string) (int, map[string]any) {
	return gửiTin(h, tin("/start "+nonce, telegramID, tên, "private"))
}

var mẫuMã = regexp.MustCompile(`\b\d{6}\b`)

// startLấyMã bấm Start rồi đọc mã bot gửi, như người dùng nhìn trong Telegram.
func startLấyMã(t *testing.T, h *harness, nonce string, telegramID int64, tên string) string {
	t.Helper()
	code, body := bấmStart(h, nonce, telegramID, tên)
	mã := mẫuMã.FindString(fmt.Sprint(body["text"]))
	if code != http.StatusOK || mã == "" {
		t.Fatalf("bấm Start mà bot không gửi mã: %d %v", code, body)
	}
	return mã
}

// gõMã là người dùng gõ mã vào trang đang chờ.
func gõMã(h *harness, c *http.Client, nonce, mã string) (int, map[string]any) {
	return h.call(c, "POST", "/auth/telegram/confirm", map[string]any{"nonce": nonce, "code": mã}, nil)
}

// TestLinkTelegramGuiChoNanNhanKhongVaoDuoc: kẻ lừa đảo xin vé ở trình duyệt của
// hắn, gửi link cho nạn nhân, nạn nhân bấm Start. Bản trước cấp phiên của nạn
// nhân cho hắn ngay ở lượt hỏi kế tiếp.
func TestLinkTelegramGuiChoNanNhanKhongVaoDuoc(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)
	const tgID int64 = 555099
	if _, err := account.Create(h.db, account.CreateUserInput{Username: "nannhan", TelegramID: &[]int64{tgID}[0]}); err != nil {
		t.Fatal(err)
	}
	kẻLừa := h.client()
	nonce, _ := xinVé(t, h, kẻLừa, map[string]any{})
	mã := startLấyMã(t, h, nonce, tgID, "nannhan")

	if _, body := h.call(kẻLừa, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil); body["status"] != "code" || body["user"] != nil {
		t.Fatalf("lượt hỏi phải chỉ báo cần mã: %v", body)
	}
	if code, _ := h.call(kẻLừa, "GET", "/me", nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("chưa có mã mà đã vào được tài khoản nạn nhân: %d", code)
	}
	saiMã := "000000"
	if mã == saiMã {
		saiMã = "000001"
	}
	for i := 1; i < trầnGõSai; i++ {
		if code, body := gõMã(h, kẻLừa, nonce, saiMã); code != http.StatusBadRequest || body["status"] != "wrong_code" {
			t.Fatalf("lần gõ sai thứ %d: %d %v", i, code, body)
		}
	}
	if _, body := gõMã(h, kẻLừa, nonce, saiMã); body["status"] != "expired" {
		t.Fatalf("gõ sai %d lần mà vé còn sống: %v", trầnGõSai, body)
	}
	if _, body := gõMã(h, kẻLừa, nonce, mã); body["status"] != "expired" {
		t.Fatalf("vé đã huỷ mà mã đúng vẫn dùng được: %v", body)
	}
}

// TestBotDatWebhookVeDungTrang: lượt soát đặt webhook về đúng địa chỉ công
// khai của trang, kèm secret_token, chỉ nhận tin nhắn; soát lại khi không có
// gì đổi thì không đặt lại, còn token đổi thì đặt lại vì secret đổi theo.
func TestBotDatWebhookVeDungTrang(t *testing.T) {
	h := newHarness(t)
	g := bậtTelegram(t, h)

	if g.webhook != "https://vi-du.test/user"+đườngWebhookBot {
		t.Fatalf("webhook đặt về %q", g.webhook)
	}
	if g.secret != bíMậtWebhook(tokenThử) || len(g.secret) < 32 {
		t.Fatalf("secret_token đặt cho Telegram không khớp phép so của tuyến: %q", g.secret)
	}
	if len(g.loại) != 1 || g.loại[0] != "message" {
		t.Fatalf("allowed_updates = %v, muốn chỉ message", g.loại)
	}
	if _, body := h.call(h.client(), "GET", "/config", nil, nil); body["telegram_enabled"] != true {
		t.Fatalf("bot đã nối mà trang không hiện nút: %v", body)
	}

	h.server.SoátBot()
	if n := g.số("setWebhook"); n != 1 {
		t.Fatalf("không có gì đổi mà soát lại vẫn đặt webhook, %d lần", n)
	}

	h.set(settingTelegramBotToken, "123456:token-moi")
	h.server.SoátBot()
	if n := g.số("setWebhook"); n != 2 {
		t.Fatalf("token đổi mà không đặt lại webhook (secret cũ sẽ bị trả 401), %d lần", n)
	}
	if g.secret != bíMậtWebhook("123456:token-moi") {
		t.Fatal("đặt lại webhook mà vẫn giữ secret của token cũ")
	}
}

// TestBotChuaNoiThiNutAn: có token và tên bot mà bot chưa nối thì không có nút.
//
// Đây đúng là cấu hình máy thật lúc người vận hành báo lỗi 2026-10-04: token, tên bot và
// bí mật đều có, trang hiện nút, nhưng không gì nhận /start, nên người dùng bấm
// Start rồi chờ tới hết hạn.
func TestBotChuaNoiThiNutAn(t *testing.T) {
	h := newHarness(t)
	dựngTelegramGiả(t, "bot_thu")
	càiBot(h, "bot_thu")

	if _, body := h.call(h.client(), "GET", "/config", nil, nil); body["telegram_enabled"] != false {
		t.Fatalf("bot chưa soát mà trang đã hiện nút: %v", body)
	}
	if _, status := xinVé(t, h, h.client(), map[string]any{}); status != http.StatusServiceUnavailable {
		t.Fatalf("bot chưa nối mà vẫn phát vé, trả %d", status)
	}
}

// TestBotKhongCoHttpsThiKhongDat: Telegram chỉ gọi webhook qua https. Trang chưa
// có địa chỉ công khai thì không đặt webhook về một địa chỉ nội bộ, và nói rõ
// lý do ở trang quản trị.
func TestBotKhongCoHttpsThiKhongDat(t *testing.T) {
	h := newHarness(t)
	g := dựngTelegramGiả(t, "bot_thu")
	càiBot(h, "bot_thu")
	h.set(settingTunnelMode, TunnelOff)
	h.server.SoátBot()

	st := h.server.Status()
	if st.TelegramReady || !strings.Contains(st.TelegramError, "https") {
		t.Fatalf("không có https mà trạng thái là %v / %q", st.TelegramReady, st.TelegramError)
	}
	if g.số("setWebhook") != 0 {
		t.Fatal("đặt webhook về một địa chỉ không phải https")
	}
}

// TestBotSaiTenThiKhongDat: tên trong cài đặt dựng ra link t.me, token quyết
// định tin về đâu. Lệch nhau thì người dùng bấm Start ở một bot và trang chờ
// tin ở bot kia, nên phải dừng ở đây và nói rõ hai cái tên.
func TestBotSaiTenThiKhongDat(t *testing.T) {
	h := newHarness(t)
	g := dựngTelegramGiả(t, "bot_khac")
	càiBot(h, "bot_thu")
	h.server.SoátBot()

	st := h.server.Status()
	if st.TelegramReady || !strings.Contains(st.TelegramError, "bot_khac") || !strings.Contains(st.TelegramError, "bot_thu") {
		t.Fatalf("token của bot khác mà trạng thái là %v / %q", st.TelegramReady, st.TelegramError)
	}
	if g.số("setWebhook") != 0 {
		t.Fatal("đặt webhook cho một bot không khớp tên trong cài đặt")
	}
}

// TestLoiGoiTelegramKhongLoToken: lỗi mạng của net/http in nguyên địa chỉ đã
// gọi, mà địa chỉ Bot API chứa token. Lỗi này đi vào nhật ký và trang quản trị.
func TestLoiGoiTelegramKhongLoToken(t *testing.T) {
	h := newHarness(t)
	càiBot(h, "bot_thu")
	cũ := telegramAPI
	telegramAPI = "http://127.0.0.1:1"
	t.Cleanup(func() { telegramAPI = cũ })
	h.server.SoátBot()

	st := h.server.Status()
	if st.TelegramReady || st.TelegramError == "" {
		t.Fatalf("gọi Telegram hỏng mà trạng thái là %v / %q", st.TelegramReady, st.TelegramError)
	}
	if strings.Contains(st.TelegramError, "token-thu") || strings.Contains(st.TelegramError, "/bot") {
		t.Fatalf("lỗi để lộ token: %q", st.TelegramError)
	}
}

// TestDeepLinkTraLinkMoApp: vé phải kèm CẢ HAI dạng link.
//
// t.me là đường chính vì nó chạy trên mọi trình duyệt và tự giao cho app khi
// máy có app; tg:// là đường vào thẳng app.
func TestDeepLinkTraLinkMoApp(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)

	status, body := h.call(h.client(), "POST", "/auth/telegram/start", map[string]any{}, nil)
	if status != http.StatusOK {
		t.Fatalf("xin vé trả %d: %v", status, body)
	}
	nonce, _ := body["nonce"].(string)
	if len(nonce) < 16 {
		t.Fatalf("nonce quá ngắn để không đoán được: %q", nonce)
	}
	if body["link"] != "https://t.me/bot_thu?start="+nonce {
		t.Fatalf("link t.me sai: %v", body["link"])
	}
	if body["app_link"] != "tg://resolve?domain=bot_thu&start="+nonce {
		t.Fatalf("link app sai: %v", body["app_link"])
	}
}

// TestDeepLinkTrinhDuyetKHACKhongDoiDuocVe là phép chặn TRUNG TÂM.
//
// Nonce đi qua một URL t.me mà người dùng thấy được và có thể chia sẻ. Thiếu vế
// cookie thì ai đọc được URL ấy cũng đổi nó thành phiên của chủ tài khoản.
func TestDeepLinkTrinhDuyetKHACKhongDoiDuocVe(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)

	người := h.client()
	nonce, status := xinVé(t, h, người, map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("xin vé trả %d", status)
	}
	mã := startLấyMã(t, h, nonce, 555001, "ainao")

	// Trình duyệt KHÁC có cookie của lần mở RIÊNG của nó, và cầm nonce của
	// người kia. Phải là cookie SAI, không phải THIẾU cookie: hai nhánh, hai
	// lần đo.
	kẻKhác := h.client()
	if _, st := xinVé(t, h, kẻKhác, map[string]any{}); st != http.StatusOK {
		t.Fatalf("kẻ khác xin vé riêng trả %d", st)
	}
	if code, body := gõMã(h, kẻKhác, nonce, mã); code != http.StatusUnauthorized {
		t.Fatalf("trình duyệt khác đổi được vé thành phiên: %d %v", code, body)
	}
	if code, body := gõMã(h, h.client(), nonce, mã); code != http.StatusUnauthorized {
		t.Fatalf("trình duyệt không có cookie đổi được vé: %d %v", code, body)
	}

	code, body := gõMã(h, người, nonce, mã)
	if code != http.StatusOK || body["user"] == nil {
		t.Fatalf("trình duyệt đúng không vào được: %d %v", code, body)
	}
}

// TestDeepLinkVeDungDungMotLan: một nonce bị đọc lại không cấp thêm phiên nào.
func TestDeepLinkVeDungDungMotLan(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)

	c := h.client()
	nonce, _ := xinVé(t, h, c, map[string]any{})
	mã := startLấyMã(t, h, nonce, 555002, "motlan")

	if code, _ := gõMã(h, c, nonce, mã); code != http.StatusOK {
		t.Fatalf("lần đổi đầu phải được, nhận %d", code)
	}
	code, body := gõMã(h, c, nonce, mã)
	if code != http.StatusOK || body["status"] != "expired" {
		t.Fatalf("vé dùng lần hai vẫn còn hiệu lực: %d %v", code, body)
	}
}

// TestDeepLinkChuaBamStartThiCho: trang phân biệt "chờ" với "hết hạn", vì hai
// trạng thái dẫn tới hai câu khác nhau trên màn hình.
func TestDeepLinkChuaBamStartThiCho(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)

	c := h.client()
	nonce, _ := xinVé(t, h, c, map[string]any{})
	code, body := h.call(c, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil)
	if code != http.StatusOK || body["status"] != "waiting" {
		t.Fatalf("chưa ai bấm Start mà trả %d %v", code, body)
	}
}

// TestWebhookSaiSecretThiChan: kẻ gọi giả không đổi được vé của ai, kể cả khi
// cầm bí mật nạp ví - quyền cộng tiền không được thành quyền cấp phiên.
func TestWebhookSaiSecretThiChan(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)
	h.set(settingTelegramWebhookSecret, "bi-mat-nap-vi")

	c := h.client()
	nonce, _ := xinVé(t, h, c, map[string]any{})
	for _, secret := range []string{"", "sai", "bi-mat-nap-vi"} {
		code, body := h.call(h.client(), "POST", đườngWebhookBot, tin("/start "+nonce, 555003, "gia", "private"),
			map[string]string{"X-Telegram-Bot-Api-Secret-Token": secret})
		if code != http.StatusUnauthorized {
			t.Fatalf("secret %q mà webhook trả %d: %v", secret, code, body)
		}
	}
	if _, body := h.call(c, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil); body["status"] != "waiting" {
		t.Fatalf("vé bị đánh dấu bởi một lời gọi sai secret: %v", body)
	}
}

// TestBotTraLoiNgayTrongTelegram: người dùng bấm Start phải thấy bot trả lời.
// Bản trước không có gì trả lời, nên người dùng nhìn một khung chat im lặng.
func TestBotTraLoiNgayTrongTelegram(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)

	c := h.client()
	nonce, _ := xinVé(t, h, c, map[string]any{})
	code, body := bấmStart(h, nonce, 555010, "traloi")
	if code != http.StatusOK || body["method"] != "sendMessage" || !mẫuMã.MatchString(fmt.Sprint(body["text"])) ||
		!strings.Contains(fmt.Sprint(body["text"]), "không đưa mã cho ai") {
		t.Fatalf("Start đúng vé mà bot trả %d %v", code, body)
	}
	if body["chat_id"] != float64(555010) {
		t.Fatalf("bot trả lời nhầm chat: %v", body["chat_id"])
	}

	if _, body := bấmStart(h, "khong-ton-tai", 555010, "traloi"); body["text"] != câuVéHết {
		t.Fatalf("vé lạ mà bot nói %v", body["text"])
	}
	if _, body := gửiTin(h, tin("/start", 555010, "traloi", "private")); !strings.Contains(fmt.Sprint(body["text"]), "https://vi-du.test/user") {
		t.Fatalf("/start trơn mà bot không chỉ đường về trang: %v", body["text"])
	}
	if code, body := gửiTin(h, tin("xin chào", 555010, "traloi", "private")); code != http.StatusOK || body["method"] != nil {
		t.Fatalf("tin thường mà bot vẫn đáp: %d %v", code, body)
	}

	// Trong nhóm thì không nhận vé: vé chỉ đổi ở chat riêng với bot.
	c2 := h.client()
	nonce2, _ := xinVé(t, h, c2, map[string]any{})
	if code, body := gửiTin(h, tin("/start "+nonce2, 555011, "nhom", "group")); code != http.StatusOK || body["method"] != nil {
		t.Fatalf("Start trong nhóm mà bot đáp: %d %v", code, body)
	}
	if _, body := h.call(c2, "GET", "/auth/telegram/poll?nonce="+nonce2, nil, nil); body["status"] != "waiting" {
		t.Fatalf("Start trong nhóm mà vé bị đánh dấu: %v", body)
	}
}

// TestNguoiBamDauTienGiuVe: người thứ hai cầm cùng link không đè được vé.
func TestNguoiBamDauTienGiuVe(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)

	c := h.client()
	nonce, _ := xinVé(t, h, c, map[string]any{})
	mã := startLấyMã(t, h, nonce, 555020, "dautien")
	if lại := startLấyMã(t, h, nonce, 555020, "dautien"); lại != mã {
		t.Fatalf("bấm Start lại nhận mã khác: %s rồi %s", mã, lại)
	}
	if _, body := bấmStart(h, nonce, 555021, "thuhai"); body["text"] != câuVéHết {
		t.Fatalf("người bấm thứ hai được báo %v", body["text"])
	}
	code, body := gõMã(h, c, nonce, mã)
	hồSơ, _ := body["user"].(map[string]any)
	if code != http.StatusOK || hồSơ == nil || hồSơ["username"] != "dautien" {
		t.Fatalf("vé không thuộc người bấm đầu tiên: %d %v", code, body)
	}
}

// TestDeepLinkVaoDungTaiKhoanSanCo: mã Telegram đã có tài khoản thì vào ĐÚNG
// tài khoản ấy, không tạo cái thứ hai.
func TestDeepLinkVaoDungTaiKhoanSanCo(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)

	const tgID int64 = 555005
	cũ, errCreate := account.Create(h.db, account.CreateUserInput{
		Username: "nguoicu", TelegramID: &[]int64{tgID}[0],
	})
	if errCreate != nil {
		t.Fatalf("tạo tài khoản sẵn: %v", errCreate)
	}

	c := h.client()
	nonce, _ := xinVé(t, h, c, map[string]any{})
	code, body := gõMã(h, c, nonce, startLấyMã(t, h, nonce, tgID, "tênkhác"))
	hồSơ, _ := body["user"].(map[string]any)
	if code != http.StatusOK || hồSơ == nil || hồSơ["username"] != cũ.Username {
		t.Fatalf("không vào đúng tài khoản sẵn có: %d %v", code, body)
	}
	var đếm int
	if err := h.db.SQL().QueryRow(`SELECT COUNT(*) FROM users WHERE telegram_id = ?`, tgID).Scan(&đếm); err != nil {
		t.Fatalf("đếm tài khoản: %v", err)
	}
	if đếm != 1 {
		t.Fatalf("có %d tài khoản gắn cùng mã Telegram, muốn 1", đếm)
	}
}

// telegramCủa đọc mã Telegram đang gắn với một tài khoản, 0 khi chưa gắn.
func telegramCủa(t *testing.T, h *harness, userID string) int64 {
	t.Helper()
	u, err := account.ByID(h.db, userID)
	if err != nil {
		t.Fatalf("đọc tài khoản %s: %v", userID, err)
	}
	if u.TelegramID == nil {
		return 0
	}
	return *u.TelegramID
}

// TestGanTelegramVaoTaiKhoanDangNhap: vé xin từ trang Tài khoản gắn mã Telegram
// vào đúng tài khoản đang đăng nhập, không tạo tài khoản mới.
func TestGanTelegramVaoTaiKhoanDangNhap(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)

	c := h.register("nguoigan", "mat-khau-du-dai")
	nonce, status := xinVé(t, h, c, map[string]any{"mode": "link", "current_password": "mat-khau-du-dai"})
	if status != http.StatusOK {
		t.Fatalf("xin vé gắn trả %d", status)
	}
	code, body := gõMã(h, c, nonce, startLấyMã(t, h, nonce, 555030, "gan"))
	if code != http.StatusOK || body["linked"] != true {
		t.Fatalf("gắn Telegram trả %d %v", code, body)
	}
	if got := telegramCủa(t, h, h.userID(c)); got != 555030 {
		t.Fatalf("tài khoản mang mã Telegram %d, muốn 555030", got)
	}

	// Vé gắn mà chưa đăng nhập thì không phát.
	if _, status := xinVé(t, h, h.client(), map[string]any{"mode": "link"}); status != http.StatusUnauthorized {
		t.Fatalf("chưa đăng nhập mà xin được vé gắn, trả %d", status)
	}
}

// TestGanTelegramDaThuocNguoiKhac: một mã Telegram chỉ thuộc một tài khoản; gắn
// đè là cướp đường đăng nhập của người kia.
func TestGanTelegramDaThuocNguoiKhac(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)

	const tgID int64 = 555040
	if _, err := account.Create(h.db, account.CreateUserInput{Username: "chucu", TelegramID: &[]int64{tgID}[0]}); err != nil {
		t.Fatalf("tạo tài khoản sẵn: %v", err)
	}
	c := h.register("nguoimoi", "mat-khau-du-dai")
	nonce, _ := xinVé(t, h, c, map[string]any{"mode": "link", "current_password": "mat-khau-du-dai"})
	if code, body := gõMã(h, c, nonce, startLấyMã(t, h, nonce, tgID, "trung")); code != http.StatusConflict {
		t.Fatalf("gắn mã Telegram của người khác trả %d %v", code, body)
	}
	if got := telegramCủa(t, h, h.userID(c)); got != 0 {
		t.Fatalf("tài khoản mới bị gắn mã %d của người khác", got)
	}
}

// TestGanTelegramPhienDoiThiChan: vé xin lúc đang ở tài khoản A, trình duyệt
// đổi sang tài khoản B, thì mã Telegram không được rơi vào B.
func TestGanTelegramPhienDoiThiChan(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)

	c := h.register("taikhoana", "mat-khau-du-dai")
	h.register("taikhoanb", "mat-khau-du-dai")
	nonce, _ := xinVé(t, h, c, map[string]any{"mode": "link", "current_password": "mat-khau-du-dai"})
	h.call(c, "POST", "/auth/logout", nil, nil)
	if code, body := h.call(c, "POST", "/auth/login",
		map[string]string{"username": "taikhoanb", "password": "mat-khau-du-dai"}, nil); code != http.StatusOK {
		t.Fatalf("đăng nhập B trả %d %v", code, body)
	}
	if code, body := gõMã(h, c, nonce, startLấyMã(t, h, nonce, 555050, "doiphien")); code != http.StatusUnauthorized {
		t.Fatalf("phiên đã sang B mà vé của A vẫn gắn được: %d %v", code, body)
	}
	if got := telegramCủa(t, h, h.userID(c)); got != 0 {
		t.Fatalf("tài khoản B bị gắn mã %d từ vé của A", got)
	}
}

// TestHoiLaiKhongBiChanTranDangNhap: trang hỏi mỗi hai giây trong tối đa năm
// phút. Bản trước đếm lượt hỏi chung xô 10 lượt một phút với đăng nhập, nên lượt
// thứ mười bị chặn và trang thôi chờ - đúng lỗi người vận hành báo 2026-10-04.
func TestHoiLaiKhongBiChanTranDangNhap(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)
	h.set(settingPublicAuthRPM, "10")

	c := h.client()
	nonce, _ := xinVé(t, h, c, map[string]any{})
	for i := 1; i <= 30; i++ {
		if code, body := h.call(c, "GET", "/auth/telegram/poll?nonce="+nonce, nil, nil); code != http.StatusOK {
			t.Fatalf("lượt hỏi thứ %d bị trả %d: %v", i, code, body)
		}
	}
	// Đăng nhập vẫn giữ trần riêng của nó.
	for i := 0; i < 12; i++ {
		h.call(c, "POST", "/auth/login", map[string]string{"username": "khongco", "password": "sai"}, nil)
	}
	if code, _ := h.call(c, "POST", "/auth/login", map[string]string{"username": "khongco", "password": "sai"}, nil); code != http.StatusTooManyRequests {
		t.Fatalf("trần đăng nhập không còn chặn, trả %d", code)
	}
}

// TestTuyenWidgetCuDaBo: widget và tuyến chờ bot ngoài đã bỏ. Còn một tuyến
// nhận chữ ký widget là còn một đường đăng nhập không ai canh.
func TestTuyenWidgetCuDaBo(t *testing.T) {
	h := newHarness(t)
	bậtTelegram(t, h)
	for _, path := range []string{"/auth/telegram", "/me/link-telegram", "/webhook/telegram-login"} {
		code, _ := h.call(h.client(), "POST", path, map[string]any{"id": 1}, nil)
		if code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
			t.Errorf("tuyến cũ %s vẫn trả %d", path, code)
		}
	}
}

// TestDuongHamLenThiSoatLaiBot: trong chế độ đường hầm nhanh, địa chỉ công khai chỉ có sau khi
// cổng đã chạy. Đợi tới lượt soát định kỳ thì nút Telegram ẩn suốt năm phút sau mỗi lần khởi
// động, và đổi cách công bố thì webhook còn trỏ về địa chỉ cũ.
func TestDuongHamLenThiSoatLaiBot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("cloudflared giả là kịch bản sh")
	}
	g := dựngTelegramGiả(t, "bot_thu")
	h := newHarness(t)
	càiBot(h, "bot_thu")
	giả := filepath.Join(t.TempDir(), "cloudflared")
	if err := os.WriteFile(giả, []byte("#!/bin/sh\nsleep 0.7\necho 'https://moi-len.trycloudflare.com' >&2\nexec sleep 60\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	h.set(settingTunnelBinary, giả)
	h.set(settingTunnelMode, TunnelQuick)
	chờ := func(muốn string) {
		t.Helper()
		var có string
		for hạn := time.Now().Add(5 * time.Second); có != muốn && time.Now().Before(hạn); {
			time.Sleep(20 * time.Millisecond)
			g.mu.Lock()
			có = g.webhook
			g.mu.Unlock()
		}
		if có != muốn {
			t.Errorf("webhook trỏ về %q, muốn %q", có, muốn)
		}
	}
	h.server.startTunnelIfEnabled()
	t.Cleanup(func() { h.server.currentTunnel().Stop() })
	h.server.SoátBot() // lượt soát lúc khởi động: chưa có địa chỉ nào
	chờ("https://moi-len.trycloudflare.com/user" + đườngWebhookBot)
	if err := h.server.SetTunnelMode(TunnelNamed); err != nil {
		t.Fatal(err)
	}
	chờ("https://vi-du.test/user" + đườngWebhookBot)
}

// TestSoatBotKhongDeNhau: lượt soát của địa chỉ cũ còn đang hỏi Telegram thì người vận hành đổi sang
// tên miền riêng. Lượt cũ về sau cùng mà đặt lại webhook là bot trỏ vào một đường hầm đã chết, trong
// khi trang quản trị báo sẵn sàng.
func TestSoatBotKhongDeNhau(t *testing.T) {
	g := dựngTelegramGiả(t, "bot_thu")
	g.chậmLầnĐầu = 400 * time.Millisecond
	h := newHarness(t)
	càiBot(h, "bot_thu")
	h.set(settingPortalPublicURL, "https://ham-cu.test")
	cũ := make(chan struct{})
	go func() { h.server.SoátBot(); close(cũ) }()
	for hạn := time.Now().Add(3 * time.Second); g.số("getMe") == 0 && time.Now().Before(hạn); {
		time.Sleep(5 * time.Millisecond)
	}
	h.set(settingPortalPublicURL, "https://vi-du.test")
	h.server.SoátBot()
	<-cũ
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.webhook != "https://vi-du.test/user"+đườngWebhookBot {
		t.Errorf("webhook trỏ về %s, là địa chỉ đã bỏ", g.webhook)
	}
}
