package core

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func dbKhoáThử(t *testing.T) *store.DB {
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
	return db
}

// TestKhoaKhongDungDuocThiNoiLyDo canh cả ba ca khoá không dùng được.
//
// Ba ca này trước đây có ba số phận khác nhau: rỗng thì Parse trả lỗi và MỌI
// lượt gọi của khách nhận 503; rác thì một dòng log; lệch thì không ai biết.
// Nay cả ba cho ra cùng một thứ - một câu nói lý do, đi ra /health.
func TestKhoaKhongDungDuocThiNoiLyDo(t *testing.T) {
	// Khoá THÔ 32 byte: ParseSecret nhận cả dạng này, và keys.Create cũng
	// nhận đúng 32 byte - dùng chuỗi hex 64 ký tự ở đây là rơi vào chính cái
	// bẫy "hai phép giải khác nhau ở hai nơi" mà đọcKhoáMãHoá nói tới.
	hợpLệ := "0123456789abcdef0123456789abcdef"

	t.Run("khoá rỗng", func(t *testing.T) {
		secret, fault := đọcKhoáMãHoá(dbKhoáThử(t), "")
		if fault == "" {
			t.Fatal("khoá rỗng mà không nói gì")
		}
		if secret != nil {
			t.Errorf("khoá rỗng mà vẫn trả %d byte", len(secret))
		}
	})

	t.Run("khoá rác", func(t *testing.T) {
		// Đúng hình dạng lỗi ngày 2026-09-19: kịch bản vá ghi chữ rác 7 ký tự.
		_, fault := đọcKhoáMãHoá(dbKhoáThử(t), "+ moi +")
		if fault == "" {
			t.Fatal("khoá 7 ký tự mà không nói gì")
		}
	})

	t.Run("khoá lệch với dữ liệu", func(t *testing.T) {
		db := dbKhoáThử(t)
		user, err := account.Create(db, account.CreateUserInput{
			Username: "chu-key", PasswordHash: "x", Role: "user", Status: "active",
		})
		if err != nil {
			t.Fatalf("tạo người dùng: %v", err)
		}
		if _, _, errKey := keys.Create(db, []byte(hợpLệ),
			keys.CreateInput{ID: "k_thu", UserID: user.ID}); errKey != nil {
			t.Fatalf("tạo key: %v", errKey)
		}
		lệch := "fedcba9876543210fedcba9876543210"
		if _, fault := đọcKhoáMãHoá(db, lệch); fault == "" {
			t.Fatal("khoá đúng độ dài mà sai giá trị lại đi qua im lặng")
		}
		if _, fault := đọcKhoáMãHoá(db, hợpLệ); fault != "" {
			t.Fatalf("khoá đúng mà báo lỗi: %s", fault)
		}
	})

	t.Run("chưa có key nào thì không phải lỗi", func(t *testing.T) {
		if _, fault := đọcKhoáMãHoá(dbKhoáThử(t), hợpLệ); fault != "" {
			t.Fatalf("bản mới dựng mà báo lỗi: %s", fault)
		}
	})
}
