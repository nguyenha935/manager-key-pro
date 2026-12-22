package portal

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Bộ kiểm này canh BẤT BIẾN của đường đăng nhập:
//
//	mọi đường thất bại chạy ĐÚNG MỘT phép xác thực argon2id, và trả về CÙNG
//	một status với CÙNG một thân; locked_until KHÔNG BAO GIỜ xuất hiện trên
//	một câu trả lời thất bại.
//
// "Đúng một" là cả hai chiều: không nhánh nào chạy 0 phép - trả sớm mà không
// băm là oracle THỜI GIAN vì argon2id ở đây là m=64MiB, t=3, p=4 - và không
// nhánh nào chạy 2 phép.
//
// KHÔNG đo đồng hồ: phép đo ấy bất ổn định trong CI. Thay bằng bộ đếm tiêm qua
// biến xácThựcMậtKhẩu.

func dựngServer(t *testing.T) (*Server, *store.DB) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	t.Cleanup(func() {
		if errClose := db.Close(); errClose != nil {
			t.Errorf("đóng cơ sở dữ liệu: %v", errClose)
		}
	})
	return &Server{db: db, secret: []byte("0123456789abcdef0123456789abcdef")}, db
}

// gọiĐăngNhập gửi một lần đăng nhập và trả status, thân đã giải, và số lần
// phép xác thực được gọi.
func gọiĐăngNhập(t *testing.T, s *Server, tên, mậtKhẩu string) (int, map[string]any, int64) {
	t.Helper()
	var đếm int64
	gốc := xácThựcMậtKhẩu
	xácThựcMậtKhẩu = func(hash, password string) (bool, error) {
		atomic.AddInt64(&đếm, 1)
		return gốc(hash, password)
	}
	t.Cleanup(func() { xácThựcMậtKhẩu = gốc })

	thân := strings.NewReader(`{"username":"` + tên + `","password":"` + mậtKhẩu + `"}`)
	req := httptest.NewRequest(http.MethodPost, "/auth/login", thân)
	rec := httptest.NewRecorder()
	s.authLogin(rec, req)

	var ra map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &ra); err != nil {
		t.Fatalf("giải thân trả lời %q: %v", rec.Body.String(), err)
	}
	return rec.Code, ra, atomic.LoadInt64(&đếm)
}

func dựngUser(t *testing.T, db *store.DB, tên, mậtKhẩu string) account.User {
	t.Helper()
	băm, errBăm := account.HashPassword(mậtKhẩu)
	if errBăm != nil {
		t.Fatalf("băm mật khẩu: %v", errBăm)
	}
	u, err := account.Create(db, account.CreateUserInput{
		Username: tên, PasswordHash: băm, Status: string(account.StatusActive),
	})
	if err != nil {
		t.Fatalf("dựng người dùng %s: %v", tên, err)
	}
	return u
}

// TestMoiDuongThatBaiGiongNhau: bốn nhánh thất bại phải cho cùng một câu trả
// lời, và mỗi nhánh chạy đúng một phép xác thực.
func TestMoiDuongThatBaiGiongNhau(t *testing.T) {
	s, db := dựngServer(t)
	dựngUser(t, db, "cóthật", "matkhaurat-dai")

	// Tài khoản chỉ đăng nhập bằng Telegram: có hàng, không có chuỗi băm.
	if _, err := db.SQL().Exec(
		`INSERT INTO users (id, username, password_hash, telegram_id, referral_code, status, created_at)
		 VALUES ('u_tele', 'chitele', '', 42, 'ma-tele', 'active', 1)`); err != nil {
		t.Fatalf("dựng tài khoản Telegram: %v", err)
	}

	loại := []struct {
		tên     string
		user    string
		mậtKhẩu string
	}{
		{"tên không tồn tại", "khongco", "matkhaugi-cung-duoc"},
		{"chỉ đăng nhập Telegram", "chitele", "matkhaugi-cung-duoc"},
		{"sai mật khẩu", "cóthật", "matkhausai-dai"},
	}
	var status0 int
	var thân0 string
	for i, ca := range loại {
		status, thân, đếm := gọiĐăngNhập(t, s, ca.user, ca.mậtKhẩu)
		if đếm != 1 {
			t.Errorf("%s: gọi phép xác thực %d lần, muốn ĐÚNG 1", ca.tên, đếm)
		}
		if _, có := thân["locked_until"]; có {
			t.Errorf("%s: thân thất bại mang locked_until", ca.tên)
		}
		raw, errMã := json.Marshal(thân)
		if errMã != nil {
			t.Fatalf("%s: mã lại thân: %v", ca.tên, errMã)
		}
		if i == 0 {
			status0, thân0 = status, string(raw)
			continue
		}
		if status != status0 {
			t.Errorf("%s: status %d, nhánh đầu %d", ca.tên, status, status0)
		}
		if string(raw) != thân0 {
			t.Errorf("%s: thân %s, nhánh đầu %s", ca.tên, raw, thân0)
		}
	}
	if status0 != http.StatusUnauthorized {
		t.Errorf("status của đường thất bại là %d, muốn 401", status0)
	}
}

// TestKhoaVaSaiMatKhauVanLaThatBaiThuong: đang bị khoá + mật khẩu SAI phải cho
// đúng câu trả lời thất bại đồng nhất - không 429, không locked_until, và vẫn
// chạy đúng một phép xác thực.
func TestKhoaVaSaiMatKhauVanLaThatBaiThuong(t *testing.T) {
	s, db := dựngServer(t)
	u := dựngUser(t, db, "bikhoa", "matkhaurat-dai")
	if _, err := db.SQL().Exec(
		`UPDATE users SET locked_until = ? WHERE id = ?`, store.Now()+3600000, u.ID); err != nil {
		t.Fatalf("khoá tài khoản: %v", err)
	}

	status, thân, đếm := gọiĐăngNhập(t, s, "bikhoa", "matkhausai-dai")
	if đếm != 1 {
		t.Errorf("gọi phép xác thực %d lần, muốn ĐÚNG 1", đếm)
	}
	if status != http.StatusUnauthorized {
		t.Errorf("status %d, muốn 401: nhánh khoá vẫn là oracle", status)
	}
	if _, có := thân["locked_until"]; có {
		t.Error("thân thất bại mang locked_until")
	}
}

// TestDangKhoaThiMatKhauDungCungNhuSai: đang bị khoá mà mật khẩu đúng nhận câu trả
// lời khác thì khoá không ngăn được dò: thử tiếp trong lúc khoá, thấy câu trả lời đổi
// là biết đã trúng. Người bị khoá vẫn biết vì sao, vì câu chung nhắc tới khoá.
func TestDangKhoaThiMatKhauDungCungNhuSai(t *testing.T) {
	s, db := dựngServer(t)
	u := dựngUser(t, db, "bikhoa2", "matkhaurat-dai")
	if _, err := db.SQL().Exec(
		`UPDATE users SET locked_until = ? WHERE id = ?`, store.Now()+3600000, u.ID); err != nil {
		t.Fatalf("khoá tài khoản: %v", err)
	}
	mãSai, thânSai, _ := gọiĐăngNhập(t, s, "bikhoa2", "matkhausai-dai")
	mãĐúng, thânĐúng, đếm := gọiĐăngNhập(t, s, "bikhoa2", "matkhaurat-dai")
	mãLạ, thânLạ, _ := gọiĐăngNhập(t, s, "khongco", "matkhaurat-dai")
	if đếm != 1 {
		t.Errorf("gọi phép xác thực %d lần, muốn ĐÚNG 1", đếm)
	}
	if mãĐúng != http.StatusUnauthorized || mãSai != mãĐúng || mãLạ != mãĐúng ||
		!reflect.DeepEqual(thânSai, thânĐúng) || !reflect.DeepEqual(thânLạ, thânĐúng) {
		t.Errorf("phân biệt được khi đang khoá: sai %d %v, đúng %d %v, tên lạ %d %v",
			mãSai, thânSai, mãĐúng, thânĐúng, mãLạ, thânLạ)
	}
	if câu, _ := thânĐúng["error"].(string); !strings.Contains(câu, "tạm khoá 15 phút") {
		t.Errorf("câu trả lời không nhắc gì tới khoá: %q", câu)
	}
	// Hết khoá thì mật khẩu đúng vào được.
	if err := account.ClearLock(db, u.ID); err != nil {
		t.Fatal(err)
	}
	if mã, _, _ := gọiĐăngNhập(t, s, "bikhoa2", "matkhaurat-dai"); mã != http.StatusOK {
		t.Errorf("hết khoá mà mật khẩu đúng trả %d", mã)
	}
}

// TestDoanTrungTrongLoatCungLuc: khoá được đặt TRONG LÚC lần đoán trúng còn đang băm. Lần
// ấy đọc tài khoản trước khi có khoá, nên phải hỏi lại sau khi băm: không vào được, không
// gỡ khoá, và câu trả lời y hệt lần sai. Cả tài khoản chưa duyệt cũng vậy.
func TestDoanTrungTrongLoatCungLuc(t *testing.T) {
	s, db := dựngServer(t)
	for _, trạngThái := range []string{string(account.StatusActive), string(account.StatusPending)} {
		tên := "bi-do-" + trạngThái
		u := dựngUser(t, db, tên, "matkhaurat-dai")
		if _, err := db.SQL().Exec(`UPDATE users SET status = ? WHERE id = ?`, trạngThái, u.ID); err != nil {
			t.Fatal(err)
		}
		_, thânSai, _ := gọiĐăngNhập(t, s, "khongco", "x")
		mốc := store.Now() + 3600000
		gốc := xácThựcMậtKhẩu
		xácThựcMậtKhẩu = func(hash, password string) (bool, error) {
			if _, err := db.SQL().Exec(`UPDATE users SET locked_until = ? WHERE id = ?`, mốc, u.ID); err != nil {
				t.Error(err)
			}
			return gốc(hash, password)
		}
		mã, thân, _ := gọiĐăngNhập(t, s, tên, "matkhaurat-dai")
		xácThựcMậtKhẩu = gốc
		sau, err := account.ByID(db, u.ID)
		if err != nil {
			t.Fatal(err)
		}
		if mã != http.StatusUnauthorized || !reflect.DeepEqual(thân, thânSai) || sau.LockedUntil != mốc || sau.FailedLogins != 0 {
			t.Errorf("%s: đoán trúng lúc vừa khoá trả %d %v, khoá còn %d; muốn như lần sai và khoá còn %d",
				trạngThái, mã, thân, sau.LockedUntil, mốc)
		}
	}
}

// TestSaiMatKhauKhongLamKhoaLoRaTen: lần sai vừa chạm ngưỡng khoá KHÔNG được
// để locked_until lọt vào thân. Tên không tồn tại chưa bao giờ chạm bộ đếm,
// nên sự có mặt của trường ấy tự nó nói tên này có thật.
func TestSaiMatKhauKhongLamKhoaLoRaTen(t *testing.T) {
	s, db := dựngServer(t)
	dựngUser(t, db, "sapkhoa", "matkhaurat-dai")
	if _, err := db.SQL().Exec(
		`INSERT INTO settings (key, value) VALUES (?, '1')`, settingLoginLockAfter); err != nil {
		t.Fatalf("đặt ngưỡng khoá: %v", err)
	}
	status, thân, _ := gọiĐăngNhập(t, s, "sapkhoa", "matkhausai-dai")
	if status != http.StatusUnauthorized {
		t.Errorf("status %d, muốn 401", status)
	}
	if _, có := thân["locked_until"]; có {
		t.Error("lần sai chạm ngưỡng khoá vẫn để locked_until lọt vào thân")
	}
	// Và bộ đếm phải thật sự khoá tài khoản.
	u, err := account.ByUsername(db, "sapkhoa")
	if err != nil {
		t.Fatalf("đọc lại tài khoản: %v", err)
	}
	if !u.IsLocked(store.Now()) {
		t.Error("chạm ngưỡng mà tài khoản không bị khoá: bộ đếm sai đã mất")
	}
}
