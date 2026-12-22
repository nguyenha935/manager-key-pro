// Command mkpctl là công cụ dòng lệnh của Manager Key Pro: dựng tài khoản quản
// trị đầu tiên, tạo tài khoản và key, và xoay khoá mã hoá.
//
// KHOÁ MÃ HOÁ KHÔNG BAO GIỜ ĐI QUA THAM SỐ DÒNG LỆNH. Tham số nằm lại trong
// lịch sử vỏ lệnh và trong bảng tiến trình, nên khoá chỉ nhận qua biến môi
// trường, và lệnh nào cần khoá thì nhận TÊN biến chứ không nhận giá trị.
package main

import (
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/api"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "init-admin":
		err = initAdmin(os.Args[2:])
	case "create-user":
		err = createUser(os.Args[2:])
	case "create-key":
		err = createKey(os.Args[2:])
	case "rotate-secret":
		err = rotateSecret(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "mkpctl: %v\n", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `mkpctl — công cụ dòng lệnh Manager Key Pro

  mkpctl init-admin    --db <tệp> --username <tên> --password <mật khẩu>
  mkpctl create-user   --db <tệp> --username <tên> --password <mật khẩu> [--balance <micro-credit>]
  mkpctl create-key    --db <tệp> --secret-env <TÊN BIẾN> --user <mã> [--name <tên>]
  mkpctl rotate-secret --db <tệp> --old-secret-env <TÊN> --new-secret-env <TÊN> [--dry-run]

Khoá mã hoá chỉ nhận qua biến môi trường: --secret-env nhận TÊN biến, không
nhận giá trị.
`)
}

// openDB mở một tệp dữ liệu ĐÃ CÓ.
//
// Công cụ này dựng một lần rồi nằm trên máy, còn plugin thì cập nhật, nên hai bên
// có thể lệch bản. Lệch là dừng: mkpctl không bao giờ tự nâng bậc hay áp lược đồ
// của nó lên tệp plugin đang chạy, kể cả với một lệnh chỉ thử như --dry-run.
func openDB(path string) (*store.DB, error) {
	if path == "" {
		return nil, errors.New("thiếu --db")
	}
	db, err := store.OpenExisting(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, fmt.Errorf("không có tệp dữ liệu %s; lệnh init-admin mới tạo tệp mới", path)
	case errors.Is(err, store.ErrSchemaMismatch):
		return nil, fmt.Errorf("%w. Chưa có gì bị thay đổi. Dựng lại mkpctl từ đúng bản mã của plugin đang chạy rồi chạy lại", err)
	}
	return db, err
}

// openOrCreateDB dành cho init-admin, lệnh duy nhất được dựng tệp mới. Tệp rỗng
// cũng là tệp mới.
func openOrCreateDB(path string) (*store.DB, error) {
	if path == "" {
		return nil, errors.New("thiếu --db")
	}
	if info, err := os.Stat(path); errors.Is(err, os.ErrNotExist) || (err == nil && info.Size() == 0) {
		return store.Open(path)
	}
	return openDB(path)
}

// secretFromEnv đọc khoá mã hoá từ biến môi trường.
//
// Nhận ba cách viết vì ba cách đều đang tồn tại trong tệp cấu hình thật: 64 ký
// tự hex, base64 chuẩn, hoặc đúng 32 byte thô. Mọi cách đều phải ra ĐÚNG 32
// byte, vì AES-256 không có độ dài nào khác.
func secretFromEnv(name string) ([]byte, error) {
	if name == "" {
		return nil, errors.New("thiếu --secret-env")
	}
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return nil, fmt.Errorf("biến môi trường %s rỗng", name)
	}
	if decoded, errHex := hex.DecodeString(raw); errHex == nil && len(decoded) == 32 {
		return decoded, nil
	}
	if decoded, errB64 := base64.StdEncoding.DecodeString(raw); errB64 == nil && len(decoded) == 32 {
		return decoded, nil
	}
	if len(raw) == 32 {
		return []byte(raw), nil
	}
	return nil, fmt.Errorf("khoá trong %s không phải 32 byte (hex, base64 hoặc thô)", name)
}

func initAdmin(args []string) error {
	fs := flag.NewFlagSet("init-admin", flag.ExitOnError)
	dbPath := fs.String("db", "", "tệp dữ liệu")
	username := fs.String("username", "", "tên đăng nhập")
	password := fs.String("password", "", "mật khẩu")
	if errParse := fs.Parse(args); errParse != nil {
		return errParse
	}
	if *username == "" || *password == "" {
		return errors.New("thiếu --username hoặc --password")
	}
	db, errOpen := openOrCreateDB(*dbPath)
	if errOpen != nil {
		return errOpen
	}
	defer func() { _ = db.Close() }()

	// "Nếu chưa có" tính theo VAI TRÒ chứ không theo tên: mục đích của lệnh này
	// là bảo đảm hệ có người vào được, và một tài khoản quản trị tên khác vẫn
	// làm được việc đó.
	var admins int
	if errCount := db.SQL().QueryRow(
		`SELECT COUNT(*) FROM users WHERE role = ?`, account.RoleAdmin).Scan(&admins); errCount != nil {
		return fmt.Errorf("đếm tài khoản quản trị: %w", errCount)
	}
	if admins > 0 {
		fmt.Printf("đã có %d tài khoản quản trị, không tạo thêm\n", admins)
		return nil
	}
	hash, errHash := account.HashPassword(*password)
	if errHash != nil {
		return errHash
	}
	user, errCreate := account.Create(db, account.CreateUserInput{
		Username: *username, PasswordHash: hash, Role: account.RoleAdmin,
	})
	if errCreate != nil {
		return errCreate
	}
	fmt.Printf("đã tạo tài khoản quản trị %s (%s)\n", user.Username, user.ID)
	return nil
}

func createUser(args []string) error {
	fs := flag.NewFlagSet("create-user", flag.ExitOnError)
	dbPath := fs.String("db", "", "tệp dữ liệu")
	username := fs.String("username", "", "tên đăng nhập")
	password := fs.String("password", "", "mật khẩu")
	balance := fs.Int64("balance", 0, "số dư ban đầu, đơn vị micro-credit (1 credit = 1.000.000)")
	if errParse := fs.Parse(args); errParse != nil {
		return errParse
	}
	if *username == "" || *password == "" {
		return errors.New("thiếu --username hoặc --password")
	}
	db, errOpen := openDB(*dbPath)
	if errOpen != nil {
		return errOpen
	}
	defer func() { _ = db.Close() }()

	hash, errHash := account.HashPassword(*password)
	if errHash != nil {
		return errHash
	}
	user, errCreate := account.Create(db, account.CreateUserInput{
		Username: *username, PasswordHash: hash,
	})
	if errCreate != nil {
		return errCreate
	}
	if *balance != 0 {
		// Đồng đầu tiên cũng phải để lại một dòng sổ cái: bất biến "số dư bằng
		// tổng cột delta" không có ngoại lệ nào, kể cả lúc khởi tạo.
		if errAdjust := db.Tx(func(tx *sql.Tx) error {
			_, errBalance := account.AdjustBalance(tx, user.ID, *balance,
				account.ReasonAdjust, "mkpctl", "cli", "")
			return errBalance
		}); errAdjust != nil {
			return errAdjust
		}
	}
	fmt.Printf("đã tạo tài khoản %s (%s), số dư %d micro-credit\n",
		user.Username, user.ID, *balance)
	return nil
}

func createKey(args []string) error {
	fs := flag.NewFlagSet("create-key", flag.ExitOnError)
	dbPath := fs.String("db", "", "tệp dữ liệu")
	secretEnv := fs.String("secret-env", "", "TÊN biến môi trường chứa khoá mã hoá")
	userID := fs.String("user", "", "mã tài khoản chủ key")
	name := fs.String("name", "", "tên gợi nhớ của key")
	if errParse := fs.Parse(args); errParse != nil {
		return errParse
	}
	if *userID == "" {
		return errors.New("thiếu --user")
	}
	secret, errSecret := secretFromEnv(*secretEnv)
	if errSecret != nil {
		return errSecret
	}
	db, errOpen := openDB(*dbPath)
	if errOpen != nil {
		return errOpen
	}
	defer func() { _ = db.Close() }()

	if _, errUser := account.ByID(db, *userID); errUser != nil {
		return fmt.Errorf("chủ key %s: %w", *userID, errUser)
	}
	key, plaintext, errCreate := keys.Create(db, secret, keys.CreateInput{
		ID: api.NewKeyID(), UserID: *userID, Name: *name,
	})
	if errCreate != nil {
		return errCreate
	}
	// Chuỗi nguyên văn in ra ĐÚNG MỘT LẦN. Không đường nào đọc lại được nó nếu
	// không có khoá giải mã.
	// NÓI RÕ KEY NÀY CHƯA GẮN GÓI. Hai đường sinh key của sản phẩm đều đòi
	// gói trong cùng một giao dịch; đường này là đường thoát cho việc vận
	// hành, nên nó phải tự khai ra rằng key vừa tạo chưa gọi được gì.
	fmt.Printf("đã tạo key %s cho %s\n%s\n", key.ID, key.UserID, plaintext)
	fmt.Println("LƯU Ý: key này CHƯA có gói nào nên chưa gọi được gì. " +
		"Gắn gói cho nó ở trang quản trị trước khi đưa cho người dùng.")
	return nil
}
