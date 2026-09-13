package account

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Session là một lần đăng nhập đang còn hiệu lực.
//
// Bảng chỉ giữ băm của cookie, không giữ cookie. Rò rỉ bảng này không cho ai
// đăng nhập được: từ băm không dựng ngược lại được chuỗi gốc, mà máy chủ thì
// so bằng cách băm chuỗi người dùng gửi lên rồi tra băm.
type Session struct {
	TokenHash string
	UserID    string
	IP        string
	UserAgent string
	CreatedAt int64
	ExpiresAt int64
}

// millisPerDay là số mili giây của một ngày, dùng để đổi số ngày sống của
// phiên ra mốc hết hạn.
const millisPerDay int64 = 24 * 60 * 60 * 1000

// HashToken băm chuỗi cookie thành thứ được lưu trong bảng.
//
// Băm trần, không thêm muối, cố ý: chuỗi gốc đã là 32 byte ngẫu nhiên nên
// không có gì để dò bằng từ điển, và tra cứu phải làm được bằng một phép so
// khoá chính chứ không phải quét cả bảng.
func HashToken(plaintext string) string {
	sum := sha256.Sum256([]byte(plaintext))
	return hex.EncodeToString(sum[:])
}

// CreateSession tạo một phiên và trả chuỗi cookie dạng thô.
//
// Chuỗi thô chỉ tồn tại ở giá trị trả về này, đúng một lần. Không có đường nào
// đọc lại nó về sau.
func CreateSession(db *store.DB, userID, ip, userAgent string, ttlDays int) (string, error) {
	if userID == "" {
		return "", fmt.Errorf("%w: thiếu mã người dùng", ErrInvalidValue)
	}
	if ttlDays <= 0 {
		return "", fmt.Errorf("%w: số ngày sống của phiên phải lớn hơn 0", ErrInvalidValue)
	}
	buf := make([]byte, 32)
	if _, errRand := rand.Read(buf); errRand != nil {
		return "", fmt.Errorf("sinh mã phiên: %w", errRand)
	}
	plaintext := base64.RawURLEncoding.EncodeToString(buf)

	now := store.Now()
	if _, errExec := db.SQL().Exec(`
		INSERT INTO sessions (token_hash, user_id, ip, user_agent, created_at, expires_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		HashToken(plaintext), userID, ip, userAgent, now,
		now+int64(ttlDays)*millisPerDay); errExec != nil {
		return "", fmt.Errorf("tạo phiên đăng nhập: %w", errExec)
	}
	return plaintext, nil
}

// SessionByToken tra một phiên từ chuỗi cookie thô.
//
// Phiên đã hết hạn được coi như không có, ngay cả khi hàng vẫn còn trong bảng:
// vòng dọn chạy theo giờ, còn người dùng thì gõ ngay bây giờ.
func SessionByToken(db *store.DB, plaintext string) (Session, error) {
	var s Session
	errRow := db.SQL().QueryRow(`
		SELECT token_hash, user_id, ip, user_agent, created_at, expires_at
		  FROM sessions
		 WHERE token_hash = ? AND expires_at > ?`,
		HashToken(plaintext), store.Now()).
		Scan(&s.TokenHash, &s.UserID, &s.IP, &s.UserAgent, &s.CreatedAt, &s.ExpiresAt)
	if errRow != nil {
		if isNoRows(errRow) {
			return Session{}, ErrNotFound
		}
		return Session{}, fmt.Errorf("đọc phiên đăng nhập: %w", errRow)
	}
	return s, nil
}

// DeleteSession xoá một phiên theo băm, tức là đăng xuất.
func DeleteSession(db *store.DB, tokenHash string) error {
	if _, errExec := db.SQL().Exec(`DELETE FROM sessions WHERE token_hash = ?`, tokenHash); errExec != nil {
		return fmt.Errorf("xoá phiên đăng nhập: %w", errExec)
	}
	return nil
}

// DeleteOtherSessions xoá mọi phiên của một người trừ phiên đang dùng, dành
// cho nút "đăng xuất khỏi các thiết bị khác".
func DeleteOtherSessions(db *store.DB, userID, keepHash string) (int64, error) {
	result, errExec := db.SQL().Exec(
		`DELETE FROM sessions WHERE user_id = ? AND token_hash <> ?`, userID, keepHash)
	if errExec != nil {
		return 0, fmt.Errorf("xoá các phiên khác: %w", errExec)
	}
	return rowsAffected(result, "xoá các phiên khác")
}

// DeleteUserSessions xoá mọi phiên của một người. Đổi mật khẩu và khoá tài
// khoản đều phải gọi hàm này, nếu không thì cookie cũ vẫn vào được.
func DeleteUserSessions(db *store.DB, userID string) (int64, error) {
	result, errExec := db.SQL().Exec(`DELETE FROM sessions WHERE user_id = ?`, userID)
	if errExec != nil {
		return 0, fmt.Errorf("xoá phiên của người dùng: %w", errExec)
	}
	return rowsAffected(result, "xoá phiên của người dùng")
}

// DeleteExpiredSessions dọn các phiên đã hết hạn.
func DeleteExpiredSessions(db *store.DB) (int64, error) {
	result, errExec := db.SQL().Exec(`DELETE FROM sessions WHERE expires_at <= ?`, store.Now())
	if errExec != nil {
		return 0, fmt.Errorf("dọn phiên hết hạn: %w", errExec)
	}
	return rowsAffected(result, "dọn phiên hết hạn")
}

func rowsAffected(result interface{ RowsAffected() (int64, error) }, what string) (int64, error) {
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return 0, fmt.Errorf("%s, đếm số hàng: %w", what, errRows)
	}
	return affected, nil
}
