// Package account giữ mọi thứ thuộc về một tài khoản: hồ sơ, ví, phiên đăng
// nhập, mật khẩu, đăng nhập Telegram, hoa hồng giới thiệu và xoá tài khoản.
//
// Gói này gom bảy tệp của bản trước lại vì chúng vốn chỉ là một chủ đề, và vì
// việc tách chúng ra đã giấu đi hai lỗi tốn tiền thật:
//
//   - Số dư bị sửa ở ba nơi khác nhau, trong đó một nơi quên ghi sổ cái. Ở đây
//     chỉ AdjustBalance được đụng vào cột balance, và nó ghi hai bảng trong
//     cùng một giao dịch.
//   - Hoa hồng giới thiệu chỉ được gọi ở đường nạp tiền của trang quản trị,
//     nên tiền nạp qua Telegram không bao giờ trả hoa hồng. Ở đây mọi đường
//     nạp đi qua Recharge, và chính Recharge gọi hoa hồng.
//
// Quy ước số: thời gian là mili giây, tiền là micro-credit (1 credit bằng
// 1.000.000 micro). Không có số thực nào trên đường tiền.
package account

import (
	"crypto/rand"
	"database/sql"
	"encoding/base32"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Các lỗi người gọi được phép rẽ nhánh theo.
var (
	// ErrNotFound dùng lại của gói store để người gọi chỉ phải biết một lỗi.
	ErrNotFound = store.ErrNotFound
	// ErrDuplicate là vi phạm một chỉ số duy nhất (tên đăng nhập, telegram_id,
	// mã giao dịch nạp tiền đã dùng).
	ErrDuplicate = errors.New("đã tồn tại")
	// ErrInsufficientBalance nghĩa là ví không đủ tiền cho khoản trừ này.
	ErrInsufficientBalance = errors.New("số dư không đủ")
	// ErrInvalidValue là giá trị không nằm trong tập hợp lệ. Vì lược đồ cố ý
	// không có CHECK cho các trường chữ, đây là chốt chặn duy nhất.
	ErrInvalidValue = errors.New("giá trị không hợp lệ")
)

// Vai trò tài khoản.
const (
	RoleUser  = "user"
	RoleAdmin = "admin"
)

// SystemUsername là tên tài khoản giữ mọi key không chọn chủ. Trang quản trị nhận
// ra tài khoản ấy BẰNG TÊN và chọn sẵn nó khi tạo key, nên chỉ người vận hành
// được đặt tên này.
const SystemUsername = "system"

// Trạng thái tài khoản.
const (
	StatusActive   = "active"
	StatusDisabled = "disabled"
	StatusBanned   = "banned"
	StatusPending  = "pending"
)

// Chế độ ví.
const (
	WalletPrepaid  = "prepaid"
	WalletPostpaid = "postpaid"
)

func validRole(v string) bool { return v == RoleUser || v == RoleAdmin }

func validStatus(v string) bool {
	switch v {
	case StatusActive, StatusDisabled, StatusBanned, StatusPending:
		return true
	}
	return false
}

func validWalletMode(v string) bool { return v == WalletPrepaid || v == WalletPostpaid }

// User là một hàng của bảng users. Ví nằm ở đây chứ không nằm trên key: một
// người có nhiều key, và tiền là của người.
type User struct {
	ID           string
	Username     string
	PasswordHash string // rỗng khi tài khoản chỉ đăng nhập bằng Telegram
	TelegramID   *int64 // nil khi tài khoản chưa gắn Telegram
	Role         string
	Status       string
	Balance      int64 // micro-credit
	WalletMode   string
	CreditLimit  int64 // micro-credit, luôn không âm
	ReferralCode string
	ReferredBy   string // rỗng khi không có người giới thiệu
	// ReferredByName là tên đăng nhập hiện tại của người giới thiệu.
	ReferredByName string
	FailedLogins   int
	LockedUntil    int64 // mốc mili giây; 0 nghĩa là không bị khoá
	CreatedAt      int64
	LastLoginAt    int64
}

// IsAdmin cho biết tài khoản có quyền quản trị hay không.
func (u User) IsAdmin() bool { return u.Role == RoleAdmin }

// IsLocked cho biết tài khoản còn đang bị khoá đăng nhập tại mốc now hay không.
func (u User) IsLocked(now int64) bool { return u.LockedUntil > now }

// CanSpend cho biết ví còn gánh nổi khoản cost hay không.
//
// Ví trả trước không bao giờ âm. Ví trả sau âm được, nhưng chỉ tới đúng
// -credit_limit. Đây là phép tính đọc trước; phép canh thật nằm trong chính
// câu cập nhật số dư ở AdjustBalance, vì giữa lúc đọc và lúc trừ ví vẫn động.
func (u User) CanSpend(cost int64) bool {
	if u.WalletMode == WalletPostpaid {
		return u.Balance-cost >= -u.CreditLimit
	}
	return u.Balance-cost >= 0
}

// CreateUserInput là dữ liệu đầu vào để tạo một tài khoản.
//
// Các trường để trống nhận giá trị mặc định: role là user, status là active,
// wallet_mode là prepaid, balance là 0. Số dư cố ý KHÔNG có ở đây: tài khoản
// mới luôn bắt đầu từ 0 và mọi đồng đầu tiên phải đi qua AdjustBalance để có
// dòng sổ cái tương ứng.
type CreateUserInput struct {
	Username     string
	PasswordHash string
	TelegramID   *int64
	Role         string
	Status       string
	WalletMode   string
	CreditLimit  int64
	ReferredBy   string
}

const userColumns = `id, username, password_hash, telegram_id, role, status,
	balance, wallet_mode, credit_limit, referral_code, referred_by,
	(SELECT g.username FROM users g WHERE g.id = users.referred_by),
	failed_logins, locked_until, created_at, last_login_at`

// rowScanner nhận cả *sql.Row lẫn *sql.Rows.
type rowScanner interface{ Scan(dest ...any) error }

func scanUser(row rowScanner) (User, error) {
	var (
		u        User
		telegram sql.NullInt64
		referred sql.NullString
		tênGT    sql.NullString
	)
	errScan := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &telegram, &u.Role,
		&u.Status, &u.Balance, &u.WalletMode, &u.CreditLimit, &u.ReferralCode,
		&referred, &tênGT, &u.FailedLogins, &u.LockedUntil, &u.CreatedAt, &u.LastLoginAt)
	if errors.Is(errScan, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if errScan != nil {
		return User{}, fmt.Errorf("đọc người dùng: %w", errScan)
	}
	if telegram.Valid {
		id := telegram.Int64
		u.TelegramID = &id
	}
	u.ReferredBy, u.ReferredByName = referred.String, tênGT.String
	return u, nil
}

// Create chèn một tài khoản mới.
//
// Tên đăng nhập được kiểm ở ĐÂY chứ không chỉ ở tầng HTTP, vì có nhiều đường
// tạo tài khoản (trang quản trị, cổng tự đăng ký, đăng nhập Telegram lần đầu)
// và chặn một đường là để hở những đường còn lại.
func Create(db *store.DB, in CreateUserInput) (User, error) {
	username := strings.TrimSpace(in.Username)
	if errName := ValidateUsername(username); errName != nil {
		return User{}, errName
	}
	if in.Role == "" {
		in.Role = RoleUser
	}
	if in.Status == "" {
		in.Status = StatusActive
	}
	if in.WalletMode == "" {
		in.WalletMode = WalletPrepaid
	}
	if !validRole(in.Role) {
		return User{}, fmt.Errorf("%w: vai trò %q", ErrInvalidValue, in.Role)
	}
	if !validStatus(in.Status) {
		return User{}, fmt.Errorf("%w: trạng thái %q", ErrInvalidValue, in.Status)
	}
	if !validWalletMode(in.WalletMode) {
		return User{}, fmt.Errorf("%w: chế độ ví %q", ErrInvalidValue, in.WalletMode)
	}
	if in.CreditLimit < 0 {
		return User{}, fmt.Errorf("%w: hạn mức nợ âm", ErrInvalidValue)
	}

	// Mã giới thiệu chỉ có 40 bit nên đụng nhau là chuyện hiếm chứ không phải
	// chuyện không thể. Thử lại vài lần với mã khác rẻ hơn nhiều so với việc
	// trả về một lỗi "đã tồn tại" mà người vận hành không hiểu nổi.
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		id, errID := newID()
		if errID != nil {
			return User{}, errID
		}
		code, errCode := newReferralCode()
		if errCode != nil {
			return User{}, errCode
		}
		_, errExec := db.SQL().Exec(`
			INSERT INTO users (id, username, password_hash, telegram_id, role, status,
				balance, wallet_mode, credit_limit, referral_code, referred_by,
				failed_logins, locked_until, created_at, last_login_at)
			VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, 0, 0, ?, 0)`,
			id, username, in.PasswordHash, in.TelegramID, in.Role, in.Status,
			in.WalletMode, in.CreditLimit, code, nullIfEmpty(in.ReferredBy), store.Now())
		if errExec == nil {
			return ByID(db, id)
		}
		switch column := uniqueColumn(errExec); column {
		case "":
			return User{}, fmt.Errorf("tạo người dùng: %w", errExec)
		case "users.referral_code", "users.id":
			lastErr = errExec
			continue
		default:
			return User{}, fmt.Errorf("tạo người dùng, trùng %s: %w", column, ErrDuplicate)
		}
	}
	return User{}, fmt.Errorf("tạo người dùng, không sinh nổi mã giới thiệu chưa dùng: %w", lastErr)
}

// ValidateUsername từ chối những ký tự làm vỡ chính cái nút đang hiện tên đó.
//
// Trang quản trị nhét tên vào thuộc tính onclick="rechargeUser('u_x','<tên>')",
// và hàm escape của trang KHÔNG xử lý dấu nháy đơn (nó chỉ đổi & < > "). Nên
// một tên có dấu nháy đơn làm vỡ cú pháp JS của cả hàng nút: nút không chạy,
// và không có lỗi nào hiện ra để biết vì sao.
//
// Đây là DANH SÁCH CẤM chứ không phải danh sách cho phép, cố ý: tên tiếng Việt
// có dấu, có khoảng trắng, có emoji đều đang dùng thật và không được gãy vì một
// lần siết. Chỉ ký tự phá cú pháp markup/JS và ký tự điều khiển bị chặn.
func ValidateUsername(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("%w: tên đăng nhập không được để trống", ErrInvalidValue)
	}
	if len([]rune(name)) > 64 {
		return fmt.Errorf("%w: tên đăng nhập quá 64 ký tự", ErrInvalidValue)
	}
	for _, r := range name {
		if strings.ContainsRune("'\"<>\\`", r) {
			return fmt.Errorf("%w: tên đăng nhập không được chứa ký tự %q", ErrInvalidValue, r)
		}
		if unicode.IsControl(r) {
			return fmt.Errorf("%w: tên đăng nhập không được chứa ký tự điều khiển", ErrInvalidValue)
		}
	}
	return nil
}

// ByID đọc một tài khoản theo mã.
func ByID(db *store.DB, id string) (User, error) {
	return scanUser(db.SQL().QueryRow(`SELECT `+userColumns+` FROM users WHERE id = ?`, id))
}

// ByUsername đọc một tài khoản theo tên đăng nhập.
func ByUsername(db *store.DB, username string) (User, error) {
	return scanUser(db.SQL().QueryRow(
		`SELECT `+userColumns+` FROM users WHERE username = ?`, strings.TrimSpace(username)))
}

// ByTelegramID đọc một tài khoản theo mã Telegram.
func ByTelegramID(db *store.DB, telegramID int64) (User, error) {
	return scanUser(db.SQL().QueryRow(
		`SELECT `+userColumns+` FROM users WHERE telegram_id = ?`, telegramID))
}

// ListFilter thu hẹp danh sách tài khoản. Trường rỗng nghĩa là không lọc.
type ListFilter struct {
	Q      string // khớp một phần tên đăng nhập hoặc mã
	Status string
	Role   string
	Limit  int
	Offset int
}

// List liệt kê tài khoản, mới nhất trước.
func List(db *store.DB, filter ListFilter) ([]User, error) {
	where := make([]string, 0, 3)
	args := make([]any, 0, 5)
	if q := strings.TrimSpace(filter.Q); q != "" {
		// Tìm cả theo danh tính Telegram: mã số, @username, tên hiện. Ô tìm vốn ghi
		// "telegram" mà trước bản này chỉ tìm username và id.
		where = append(where, `(username LIKE ? OR id LIKE ? OR CAST(telegram_id AS TEXT) LIKE ?
			OR telegram_id IN (SELECT telegram_id FROM telegram_profiles
			                    WHERE username LIKE ? OR trim(first_name || ' ' || last_name) LIKE ?))`)
		pattern := "%" + q + "%"
		tg := "%" + strings.TrimPrefix(q, "@") + "%"
		args = append(args, pattern, pattern, pattern, tg, pattern)
	}
	if filter.Status != "" {
		if !validStatus(filter.Status) {
			return nil, fmt.Errorf("%w: trạng thái lọc %q", ErrInvalidValue, filter.Status)
		}
		where = append(where, `status = ?`)
		args = append(args, filter.Status)
	}
	if filter.Role != "" {
		if !validRole(filter.Role) {
			return nil, fmt.Errorf("%w: vai trò lọc %q", ErrInvalidValue, filter.Role)
		}
		where = append(where, `role = ?`)
		args = append(args, filter.Role)
	}
	// Trần cứng: một trang quản trị lỡ tay gửi limit rỗng không được kéo về cả
	// bảng rồi dựng chừng ấy hàng trong bộ nhớ.
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	query := `SELECT ` + userColumns + ` FROM users`
	if len(where) > 0 {
		query += ` WHERE ` + strings.Join(where, ` AND `)
	}
	query += ` ORDER BY created_at DESC, id LIMIT ? OFFSET ?`
	args = append(args, limit, offset)

	rows, errQuery := db.SQL().Query(query, args...)
	if errQuery != nil {
		return nil, fmt.Errorf("liệt kê người dùng: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]User, 0, 16)
	for rows.Next() {
		u, errScan := scanUser(rows)
		if errScan != nil {
			return nil, errScan
		}
		out = append(out, u)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt danh sách người dùng: %w", errRows)
	}
	return out, nil
}

// updatableColumns là danh sách cột UpdateFields được phép ghi.
//
// balance cố ý KHÔNG có ở đây. Số dư chỉ đổi qua AdjustBalance, nơi nó luôn đi
// kèm một dòng sổ cái; cho phép sửa thẳng ở đây là mở lại đúng cái lỗ đã làm
// số dư lệch với sổ cái ở bản trước.
var updatableColumns = map[string]bool{
	"username":      true,
	"password_hash": true,
	"telegram_id":   true,
	"role":          true,
	"status":        true,
	"wallet_mode":   true,
	"credit_limit":  true,
	"referred_by":   true,
	"failed_logins": true,
	"locked_until":  true,
	"last_login_at": true,
}

// UpdateFields ghi nhiều cột của một tài khoản trong MỘT câu lệnh, trong MỘT
// giao dịch.
//
// Bản trước chạy mỗi cột một câu UPDATE riêng trong vòng lặp trên map. Đổi tên
// đăng nhập sang tên đã có người dùng thì câu username nổ vì UNIQUE, còn các
// câu chạy trước đó ĐÃ ghi xong. Thứ tự lặp trên map lại ngẫu nhiên nên lần nào
// hỏng nửa nào cũng khác, và người vận hành thấy "lỗi" mà không biết mình vừa
// đổi được gì.
func UpdateFields(db *store.DB, userID string, fields map[string]any) error {
	if len(fields) == 0 {
		return nil
	}
	// Sắp tên cột để câu SQL sinh ra là tất định: cùng một lời gọi phải cho
	// cùng một câu lệnh, nếu không thì đọc log không ghép lại được.
	columns := make([]string, 0, len(fields))
	for column := range fields {
		if !updatableColumns[column] {
			return fmt.Errorf("%w: không được sửa cột %q", ErrInvalidValue, column)
		}
		columns = append(columns, column)
	}
	sort.Strings(columns)

	set := make([]string, 0, len(columns))
	args := make([]any, 0, len(columns)+1)
	for _, column := range columns {
		value := fields[column]
		if errCheck := checkFieldValue(userID, column, value); errCheck != nil {
			return errCheck
		}
		if column == "referred_by" && value != nil {
			// Cột này nhận NULL, và chuỗi rỗng không phải là NULL: để rỗng thì
			// khoá ngoại sẽ đi tìm một người dùng có mã rỗng.
			value = nullIfEmpty(toString(value))
		}
		set = append(set, column+" = ?")
		args = append(args, value)
	}
	args = append(args, userID)

	return db.Tx(func(tx *sql.Tx) error {
		result, errExec := tx.Exec(`UPDATE users SET `+strings.Join(set, ", ")+` WHERE id = ?`, args...)
		if errExec != nil {
			if column := uniqueColumn(errExec); column != "" {
				return fmt.Errorf("cập nhật người dùng, trùng %s: %w", column, ErrDuplicate)
			}
			return fmt.Errorf("cập nhật người dùng: %w", errExec)
		}
		return requireOneRow(result)
	})
}

// checkFieldValue canh những giá trị mà lược đồ cố ý không canh.
func checkFieldValue(userID, column string, value any) error {
	if value == nil {
		// NULL chỉ có nghĩa ở hai cột cho phép NULL; các cột còn lại là NOT NULL
		// nên để CSDL từ chối, thay vì lặng lẽ ghi một chuỗi "<nil>".
		if column == "referred_by" || column == "telegram_id" {
			return nil
		}
		return fmt.Errorf("%w: cột %q không nhận giá trị rỗng", ErrInvalidValue, column)
	}
	switch column {
	case "username":
		return ValidateUsername(toString(value))
	case "role":
		if !validRole(toString(value)) {
			return fmt.Errorf("%w: vai trò %q", ErrInvalidValue, toString(value))
		}
	case "status":
		if !validStatus(toString(value)) {
			return fmt.Errorf("%w: trạng thái %q", ErrInvalidValue, toString(value))
		}
	case "wallet_mode":
		if !validWalletMode(toString(value)) {
			return fmt.Errorf("%w: chế độ ví %q", ErrInvalidValue, toString(value))
		}
	case "referred_by":
		if toString(value) == userID {
			return fmt.Errorf("%w: không tự giới thiệu chính mình", ErrInvalidValue)
		}
	}
	return nil
}

func toString(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	return fmt.Sprint(value)
}

// SetStatus đổi trạng thái tài khoản.
func SetStatus(db *store.DB, userID, status string) error {
	if !validStatus(status) {
		return fmt.Errorf("%w: trạng thái %q", ErrInvalidValue, status)
	}
	result, errExec := db.SQL().Exec(`UPDATE users SET status = ? WHERE id = ?`, status, userID)
	if errExec != nil {
		return fmt.Errorf("đổi trạng thái người dùng: %w", errExec)
	}
	return requireOneRow(result)
}

// newID sinh mã người dùng dạng u_ kèm 12 ký tự base32 chữ thường.
func newID() (string, error) {
	body, errRand := randomBase32(12)
	if errRand != nil {
		return "", fmt.Errorf("sinh mã người dùng: %w", errRand)
	}
	return "u_" + strings.ToLower(body), nil
}

// newReferralCode sinh 8 ký tự base32 chữ HOA. Chữ hoa vì mã này được đọc qua
// điện thoại và gõ lại bằng tay.
func newReferralCode() (string, error) {
	code, errRand := randomBase32(8)
	if errRand != nil {
		return "", fmt.Errorf("sinh mã giới thiệu: %w", errRand)
	}
	return code, nil
}

// randomBase32 trả n ký tự base32 chữ hoa lấy từ nguồn ngẫu nhiên mật mã.
func randomBase32(n int) (string, error) {
	// Mỗi 5 bit thành một ký tự, nên cần đủ byte rồi cắt cho vừa.
	buf := make([]byte, (n*5+7)/8+1)
	if _, errRand := rand.Read(buf); errRand != nil {
		return "", errRand
	}
	encoded := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buf)
	return encoded[:n], nil
}

// nullIfEmpty đổi chuỗi rỗng thành NULL cho các cột cho phép NULL.
func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// requireOneRow biến "không có hàng nào khớp" thành ErrNotFound, thay vì để
// người gọi tưởng là đã ghi xong.
func requireOneRow(result sql.Result) error {
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return fmt.Errorf("đếm số hàng đã ghi: %w", errRows)
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

// uniqueColumn trả tên cột hoặc chỉ số đã vi phạm ràng buộc duy nhất, rỗng nếu
// lỗi không phải loại đó.
//
// Trình điều khiển SQLite thuần Go không phơi mã lỗi ra dưới dạng kiểu riêng,
// nên đây là cách duy nhất phân biệt "trùng tên đăng nhập" với "trùng mã giới
// thiệu": một cái là lỗi của người dùng, cái kia chỉ cần sinh lại mã.
func uniqueColumn(err error) string {
	if err == nil {
		return ""
	}
	const marker = "UNIQUE constraint failed: "
	message := err.Error()
	start := strings.Index(message, marker)
	if start < 0 {
		return ""
	}
	rest := message[start+len(marker):]
	if end := strings.IndexAny(rest, " ,)\n"); end >= 0 {
		rest = rest[:end]
	}
	return rest
}

// isUniqueViolation cho biết lỗi có phải vi phạm ràng buộc duy nhất hay không.
func isUniqueViolation(err error) bool { return uniqueColumn(err) != "" }
