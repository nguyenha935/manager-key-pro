package api

import (
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// userRow là một tài khoản trên màn hình. Băm mật khẩu KHÔNG đi ra ngoài:
// account.User mang nó vì tầng đăng nhập cần, còn màn hình thì không.
type userRow struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	Role         string `json:"role"`
	Status       string `json:"status"`
	Balance      int64  `json:"balance"`
	WalletMode   string `json:"wallet_mode"`
	CreditLimit  int64  `json:"credit_limit"`
	ReferralCode string `json:"referral_code"`
	ReferredBy   string `json:"referred_by,omitempty"`
	// ReferredByName đi kèm mã, vì danh sách đã lọc thường không có người giới thiệu.
	ReferredByName string `json:"referred_by_name,omitempty"`
	// HasPassword để hộp quản lý biết gỡ Telegram xong người ấy còn cách nào vào.
	HasPassword bool   `json:"has_password"`
	TelegramID  *int64 `json:"telegram_id,omitempty"`
	// Danh tính Telegram đọc từ telegram_profiles: @username (không có @) và
	// tên hiện, cùng lần soát cuối để trang biết khi nào nên hỏi lại.
	TelegramUsername  string `json:"telegram_username,omitempty"`
	TelegramName      string `json:"telegram_name,omitempty"`
	TelegramCheckedAt int64  `json:"telegram_checked_at,omitempty"`
	FailedLogins      int    `json:"failed_logins"`
	LockedUntil       int64  `json:"locked_until"`
	CreatedAt         int64  `json:"created_at"`
	LastLoginAt       int64  `json:"last_login_at"`
}

func rowOfUser(u account.User) userRow {
	return userRow{
		ID: u.ID, Username: u.Username, Role: u.Role, Status: u.Status,
		Balance: u.Balance, WalletMode: u.WalletMode, CreditLimit: u.CreditLimit,
		ReferralCode: u.ReferralCode, ReferredBy: u.ReferredBy, ReferredByName: u.ReferredByName,
		TelegramID:   u.TelegramID,
		HasPassword:  u.PasswordHash != "",
		FailedLogins: u.FailedLogins, LockedUntil: u.LockedUntil,
		CreatedAt: u.CreatedAt, LastLoginAt: u.LastLoginAt,
	}
}

// rowsWithTelegram dựng hàng màn hình cho nhiều tài khoản, kèm danh tính
// Telegram đọc trong MỘT câu: danh sách 500 người không được thành 500 câu.
func rowsWithTelegram(a *App, list []account.User) ([]userRow, error) {
	ids := make([]int64, 0, len(list))
	for _, u := range list {
		if u.TelegramID != nil {
			ids = append(ids, *u.TelegramID)
		}
	}
	hồSơ, errProfile := account.TelegramProfiles(a.DB, ids)
	if errProfile != nil {
		return nil, errProfile
	}
	rows := make([]userRow, 0, len(list))
	for _, u := range list {
		row := rowOfUser(u)
		if u.TelegramID != nil {
			if p, có := hồSơ[*u.TelegramID]; có {
				row.TelegramUsername, row.TelegramName, row.TelegramCheckedAt = p.Username, p.Name(), p.CheckedAt
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func rowWithTelegram(a *App, u account.User) (userRow, error) {
	rows, err := rowsWithTelegram(a, []account.User{u})
	if err != nil {
		return userRow{}, err
	}
	return rows[0], nil
}

// usersTelegramRefresh hỏi lại Telegram danh tính hiện tại của một tài khoản.
//
// Trang chi tiết gọi nó khi danh tính đã cũ: người dùng đổi username trên
// Telegram thì trang quản lý theo kịp ngay lúc mở, không phải chờ lượt soát
// định kỳ. Telegram không trả lời được thì vẫn trả hàng đang có kèm lý do.
func usersTelegramRefresh(a *App, c *Ctx) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	u, errUser := lookupUser(a, in.ID)
	if errUser != nil {
		return nil, errUser
	}
	if u.TelegramID == nil {
		return nil, fmt.Errorf("%w: tài khoản chưa gắn Telegram", errBadRequest)
	}
	lỗi := ""
	if _, errRefresh := portal.Current().LàmMớiTelegram(*u.TelegramID); errRefresh != nil {
		lỗi = errRefresh.Error()
	}
	row, errRow := rowWithTelegram(a, u)
	if errRow != nil {
		return nil, errRow
	}
	return map[string]any{"user": row, "refresh_error": lỗi}, nil
}

// usersTelegramUnlink gỡ Telegram khỏi một tài khoản và thu hồi mọi phiên.
//
// Đây là cách đuổi một Telegram lạ: đặt lại mật khẩu không đụng tới đường đăng
// nhập bằng Telegram. Làm được cả với tài khoản chưa có mật khẩu, vì người vận
// hành đặt mật khẩu cho họ được ngay sau đó; hộp quản lý nhắc điều ấy.
func usersTelegramUnlink(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	u, errUser := lookupUser(a, id)
	if errUser != nil {
		return nil, errUser
	}
	if u.TelegramID == nil {
		return nil, fmt.Errorf("%w: tài khoản chưa gắn Telegram", errBadRequest)
	}
	if errUnlink := account.UnlinkTelegram(a.DB, id, *u.TelegramID); errUnlink != nil {
		return nil, errUnlink
	}
	c.auditDetail = fmt.Sprintf("Telegram ID %d", *u.TelegramID)
	dropped, errSessions := account.DeleteUserSessions(a.DB, id)
	if errSessions != nil {
		return nil, errSessions
	}
	u.TelegramID = nil
	return map[string]any{"user": rowOfUser(u), "sessions_dropped": dropped}, nil
}

// lookupUser đọc một tài khoản và trả lỗi không tìm thấy y nguyên, để cổng đổi
// nó thành 404 chứ không thành 500.
func lookupUser(a *App, id string) (account.User, error) {
	return account.ByID(a.DB, id)
}

func usersList(a *App, c *Ctx) (any, error) {
	limit, offset := c.limit(100, 500)
	list, errList := account.List(a.DB, account.ListFilter{
		Q:      c.Str("q"),
		Status: c.Str("status"),
		Role:   c.Str("role"),
		Limit:  int(limit),
		Offset: int(offset),
	})
	if errList != nil {
		return nil, errList
	}
	rows, errRows := rowsWithTelegram(a, list)
	if errRows != nil {
		return nil, errRows
	}
	return map[string]any{"users": rows}, nil
}

func usersCreate(a *App, c *Ctx) (any, error) {
	var in struct {
		Username    string `json:"username"`
		Password    string `json:"password"`
		Role        string `json:"role"`
		Status      string `json:"status"`
		WalletMode  string `json:"wallet_mode"`
		CreditLimit int64  `json:"credit_limit"`
		ReferredBy  string `json:"referred_by"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.Password == "" {
		return nil, fmt.Errorf("%w: thiếu mật khẩu", errBadRequest)
	}
	hash, errHash := account.HashPassword(in.Password)
	if errHash != nil {
		return nil, errHash
	}
	user, errCreate := account.Create(a.DB, account.CreateUserInput{
		Username:     in.Username,
		PasswordHash: hash,
		Role:         in.Role,
		Status:       in.Status,
		WalletMode:   in.WalletMode,
		CreditLimit:  in.CreditLimit,
		ReferredBy:   in.ReferredBy,
	})
	if errCreate != nil {
		return nil, errCreate
	}
	c.auditUserID = user.ID
	c.auditDetail = user.Username + ", vai trò " + chữSổ(user.Role) + ", chế độ ví " + chữSổ(user.WalletMode)
	if user.CreditLimit != 0 {
		c.auditDetail += ", hạn mức nợ " + tiềnSổ(float64(user.CreditLimit))
	}
	return map[string]any{"user": rowOfUser(user)}, nil
}

// systemUsername là tài khoản giữ mọi key không chọn chủ. Xoá nó là làm mồ côi
// cách tạo key nhanh, nên nó là ngoại lệ DUY NHẤT của luật "xoá theo ý người
// vận hành".
const systemUsername = account.SystemUsername

func isSystemUser(a *App, id string) bool {
	var username string
	_ = a.DB.SQL().QueryRow(`SELECT username FROM users WHERE id = ?`, id).Scan(&username)
	return username == systemUsername
}

func usersDelete(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	if isSystemUser(a, id) {
		return nil, fmt.Errorf("%w: tài khoản hệ thống giữ các key không chủ, không xoá được", errBadRequest)
	}
	counts, errDelete := account.Delete(a.DB, id)
	if errDelete != nil {
		// Đếm lại đi kèm lỗi: người vận hành cần biết còn gì đang chặn, không
		// chỉ biết là không xoá được.
		return nil, fmt.Errorf("%w (còn: %v)", errDelete, counts.Blockers())
	}
	return map[string]any{"deleted": id}, nil
}

func usersUpdate(a *App, c *Ctx) (any, error) {
	var in struct {
		ID          string  `json:"id"`
		Username    *string `json:"username"`
		Role        *string `json:"role"`
		WalletMode  *string `json:"wallet_mode"`
		CreditLimit *int64  `json:"credit_limit"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.ID == "" {
		return nil, fmt.Errorf("%w: thiếu id", errBadRequest)
	}
	// Chỉ những trường THẬT SỰ gửi lên mới đi vào câu cập nhật: gửi cả những
	// trường không đổi sẽ ghi đè thay đổi của một đường khác vừa ghi xong.
	fields := map[string]any{}
	if in.Username != nil {
		fields["username"] = *in.Username
	}
	if in.Role != nil {
		fields["role"] = *in.Role
	}
	if in.WalletMode != nil {
		fields["wallet_mode"] = *in.WalletMode
	}
	if in.CreditLimit != nil {
		fields["credit_limit"] = *in.CreditLimit
	}
	if len(fields) == 0 {
		return nil, fmt.Errorf("%w: không có trường nào để sửa", errBadRequest)
	}
	cũ, errOld := lookupUser(a, in.ID)
	if errOld != nil {
		return nil, errOld
	}
	if errUpdate := account.UpdateFields(a.DB, in.ID, fields); errUpdate != nil {
		return nil, errUpdate
	}
	user, errRead := lookupUser(a, in.ID)
	if errRead != nil {
		return nil, errRead
	}
	var đổi sổĐổi
	đổi.ô("username", cũ.Username, user.Username)
	đổi.ô("vai trò", chữSổ(cũ.Role), chữSổ(user.Role))
	đổi.ô("chế độ ví", chữSổ(cũ.WalletMode), chữSổ(user.WalletMode))
	đổi.ô("hạn mức nợ", tiềnSổ(float64(cũ.CreditLimit)), tiềnSổ(float64(user.CreditLimit)))
	c.auditDetail = đổi.String()
	// Kèm danh tính Telegram: trang thay hàng trong bộ nhớ bằng hàng này, và một
	// hàng thiếu @username làm danh tính biến mất khỏi màn hình sau khi lưu.
	row, errRow := rowWithTelegram(a, user)
	if errRow != nil {
		return nil, errRow
	}
	return map[string]any{"user": row}, nil
}

func usersStatus(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	status, errStatus := c.Require("status")
	if errStatus != nil {
		return nil, errStatus
	}
	cũ, errOld := lookupUser(a, id)
	if errOld != nil {
		return nil, errOld
	}
	if errSet := account.SetStatus(a.DB, id, status); errSet != nil {
		return nil, errSet
	}
	var đổi sổĐổi
	đổi.ô("trạng thái", trạngTháiUser(cũ.Status), trạngTháiUser(status))
	c.auditDetail = đổi.String()
	// Khoá tài khoản mà để cookie cũ sống tiếp thì việc khoá không có nghĩa gì.
	if status != account.StatusActive {
		if _, errSessions := account.DeleteUserSessions(a.DB, id); errSessions != nil {
			return nil, errSessions
		}
	}
	return map[string]any{"id": id, "status": status}, nil
}

func usersUnlock(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	if errClear := account.ClearLock(a.DB, id); errClear != nil {
		return nil, errClear
	}
	return map[string]any{"id": id, "locked_until": 0}, nil
}

func usersResetPassword(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	password, errPassword := c.Require("password")
	if errPassword != nil {
		return nil, errPassword
	}
	hash, errHash := account.HashPassword(password)
	if errHash != nil {
		return nil, errHash
	}
	if errUpdate := account.UpdateFields(a.DB, id, map[string]any{"password_hash": hash}); errUpdate != nil {
		return nil, errUpdate
	}
	// Đổi mật khẩu phải đá mọi phiên đang mở, nếu không thì cookie cũ vẫn vào
	// được và việc đổi chỉ là hình thức.
	dropped, errSessions := account.DeleteUserSessions(a.DB, id)
	if errSessions != nil {
		return nil, errSessions
	}
	return map[string]any{"id": id, "sessions_dropped": dropped}, nil
}

func usersRecharge(a *App, c *Ctx) (any, error) {
	var in struct {
		UserID  string `json:"user_id"`
		Amount  int64  `json:"amount"`
		Reason  string `json:"reason"`
		RefID   string `json:"ref_id"`
		Channel string `json:"channel"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.UserID == "" || in.Amount == 0 {
		return nil, fmt.Errorf("%w: thiếu user_id hoặc amount", errBadRequest)
	}
	if in.Reason == "" {
		in.Reason = account.ReasonRecharge
	}
	if in.Channel == "" {
		in.Channel = "admin"
	}
	cfg, errCfg := referralConfig(a)
	if errCfg != nil {
		return nil, errCfg
	}
	balance, errRecharge := account.Recharge(a.DB, in.UserID, in.Amount,
		in.Reason, in.RefID, in.Channel, cfg)
	if errRecharge != nil {
		return nil, errRecharge
	}
	c.auditDetail = nạpSổ(in.Amount, plans.DimensionCredit) + ", số dư " + tiềnSổ(float64(balance))
	if in.Reason == account.ReasonAdjust {
		c.auditDetail = "điều chỉnh, " + strings.Replace(c.auditDetail, "nạp ", "cộng ", 1)
	}
	return map[string]any{"user_id": in.UserID, "balance": balance}, nil
}

func usersLedger(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	limit, _ := c.limit(100, 1000)
	entries, errLedger := account.Ledger(a.DB, id, int(limit))
	if errLedger != nil {
		return nil, errLedger
	}
	return map[string]any{"user_id": id, "entries": entries}, nil
}

func usersKeys(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	list, errList := keys.ByUser(a.DB, id)
	if errList != nil {
		return nil, errList
	}
	return map[string]any{"user_id": id, "keys": rowsOf(list)}, nil
}

func usersDeletePreflight(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	counts, errCount := account.DeletePreflight(a.DB, id)
	if errCount != nil {
		return nil, errCount
	}
	out := map[string]any{
		"user_id":  id,
		"counts":   counts,
		"clean":    counts.Clean(),
		"blockers": counts.Blockers(),
		"lost":     counts.Lost(),
		"kept":     counts.Kept(),
	}
	if isSystemUser(a, id) {
		out["protected"] = true
		out["reason"] = "Tài khoản hệ thống giữ các key không chọn chủ; không xoá được."
	}
	return out, nil
}

// sessionRow là một phiên đăng nhập trên màn hình. Băm cookie KHÔNG đi ra
// ngoài: nó là thứ tra được phiên, và màn hình chỉ cần biết phiên tồn tại.
type sessionRow struct {
	UserID    string `json:"user_id"`
	IP        string `json:"ip"`
	UserAgent string `json:"user_agent"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
}

func usersSessions(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	rows, errQuery := a.DB.SQL().Query(`
		SELECT user_id, ip, user_agent, created_at, expires_at
		  FROM sessions
		 WHERE user_id = ? AND expires_at > ?
		 ORDER BY created_at DESC`, id, store.Now())
	if errQuery != nil {
		return nil, fmt.Errorf("đọc phiên của %s: %w", id, errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]sessionRow, 0, 8)
	for rows.Next() {
		var s sessionRow
		if errScan := rows.Scan(&s.UserID, &s.IP, &s.UserAgent, &s.CreatedAt, &s.ExpiresAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng phiên: %w", errScan)
		}
		out = append(out, s)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt phiên: %w", errRows)
	}
	return map[string]any{"user_id": id, "sessions": out}, nil
}

func usersSessionsDelete(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	dropped, errDelete := account.DeleteUserSessions(a.DB, id)
	if errDelete != nil {
		return nil, errDelete
	}
	return map[string]any{"user_id": id, "sessions_dropped": dropped}, nil
}
