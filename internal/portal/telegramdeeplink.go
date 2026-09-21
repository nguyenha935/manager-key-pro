package portal

// ĐĂNG NHẬP TELEGRAM BẰNG DEEP LINK VÀO APP.
//
// VÌ SAO CẦN. Đường cũ là Telegram Login Widget, và widget LUÔN mở
// oauth.telegram.org trong trình duyệt rồi đòi số điện thoại cùng mã xác nhận —
// kể cả khi máy đã cài app Telegram. Đó là thiết kế của Telegram cho widget,
// không phải lỗi cấu hình, và không có tham số nào bảo nó mở app. Đo được trên
// dữ liệu đang chạy: token và tên bot đã cấu hình từ trước mà 0 trong 4 tài
// khoản gắn được Telegram.
//
// Đường mới: trang xin một nonce, mở https://t.me/<bot>?start=<nonce>. Máy có
// app thì hệ điều hành mở app ngay, người dùng bấm Start, bot báo về, trang
// nhận phiên.
//
// PLUGIN KHÔNG NÓI VỚI TELEGRAM, và đó là một quyết định có lý do đo được:
// người vận hành đã có một con bot khác chạy trên cùng token. Telegram không
// cho vừa webhook vừa getUpdates, nên setWebhook sẽ làm con bot ấy nhận 409 và
// ngừng nhận tin; còn getUpdates thì hai bên giành update và tin rơi ngẫu nhiên
// về một phía. Nên plugin chỉ MỞ MỘT TUYẾN cho bot gọi vào, đúng khuôn mà
// webhook nạp ví đang dùng.
//
// NONCE GIỮ TRONG BỘ NHỚ, không trong tệp dữ liệu. Nó sống vài phút và không
// phải dữ liệu cần bền: đánh đổi là một lần deploy giữa lúc đăng nhập làm người
// dùng phải bấm lại, và cái giá ấy rẻ hơn một bậc lược đồ MỘT CHIỀU cho dữ liệu
// dùng xong là bỏ.

import (
	"crypto/hmac"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// nonceTTL là hạn dùng của một lần mở Telegram.
//
// Năm phút: đủ để mở app, tìm chat, bấm Start trên một máy chậm, và ngắn đủ để
// một nonce lộ ra ngoài không còn giá trị bao lâu.
const nonceTTL = 5 * time.Minute

// véTelegram là một lần mở Telegram đang chờ.
type véTelegram struct {
	// bíMật gắn vé với ĐÚNG trình duyệt đã xin nó.
	//
	// Cần thiết vì nonce đi qua một URL t.me mà người dùng thấy được và có thể
	// chia sẻ; thiếu vế này thì ai đọc được URL ấy cũng đổi được nó thành phiên.
	bíMật      string
	hếtHạn     time.Time
	telegramID int64
	trường     map[string]string
	đãBáo      bool
}

// khoTelegram giữ các vé đang chờ.
type khoTelegram struct {
	mu sync.Mutex
	vé map[string]*véTelegram
}

var khoVé = khoTelegram{vé: map[string]*véTelegram{}}

// dọn bỏ mọi vé đã hết hạn. Gọi trong mỗi lần ghi, nên kho không phình: số vé
// cùng lúc bị chặn bởi tần suất của đường xin vé, mà đường ấy đã có chặn tần
// suất của cổng công khai.
func (k *khoTelegram) dọn(bâyGiờ time.Time) {
	for n, v := range k.vé {
		if bâyGiờ.After(v.hếtHạn) {
			delete(k.vé, n)
		}
	}
}

func mãNgẫuNhiên(sốByte int) (string, error) {
	b := make([]byte, sốByte)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// telegramStart sinh một vé và trả link mở app.
func (s *Server) telegramStart(w http.ResponseWriter, r *http.Request) {
	bot := strings.TrimSpace(s.setting(settingTelegramBotUsername, ""))
	if bot == "" || strings.TrimSpace(s.setting(settingTelegramBotToken, "")) == "" {
		writeErr(w, http.StatusServiceUnavailable, "chưa cấu hình Telegram")
		return
	}
	if strings.TrimSpace(s.setting(settingTelegramWebhookSecret, "")) == "" {
		// Thiếu bí mật thì bot không có cách nào báo về, nên vé sinh ra sẽ chờ
		// tới hết hạn. Nói ngay còn hơn để người dùng đứng nhìn một ô xoay.
		writeErr(w, http.StatusServiceUnavailable,
			"chưa đặt bí mật webhook đăng nhập Telegram (telegram_webhook_secret)")
		return
	}
	nonce, errNonce := mãNgẫuNhiên(16)
	bíMật, errBí := mãNgẫuNhiên(16)
	if errNonce != nil || errBí != nil {
		writeErr(w, http.StatusInternalServerError, "không sinh được mã")
		return
	}

	khoVé.mu.Lock()
	khoVé.dọn(time.Now())
	khoVé.vé[nonce] = &véTelegram{bíMật: bíMật, hếtHạn: time.Now().Add(nonceTTL)}
	khoVé.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     "mkp_tg",
		Value:    bíMật,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"),
		MaxAge:   int(nonceTTL / time.Second),
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"nonce": nonce,
		// Hai dạng link: t.me để trình duyệt nào cũng mở được, tg:// để hệ điều
		// hành giao thẳng cho app mà không ghé web.
		"link":     "https://t.me/" + bot + "?start=" + nonce,
		"app_link": "tg://resolve?domain=" + bot + "&start=" + nonce,
		"ttl":      int(nonceTTL / time.Second),
	})
}

// telegramClaim là tuyến BOT gọi vào khi ai đó bấm Start.
//
// Thân yêu cầu mang nonce cùng danh tính Telegram của người bấm. Bí mật so bằng
// hmac.Equal, không bằng phép so chuỗi: so chuỗi dừng ở byte lệch đầu tiên và
// thời gian dừng nói cho kẻ dò biết nó đã đoán đúng bao nhiêu byte.
func (s *Server) telegramClaim(w http.ResponseWriter, r *http.Request) {
	secret := strings.TrimSpace(s.setting(settingTelegramWebhookSecret, ""))
	if secret == "" {
		writeErr(w, http.StatusServiceUnavailable,
			"chưa đặt bí mật webhook đăng nhập Telegram (telegram_webhook_secret)")
		return
	}
	if !hmac.Equal([]byte(r.Header.Get("X-Webhook-Secret")), []byte(secret)) {
		writeErr(w, http.StatusUnauthorized, "bí mật webhook không đúng")
		return
	}
	var in struct {
		Nonce      string `json:"nonce"`
		TelegramID int64  `json:"telegram_id"`
		Username   string `json:"username"`
		FirstName  string `json:"first_name"`
	}
	if errRead := readJSON(r, &in); errRead != nil {
		writeErr(w, http.StatusBadRequest, "thân yêu cầu không đọc được")
		return
	}
	in.Nonce = strings.TrimSpace(in.Nonce)
	if in.Nonce == "" || in.TelegramID == 0 {
		writeErr(w, http.StatusBadRequest, "thiếu nonce hoặc telegram_id")
		return
	}

	khoVé.mu.Lock()
	defer khoVé.mu.Unlock()
	khoVé.dọn(time.Now())
	v, có := khoVé.vé[in.Nonce]
	if !có {
		// Hết hạn hoặc chưa từng có. Trả 200 kèm dấu, không trả lỗi: bot thử
		// lại một nonce đã hết hạn là chuyện thường, và một con bot nhận 4xx
		// thường sẽ thử lại mãi.
		writeJSON(w, http.StatusOK, map[string]any{"matched": false,
			"reason": "nonce không còn hiệu lực"})
		return
	}
	v.telegramID = in.TelegramID
	v.trường = map[string]string{
		"id":         strconv.FormatInt(in.TelegramID, 10),
		"username":   strings.TrimSpace(in.Username),
		"first_name": strings.TrimSpace(in.FirstName),
	}
	v.đãBáo = true
	writeJSON(w, http.StatusOK, map[string]any{"matched": true})
}

// telegramPoll là đường trang hỏi "xong chưa", và là chỗ phiên được cấp.
//
// Vé dùng ĐÚNG MỘT LẦN: xoá khỏi kho ngay khi đổi được thành phiên, nên một
// nonce bị đọc lại không cấp thêm phiên nào.
func (s *Server) telegramPoll(w http.ResponseWriter, r *http.Request) {
	nonce := strings.TrimSpace(r.URL.Query().Get("nonce"))
	if nonce == "" {
		writeErr(w, http.StatusBadRequest, "thiếu nonce")
		return
	}
	ck, errCookie := r.Cookie("mkp_tg")
	if errCookie != nil {
		writeErr(w, http.StatusUnauthorized, "thiếu cookie của lần mở Telegram")
		return
	}

	khoVé.mu.Lock()
	khoVé.dọn(time.Now())
	v, có := khoVé.vé[nonce]
	if !có {
		khoVé.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"status": "expired"})
		return
	}
	if !hmac.Equal([]byte(ck.Value), []byte(v.bíMật)) {
		khoVé.mu.Unlock()
		// Nonce đúng mà cookie sai: đây là một trình duyệt KHÁC đang cầm nonce.
		writeErr(w, http.StatusUnauthorized, "lần mở Telegram này không thuộc trình duyệt hiện tại")
		return
	}
	if !v.đãBáo {
		khoVé.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"status": "waiting"})
		return
	}
	telegramID, trường := v.telegramID, v.trường
	delete(khoVé.vé, nonce)
	khoVé.mu.Unlock()

	// Từ đây trở đi là ĐÚNG luồng của Login Widget, gọi cùng một hàm: tìm tài
	// khoản theo mã Telegram, hoặc tạo mới dưới đúng hai cờ của đường đăng ký.
	s.vàoBằngTelegram(w, r, telegramID, trường)
}
