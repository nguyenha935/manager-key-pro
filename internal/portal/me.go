package portal

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// profile là hồ sơ người dùng như trang hiện.
//
// Chuỗi băm mật khẩu KHÔNG có mặt ở đây, và đó là lý do kiểu này tồn tại thay
// vì trả thẳng account.User: trả thẳng thì một trường mới thêm vào tầng dưới
// sẽ tự động chảy ra trình duyệt mà không ai quyết định gì.
type profile struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	Status       string `json:"status"`
	Balance      int64  `json:"balance"`
	WalletMode   string `json:"wallet_mode"`
	CreditLimit  int64  `json:"credit_limit"`
	ReferralCode string `json:"referral_code"`
	HasPassword  bool   `json:"has_password"`
	TelegramID   *int64 `json:"telegram_id"`
	CreatedAt    int64  `json:"created_at"`
	LastLoginAt  int64  `json:"last_login_at"`
}

func profileOf(u account.User) profile {
	return profile{
		ID: u.ID, Username: u.Username, Status: u.Status,
		Balance: u.Balance, WalletMode: u.WalletMode, CreditLimit: u.CreditLimit,
		ReferralCode: u.ReferralCode, HasPassword: u.PasswordHash != "",
		TelegramID: u.TelegramID, CreatedAt: u.CreatedAt, LastLoginAt: u.LastLoginAt,
	}
}

func (s *Server) meProfile(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"user":         profileOf(who.User),
		"referral_url": s.referralURL(who.User.ReferralCode),
	})
}

// referralURL dựng liên kết giới thiệu từ địa chỉ công khai người vận hành
// khai. Thiếu địa chỉ đó thì chỉ trả mã, vì một liên kết trỏ về địa chỉ nội bộ
// là thứ người dùng gửi đi rồi mới biết là hỏng.
func (s *Server) referralURL(code string) string {
	base := strings.TrimRight(strings.TrimSpace(s.setting(settingPortalPublicURL, "")), "/")
	if base == "" || code == "" {
		return ""
	}
	return base + MountPath(s.setting(settingPortalPath, DefaultPortalPath)) + "/?ref=" + code
}

// ------------------------------------------------------------------- ví

func (s *Server) meWallet(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	entries, errLedger := account.Ledger(s.db, who.User.ID, limitOf(r, 100, 500))
	if errLedger != nil {
		fail(w, errLedger)
		return
	}
	type row struct {
		Delta        int64  `json:"delta"`
		Reason       string `json:"reason"`
		KeyID        string `json:"key_id"`
		Channel      string `json:"channel"`
		BalanceAfter int64  `json:"balance_after"`
		CreatedAt    int64  `json:"created_at"`
	}
	out := make([]row, 0, len(entries))
	for _, e := range entries {
		// RefID không ra ngoài: nó là mã giao dịch của kênh thanh toán, và nó
		// không nói gì thêm cho chủ ví.
		out = append(out, row{
			Delta: e.Delta, Reason: e.Reason, KeyID: e.KeyID, Channel: e.Channel,
			BalanceAfter: e.BalanceAfter, CreatedAt: e.CreatedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"balance":      who.User.Balance,
		"wallet_mode":  who.User.WalletMode,
		"credit_limit": who.User.CreditLimit,
		"ledger":       out,
		// Tỷ giá đi kèm để trang người dùng hiện thêm số tiền Việt. 0 nghĩa
		// chưa có tỷ giá, và khi đó trang KHÔNG vẽ dòng VNĐ nào thay vì quy đổi
		// theo một con số bịa.
		"fx_rate": pricing.FXRate(s.db),
	})
}

// --------------------------------------------------------------- giới thiệu

func (s *Server) meReferrals(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	rows, errQuery := s.db.SQL().Query(`
		SELECT e.tier, e.mode, e.base_amount, e.reward, e.created_at,
		       COALESCE(u.username, '')
		  FROM referral_earnings e
		  LEFT JOIN users u ON u.id = e.from_user_id
		 WHERE e.user_id = ?
		 ORDER BY e.created_at DESC
		 LIMIT 200`, who.User.ID)
	if errQuery != nil {
		fail(w, fmt.Errorf("đọc hoa hồng giới thiệu: %w", errQuery))
		return
	}
	defer func() { _ = rows.Close() }()

	type earning struct {
		Tier       int    `json:"tier"`
		Mode       string `json:"mode"`
		BaseAmount int64  `json:"base_amount"`
		Reward     int64  `json:"reward"`
		CreatedAt  int64  `json:"created_at"`
		FromUser   string `json:"from_user"`
	}
	out := make([]earning, 0, 32)
	var total int64
	for rows.Next() {
		var e earning
		if errScan := rows.Scan(&e.Tier, &e.Mode, &e.BaseAmount, &e.Reward,
			&e.CreatedAt, &e.FromUser); errScan != nil {
			fail(w, fmt.Errorf("đọc dòng hoa hồng: %w", errScan))
			return
		}
		total += e.Reward
		out = append(out, e)
	}
	if errRows := rows.Err(); errRows != nil {
		fail(w, fmt.Errorf("duyệt hoa hồng: %w", errRows))
		return
	}

	var downline int64
	if errCount := s.db.SQL().QueryRow(
		`SELECT COUNT(*) FROM users WHERE referred_by = ?`, who.User.ID).Scan(&downline); errCount != nil {
		fail(w, fmt.Errorf("đếm tuyến dưới: %w", errCount))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"referral_code": who.User.ReferralCode,
		"referral_url":  s.referralURL(who.User.ReferralCode),
		"downline":      downline,
		"total_reward":  total,
		"earnings":      out,
	})
}

// ------------------------------------------------------------------ phiên

func (s *Server) meSessions(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	rows, errQuery := s.db.SQL().Query(`
		SELECT token_hash, ip, user_agent, created_at, expires_at
		  FROM sessions
		 WHERE user_id = ? AND expires_at > ?
		 ORDER BY created_at DESC`, who.User.ID, store.Now())
	if errQuery != nil {
		fail(w, fmt.Errorf("đọc danh sách phiên: %w", errQuery))
		return
	}
	defer func() { _ = rows.Close() }()

	type row struct {
		IP        string `json:"ip"`
		UserAgent string `json:"user_agent"`
		CreatedAt int64  `json:"created_at"`
		ExpiresAt int64  `json:"expires_at"`
		Current   bool   `json:"current"`
	}
	out := make([]row, 0, 8)
	for rows.Next() {
		var (
			item      row
			tokenHash string
		)
		if errScan := rows.Scan(&tokenHash, &item.IP, &item.UserAgent,
			&item.CreatedAt, &item.ExpiresAt); errScan != nil {
			fail(w, fmt.Errorf("đọc hàng phiên: %w", errScan))
			return
		}
		// Băm KHÔNG ra ngoài. Nó chỉ dùng để đánh dấu phiên đang mở, vì hiện
		// nó ra là cho bất cứ ai đọc được màn hình biết khoá tra của bảng.
		item.Current = tokenHash == who.Session.TokenHash
		out = append(out, item)
	}
	if errRows := rows.Err(); errRows != nil {
		fail(w, fmt.Errorf("duyệt phiên: %w", errRows))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": out})
}

func (s *Server) meLogoutOthers(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	removed, errDelete := account.DeleteOtherSessions(s.db, who.User.ID, who.Session.TokenHash)
	if errDelete != nil {
		fail(w, errDelete)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"removed": removed})
}

// ---------------------------------------------------------------- mật khẩu

func (s *Server) meSetPassword(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var in struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if errRead := readJSON(r, &in); errRead != nil {
		writeErr(w, http.StatusBadRequest, "thân yêu cầu không đọc được")
		return
	}
	// Tài khoản ĐÃ có mật khẩu thì phải chứng minh mình biết mật khẩu cũ. Bỏ
	// phép này là biến một phiên bị mượn thành một tài khoản bị chiếm hẳn.
	if who.User.PasswordHash != "" {
		match, errVerify := account.VerifyPassword(who.User.PasswordHash, in.Current)
		if errVerify != nil {
			fail(w, errVerify)
			return
		}
		if !match {
			writeErr(w, http.StatusUnauthorized, "mật khẩu hiện tại không đúng")
			return
		}
	}
	minLen := s.settingInt(settingMinPasswordLen, defaultMinPasswordLen)
	if len([]rune(in.New)) < minLen {
		writeErr(w, http.StatusBadRequest,
			fmt.Sprintf("mật khẩu phải dài ít nhất %d ký tự", minLen))
		return
	}
	hash, errHash := account.HashPassword(in.New)
	if errHash != nil {
		fail(w, errHash)
		return
	}
	if errUpdate := account.UpdateFields(s.db, who.User.ID,
		map[string]any{"password_hash": hash}); errUpdate != nil {
		fail(w, errUpdate)
		return
	}
	// Đổi mật khẩu là đuổi mọi cookie cũ, kể cả cookie đang cầm: nếu một phiên
	// lạ là lý do người dùng đổi mật khẩu thì để phiên đó sống tiếp là vô
	// nghĩa. Thiết bị đang thao tác được cấp phiên mới ngay tại đây.
	if _, errSessions := account.DeleteUserSessions(s.db, who.User.ID); errSessions != nil {
		fail(w, errSessions)
		return
	}
	ttl := s.settingInt(settingSessionTTLDays, defaultSessionTTLDays)
	token, errSession := account.CreateSession(s.db, who.User.ID, s.clientIP(r), r.UserAgent(), ttl)
	if errSession != nil {
		fail(w, errSession)
		return
	}
	s.setSessionCookie(w, token, ttl)
	writeJSON(w, http.StatusOK, map[string]any{"updated": true})
}

// ------------------------------------------------------------ gắn Telegram

func (s *Server) meLinkTelegram(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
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
	if errVerify := account.VerifyLoginWidget(token, fields); errVerify != nil {
		writeErr(w, http.StatusUnauthorized, "chữ ký Telegram không hợp lệ")
		return
	}
	telegramID, errParse := strconv.ParseInt(fields["id"], 10, 64)
	if errParse != nil || telegramID == 0 {
		writeErr(w, http.StatusBadRequest, "thiếu mã Telegram")
		return
	}
	if errUpdate := account.UpdateFields(s.db, who.User.ID,
		map[string]any{"telegram_id": telegramID}); errUpdate != nil {
		fail(w, errUpdate)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"telegram_id": telegramID})
}

// ------------------------------------------------------------------ chung

// limitOf đọc tham số limit của một màn hình danh sách.
//
// Số không đọc được hay số âm rơi về mặc định chứ KHÔNG rơi về trần: một ô lọc
// gõ sai không được biến thành lệnh đọc cả bảng.
// mốcOf đọc một mốc thời gian từ query. 0 khi không khai hoặc không đọc được.
//
// Dùng cho con trỏ phân trang, nên giá trị lạ trả 0 tức "trang đầu": một con trỏ
// gõ sai không được làm hỏng cả trang, nó chỉ đưa người đọc về đầu danh sách.
func mốcOf(r *http.Request, tên string) int64 {
	raw := strings.TrimSpace(r.URL.Query().Get(tên))
	if raw == "" {
		return 0
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func limitOf(r *http.Request, def, max int) int {
	raw := strings.TrimSpace(r.URL.Query().Get("limit"))
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

// offsetOf đọc tham số offset của một màn hình danh sách.
func offsetOf(r *http.Request) int {
	n, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("offset")))
	if err != nil || n < 0 {
		return 0
	}
	return n
}
