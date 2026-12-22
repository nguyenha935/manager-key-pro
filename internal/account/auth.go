package account

import (
	"crypto/rand"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Tham số argon2id.
//
// Số này là đánh đổi giữa chi phí của kẻ dò mật khẩu và chi phí của chính máy
// chủ: 64 MiB bộ nhớ cho mỗi lần băm nghĩa là một máy có card đồ hoạ không dò
// song song được nhiều, còn máy chủ thì mỗi lần đăng nhập tốn chừng ấy bộ nhớ
// trong khoảnh khắc. Với lượng đăng nhập của hệ này, chi phí đó không đáng kể.
const (
	argonTime    uint32 = 3
	argonMemory  uint32 = 64 * 1024 // KiB
	argonThreads uint8  = 4
	argonKeyLen  uint32 = 32
	argonSaltLen        = 16
)

// lượtBăm giữ số phép băm chạy cùng lúc. Mỗi phép chiếm 64 MiB, và trần tần suất
// ở cổng đếm theo địa chỉ nên không chặn được nhiều địa chỉ cùng gọi: thiếu chỗ
// này thì vài chục lượt đăng nhập song song là hết bộ nhớ của cả máy chủ.
var lượtBăm = make(chan struct{}, 4)

func băm(password string, salt []byte, time, memory uint32, threads uint8, keyLen uint32) []byte {
	lượtBăm <- struct{}{}
	defer func() { <-lượtBăm }()
	return argon2.IDKey([]byte(password), salt, time, memory, threads, keyLen)
}

// ErrPasswordHashFormat nghĩa là chuỗi băm lưu trong CSDL không đọc được.
// Đây KHÁC với mật khẩu sai, và người gọi phải xử lý khác: mật khẩu sai là
// việc thường ngày, còn chuỗi băm hỏng là dữ liệu hỏng.
var ErrPasswordHashFormat = fmt.Errorf("%w: chuỗi băm mật khẩu không đúng định dạng", ErrInvalidValue)

// HashPassword băm mật khẩu bằng argon2id với muối ngẫu nhiên 16 byte.
//
// Chuỗi trả về mang theo cả tham số lẫn muối, nên đổi tham số sau này không
// làm hỏng mật khẩu cũ: chuỗi cũ vẫn tự nói nó được băm bằng tham số nào.
func HashPassword(password string) (string, error) {
	if password == "" {
		return "", fmt.Errorf("%w: mật khẩu rỗng", ErrInvalidValue)
	}
	salt := make([]byte, argonSaltLen)
	if _, errRand := rand.Read(salt); errRand != nil {
		return "", fmt.Errorf("sinh muối cho mật khẩu: %w", errRand)
	}
	sum := băm(password, salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	encode := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads,
		encode(salt), encode(sum)), nil
}

// VerifyPassword so mật khẩu người dùng gõ với chuỗi băm đã lưu.
//
// Trả về (false, nil) khi mật khẩu sai, và lỗi chỉ khi chuỗi băm không đọc
// được. Phép so dùng subtle.ConstantTimeCompare: so bằng dấu bằng thường sẽ
// dừng ở byte lệch đầu tiên, và thời gian dừng đó tự nó là một kênh rò rỉ.
func VerifyPassword(encoded, password string) (bool, error) {
	parts := strings.Split(encoded, "$")
	// Chuỗi bắt đầu bằng dấu $ nên phần tử đầu luôn rỗng: "", thuật toán,
	// phiên bản, tham số, muối, băm.
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return false, ErrPasswordHashFormat
	}
	var version int
	if _, errScan := fmt.Sscanf(parts[2], "v=%d", &version); errScan != nil || version != argon2.Version {
		return false, ErrPasswordHashFormat
	}
	var (
		memory   uint32
		timeCost uint32
		threads  uint8
	)
	if _, errScan := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &timeCost, &threads); errScan != nil {
		return false, ErrPasswordHashFormat
	}
	// Chặn tham số phi lý trước khi cấp phát theo nó. Chuỗi băm vốn đến từ CSDL
	// của chính mình, nhưng một dòng bị sửa bậy không được phép biến một lần
	// đăng nhập thành lệnh xin cấp vài GiB bộ nhớ.
	if timeCost == 0 || threads == 0 || memory < 8*uint32(threads) || memory > 1<<20 {
		return false, ErrPasswordHashFormat
	}
	decode := base64.RawStdEncoding.DecodeString
	salt, errSalt := decode(parts[4])
	if errSalt != nil || len(salt) == 0 {
		return false, ErrPasswordHashFormat
	}
	want, errHash := decode(parts[5])
	if errHash != nil || len(want) == 0 {
		return false, ErrPasswordHashFormat
	}
	got := băm(password, salt, timeCost, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// hashMồi là một chuỗi băm argon2id THẬT, dựng một lần lúc nạp gói từ một mật
// khẩu ngẫu nhiên 32 byte mà không ai biết.
//
// VÌ SAO CẦN. Đường đăng nhập phải chạy ĐÚNG MỘT phép xác thực trên MỌI đường
// thất bại. Tên không tồn tại, hoặc tài khoản chỉ đăng nhập bằng Telegram, thì
// không có chuỗi băm nào để xác thực - và trả về sớm là một oracle THỜI GIAN:
// argon2id ở đây là m=64MiB, t=3, p=4, tức hàng chục mili giây, còn nhánh trả
// sớm gần như tức thì. Chênh lệch đó đo được qua mạng.
//
// Băm mồi dựng bằng CHÍNH HashPassword nên tham số luôn khớp: đổi argonMemory
// mà quên chỗ này là không thể xảy ra.
var hashMồi = func() string {
	thô := make([]byte, 32)
	if _, err := rand.Read(thô); err != nil {
		// Không có ngẫu nhiên thì không có gì an toàn để làm tiếp.
		panic("account: không sinh được mật khẩu mồi: " + err.Error())
	}
	h, err := HashPassword(base64.RawStdEncoding.EncodeToString(thô))
	if err != nil {
		panic("account: không dựng được băm mồi: " + err.Error())
	}
	return h
}()

// HashMoi trả chuỗi băm mồi. Đường đăng nhập dùng nó khi không có chuỗi băm
// thật, để phép xác thực vẫn chạy đúng một lần với đúng chi phí.
//
// Nó KHÔNG BAO GIỜ khớp: mật khẩu sinh nó là 32 byte ngẫu nhiên không lưu lại.
func HashMoi() string { return hashMồi }

// RecordLogin đóng dấu thời điểm của một lần đăng nhập thành công. Nó không đụng tới
// khoá, xem ClearFailedLogins.
func RecordLogin(db *store.DB, userID string) error {
	result, errExec := db.SQL().Exec(
		`UPDATE users SET last_login_at = ? WHERE id = ?`, store.Now(), userID)
	if errExec != nil {
		return fmt.Errorf("ghi nhận đăng nhập: %w", errExec)
	}
	return requireOneRow(result)
}

// ClearFailedLogins xoá bộ đếm sai sau khi mật khẩu đã khớp, và trả false khi tài khoản
// ĐANG bị khoá, tức lần đăng nhập ấy không được nhận.
//
// Hỏi và ghi trong một câu, sau khi băm xong. Băm xếp hàng qua vài chỗ nên một loạt lần
// đoán tới cùng lúc đều đọc tài khoản trước khi khoá được đặt; tin bản đọc ấy là lần đoán
// trúng vẫn vào được khi khoá đã có, và còn gỡ luôn khoá.
func ClearFailedLogins(db *store.DB, userID string) (bool, error) {
	result, err := db.SQL().Exec(
		`UPDATE users SET failed_logins = 0, locked_until = 0 WHERE id = ? AND locked_until <= ?`,
		userID, store.Now())
	if err != nil {
		return false, fmt.Errorf("xoá bộ đếm đăng nhập sai: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("đếm hàng đã xoá bộ đếm: %w", err)
	}
	return n == 1, nil
}

// RecordFailedLogin đếm một lần sai mật khẩu, và khoá tài khoản khi đủ số lần.
//
// Khi khoá, bộ đếm được đưa về 0 chứ không giữ nguyên. Giữ nguyên thì sau khi
// khoá hết hạn, lần sai kế tiếp lập tức chạm ngưỡng và khoá lại ngay: người
// quên mật khẩu sẽ bị khoá vĩnh viễn bằng những khoảng mười lăm phút nối nhau.
// Đưa về 0 là mở một cửa sổ đếm mới.
//
// Trả về mốc hết khoá, hoặc 0 khi lần này chưa khoá.
func RecordFailedLogin(db *store.DB, userID string, lockAfter int, lockForMs int64) (int64, error) {
	var lockedUntil int64
	errTx := db.Tx(func(tx *sql.Tx) error {
		var failed int
		var locked int64
		errRow := tx.QueryRow(`SELECT failed_logins, locked_until FROM users WHERE id = ?`, userID).Scan(&failed, &locked)
		if isNoRows(errRow) {
			return ErrNotFound
		}
		if errRow != nil {
			return fmt.Errorf("đọc số lần đăng nhập sai: %w", errRow)
		}
		// Lần sai này đọc tài khoản trước khi khoá được đặt: băm mật khẩu mất vài
		// chục mili giây, và một loạt lần sai cùng lúc thì lần chạm ngưỡng xong
		// trước. Ghi tiếp ở đây là gỡ mất chính cái khoá ấy.
		now := store.Now()
		if locked > now {
			lockedUntil = locked
			return nil
		}
		failed++
		if lockAfter > 0 && failed >= lockAfter {
			lockedUntil = now + lockForMs
			failed = 0
		}
		if _, errExec := tx.Exec(
			`UPDATE users SET failed_logins = ?, locked_until = ? WHERE id = ?`,
			failed, lockedUntil, userID); errExec != nil {
			return fmt.Errorf("ghi số lần đăng nhập sai: %w", errExec)
		}
		return nil
	})
	if errTx != nil {
		return 0, errTx
	}
	return lockedUntil, nil
}

// ClearLock mở khoá đăng nhập bằng tay.
//
// Trước khi có hàm này, locked_until chỉ được xoá bởi một lần đăng nhập THÀNH
// CÔNG, thứ mà người đang bị khoá không làm được. Khoá tự hết sau mười lăm
// phút, nhưng người vận hành không có cách nào rút ngắn cho một người đang cần.
func ClearLock(db *store.DB, userID string) error {
	result, errExec := db.SQL().Exec(
		`UPDATE users SET failed_logins = 0, locked_until = 0 WHERE id = ?`, userID)
	if errExec != nil {
		return fmt.Errorf("mở khoá đăng nhập: %w", errExec)
	}
	return requireOneRow(result)
}
