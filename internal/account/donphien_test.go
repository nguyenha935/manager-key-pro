package account

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestDonPhienHetHanChiXoaPhienHetHan canh HÀNH VI của hàm dọn.
//
// Trước bản này hàm không có người gọi nào, nên nó cũng chưa từng có phép kiểm:
// bảng sessions phình vô hạn, một hàng mỗi lần đăng nhập, không bao giờ bị xoá
// kể cả sau expires_at.
func TestDonPhienHetHanChiXoaPhienHetHan(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	defer func() {
		if errClose := db.Close(); errClose != nil {
			t.Errorf("đóng cơ sở dữ liệu: %v", errClose)
		}
	}()
	if _, err = db.SQL().Exec(
		`INSERT INTO users (id, username, password_hash, referral_code, created_at)
		 VALUES ('u1', 'nguoidung', 'x', 'ma', 1)`); err != nil {
		t.Fatalf("dựng người dùng: %v", err)
	}
	nay := store.Now()
	for _, p := range []struct {
		token string
		hết   int64
	}{
		{"con-song", nay + 3600000},
		{"het-han-1", nay - 1000},
		{"het-han-2", nay - 86400000},
	} {
		if _, err = db.SQL().Exec(
			`INSERT INTO sessions (token_hash, user_id, created_at, expires_at)
			 VALUES (?, 'u1', 1, ?)`, p.token, p.hết); err != nil {
			t.Fatalf("dựng phiên %s: %v", p.token, err)
		}
	}

	n, errDọn := DeleteExpiredSessions(db)
	if errDọn != nil {
		t.Fatalf("dọn phiên: %v", errDọn)
	}
	if n != 2 {
		t.Errorf("dọn %d phiên, muốn 2", n)
	}
	var còn int
	if errĐếm := db.SQL().QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&còn); errĐếm != nil {
		t.Fatalf("đếm phiên còn lại: %v", errĐếm)
	}
	if còn != 1 {
		t.Errorf("còn %d phiên, muốn 1 phiên chưa hết hạn", còn)
	}
}
