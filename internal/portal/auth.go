package portal

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// caller là người đang gọi một tuyến /me/*.
type caller struct {
	User    account.User
	Session account.Session
}

// requireUser canh phiên đăng nhập và trả về CHỦ của phiên đó.
//
// Mọi tuyến /me/* bắt đầu bằng đúng hàm này, và mọi truy vấn phía sau lọc theo
// caller.User.ID chứ không theo một mã lấy từ thân yêu cầu. Đó là toàn bộ cơ
// chế ngăn người dùng A đọc dữ liệu của người dùng B.
func (s *Server) requireUser(w http.ResponseWriter, r *http.Request) (caller, bool) {
	who, err := s.phiênCủa(r)
	switch {
	case err == nil:
		return who, true
	case errors.Is(err, errChưaĐăngNhập):
		writeErr(w, http.StatusUnauthorized, "chưa đăng nhập")
	case errors.Is(err, errPhiênHết):
		s.clearSessionCookie(w)
		writeErr(w, http.StatusUnauthorized, "phiên đã hết hạn, đăng nhập lại")
	case errors.Is(err, errTàiKhoảnKhoá):
		writeErr(w, http.StatusForbidden, "tài khoản đang bị khoá hoặc chờ duyệt")
	default:
		fail(w, err)
	}
	return caller{}, false
}

var (
	errChưaĐăngNhập = errors.New("chưa đăng nhập")
	errPhiênHết     = errors.New("phiên đã hết hạn")
	errTàiKhoảnKhoá = errors.New("tài khoản đang bị khoá hoặc chờ duyệt")
)

// phiênCủa đọc chủ phiên của request mà KHÔNG viết gì ra câu trả lời.
//
// requireUser là lớp vỏ của nó cho các tuyến /me/*. Tuyến kiểm key công khai
// gọi thẳng hàm này: ở đó phiên là TUỲ CHỌN, chỉ để nói "key vừa dán là key của
// bạn", và một phiên hỏng không được biến lượt kiểm key thành lỗi 401.
func (s *Server) phiênCủa(r *http.Request) (caller, error) {
	cookie, errCookie := r.Cookie(sessionCookie)
	if errCookie != nil || cookie.Value == "" {
		return caller{}, errChưaĐăngNhập
	}
	session, errSession := account.SessionByToken(s.db, cookie.Value)
	if errSession != nil {
		if errors.Is(errSession, store.ErrNotFound) {
			return caller{}, errPhiênHết
		}
		return caller{}, errSession
	}
	user, errUser := account.ByID(s.db, session.UserID)
	if errUser != nil {
		return caller{}, errUser
	}
	// Trạng thái tài khoản xét ở MỖI request, không xét một lần lúc đăng nhập:
	// người vận hành khoá một tài khoản đang mở sẵn trình duyệt thì lần bấm kế
	// tiếp phải dừng lại, chứ không phải chờ cookie hết hạn sau hai tuần.
	if user.Status != account.StatusActive {
		return caller{}, errTàiKhoảnKhoá
	}
	return caller{User: user, Session: session}, nil
}

// setSessionCookie phát cookie phiên.
//
// Không có cờ Secure: cổng này không có TLS và đứng sau proxy, nên bật cờ đó
// là cookie không bao giờ được gửi lại. SameSite=Lax đủ chặn gửi chéo trang
// cho mọi phương thức đổi trạng thái, vì trang này không nhận POST chéo nào.
func (s *Server) setSessionCookie(w http.ResponseWriter, token string, ttlDays int) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   ttlDays * 24 * 60 * 60,
	})
}

func (s *Server) clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// clientIP là địa chỉ ghi vào hàng phiên.
//
// Đọc X-Forwarded-For vì cổng luôn đứng sau proxy; địa chỉ kết nối trực tiếp
// khi đó luôn là chính proxy và không nói được gì. Giá trị này chỉ để người
// dùng nhận ra thiết bị của mình trong danh sách phiên, KHÔNG dùng để quyết
// định quyền, nên việc nó giả được không mở ra cửa nào.
// SettingTrustedIPHeader là tên tiêu đề mang địa chỉ người gọi thật.
//
// Cùng một khoá với core.SettingTrustedIPHeader, khai lại ở đây vì gói portal
// nằm dưới gói core trong thứ tự phụ thuộc nên không import được. Hai hằng số
// bị ghim bằng nhau bởi TestTenTieuDeTinCayKhaiGiongNhau ở gói core.
const SettingTrustedIPHeader = "trusted_ip_header"

// clientIP trả địa chỉ người gọi, và CHỈ tin tiêu đề người vận hành đã khai.
//
// Bản trước đọc X-Forwarded-For vô điều kiện và lấy giá trị ĐẦU. Cổng này đứng
// sau cloudflared, và cloudflared NỐI THÊM địa chỉ thật vào SAU giá trị client
// gửi, nên giá trị đầu là giá trị do chính người gọi tự đặt. Hai hệ quả đo
// được: trần tần suất khoá theo một chuỗi kẻ dò tự chọn (đổi mỗi lượt thì
// không bao giờ chạm trần), và IP trong sổ thao tác là IP họ muốn ta ghi.
//
// Nay dùng đúng cài đặt trusted_ip_header mà đường request đã dùng từ trước.
// Rỗng nghĩa KHÔNG tin tiêu đề nào, và khi ấy địa chỉ là địa chỉ kết nối thật.
// Đứng sau Cloudflare thì khai "Cf-Connecting-Ip" - Cloudflare GHI ĐÈ tiêu đề
// ấy ở biên nên client không đặt được.
//
// Lấy giá trị CUỐI trong chuỗi ngăn bởi dấu phẩy: đó là giá trị do hop tin cậy
// gần nhất nối vào. Tiêu đề một giá trị như Cf-Connecting-Ip thì đầu và cuối
// là một.
func (s *Server) clientIP(r *http.Request) string {
	if name := strings.TrimSpace(s.setting(SettingTrustedIPHeader, "")); name != "" {
		if raw := strings.TrimSpace(r.Header.Get(name)); raw != "" {
			phần := strings.Split(raw, ",")
			return strings.TrimSpace(phần[len(phần)-1])
		}
	}
	host, _, errSplit := net.SplitHostPort(r.RemoteAddr)
	if errSplit != nil {
		return r.RemoteAddr
	}
	return host
}

// ---------------------------------------------------------------- đăng ký

func (s *Server) authRegister(w http.ResponseWriter, r *http.Request) {
	// Cờ đọc NGAY TẠI ĐÂY, không đọc một lần lúc khởi động: người vận hành tắt
	// cửa đăng ký thì lần gửi tiếp theo phải bị chặn, không phải chờ khởi động
	// lại plugin.
	if !s.settingBool(settingRegistrationOpen) {
		writeErr(w, http.StatusForbidden,
			"trang chưa mở đăng ký; người vận hành bật cài đặt registration_open để mở")
		return
	}
	var in struct {
		Username     string `json:"username"`
		Password     string `json:"password"`
		ReferralCode string `json:"ref"`
	}
	if errRead := readJSON(r, &in); errRead != nil {
		writeErr(w, http.StatusBadRequest, "thân yêu cầu không đọc được")
		return
	}
	in.Username = strings.TrimSpace(in.Username)
	minLen := s.settingInt(settingMinPasswordLen, defaultMinPasswordLen)
	if len([]rune(in.Password)) < minLen {
		writeErr(w, http.StatusBadRequest,
			fmt.Sprintf("mật khẩu phải dài ít nhất %d ký tự", minLen))
		return
	}
	// MÃ GIỚI THIỆU GIẢI TRƯỚC KHI BĂM, và đó không phải chuyện thứ tự cho
	// đẹp: băm mật khẩu chạy Argon2id m=64MiB, nên mọi phép gác từ chối được
	// đều phải đứng TRƯỚC nó.
	//
	// Mã nhận từ thân yêu cầu, và khi thiếu thì lấy từ cookie mà trang đã cất
	// lúc người dùng bấm vào liên kết giới thiệu.
	code := strings.TrimSpace(in.ReferralCode)
	if code == "" {
		if cookie, errCookie := r.Cookie(referralCookie); errCookie == nil {
			code = strings.TrimSpace(cookie.Value)
		}
	}
	referredBy := s.referrerID(code)

	// CHỈ NHẬN NGƯỜI ĐƯỢC MỜI, khi người vận hành bật cài đặt ấy. Mặc định TẮT.
	//
	// Đây là nút duy nhất thu hẹp được mặt liệt kê tên của đường đăng ký: câu
	// "đã tồn tại" là thứ người đăng ký BẮT BUỘC phải biết, và hệ này không có
	// email hay kênh nào khác để nói riêng với họ, nên không che được. Bật nút
	// này thì chỉ người giữ một mã giới thiệu hợp lệ mới tới được chỗ đó.
	if s.settingBool(settingRegistrationRequireInvite) && referredBy == "" {
		writeErr(w, http.StatusForbidden,
			"trang chỉ nhận đăng ký qua liên kết giới thiệu")
		return
	}

	hash, errHash := account.HashPassword(in.Password)
	if errHash != nil {
		fail(w, errHash)
		return
	}

	status := account.StatusActive
	if s.settingBool(settingRequireApproval) {
		status = account.StatusPending
	}
	user, errCreate := account.Create(s.db, account.CreateUserInput{
		Username:     in.Username,
		PasswordHash: hash,
		Status:       status,
		ReferredBy:   referredBy,
	})
	if errCreate != nil {
		// Tên đã có là lối liệt kê tên DUY NHẤT còn lại, và nó không che được
		// (xem cài đặt chỉ nhận người được mời ở trên). Ghi lại để một vòng lặp
		// dò tên nhìn thấy được: trước bản này cả gói auth.go không ghi một dòng
		// sổ nào, nên một lượt dò hàng nghìn tên không để lại dấu vết nào cả.
		//
		// KHÔNG ghi tên đã thử: đếm theo địa chỉ là đủ để thấy một vòng lặp,
		// còn lưu tên là lưu chữ do người ngoài gửi, và lưu cả tên người khác.
		if errors.Is(errCreate, account.ErrDuplicate) {
			s.audit("", "", "portal.register.rejected", s.clientIP(r))
		}
		fail(w, errCreate)
		return
	}
	s.audit(user.ID, "", "portal.register", s.clientIP(r))

	if status != account.StatusActive {
		// Không phát phiên cho tài khoản chờ duyệt: phát rồi chặn ở mọi tuyến
		// là hai lần nói không với cùng một người.
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  account.StatusPending,
			"message": "đã tạo tài khoản, chờ người vận hành duyệt",
		})
		return
	}
	s.issueSession(w, r, user)
}

// referrerID đổi một mã giới thiệu thành mã người giới thiệu.
//
// Mã sai trả về rỗng chứ không phải lỗi: một người gõ nhầm mã giới thiệu vẫn
// phải đăng ký được, chỉ là không ai được ghi công.
func (s *Server) referrerID(code string) string {
	if code == "" {
		return ""
	}
	var id string
	if err := s.db.SQL().QueryRow(
		`SELECT id FROM users WHERE referral_code = ?`, strings.ToUpper(code)).Scan(&id); err != nil {
		return ""
	}
	return id
}

// issueSession tạo phiên và trả hồ sơ cho trang.
func (s *Server) issueSession(w http.ResponseWriter, r *http.Request, user account.User) {
	ttl := s.settingInt(settingSessionTTLDays, defaultSessionTTLDays)
	token, errSession := account.CreateSession(s.db, user.ID, s.clientIP(r), r.UserAgent(), ttl)
	if errSession != nil {
		fail(w, errSession)
		return
	}
	if errLogin := account.RecordLogin(s.db, user.ID); errLogin != nil {
		fail(w, errLogin)
		return
	}
	s.setSessionCookie(w, token, ttl)
	writeJSON(w, http.StatusOK, map[string]any{"user": profileOf(user)})
}

// xácThựcMậtKhẩu là cửa DUY NHẤT của đường đăng nhập tới argon2id.
//
// Nó là biến ở phạm vi gói để phép kiểm đếm được số lần gọi: bất biến của
// đường đăng nhập là mọi đường thất bại chạy ĐÚNG MỘT phép xác thực - không
// nhánh nào chạy 0 phép (lộ bằng thời gian) và không nhánh nào chạy 2.
// Không đo đồng hồ trong CI: phép đo ấy bất ổn định.
var xácThựcMậtKhẩu = account.VerifyPassword

// --------------------------------------------------------------- đăng nhập

func (s *Server) authLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if errRead := readJSON(r, &in); errRead != nil {
		writeErr(w, http.StatusBadRequest, "thân yêu cầu không đọc được")
		return
	}
	user, errUser := account.ByUsername(s.db, strings.TrimSpace(in.Username))
	if errUser != nil && !errors.Is(errUser, store.ErrNotFound) {
		fail(w, errUser)
		return
	}
	cóUser := errUser == nil

	// TRA MẬT KHẨU TRƯỚC, KIỂM KHOÁ SAU.
	//
	// Bất biến của đường này: MỌI đường thất bại chạy ĐÚNG MỘT phép xác thực
	// argon2id, và trả về CÙNG một status với CÙNG một thân. Bản trước có bốn
	// chỗ phân biệt được tên tài khoản có thật hay không:
	//
	//	tên không có   -> 401, KHÔNG băm gì     (oracle thời gian: m=64MiB, t=3)
	//	đang bị khoá   -> 429 kèm locked_until  (oracle status, cũng không băm)
	//	chỉ có Telegram-> 401 câu chữ KHÁC      (oracle câu chữ, cũng không băm)
	//	sai mật khẩu   -> 401, CÓ băm
	//	sai và vừa khoá-> 401 kèm locked_until  (oracle: tên không có thì không
	//	                                         bao giờ có trường ấy)
	//
	// Thiếu chuỗi băm - tên không tồn tại, hoặc tài khoản chỉ đăng nhập bằng
	// Telegram - thì xác thực trên BĂM MỒI của gói account: cùng tham số nên
	// cùng chi phí, và nó không bao giờ khớp.
	hash := account.HashMoi()
	if cóUser && user.PasswordHash != "" {
		hash = user.PasswordHash
	}
	now := store.Now()
	ok, errVerify := xácThựcMậtKhẩu(hash, in.Password)
	if errVerify != nil {
		// Chuỗi băm hỏng là DỮ LIỆU HỎNG, không phải việc thường ngày - nhưng
		// nó cũng không được làm oracle. Ghi log thật to rồi trả cùng một câu
		// trả lời thất bại như mọi đường khác.
		log.Printf("[mkp] CHUỖI BĂM MẬT KHẨU HỎNG, user %q: %v", strings.TrimSpace(in.Username), errVerify)
		ok = false
	}
	// Băm mồi không bao giờ khớp, nhưng đừng để một lỗi sau này biến nó thành
	// đường vào: không có user thì không có đăng nhập nào thành công.
	if !cóUser {
		ok = false
	}
	if !ok {
		// Đếm lần sai CHỈ cho tài khoản thật, có mật khẩu, và chưa bị khoá.
		// Đếm cho tên không tồn tại là tạo state mới và mở đường DoS; đếm cho
		// tài khoản chỉ-Telegram là khoá một đường đăng nhập họ không dùng.
		if cóUser && user.PasswordHash != "" && !user.IsLocked(now) {
			if _, errFailed := account.RecordFailedLogin(s.db, user.ID,
				s.settingInt(settingLoginLockAfter, defaultLoginLockAfter),
				loginLockMs); errFailed != nil {
				fail(w, errFailed)
				return
			}
		}
		// Ghi sổ MỌI đường thất bại, kể cả tên không tồn tại, và luôn với
		// user_id RỖNG. Ghi mã người dùng chỉ khi tên có thật thì chính bảng sổ
		// thành oracle, và thêm một câu ghi chỉ ở một nhánh thì thành oracle
		// thời gian - đúng cái bất biến của hàm này.
		s.audit("", "", "portal.login.failed", s.clientIP(r))
		// MỘT câu duy nhất, và KHÔNG có locked_until: sự có mặt của trường ấy
		// tự nó nói tên này có thật.
		writeErr(w, http.StatusUnauthorized, "tên đăng nhập hoặc mật khẩu không đúng")
		return
	}

	// Tới đây người gửi đã tự chứng minh danh tính, nên nói về trạng thái khoá
	// không còn là oracle nữa. Giao diện đọc locked_until ở mọi status, nên
	// nhánh này giữ đúng 429 kèm trường ấy.
	if user.IsLocked(now) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":        "tài khoản đang bị khoá vì đăng nhập sai nhiều lần",
			"locked_until": user.LockedUntil,
		})
		return
	}
	if user.Status != account.StatusActive {
		// TÁCH HAI TRẠNG THÁI. "khoá hoặc chờ duyệt" gộp hai chuyện khác hẳn
		// nhau: một người vừa đăng ký cần biết mình đang chờ người vận hành, còn
		// một người bị chặn cần biết là bị chặn. Trên máy thật require_approval
		// đang bật, nên chờ duyệt là đường đi của MỌI người mới.
		if user.Status == account.StatusPending {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error":  "tài khoản đang chờ người vận hành duyệt",
				"status": string(account.StatusPending),
			})
			return
		}
		writeErr(w, http.StatusForbidden, "tài khoản đang bị khoá")
		return
	}
	s.audit(user.ID, "", "portal.login", s.clientIP(r))
	s.issueSession(w, r, user)
}

// publicConfig nói cho trang biết cửa nào đang mở. KHÔNG cần đăng nhập.
//
// Bản trước không có tuyến này, nên trang không bao giờ biết registration_open
// đang bật hay tắt: đo trên trang đang phục vụ thật, chuỗi ấy xuất hiện 0 lần.
// Hệ quả là lối vào đăng ký hiện hay ẩn không theo cấu hình gì cả, và người
// bấm vào lúc cửa đóng nhận một câu lỗi thay vì thấy trước là không mở.
//
// CHỈ TRẢ ĐÚNG NHỮNG GÌ TRANG CẦN ĐỂ QUYẾT ĐỊNH VẼ GÌ, và trả dạng bool. Tuyệt
// đối không trả tên bot lẫn token: tên bot đã đi theo trang qua chỗ trống của
// nó, còn token là bí mật.
func (s *Server) publicConfig(w http.ResponseWriter, r *http.Request) {
	// Telegram chỉ dùng được khi có CẢ tên bot lẫn token: tên để vẽ nút, token
	// để kiểm chữ ký. Thiếu một trong hai thì nút vẽ ra cũng không đăng nhập
	// được, và một cái nút chết tệ hơn không có cái nút nào.
	telegram := strings.TrimSpace(s.setting(settingTelegramBotUsername, "")) != "" &&
		strings.TrimSpace(s.setting(settingTelegramBotToken, "")) != ""
	// Nút mở app là một cờ RIÊNG, vì nó cần thêm một thứ nữa: bí mật để bot
	// báo vé về. Bot có mà bí mật chưa đặt thì cái nút ấy mở được app rồi
	// đứng đó chờ tới hết hạn, đúng loại nút chết mà câu trên vừa tránh.
	deepLink := telegram &&
		strings.TrimSpace(s.setting(settingTelegramLoginSecret, "")) != ""
	writeJSON(w, http.StatusOK, map[string]any{
		"registration_open": s.settingBool(settingRegistrationOpen),
		"require_approval":  s.settingBool(settingRequireApproval),
		"telegram_enabled":  telegram,
		"telegram_deeplink": deepLink,
	})
}

func (s *Server) authLogout(w http.ResponseWriter, r *http.Request) {
	cookie, errCookie := r.Cookie(sessionCookie)
	if errCookie == nil && cookie.Value != "" {
		// Tra phiên TRƯỚC khi xoá, chỉ để biết dòng sổ này của ai. Tra không ra
		// thì vẫn xoá và vẫn trả lời thành công: một người bấm đăng xuất phải
		// đăng xuất được, kể cả khi phiên đã hết hạn từ trước.
		chủPhiên := ""
		if phiên, errPhiên := account.SessionByToken(s.db, cookie.Value); errPhiên == nil {
			chủPhiên = phiên.UserID
		}
		if errDelete := account.DeleteSession(s.db, account.HashToken(cookie.Value)); errDelete != nil &&
			!errors.Is(errDelete, store.ErrNotFound) {
			fail(w, errDelete)
			return
		}
		if chủPhiên != "" {
			s.audit(chủPhiên, "", "portal.logout", s.clientIP(r))
		}
	}
	s.clearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"logged_out": true})
}

// --------------------------------------------------------------- Telegram

// telegramFields đọc các trường Login Widget từ thân yêu cầu.
//
// Chúng vào dưới dạng chuỗi hết, kể cả id và auth_date, vì chữ ký được ký trên
// CHÍNH chuỗi Telegram gửi: đọc id thành số rồi in lại có thể đổi cách viết và
// làm chữ ký trượt.
func telegramFields(r *http.Request) (map[string]string, error) {
	var raw map[string]any
	if err := readJSON(r, &raw); err != nil {
		return nil, err
	}
	fields := make(map[string]string, len(raw))
	for key, value := range raw {
		switch v := value.(type) {
		case string:
			fields[key] = v
		case float64:
			fields[key] = strconv.FormatInt(int64(v), 10)
		case bool:
			fields[key] = strconv.FormatBool(v)
		}
	}
	return fields, nil
}

func (s *Server) authTelegram(w http.ResponseWriter, r *http.Request) {
	token := s.setting(settingTelegramBotToken, "")
	if token == "" {
		writeErr(w, http.StatusServiceUnavailable, "chưa cấu hình Telegram")
		return
	}
	fields, errFields := telegramFields(r)
	if errFields != nil {
		writeErr(w, http.StatusBadRequest, "thân yêu cầu không đọc được")
		return
	}
	// Phép kiểm chữ ký nằm trọn ở gói account, không viết lại ở đây: hai bản
	// cùng một thuật toán là hai chỗ để chúng trôi khỏi nhau.
	if errVerify := account.VerifyLoginWidget(token, fields); errVerify != nil {
		writeErr(w, http.StatusUnauthorized, "chữ ký Telegram không hợp lệ")
		return
	}
	telegramID, errParse := strconv.ParseInt(fields["id"], 10, 64)
	if errParse != nil || telegramID == 0 {
		writeErr(w, http.StatusBadRequest, "thiếu mã Telegram")
		return
	}

	s.vàoBằngTelegram(w, r, telegramID, fields)
}

// vàoBằngTelegram đổi một mã Telegram ĐÃ XÁC THỰC thành phiên, và tạo tài khoản
// khi mã ấy chưa gắn với ai.
//
// Tách ra vì có HAI đường tới đây: Login Widget (chữ ký của Telegram) và deep
// link vào app (bot của người vận hành báo về qua webhook). Hai bản chép của
// luồng tìm-hoặc-tạo-tài-khoản là hai chỗ để cờ đăng ký và cờ chờ duyệt trôi
// khỏi nhau.
//
// Người gọi PHẢI xác thực trước. Hàm này tin telegramID.
func (s *Server) vàoBằngTelegram(w http.ResponseWriter, r *http.Request, telegramID int64, fields map[string]string) {
	user, errUser := account.ByTelegramID(s.db, telegramID)
	if errUser == nil {
		if user.Status != account.StatusActive {
			writeErr(w, http.StatusForbidden, "tài khoản đang bị khoá hoặc chờ duyệt")
			return
		}
		s.audit(user.ID, "", "portal.login.telegram", s.clientIP(r))
		s.issueSession(w, r, user)
		return
	}
	if !errors.Is(errUser, store.ErrNotFound) {
		fail(w, errUser)
		return
	}
	// Chưa có tài khoản nào gắn mã Telegram này: đây là một lần ĐĂNG KÝ, nên
	// nó chịu đúng hai cờ của đường đăng ký thường.
	if !s.settingBool(settingRegistrationOpen) {
		writeErr(w, http.StatusForbidden, "trang chưa mở đăng ký")
		return
	}
	status := account.StatusActive
	if s.settingBool(settingRequireApproval) {
		status = account.StatusPending
	}
	// Thử tên Telegram trước, rồi LÙI về tên chắc chắn riêng khi tên ấy đã có
	// người dùng. Bản trước chỉ lùi khi tên rỗng, nên một người có tên Telegram
	// trùng tên một tài khoản sẵn có thì đăng nhập hỏng hẳn — đúng trường hợp
	// mà chú thích của hàm chọn tên tuyên bố đã lo.
	tên, dựPhòng := telegramUsername(fields, telegramID)
	dựng := func(u string) (account.User, error) {
		return account.Create(s.db, account.CreateUserInput{
			Username:   u,
			TelegramID: &telegramID,
			Status:     status,
			ReferredBy: s.referrerID(referralFromRequest(r)),
		})
	}
	created, errCreate := dựng(tên)
	if errCreate != nil && tên != dựPhòng && errors.Is(errCreate, account.ErrDuplicate) {
		created, errCreate = dựng(dựPhòng)
	}
	if errCreate != nil {
		fail(w, errCreate)
		return
	}
	if status != account.StatusActive {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  account.StatusPending,
			"message": "đã tạo tài khoản, chờ người vận hành duyệt",
		})
		return
	}
	s.issueSession(w, r, created)
}

// telegramUsername chọn tên đăng nhập cho tài khoản Telegram mới.
//
// Tên Telegram có thể trùng với một tài khoản đã có hoặc không hợp lệ, nên mã
// Telegram là đường lùi: nó là số duy nhất và luôn dùng được.
// telegramUsername chọn tên đăng nhập cho một tài khoản mở bằng Telegram, và
// tên dự phòng LUÔN dùng được.
//
// Bản trước chỉ lùi về "tg<id>" khi tên Telegram RỖNG, không lùi khi tên ấy đã
// có người dùng — đúng trường hợp mà chú thích của nó tuyên bố đã lo. Nay trả
// cả hai để người gọi thử tên thật trước rồi lùi về tên chắc chắn riêng.
func telegramUsername(fields map[string]string, telegramID int64) (string, string) {
	duPhong := "tg" + strconv.FormatInt(telegramID, 10)
	name := strings.TrimSpace(fields["username"])
	if name == "" {
		return duPhong, duPhong
	}
	return name, duPhong
}

func referralFromRequest(r *http.Request) string {
	if code := strings.TrimSpace(r.URL.Query().Get("ref")); code != "" {
		return code
	}
	if cookie, err := r.Cookie(referralCookie); err == nil {
		return strings.TrimSpace(cookie.Value)
	}
	return ""
}
