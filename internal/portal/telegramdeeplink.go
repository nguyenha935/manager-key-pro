package portal

// ĐĂNG NHẬP, ĐĂNG KÝ VÀ GẮN TELEGRAM: MỘT NÚT, MỘT ĐƯỜNG.
//
// Trang xin một vé rồi mở https://t.me/<bot>?start=<vé>. Máy có app thì hệ
// điều hành mở app ngay, máy không có app thì t.me mở Telegram Web. Người dùng
// bấm Start, Telegram gọi webhook của chính trang (telegrambot.go), bot trả lời
// ngay trong Telegram kèm một mã sáu số, người dùng gõ mã ấy vào trang đang chờ
// và trang nhận phiên.
//
// VÌ SAO CÓ MÃ. Link t.me gửi đi được cho người khác. Kẻ lừa đảo xin vé ở trình
// duyệt CỦA HẮN rồi gửi link cho nạn nhân: nạn nhân bấm Start trong bot thật, và
// bản trước cấp phiên của nạn nhân cho trình duyệt của hắn. Mã chỉ hiện trong
// Telegram của người bấm Start, nên trình duyệt xin vé phải do chính người ấy
// ngồi trước.
//
// Một đường cho cả ba việc: mã Telegram chưa gắn với ai thì đăng nhập chính là
// đăng ký, còn vé xin từ trang Tài khoản thì gắn mã ấy vào tài khoản đang đăng
// nhập. Bản trước còn có Telegram Login Widget: một đường thứ hai đòi số điện
// thoại và mã xác nhận trên trình duyệt, cần đăng ký tên miền với BotFather,
// và trang Đăng ký chỉ có đường ấy. Người vận hành chốt 2026-10-04 bỏ hẳn.
//
// NONCE GIỮ TRONG BỘ NHỚ, không trong tệp dữ liệu. Nó sống vài phút và không
// phải dữ liệu cần bền: đánh đổi là một lần deploy giữa lúc đăng nhập làm người
// dùng phải bấm lại, và cái giá ấy rẻ hơn một bậc lược đồ MỘT CHIỀU cho dữ liệu
// dùng xong là bỏ.

import (
	"crypto/hmac"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// nonceTTL là hạn dùng của một lần mở Telegram.
//
// Năm phút: đủ để mở app, tìm chat, bấm Start trên một máy chậm, và ngắn đủ để
// một nonce lộ ra ngoài không còn giá trị bao lâu.
const nonceTTL = 5 * time.Minute

// settingTelegramPollRPM là trần lượt hỏi "xong chưa" của một địa chỉ.
const settingTelegramPollRPM = "public_telegram_poll_rpm"

// DefaultTelegramPollRPM là trần mặc định của lượt hỏi.
//
// Trang hỏi mỗi hai giây, tức 30 lượt một phút; 60 chừa chỗ cho hai thẻ cùng
// chờ. Vé là 128 bit ngẫu nhiên gắn với cookie của trình duyệt, nên lượt hỏi
// không phải một đường dò.
const DefaultTelegramPollRPM = 60

// véTelegram là một lần mở Telegram đang chờ.
type véTelegram struct {
	// bíMật gắn vé với ĐÚNG trình duyệt đã xin nó.
	//
	// Cần thiết vì nonce đi qua một URL t.me mà người dùng thấy được và có thể
	// chia sẻ; thiếu vế này thì ai đọc được URL ấy cũng đổi được nó thành phiên.
	bíMật string
	// chủ là tài khoản xin vé để GẮN Telegram. Rỗng là vé đăng nhập.
	chủ string
	// mãGiớiThiệu là mã người dùng gõ trên trang Đăng ký trước khi bấm nút.
	// Nó đi theo vé vì lúc bấm Start trang không còn gửi gì nữa: phiên được cấp
	// ở lượt hỏi, và lượt hỏi không mang thân.
	mãGiớiThiệu string
	hếtHạn      time.Time
	telegramID  int64
	trường      map[string]string
	đãBáo       bool
	// mã là sáu số bot gửi cho người bấm Start; sai đếm số lần gõ nhầm.
	mã  string
	sai int
}

// trầnGõSai là số lần gõ nhầm mã trước khi vé bị huỷ. Mã có một triệu khả năng,
// nên năm lần đoán không đáng kể, còn người gõ nhầm thì xin lại vé mất một cú bấm.
const trầnGõSai = 5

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

// báo ghi danh tính Telegram của người vừa bấm Start vào vé và trả mã họ phải gõ
// vào trang. Rỗng là vé không còn hiệu lực với người ấy. Bấm lại nhận đúng mã cũ.
//
// NGƯỜI BẤM ĐẦU TIÊN GIỮ VÉ. Một lần bấm Start thứ hai, từ một tài khoản
// Telegram khác cầm cùng đường link, không được đè lên: với vé gắn tài khoản,
// đè lên nghĩa là gắn Telegram của người lạ vào tài khoản của chủ vé.
func (k *khoTelegram) báo(nonce string, telegramID int64, username, firstName, lastName string) string {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.dọn(time.Now())
	v, có := k.vé[nonce]
	if !có {
		return ""
	}
	if v.đãBáo {
		if v.telegramID != telegramID {
			return ""
		}
		return v.mã
	}
	mã, errMã := mãSáuSố()
	if errMã != nil {
		log.Printf("[mkp] sinh mã đăng nhập Telegram: %v", errMã)
		return ""
	}
	v.mã = mã
	v.telegramID = telegramID
	v.trường = map[string]string{
		"id":         strconv.FormatInt(telegramID, 10),
		"username":   strings.TrimSpace(username),
		"first_name": strings.TrimSpace(firstName),
		"last_name":  strings.TrimSpace(lastName),
	}
	v.đãBáo = true
	return mã
}

func mãSáuSố() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n), nil
}

func mãNgẫuNhiên(sốByte int) (string, error) {
	b := make([]byte, sốByte)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// telegramStart sinh một vé và trả link mở app.
//
// Thân {"mode":"link","current_password":"…"} là vé GẮN Telegram vào tài khoản
// đang đăng nhập. Mật khẩu kiểm ở ĐÂY, nên vé mang tên chủ là vé đã qua phép ấy.
// {"mode":"register","ref":"<mã>"} là vé từ trang Đăng ký, mang mã giới thiệu.
// Thân trống hay mode khác là vé đăng nhập, cũng là vé đăng ký khi Telegram
// chưa có tài khoản.
//
// Vé đăng ký bị từ chối NGAY, trước khi mở Telegram, khi trang chưa mở đăng ký
// hoặc khi trang chỉ nhận người có mã giới thiệu mà mã thiếu hay sai: bắt người
// dùng bấm Start rồi mới báo là để họ đi hết một vòng vô ích.
func (s *Server) telegramStart(w http.ResponseWriter, r *http.Request) {
	// Bot chưa nối thì vé sinh ra sẽ chờ tới hết hạn. Nói ngay còn hơn để người
	// dùng đứng nhìn một ô xoay. Lý do cụ thể chỉ ở trang quản trị: câu này đi
	// ra trang công khai.
	if sẵn, _ := s.botSẵnSàng(); !sẵn {
		writeErr(w, http.StatusServiceUnavailable, "đăng nhập bằng Telegram đang tạm ngừng")
		return
	}
	var in struct {
		Mode    string `json:"mode"`
		Ref     string `json:"ref"`
		Current string `json:"current_password"`
	}
	// Thân trống là vé đăng nhập, không phải lỗi.
	_ = readJSON(r, &in)
	mã := strings.TrimSpace(in.Ref)
	if in.Mode == "register" {
		if !s.settingBool(settingRegistrationOpen) {
			writeErr(w, http.StatusForbidden, "trang chưa mở đăng ký")
			return
		}
		if s.settingBool(settingRegistrationRequireInvite) && s.referrerID(mã) == "" {
			writeErr(w, http.StatusBadRequest, câuThiếuMãGiớiThiệu(mã))
			return
		}
	}
	chủ := ""
	if in.Mode == "link" {
		// Vé gắn Telegram không đăng ký ai, nên không mang mã giới thiệu nào.
		mã = ""
		who, errPhiên := s.phiênCủa(r)
		if errPhiên != nil {
			writeErr(w, http.StatusUnauthorized, "phiên đăng nhập đã hết, đăng nhập lại rồi gắn Telegram")
			return
		}
		// Telegram là đường vào duy nhất của tài khoản chưa có mật khẩu: đổi nó
		// mà không có gì để chứng minh là trao tài khoản cho người mượn phiên.
		if who.User.PasswordHash == "" && who.User.TelegramID != nil {
			writeErr(w, http.StatusConflict, "tài khoản chưa có mật khẩu; đặt mật khẩu trước rồi mới đổi Telegram được")
			return
		}
		if !biếtMậtKhẩu(w, who.User, in.Current) {
			return
		}
		chủ = who.User.ID
	}
	nonce, errNonce := mãNgẫuNhiên(16)
	bíMật, errBí := mãNgẫuNhiên(16)
	if errNonce != nil || errBí != nil {
		writeErr(w, http.StatusInternalServerError, "không sinh được mã")
		return
	}

	khoVé.mu.Lock()
	khoVé.dọn(time.Now())
	khoVé.vé[nonce] = &véTelegram{bíMật: bíMật, chủ: chủ, mãGiớiThiệu: mã,
		hếtHạn: time.Now().Add(nonceTTL)}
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
	bot := strings.TrimPrefix(strings.TrimSpace(s.setting(settingTelegramBotUsername, "")), "@")
	writeJSON(w, http.StatusOK, map[string]any{
		"nonce": nonce,
		// Hai dạng link: t.me để trình duyệt nào cũng mở được, tg:// để hệ điều
		// hành giao thẳng cho app mà không ghé web.
		"link":     "https://t.me/" + bot + "?start=" + nonce,
		"app_link": "tg://resolve?domain=" + bot + "&start=" + nonce,
		"ttl":      int(nonceTTL / time.Second),
	})
}

// câuVéHết là câu bot trả lời khi vé trong link không còn dùng được.
const câuVéHết = "Lần mở này đã hết hạn hoặc đã được dùng. Bấm lại nút Telegram trên trang."

// câuGửiMã đưa mã cho người vừa bấm Start, và nói rõ khi nào KHÔNG được dùng nó:
// người bị lừa bấm link chỉ có đúng câu này để nhận ra.
func (s *Server) câuGửiMã(mã string) string {
	return "Mã của bạn: " + mã + "\n\nNhập mã này vào trang " + s.Status().PublicURL +
		" bạn vừa mở. Mã có hạn 5 phút.\n\nNếu bạn không tự mở trang ấy, có người đang tìm cách vào tài khoản của bạn: bỏ qua tin này và không đưa mã cho ai."
}

// câuChỉDẫn trả lời /start không kèm vé: người dùng tự tìm tới bot thay vì đi
// từ nút trên trang.
func (s *Server) câuChỉDẫn() string {
	return "Bot này dùng để đăng nhập. Mở " + s.Status().PublicURL + " rồi bấm nút Telegram."
}

// telegramUpdate là tuyến TELEGRAM gọi vào với mỗi tin nhắn gửi bot.
//
// Không qua bộ chặn tần suất: mọi tin của mọi người dùng đến từ vài địa chỉ
// của Telegram, nên đếm theo địa chỉ là chặn chính Telegram lúc đông người.
// Kẻ gọi giả thì dừng ở phép so secret_token, rẻ và không rò theo thời gian.
//
// Tin đã xác thực luôn nhận 200, kể cả tin không hiểu: Telegram gửi lại tin
// nhận mã khác 2xx, và một tin lạ gửi lại mãi làm nghẽn cả hàng đợi của bot.
//
// Câu trả lời cho người dùng đi NGAY TRONG thân trả lời webhook (method
// sendMessage), cách Bot API cho phép, nên không cần lời gọi ra ngoài nào.
func (s *Server) telegramUpdate(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(s.setting(settingTelegramBotToken, ""))
	if token == "" {
		writeErr(w, http.StatusNotFound, "trang chưa có bot Telegram")
		return
	}
	if !hmac.Equal([]byte(r.Header.Get("X-Telegram-Bot-Api-Secret-Token")), []byte(bíMậtWebhook(token))) {
		writeErr(w, http.StatusUnauthorized, "secret_token không đúng")
		return
	}
	var u struct {
		Message *struct {
			Text string `json:"text"`
			Chat struct {
				ID   int64  `json:"id"`
				Type string `json:"type"`
			} `json:"chat"`
			From *struct {
				ID        int64  `json:"id"`
				IsBot     bool   `json:"is_bot"`
				Username  string `json:"username"`
				FirstName string `json:"first_name"`
				LastName  string `json:"last_name"`
			} `json:"from"`
		} `json:"message"`
	}
	if errRead := readJSON(r, &u); errRead != nil {
		w.WriteHeader(http.StatusOK)
		return
	}
	m := u.Message
	// Chỉ trả lời /start trong chat riêng. Tin khác bỏ qua chứ không trả lời:
	// bot này còn có thể có người nhắn vì việc khác, và tự động đáp mọi tin là
	// đổi hành vi của nó nhiều hơn mức cần.
	if m == nil || m.From == nil || m.From.IsBot || m.Chat.Type != "private" {
		w.WriteHeader(http.StatusOK)
		return
	}
	// Mỗi tin của người đã gắn mang username HIỆN TẠI của họ: ghi lại, để màn
	// hình theo kịp khi họ đổi username trên Telegram.
	s.ghiDanhTínhNếuĐãGắn(account.TelegramProfile{TelegramID: m.From.ID,
		Username: m.From.Username, FirstName: m.From.FirstName, LastName: m.From.LastName})
	phần := strings.Fields(m.Text)
	if len(phần) == 0 || strings.SplitN(phần[0], "@", 2)[0] != "/start" {
		w.WriteHeader(http.StatusOK)
		return
	}
	câu := s.câuChỉDẫn()
	if len(phần) > 1 {
		câu = câuVéHết
		if mã := khoVé.báo(phần[1], m.From.ID, m.From.Username, m.From.FirstName, m.From.LastName); mã != "" {
			câu = s.câuGửiMã(mã)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"method":  "sendMessage",
		"chat_id": m.Chat.ID,
		"text":    ngonngu.Khách(câu),
	})
}

// véCủaTrìnhDuyệt tra vé theo nonce và so cookie của trình duyệt đang hỏi. Trả
// nil sau khi đã tự trả lời người gọi. Người gọi phải đang giữ khoá của kho.
func (s *Server) véCủaTrìnhDuyệt(w http.ResponseWriter, r *http.Request, nonce string) *véTelegram {
	if nonce == "" {
		writeErr(w, http.StatusBadRequest, "thiếu nonce")
		return nil
	}
	ck, errCookie := r.Cookie("mkp_tg")
	if errCookie != nil {
		writeErr(w, http.StatusUnauthorized, "thiếu cookie của lần mở Telegram")
		return nil
	}
	khoVé.dọn(time.Now())
	v, có := khoVé.vé[nonce]
	if !có {
		writeJSON(w, http.StatusOK, map[string]any{"status": "expired"})
		return nil
	}
	if !hmac.Equal([]byte(ck.Value), []byte(v.bíMật)) {
		// Nonce đúng mà cookie sai: đây là một trình duyệt KHÁC đang cầm nonce.
		writeErr(w, http.StatusUnauthorized, "lần mở Telegram này không thuộc trình duyệt hiện tại")
		return nil
	}
	return v
}

// telegramPoll là đường trang hỏi "đã bấm Start chưa". Nó KHÔNG cấp phiên: trả
// "code" nghĩa là bot đã gửi mã, và trang phải hỏi người dùng mã ấy.
func (s *Server) telegramPoll(w http.ResponseWriter, r *http.Request) {
	khoVé.mu.Lock()
	defer khoVé.mu.Unlock()
	v := s.véCủaTrìnhDuyệt(w, r, strings.TrimSpace(r.URL.Query().Get("nonce")))
	if v == nil {
		return
	}
	status := "waiting"
	if v.đãBáo {
		status = "code"
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": status})
}

// telegramConfirm nhận mã người dùng gõ, và là chỗ phiên được cấp.
//
// Vé dùng ĐÚNG MỘT LẦN: xoá khỏi kho ngay khi mã khớp, nên một nonce bị đọc lại
// không cấp thêm phiên nào. Gõ sai quá trầnGõSai lần thì vé cũng bị xoá.
func (s *Server) telegramConfirm(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Nonce string `json:"nonce"`
		Code  string `json:"code"`
	}
	if errRead := readJSON(r, &in); errRead != nil {
		writeErr(w, http.StatusBadRequest, "thân yêu cầu không đọc được")
		return
	}
	khoVé.mu.Lock()
	v := s.véCủaTrìnhDuyệt(w, r, strings.TrimSpace(in.Nonce))
	if v == nil {
		khoVé.mu.Unlock()
		return
	}
	if !v.đãBáo {
		khoVé.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"status": "waiting"})
		return
	}
	if !hmac.Equal([]byte(strings.TrimSpace(in.Code)), []byte(v.mã)) {
		v.sai++
		if v.sai >= trầnGõSai {
			delete(khoVé.vé, strings.TrimSpace(in.Nonce))
			khoVé.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"status": "expired"})
			return
		}
		khoVé.mu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "mã không đúng, xem lại tin nhắn của bot", "status": "wrong_code"})
		return
	}
	telegramID, trường, chủ, mãGiớiThiệu := v.telegramID, v.trường, v.chủ, v.mãGiớiThiệu
	delete(khoVé.vé, strings.TrimSpace(in.Nonce))
	khoVé.mu.Unlock()

	if chủ != "" {
		s.gắnTelegram(w, r, chủ, telegramID)
	} else {
		s.vàoBằngTelegram(w, r, telegramID, trường, mãGiớiThiệu)
	}
	// Ghi SAU khi gắn hay vào xong: mã chỉ được lưu danh tính khi nó đã thuộc một
	// tài khoản, người chỉ bấm Start mà không vào đâu thì hệ không giữ tên họ.
	s.ghiDanhTínhNếuĐãGắn(account.TelegramProfile{TelegramID: telegramID,
		Username: trường["username"], FirstName: trường["first_name"], LastName: trường["last_name"]})
}

// ghiDanhTínhNếuĐãGắn ghi danh tính Telegram, chỉ khi mã ấy đang gắn với một
// tài khoản. Lỗi chỉ ghi nhật ký: đăng nhập không được hỏng vì một dòng tên hiện.
func (s *Server) ghiDanhTínhNếuĐãGắn(p account.TelegramProfile) {
	if _, errUser := account.ByTelegramID(s.db, p.TelegramID); errUser != nil {
		return
	}
	if errSave := account.SaveTelegramProfile(s.db, p); errSave != nil {
		log.Printf("[mkp] ghi danh tính Telegram: %v", errSave)
	}
}

// gắnTelegram gắn một mã Telegram ĐÃ XÁC THỰC vào tài khoản đã xin vé.
//
// Phiên hiện tại phải vẫn là của chủ vé: vé xin lúc đang ở tài khoản A, rồi
// trình duyệt đăng xuất và vào tài khoản B, thì mã Telegram không được rơi vào
// B. Và một mã Telegram chỉ thuộc một tài khoản: gắn đè là cướp đường đăng
// nhập của người kia.
func (s *Server) gắnTelegram(w http.ResponseWriter, r *http.Request, chủ string, telegramID int64) {
	who, errPhiên := s.phiênCủa(r)
	if errPhiên != nil || who.User.ID != chủ {
		writeErr(w, http.StatusUnauthorized, "phiên đăng nhập đã đổi, bấm gắn Telegram lại")
		return
	}
	đangCó, errTra := account.ByTelegramID(s.db, telegramID)
	switch {
	case errTra == nil && đangCó.ID != chủ:
		writeErr(w, http.StatusConflict, "tài khoản Telegram này đã gắn với một tài khoản khác")
		return
	case errTra == nil:
		writeJSON(w, http.StatusOK, map[string]any{"linked": true})
		return
	case !errors.Is(errTra, store.ErrNotFound):
		fail(w, errTra)
		return
	}
	if errUpdate := account.UpdateFields(s.db, chủ,
		map[string]any{"telegram_id": telegramID}); errUpdate != nil {
		fail(w, errUpdate)
		return
	}
	if cũ := who.User.TelegramID; cũ != nil {
		if errForget := account.ForgetTelegramProfile(s.db, *cũ); errForget != nil {
			log.Printf("[mkp] %v", errForget)
		}
	}
	s.audit(chủ, "", "portal.link.telegram", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"linked": true})
}

// meUnlinkTelegram gỡ Telegram khỏi tài khoản của chính người gọi.
//
// Chỉ khi tài khoản có mật khẩu, kẻo người gỡ tự khoá mình ở ngoài. Phiên trên
// các thiết bị khác đi theo: bảng phiên không nói phiên nào mở bằng Telegram, và
// gỡ một Telegram lạ mà để phiên của nó sống tiếp thì chưa đuổi được ai.
func (s *Server) meUnlinkTelegram(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var in struct {
		Current string `json:"current_password"`
	}
	if errRead := readJSON(r, &in); errRead != nil {
		writeErr(w, http.StatusBadRequest, "thân yêu cầu không đọc được")
		return
	}
	if who.User.TelegramID == nil {
		writeErr(w, http.StatusConflict, "tài khoản chưa gắn Telegram")
		return
	}
	if who.User.PasswordHash == "" {
		writeErr(w, http.StatusConflict, "Telegram đang là cách đăng nhập duy nhất của tài khoản; đặt mật khẩu trước rồi mới gỡ được")
		return
	}
	if !biếtMậtKhẩu(w, who.User, in.Current) {
		return
	}
	if errUnlink := account.UnlinkTelegram(s.db, who.User.ID, *who.User.TelegramID); errUnlink != nil {
		fail(w, errUnlink)
		return
	}
	s.audit(who.User.ID, "", "portal.unlink.telegram", s.clientIP(r))
	removed, errSessions := account.DeleteOtherSessions(s.db, who.User.ID, who.Session.TokenHash)
	if errSessions != nil {
		fail(w, errSessions)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"unlinked": true, "removed": removed})
}
