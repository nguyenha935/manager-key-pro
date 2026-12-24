// Package portal chạy cổng HTTP riêng cho người dùng cuối.
//
// Vì sao phải là listener riêng chứ không dùng tuyến quản trị của máy chủ: máy
// chủ chỉ định tuyến GET tới tài nguyên của plugin, còn trang người dùng cần
// POST cho đăng nhập, mua gói và nạp ví. Đó là lý do kỹ thuật duy nhất, và nó
// không đổi.
//
// Mọi con số tiền và token của một request đọc từ khung nhìn request_view,
// đúng những cột mà trang quản trị đọc. Bản trước để trang người dùng cộng lại
// từ một bảng khác, nên hai màn hình cạnh nhau nói hai con số cho cùng một
// request.
package portal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Khoá cài đặt trang người dùng đọc từ bảng settings.
//
// Chúng nằm trong BẢNG chứ không trong khối cấu hình YAML vì người vận hành
// phải bật tắt được ngay từ trang quản trị: một lần khởi động lại plugin là
// một lần ngắt phục vụ mọi khách đang gọi.
const (
	settingPortalPath       = "portal_path"
	settingPortalPublicURL  = "portal_public_url"
	settingRegistrationOpen = "registration_open"
	settingRequireApproval  = "require_approval"
	// settingRegistrationRequireInvite bật chế độ chỉ nhận người có mã giới
	// thiệu hợp lệ. Mặc định TẮT, nên bản đang chạy không đổi hành vi.
	settingRegistrationRequireInvite = "registration_require_invite"
	settingMinPasswordLen            = "min_password_len"
	settingLoginLockAfter            = "login_lock_after"
	settingSessionTTLDays            = "session_ttl_days"
	settingTelegramBotToken          = "telegram_bot_token"
	settingTelegramWebhookSecret     = "telegram_webhook_secret"
	settingTunnelMode                = "tunnel_mode"
	settingTunnelBinary              = "tunnel_binary"
)

// Khoá cài đặt hoa hồng. Tên phải TRÙNG ĐÚNG tên gói api dùng, vì cả hai đường
// nạp tiền đọc cùng một cấu hình; lệch một ký tự là đường Telegram trả hoa hồng
// theo một cấu hình rỗng mà không ai thấy.
const (
	settingReferralMode    = "referral.mode"
	settingReferralTiers   = "referral.tiers"
	settingReferralFixed   = "referral.fixed_credit"
	settingReferralQualify = "referral.qualify_recharge"
)

// Mặc định khi chưa ai đặt cài đặt tương ứng.
const (
	// DefaultPortalPath là tiền tố trang người dùng trả lời dưới nó.
	DefaultPortalPath = "/user"
	// sessionCookie không mang cờ Secure: cổng này đứng sau proxy và tự nó
	// không có TLS, nên gắn cờ đó là tự chặn chính mình.
	sessionCookie  = "mkp_session"
	referralCookie = "mkp_ref"

	defaultMinPasswordLen = 8
	defaultLoginLockAfter = 5
	defaultSessionTTLDays = 14
	// loginLockMs là thời gian khoá sau khi sai mật khẩu đủ số lần.
	loginLockMs int64 = 15 * 60 * 1000
)

// SettingDefaults là giá trị cổng đang dùng cho những cài đặt chưa ai đặt mà trang
// quản trị hiện ra. Trang đọc từ đây chứ không tự chép số: chép lệch thì màn hình nói
// một đằng, và lần Lưu kế tiếp ghi con số chép sai ấy xuống thật.
func SettingDefaults() map[string]string {
	return map[string]string{
		settingPortalPath:     DefaultPortalPath,
		settingUserLogColumns: strings.Join(DefaultUserLogColumns, ","),
		settingMinPasswordLen: strconv.Itoa(defaultMinPasswordLen),
		settingLoginLockAfter: strconv.Itoa(defaultLoginLockAfter),
		settingSessionTTLDays: strconv.Itoa(defaultSessionTTLDays),
		settingPublicAuthRPM:  strconv.Itoa(DefaultPublicAuthRPM),
	}
}

// Config là những gì cổng cần mà bảng cài đặt KHÔNG được giữ.
type Config struct {
	// Listen là địa chỉ nghe. Rỗng nghĩa là tắt cổng.
	Listen string
	// Secret là khoá giải mã chuỗi key. Nó KHÔNG nằm trong bảng cài đặt và
	// không bao giờ được nằm ở đó: bảng cài đặt ở cùng tệp dữ liệu với bản mã
	// của key, nên cất khoá cạnh bản mã là bỏ luôn lớp mã hoá.
	//
	// Rỗng thì mọi tuyến khác vẫn chạy, chỉ tuyến lộ lại key từ chối với một
	// câu nói rõ lý do.
	Secret []byte
	// BotTelegram chọn cách cổng giữ webhook của bot đăng nhập: BotThật hay
	// BotGiả. Rỗng là không giữ bot, và nút Telegram không hiện.
	BotTelegram string
	// Embeddings phục vụ POST /v1/embeddings. Cổng không biết gì về việc ấy;
	// lớp nối dây đưa vào, vì máy chủ không có đường embeddings nào và cổng
	// này là cổng duy nhất plugin tự mở. Nil thì tuyến không có.
	Embeddings http.Handler
	// Live phục vụ Gemini Live, tức WebSocket BidiGenerateContent, trên mọi
	// đường trong LivePaths, cùng lý do với Embeddings. Đường do gói live khai,
	// lớp nối dây chuyển vào: cổng không nhập gói ấy. Nil thì tuyến không có.
	Live      http.Handler
	LivePaths []string
	// SystemOne phục vụ POST /v1/systemone (Jev và các model quyết định),
	// cùng lý do với Embeddings. Nil thì tuyến không có.
	SystemOne http.Handler
	// Rerank phục vụ POST /v1/rerank và POST /v2/rerank. Nil thì tuyến không có.
	Rerank http.Handler
}

// Server là cổng người dùng.
type Server struct {
	http      *http.Server
	addr      string
	db        *store.DB
	secret    []byte
	startedAt int64
	mux       *http.ServeMux

	// chặn đếm lượt gọi trên hai tuyến công khai, theo địa chỉ. Xem
	// chantansuat.go: chúng là mặt công khai duy nhất của hệ và một trong hai
	// còn mở giao dịch ghi.
	chặn bộĐếmChặn

	// chỗ giữ cho mỗi tài khoản một lượt đọc màn hình cùng lúc, xem
	// chomanhinh.go.
	chỗ chỗTheoChủ

	// mu canh con trỏ đường hầm: tuyến quản trị bật tắt nó trong khi đường đọc
	// tình trạng và đường đóng cổng vẫn có thể chạm vào cùng lúc.
	mu     sync.RWMutex
	tunnel *Tunnel
	đóng   bool // cổng đã đóng, không nhận đường hầm mới

	// chếĐộBot, bot và dừngBot giữ webhook của bot Telegram: xem telegrambot.go.
	chếĐộBot string
	bot      trạngTháiBot
	dừngBot  chan struct{}

	embeddings http.Handler
	live       http.Handler
	livePaths  []string
	systemone  http.Handler
	rerank     http.Handler
}

// current là cổng đang chạy trong tiến trình này.
//
// Tuyến quản trị nằm ở gói api, và cấu trúc App của gói đó KHÔNG có chỗ cho
// một con trỏ cổng. Một biến gói là đường duy nhất còn lại để trang quản trị
// hỏi được "cổng đang nghe ở đâu" mà không phải cất trạng thái chạy vào bảng
// cài đặt, nơi nó sẽ lẫn với cấu hình người vận hành đặt.
var (
	currentMu sync.RWMutex
	current   *Server
)

// Current trả cổng đang chạy, nil khi cổng tắt.
func Current() *Server {
	currentMu.RLock()
	defer currentMu.RUnlock()
	return current
}

// Start dựng và chạy cổng trên một luồng riêng, không mang khoá giải mã.
//
// Chữ ký này là chữ ký gói core đang gọi. Tuyến lộ lại chuỗi key cần khoá, nên
// bản dựng đầy đủ là StartWith.
func Start(db *store.DB, addr string) (*Server, error) {
	return StartWith(db, Config{Listen: addr})
}

// StartWith dựng và chạy cổng với đầy đủ cấu hình.
//
// Địa chỉ rỗng nghĩa là tắt cổng, và đó là lựa chọn hợp lệ chứ không phải lỗi
// cấu hình. Lỗi mở cổng KHÔNG làm hỏng cả plugin: mất trang người dùng thì
// khách vẫn gọi được API, còn dừng plugin vì một cổng phụ là biến một phiền
// toái thành một lần ngừng phục vụ.
func StartWith(db *store.DB, cfg Config) (*Server, error) {
	if cfg.Listen == "" {
		return nil, nil
	}
	listener, errListen := net.Listen("tcp", cfg.Listen)
	if errListen != nil {
		return nil, fmt.Errorf("mở cổng người dùng tại %s: %w", cfg.Listen, errListen)
	}

	// Địa chỉ lấy từ chính listener chứ không từ tham số: cấu hình có thể ghi
	// cổng 0 để hệ tự chọn, và khi đó tham số không nói được cổng thật.
	s := &Server{
		addr:       listener.Addr().String(),
		db:         db,
		secret:     cfg.Secret,
		startedAt:  store.Now(),
		chếĐộBot:   cfg.BotTelegram,
		embeddings: cfg.Embeddings,
		live:       cfg.Live,
		livePaths:  cfg.LivePaths,
		systemone:  cfg.SystemOne,
		rerank:     cfg.Rerank,
	}
	s.mux = s.routes()
	s.http = &http.Server{
		Handler:           s,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      120 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		if errServe := s.http.Serve(listener); errServe != nil &&
			!errors.Is(errServe, http.ErrServerClosed) {
			log.Printf("[mkp] cổng người dùng dừng: %v", errServe)
		}
	}()
	currentMu.Lock()
	current = s
	currentMu.Unlock()
	s.startTunnelIfEnabled()
	if s.chếĐộBot == BotThật {
		s.dừngBot = make(chan struct{})
		go s.giữBot(s.dừngBot)
	}
	log.Printf("[mkp] cổng người dùng đang nghe tại %s", s.addr)
	return s, nil
}

// routes khai bảng tuyến. Mọi đường dẫn ở đây là đường TRẦN, không tiền tố:
// ServeHTTP bóc tiền tố trước khi tra, nên đổi portal_path có hiệu lực ngay mà
// không phải dựng lại bảng.
func (s *Server) routes() *http.ServeMux {
	mux := http.NewServeMux()

	// Các tuyến BĂM MẬT KHẨU bị đếm lượt (đổi mật khẩu và gỡ Telegram ở dưới cũng vậy); đăng xuất thì không, nó không tốn gì và
	// chặn nó chỉ làm người đang đăng nhập không ra được.
	mux.HandleFunc("POST /auth/register", s.chặnXácThực(s.authRegister))
	mux.HandleFunc("POST /auth/login", s.chặnXácThực(s.authLogin))
	mux.HandleFunc("POST /auth/logout", s.authLogout)
	// Nút Telegram: xin vé là một lượt đăng nhập nên chịu trần của nhóm xác
	// thực. Lượt hỏi "xong chưa" có nhóm đếm RIÊNG: trang hỏi mỗi hai giây, nên
	// chung xô 10 lượt một phút với đăng nhập thì tới giây thứ 20 lượt hỏi bị
	// chặn, trang thôi chờ và hiện một thông báo 5 giây rồi tắt - đúng lỗi người vận hành
	// báo 2026-10-04.
	mux.HandleFunc("POST /auth/telegram/start", s.chặnXácThực(s.telegramStart))
	mux.HandleFunc("GET /auth/telegram/poll", s.chặnNhóm("tg-poll", settingTelegramPollRPM,
		DefaultTelegramPollRPM, "trang hỏi Telegram quá dày, thử lại sau một phút", s.telegramPoll))
	mux.HandleFunc("POST /auth/telegram/confirm", s.chặnXácThực(s.telegramConfirm))

	mux.HandleFunc("GET /me", s.meProfile)
	mux.HandleFunc("GET /me/wallet", s.meWallet)
	mux.HandleFunc("GET /me/keys", s.meKeys)
	mux.HandleFunc("GET /me/keys/detail", s.meKeyDetail)
	mux.HandleFunc("GET /me/logs", s.meLogs)
	// KHÔNG có tuyến chi tiết log cho người dùng. Chi tiết là của admin;
	// trang người dùng dùng CHUNG một hệ log, chỉ ẩn cột theo cài đặt của
	// người vận hành. Tuyến cũ trả logRow THÔ (không qua restrictLogs) cùng
	// các dòng chốt có cả provider và hệ số giá, và giao diện chưa từng gọi
	// nó - một cửa mở mà không ai dùng.
	mux.HandleFunc("GET /me/stats", s.meStats)
	mux.HandleFunc("GET /me/usage", s.meUsage)
	mux.HandleFunc("GET /me/packages", s.mePackages)
	mux.HandleFunc("GET /me/orders", s.meOrders)
	mux.HandleFunc("GET /me/referrals", s.meReferrals)
	mux.HandleFunc("GET /me/sessions", s.meSessions)

	mux.HandleFunc("POST /me/keys/update", s.meKeyUpdate)
	mux.HandleFunc("POST /me/keys/reveal", s.meKeyReveal)
	mux.HandleFunc("POST /me/keys/regenerate", s.meKeyRegenerate)
	mux.HandleFunc("POST /me/keys/packages/priority", s.mePackagePriority)
	mux.HandleFunc("POST /me/keys/packages/remove", s.mePackageRemove)
	mux.HandleFunc("POST /me/orders", s.meBuy)
	mux.HandleFunc("POST /me/set-password", s.chặnXácThực(s.meSetPassword))
	mux.HandleFunc("POST /me/telegram/unlink", s.chặnXácThực(s.meUnlinkTelegram))
	mux.HandleFunc("POST /me/logout-others", s.meLogoutOthers)

	// HAI TUYẾN NÀY BỊ CHẶN TẦN SUẤT. Chúng là mặt công khai duy nhất của hệ,
	// và keyCheck còn mở giao dịch GHI qua plans.BuildView.
	mux.HandleFunc("GET /v1/key/check", s.chặnCôngKhai(s.keyCheck))
	mux.HandleFunc("GET /v1/key/logs", s.chặnCôngKhai(s.keyLogs))
	mux.HandleFunc("GET /v1/key/usage", s.chặnCôngKhai(s.keyUsage))

	// CHẶN TẦN SUẤT CẢ TUYẾN NÀY. Nó là tuyến công khai duy nhất CỘNG TIỀN, và
	// bí mật của nó tuy so bằng hmac.Equal (không rò theo thời gian) nhưng số
	// lần thử thì trước bản này không có trần nào.
	mux.HandleFunc("POST /webhook/recharge", s.chặnCôngKhai(s.webhookRecharge))
	// Telegram gọi vào với mỗi tin nhắn gửi bot. Không chặn tần suất: lý do ở
	// telegramUpdate.
	mux.HandleFunc("POST "+đườngWebhookBot, s.telegramUpdate)

	// Embeddings KHÔNG đi qua bộ đếm công khai: nó mang key, và số lượt mỗi
	// phút của key do cổng nhận canh như mọi request khác. Nhận cả đường trần
	// lẫn đường dưới tiền tố trang (ServeHTTP bóc tiền tố), nên một reverse
	// proxy chỉ chuyển /user vẫn dùng được /user/v1/embeddings.
	if s.embeddings != nil {
		mux.Handle("POST /v1/embeddings", s.embeddings)
	}
	// Gemini Live: WebSocket nên chỉ GET. Cùng lý do không chặn tần suất như
	// embeddings: mỗi lượt của phiên qua cổng nhận.
	if s.live != nil {
		for _, p := range s.livePaths {
			mux.Handle("GET "+p, s.live)
		}
	}
	// System One: cùng lý do không chặn tần suất như embeddings.
	if s.systemone != nil {
		mux.Handle("POST /v1/systemone", s.systemone)
	}
	// Rerank: nhận cả /v1/rerank (chuẩn / Jina / Voyage / TEI) và /v2/rerank (Cohere v2).
	// Các phương thức khác POST bị từ chối bằng 405 Method Not Allowed.
	if s.rerank != nil {
		mux.Handle("POST /v1/rerank", s.rerank)
		mux.Handle("POST /v2/rerank", s.rerank)
		notAllowed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Allow", http.MethodPost)
			writeErr(w, http.StatusMethodNotAllowed, "chỉ nhận POST")
		})
		mux.Handle("GET /v1/rerank", notAllowed)
		mux.Handle("GET /v2/rerank", notAllowed)
	}

	mux.HandleFunc("GET /config", s.publicConfig)
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("GET /ui/background/file", s.uiBackground)
	mux.HandleFunc("GET /brand", s.brandAsset)
	mux.HandleFunc("GET /brand/{file}", s.brandAsset)
	mux.HandleFunc("GET /", s.index)
	return mux
}

// ServeHTTP bóc tiền tố trang rồi giao lại cho bảng tuyến.
//
// Tiền tố đọc từ bảng cài đặt ở MỖI request chứ không chốt lúc dựng: reverse
// proxy của người vận hành mới quyết định đường dẫn nào được chuyển tiếp, và
// đổi nó không được bắt cả plugin khởi động lại. Một lần đọc khoá chính trên
// SQLite rẻ hơn nhiều lần so với phần việc còn lại của một request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if prefix := MountPath(s.setting(settingPortalPath, DefaultPortalPath)); prefix != "" {
		path := r.URL.Path
		if path == prefix {
			r.URL.Path = "/"
		} else if strings.HasPrefix(path, prefix+"/") {
			r.URL.Path = strings.TrimPrefix(path, prefix)
		}
	}
	// Các đường API mà plugin tự phục vụ nói bằng thứ tiếng chung của hệ, không theo
	// trình duyệt: người gọi chúng là một chương trình.
	if s.đườngCủaTrang(r) {
		w.Header().Set(tiêuĐềNgữ, s.ngônNgữCủa(r))
	}
	if !gatedByScreen(r) {
		s.mux.ServeHTTP(w, r)
		return
	}
	hạn := time.Now().Add(screenWait)
	nhả, tớiLượt := s.chỗ.giữ(r.Context(), s.chủCủaLượt(r), screenWait)
	if !tớiLượt {
		w.Header().Set("Retry-After", "5")
		writeErr(w, http.StatusTooManyRequests, "bạn đang mở nhiều trang cùng lúc, chờ vài giây rồi tải lại")
		return
	}
	release, errHold := s.db.HoldScreen(time.Until(hạn))
	if errHold != nil {
		nhả()
		writeErr(w, http.StatusServiceUnavailable, errHold.Error())
		return
	}
	reply := &heldReply{ResponseWriter: w}
	func() {
		defer nhả()
		defer release()
		s.mux.ServeHTTP(reply, r)
	}()
	reply.send()
}

// heldReply giữ câu trả lời trong bộ nhớ tới khi mọi chỗ đã nhả.
//
// Chỗ ấy để canh việc đọc cơ sở dữ liệu. Ghi thẳng ra kết nối trong lúc còn giữ nó
// thì hai người mở trang log rồi không đọc là chiếm cả hai chỗ tới hết hạn ghi, và
// mọi trang khác, kể cả trang quản trị, trả "hệ đang bận".
type heldReply struct {
	http.ResponseWriter
	status int
	body   bytes.Buffer
}

func (h *heldReply) WriteHeader(status int) {
	if h.status == 0 {
		h.status = status
	}
}

func (h *heldReply) Write(p []byte) (int, error) {
	h.WriteHeader(http.StatusOK)
	return h.body.Write(p)
}

func (h *heldReply) send() {
	if h.status != 0 {
		h.ResponseWriter.WriteHeader(h.status)
	}
	_, _ = h.body.WriteTo(h.ResponseWriter)
}

// screenWait là thời gian một lời gọi chờ chỗ của màn hình. Biến chứ không
// phải hằng chỉ để phép kiểm khỏi chờ mười giây.
var screenWait = store.ScreenWait

// gatedByScreen nói một lời gọi có phải phép ĐỌC của màn hình không: các
// trang của người dùng và ba tuyến công khai tra cứu key. Chúng giữ một chỗ
// của màn hình, xem store.ScreenSlots.
//
// Embeddings, Live, System One, đăng nhập, webhook và tệp tĩnh không đi qua
// đây. Ba đường đầu là request của khách; webhook nạp tiền mà trả bận là để nhà cung
// cấp thanh toán gửi lại, không có lý do gì bắt nó chờ trang thống kê.
func gatedByScreen(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	p := r.URL.Path
	return p == "/me" || strings.HasPrefix(p, "/me/") || strings.HasPrefix(p, "/v1/key/")
}

// MountPath rút một tiền tố cấu hình về dạng "" hoặc "/x" không có gạch chéo
// cuối. "/" nghĩa là trang nằm ngay gốc site, tức không có tiền tố nào.
func MountPath(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" || trimmed == "/" {
		return ""
	}
	if !strings.HasPrefix(trimmed, "/") {
		trimmed = "/" + trimmed
	}
	return strings.TrimRight(trimmed, "/")
}

// Close đóng cổng, chờ các kết nối đang dở tối đa năm giây.
func (s *Server) Close() error {
	if s == nil || s.http == nil {
		return nil
	}
	s.mu.Lock()
	s.đóng = true
	s.mu.Unlock()
	s.currentTunnel().Stop()
	if s.dừngBot != nil {
		close(s.dừngBot)
		s.dừngBot = nil
	}
	currentMu.Lock()
	if current == s {
		current = nil
	}
	currentMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.http.Shutdown(ctx); err != nil {
		// Còn kết nối đang trả lời sau năm giây: cắt chúng. Cơ sở dữ liệu sắp
		// đóng, nên để chúng chạy tiếp chỉ nhận được lỗi.
		_ = s.http.Close()
		return fmt.Errorf("đóng cổng người dùng: %w", err)
	}
	return nil
}

// Addr trả địa chỉ đang nghe, rỗng khi cổng tắt.
func (s *Server) Addr() string {
	if s == nil {
		return ""
	}
	return s.addr
}

// DB trả kết nối cổng đang dùng. Tuyến quản trị cần nó để đọc cài đặt của
// chính cổng mà không phải mở một kết nối thứ hai.
func (s *Server) DB() *store.DB {
	if s == nil {
		return nil
	}
	return s.db
}

// ------------------------------------------------------------------ cài đặt

// setting đọc một cài đặt. Thiếu hàng là chuyện bình thường, không phải lỗi:
// nó nghĩa là chưa ai đặt, và nơi gọi có giá trị mặc định của mình.
func (s *Server) setting(key, def string) string {
	if s == nil || s.db == nil {
		return def
	}
	var v string
	if err := s.db.SQL().QueryRow(
		`SELECT value FROM settings WHERE key = ?`, key).Scan(&v); err != nil {
		return def
	}
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}

func (s *Server) settingInt(key string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(s.setting(key, "")))
	if err != nil || n <= 0 {
		return def
	}
	return n
}

// settingBool đọc một cờ bật tắt.
//
// Thiếu hàng là TẮT, không phải bật. Cờ duy nhất chịu ảnh hưởng của lựa chọn
// này là registration_open, và một trang tự mở cửa đăng ký vì chưa ai đặt gì
// là cách hỏng tệ hơn hẳn một trang phải bật tay một lần.
func (s *Server) settingBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(s.setting(key, ""))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// referralConfig đọc cấu hình hoa hồng từ bảng cài đặt.
//
// Giá trị không đọc được coi như tắt hoa hồng chứ không phải lỗi: một khoản
// nạp tiền thật không được hỏng vì một ô cấu hình gõ sai.
func (s *Server) referralConfig() account.ReferralConfig {
	cfg := account.ReferralConfig{Mode: s.setting(settingReferralMode, "")}
	if raw := s.setting(settingReferralTiers, ""); raw != "" {
		var tiers []int
		if json.Unmarshal([]byte(raw), &tiers) == nil {
			cfg.Tiers = tiers
		}
	}
	if n, err := strconv.ParseInt(s.setting(settingReferralFixed, "0"), 10, 64); err == nil {
		cfg.FixedCredit = n
	}
	if n, err := strconv.ParseInt(s.setting(settingReferralQualify, "0"), 10, 64); err == nil {
		cfg.QualifyRecharge = n
	}
	return cfg
}

// ------------------------------------------------------------------ trả lời

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	thân, err := json.Marshal(body)
	if err == nil {
		if ngữ := w.Header().Get(tiêuĐềNgữ); ngữ != "" {
			thân = ngonngu.JSON(ngữ, thân)
		}
		w.WriteHeader(status)
		_, err = w.Write(append(thân, '\n'))
	}
	if err != nil {
		log.Printf("[mkp] ghi câu trả lời cổng người dùng: %v", err)
	}
}

// writeErr trả một lỗi cho trình duyệt.
func writeErr(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// fail đổi một lỗi của tầng dưới thành mã HTTP.
//
// Chỉ những lỗi người gọi sửa được mới thành 4xx; phần còn lại là 500, vì nói
// "bạn gõ sai" cho một sự cố của hệ là đẩy việc sang cho người không sửa được.
func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "không tìm thấy")
	case errors.Is(err, plans.ErrNotForSale):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, account.ErrDuplicate):
		writeErr(w, http.StatusConflict, "đã tồn tại")
	case errors.Is(err, account.ErrInsufficientBalance):
		writeErr(w, http.StatusPaymentRequired, "số dư không đủ")
	case errors.Is(err, account.ErrInvalidValue), errors.Is(err, plans.ErrUnlimitedTopup):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, plans.ErrNoRoom):
		writeErr(w, http.StatusConflict, "hạn mức không còn chỗ")
	case errors.Is(err, plans.ErrTotalBelowUsed):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		log.Printf("[mkp] cổng người dùng: %v", err)
		writeErr(w, http.StatusInternalServerError, "hệ thống đang trục trặc, thử lại sau")
	}
}

// readJSON đọc thân yêu cầu, chặn thân quá lớn trước khi giải mã.
func readJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("đọc thân yêu cầu: %w", err)
	}
	return nil
}

// ------------------------------------------------------------------ mốc sống

// health là mốc sống mà quy trình triển khai chờ.
//
// Nó trả 200 kể cả khi cơ sở dữ liệu đang trục trặc, vì nó trả lời một câu
// khác: tiến trình đã dựng xong và đang nhận kết nối. Trạng thái cơ sở dữ liệu
// nằm trong thân trả lời.
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{
		"status":         "ok",
		"schema_version": store.SchemaVersion,
		"started_at":     s.startedAt,
		"uptime_ms":      store.Now() - s.startedAt,
	}
	if s.db != nil {
		if err := s.db.SQL().PingContext(r.Context()); err != nil {
			body["status"] = "degraded"
			body["database"] = "không đọc được"
		}
	}
	writeJSON(w, http.StatusOK, body)
}

// ---------------------------------------------------------------- kiểm toán

// audit ghi một dòng nhật ký kiểm toán cho việc người dùng vừa làm.
//
// Actor là "portal" chứ không phải tên người dùng: cột user_id đã nói ai làm,
// còn cột actor nói việc đó tới từ đường nào. Lỗi ghi chỉ log chứ không làm
// hỏng câu trả lời — người dùng đã được phục vụ xong rồi.
func (s *Server) audit(userID, keyID, action, ip string) {
	if s == nil || s.db == nil {
		return
	}
	if _, err := s.db.SQL().Exec(`
		INSERT INTO audit_log (user_id, key_id, actor, action, detail, ip, created_at)
		VALUES (?, ?, 'portal', ?, '', ?, ?)`,
		userID, keyID, action, ip, store.Now()); err != nil {
		log.Printf("[mkp] ghi nhật ký kiểm toán %s: %v", action, err)
	}
}

// ------------------------------------------------------------ quyền sở hữu

// ownedKey đọc một key và canh nó thuộc về đúng người đang hỏi.
//
// Mọi tuyến /me/* đụng tới key đi qua đây. Một hàm duy nhất chứ không phải một
// dòng kiểm ở mỗi tuyến: bản trước bỏ sót phép kiểm ở hai tuyến, và hai tuyến
// đó đọc được key của người khác chỉ bằng cách đoán mã.
func (s *Server) ownedKey(userID, keyID string) (keys.Key, error) {
	if strings.TrimSpace(keyID) == "" {
		return keys.Key{}, fmt.Errorf("%w: thiếu mã key", account.ErrInvalidValue)
	}
	key, errKey := keys.ByID(s.db, keyID)
	if errKey != nil {
		return keys.Key{}, errKey
	}
	if key.UserID != userID {
		// Trả "không tìm thấy" chứ không "không có quyền": phân biệt hai câu
		// đó cho người ngoài biết mã nào có thật.
		return keys.Key{}, store.ErrNotFound
	}
	return key, nil
}
