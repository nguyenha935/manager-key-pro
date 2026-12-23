package portal

// BOT TELEGRAM CỦA TRANG: PLUGIN TỰ NHẬN TIN QUA WEBHOOK.
//
// VÌ SAO. Bản trước không nói với Telegram mà chờ "một con bot khác chạy cùng
// token" chuyển lệnh /start về tuyến /webhook/telegram-login. Không có con bot
// nào làm việc ấy: đo 2026-10-04, không tệp nào ngoài kho nhắc tới tuyến đó,
// 0 trong 7 tài khoản gắn được Telegram, và lệnh /start người vận hành gửi
// không tới đâu. Người vận hành chốt cùng ngày: plugin giữ con bot này độc quyền.
//
// Webhook thay vì getUpdates: tin tới ngay khi người dùng bấm Start, không có
// vòng hỏi chạy suốt đời plugin, và đường dẫn của trang vốn đã ra internet qua
// tên miền công khai. Cái giá đã biết: webhook là độc quyền, chương trình nào
// còn lấy tin bằng getUpdates trên cùng token sẽ nhận 409.

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/upstreamhttp"
)

// Ba cách cổng giữ bot, chọn lúc dựng cổng (Config.BotTelegram).
const (
	// BotThật soát và đặt webhook qua Bot API. Plugin chạy trong CPA dùng nó.
	BotThật = "that"
	// BotGiả coi bot luôn sẵn sàng mà KHÔNG gọi ra mạng. Dành cho mkpdev: bản
	// sao dữ liệu mang token thật, và một máy soi giao diện không được đổi
	// webhook của con bot đang phục vụ.
	BotGiả = "gia"
)

// đườngWebhookBot là tuyến Telegram gọi vào, tính từ gốc của trang.
const đườngWebhookBot = "/webhook/telegram-bot"

// chuKỳSoátBot là nhịp soát lại webhook.
//
// Soát định kỳ vì ba thứ đổi được sau lúc khởi động mà không ai báo: token và
// tên bot (trang quản trị lưu là áp ngay), địa chỉ công khai (đường hầm nhanh
// đổi địa chỉ mỗi lần lên), và webhook bị một chương trình khác gỡ đi.
const chuKỳSoátBot = 5 * time.Minute

// tuổiDanhTính là tuổi tối đa của một danh tính Telegram trước khi lượt soát
// hỏi lại Telegram. Người dùng nhắn bot hay đăng nhập thì danh tính tươi ngay,
// mốc này chỉ bắt người đổi username mà không quay lại.
const tuổiDanhTính = 6 * time.Hour

// sốDanhTínhMỗiLượt chặn số lời gọi getChat trong một lượt soát, để một danh
// sách dài không dồn hết vào một lúc.
const sốDanhTínhMỗiLượt = 30

// errBotKhôngChạy là lời đáp khi cổng không giữ bot thật (mkpdev, hay cổng tắt).
var errBotKhôngChạy = errors.New("cổng không giữ bot Telegram nào")

var (
	// telegramAPI là gốc Bot API. Biến chứ không phải hằng để test trỏ được nó
	// về một máy chủ giả.
	telegramAPI    = "https://api.telegram.org"
	telegramClient = upstreamhttp.New(15 * time.Second)
)

// trạngTháiBot là kết quả lần soát gần nhất.
type trạngTháiBot struct {
	// lượt cho mỗi lúc một lượt soát: nhiều nơi cùng gọi SoátBot, và lượt của địa chỉ cũ
	// về sau cùng sẽ đặt webhook ngược về địa chỉ ấy.
	lượt    sync.Mutex
	mu      sync.Mutex
	sẵnSàng bool
	lỗi     string
	webhook string
	// đặtVới là băm của token lúc đặt webhook. Token đổi thì secret_token đổi
	// theo, nên webhook phải đặt lại dù địa chỉ vẫn y nguyên; nếu không,
	// Telegram gửi secret cũ và mọi tin bị trả 401.
	đặtVới [32]byte
}

// bíMậtWebhook là secret_token đưa cho Telegram lúc đặt webhook; Telegram gửi
// lại nó trong header X-Telegram-Bot-Api-Secret-Token ở mỗi tin.
//
// Rút từ token chứ không thêm một ô cài đặt: ai có token thì đã điều khiển
// được bot, nên khoá này không cho thêm quyền gì. Nó là khoá RIÊNG của tuyến
// này, không dùng chung với bí mật nạp ví. Hex nằm trong bảng ký tự Telegram
// nhận cho secret_token.
func bíMậtWebhook(token string) string {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte("mkp-telegram-webhook"))
	return hex.EncodeToString(mac.Sum(nil))
}

// gọiTelegram gọi một phương thức Bot API và đọc phần result vào out.
//
// Lỗi trả về KHÔNG BAO GIỜ mang địa chỉ đã gọi: địa chỉ ấy chứa token, mà
// *url.Error của net/http in nguyên địa chỉ. Lỗi này đi vào nhật ký và trang
// quản trị.
func gọiTelegram(token, method string, body, out any) error {
	raw, errJSON := json.Marshal(body)
	if errJSON != nil {
		return fmt.Errorf("đóng gói lời gọi Telegram %s: %w", method, errJSON)
	}
	req, errReq := http.NewRequest(http.MethodPost, telegramAPI+"/bot"+token+"/"+method, bytes.NewReader(raw))
	if errReq != nil {
		return fmt.Errorf("dựng lời gọi Telegram %s", method)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, errDo := telegramClient.Do(req)
	if errDo != nil {
		var lỗiURL *url.Error
		if errors.As(errDo, &lỗiURL) {
			errDo = lỗiURL.Err
		}
		return fmt.Errorf("gọi Telegram %s: %w", method, errDo)
	}
	defer func() { _ = resp.Body.Close() }()
	var vỏ struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		Description string          `json:"description"`
	}
	if errDecode := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&vỏ); errDecode != nil {
		return fmt.Errorf("đọc trả lời Telegram %s (HTTP %d): %w", method, resp.StatusCode, errDecode)
	}
	if !vỏ.OK {
		return fmt.Errorf("bị Telegram từ chối %s: %s", method, vỏ.Description)
	}
	if out == nil {
		return nil
	}
	if errOut := json.Unmarshal(vỏ.Result, out); errOut != nil {
		return fmt.Errorf("đọc kết quả Telegram %s: %w", method, errOut)
	}
	return nil
}

// địaChỉWebhook là nơi Telegram gọi vào: đúng địa chỉ công khai mà trang quản
// trị hiện, cộng tuyến webhook.
func (s *Server) địaChỉWebhook() string {
	return s.Status().PublicURL + đườngWebhookBot
}

// botSẵnSàng nói nút Telegram có dùng được không, và vì sao nếu không.
func (s *Server) botSẵnSàng() (bool, string) {
	if s.chếĐộBot == BotGiả {
		return true, ""
	}
	s.bot.mu.Lock()
	defer s.bot.mu.Unlock()
	if !s.bot.sẵnSàng && s.bot.lỗi == "" {
		return false, "chưa soát bot lần nào"
	}
	return s.bot.sẵnSàng, s.bot.lỗi
}

// SoátBot đưa webhook của bot về đúng trang này và ghi lại kết quả. Trang quản
// trị gọi nó ngay sau khi lưu cài đặt, để người vận hành không phải chờ tới
// lượt soát định kỳ kế tiếp.
//
// Chỉ ghi nhật ký khi kết quả ĐỔI: một lỗi kéo dài không được lặp lại mỗi năm
// phút.
func (s *Server) SoátBot() {
	if s == nil || s.chếĐộBot != BotThật {
		return
	}
	s.bot.lượt.Lock()
	defer s.bot.lượt.Unlock()
	ok, lỗi, webhook := s.soátBotMộtLần()
	s.bot.mu.Lock()
	đổi := ok != s.bot.sẵnSàng || lỗi != s.bot.lỗi
	s.bot.sẵnSàng, s.bot.lỗi, s.bot.webhook = ok, lỗi, webhook
	s.bot.mu.Unlock()
	if !đổi {
		return
	}
	if ok {
		log.Printf("[mkp] bot Telegram: webhook trỏ về %s", webhook)
	} else {
		log.Printf("[mkp] bot Telegram chưa dùng được: %s", lỗi)
	}
}

// soátBotMộtLần trả (sẵn sàng, lý do khi chưa, địa chỉ webhook).
func (s *Server) soátBotMộtLần() (bool, string, string) {
	token := strings.TrimSpace(s.setting(settingTelegramBotToken, ""))
	tên := strings.TrimPrefix(strings.TrimSpace(s.setting(settingTelegramBotUsername, "")), "@")
	if token == "" || tên == "" {
		return false, "chưa đặt token hoặc tên bot", ""
	}
	muốn := s.địaChỉWebhook()
	if !strings.HasPrefix(muốn, "https://") {
		return false, "trang chưa có địa chỉ https công khai, Telegram chỉ gọi webhook qua https", ""
	}
	// Tên trong cài đặt dựng ra link t.me, token quyết định tin đi về đâu. Lệch
	// nhau thì người dùng bấm Start ở một con bot và chờ tin ở con bot khác.
	var bot struct {
		Username string `json:"username"`
	}
	if err := gọiTelegram(token, "getMe", struct{}{}, &bot); err != nil {
		return false, err.Error(), ""
	}
	if !strings.EqualFold(bot.Username, tên) {
		return false, fmt.Sprintf("token là của bot @%s, còn tên bot trong cài đặt là @%s", bot.Username, tên), ""
	}
	var info struct {
		URL string `json:"url"`
	}
	if err := gọiTelegram(token, "getWebhookInfo", struct{}{}, &info); err != nil {
		return false, err.Error(), ""
	}
	băm := sha256.Sum256([]byte(token))
	s.bot.mu.Lock()
	đãĐặt := s.bot.đặtVới == băm
	s.bot.mu.Unlock()
	if info.URL == muốn && đãĐặt {
		return true, "", muốn
	}
	if err := gọiTelegram(token, "setWebhook", map[string]any{
		"url":             muốn,
		"secret_token":    bíMậtWebhook(token),
		"allowed_updates": []string{"message"},
	}, nil); err != nil {
		return false, err.Error(), ""
	}
	s.bot.mu.Lock()
	s.bot.đặtVới = băm
	s.bot.mu.Unlock()
	if info.URL != "" && info.URL != muốn {
		cũ, _ := url.Parse(info.URL)
		if cũ != nil {
			log.Printf("[mkp] bot Telegram: thay webhook cũ ở %s", cũ.Host)
		}
	}
	return true, "", muốn
}

// LàmMớiTelegram hỏi Telegram danh tính hiện tại của một mã (getChat) và ghi
// lại. Telegram không trả lời được thì vẫn đánh dấu đã hỏi, để lượt soát sau
// không hỏi lại ngay đúng người ấy.
func (s *Server) LàmMớiTelegram(telegramID int64) (account.TelegramProfile, error) {
	if s == nil || s.chếĐộBot != BotThật {
		return account.TelegramProfile{}, errBotKhôngChạy
	}
	token := strings.TrimSpace(s.setting(settingTelegramBotToken, ""))
	if token == "" {
		return account.TelegramProfile{}, errBotKhôngChạy
	}
	var chat struct {
		Username  string `json:"username"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
	}
	if err := gọiTelegram(token, "getChat", map[string]any{"chat_id": telegramID}, &chat); err != nil {
		_ = account.TouchTelegramProfile(s.db, telegramID)
		return account.TelegramProfile{}, err
	}
	p := account.TelegramProfile{TelegramID: telegramID, Username: chat.Username,
		FirstName: chat.FirstName, LastName: chat.LastName}
	if err := account.SaveTelegramProfile(s.db, p); err != nil {
		return account.TelegramProfile{}, err
	}
	return p, nil
}

// làmMớiDanhTínhCũ hỏi lại danh tính đã cũ của các tài khoản đang gắn. Chỉ
// ghi nhật ký một dòng mỗi lượt khi có lỗi, không một dòng mỗi người.
func (s *Server) làmMớiDanhTínhCũ() {
	ids, errStale := account.StaleTelegramIDs(s.db, store.Now()-tuổiDanhTính.Milliseconds(), sốDanhTínhMỗiLượt)
	if errStale != nil {
		log.Printf("[mkp] bot Telegram: %v", errStale)
		return
	}
	hỏng, lỗiĐầu := 0, ""
	for _, id := range ids {
		if _, err := s.LàmMớiTelegram(id); err != nil {
			if hỏng == 0 {
				lỗiĐầu = err.Error()
			}
			hỏng++
		}
	}
	if hỏng > 0 {
		log.Printf("[mkp] bot Telegram: không hỏi được danh tính của %d/%d mã: %s", hỏng, len(ids), lỗiĐầu)
	}
}

// giữBot soát ngay rồi soát lại mỗi chuKỳSoátBot, tới khi cổng đóng. Bot đã
// nối thì cùng lượt làm mới danh tính Telegram đã cũ.
func (s *Server) giữBot(dừng <-chan struct{}) {
	for {
		s.SoátBot()
		if sẵn, _ := s.botSẵnSàng(); sẵn {
			s.làmMớiDanhTínhCũ()
		}
		select {
		case <-dừng:
			return
		case <-time.After(chuKỳSoátBot):
		}
	}
}
