package keys

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func dbThu(t *testing.T) *store.DB {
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
	for _, u := range []struct{ id, tên, mã string }{
		{"u_cu", "chu-cu", "ma-cu"}, {"u_moi", "chu-moi", "ma-moi"},
	} {
		if _, err = db.SQL().Exec(
			`INSERT INTO users (id, username, password_hash, referral_code, created_at)
			 VALUES (?, ?, 'x', ?, 1)`, u.id, u.tên, u.mã); err != nil {
			t.Fatalf("dựng người dùng %s: %v", u.id, err)
		}
	}
	return db
}

// TestDoiChuKeyCoTacDung là phép kiểm mà đợt này tồn tại vì nó.
//
// Hộp sửa key có ô chọn chủ sở hữu, gửi user_id lên, và báo "Đã lưu tên và chủ
// key" - nhưng câu UPDATE của bản trước KHÔNG có cột user_id. Người vận hành
// bấm lưu, thấy báo thành công, chủ key vẫn nguyên.
func TestDoiChuKeyCoTacDung(t *testing.T) {
	db := dbThu(t)
	bíMật := []byte("0123456789abcdef0123456789abcdef")
	key, _, err := Create(db, bíMật, CreateInput{
		ID: "k1", UserID: "u_cu", Name: "key thử", ExpiresAt: NeverExpires,
	})
	if err != nil {
		t.Fatalf("tạo key: %v", err)
	}

	if errUp := Update(db, key.ID, CreateInput{
		UserID: "u_moi", Name: "key thử", ExpiresAt: NeverExpires,
	}); errUp != nil {
		t.Fatalf("đổi chủ: %v", errUp)
	}
	sau, errĐọc := ByID(db, key.ID)
	if errĐọc != nil {
		t.Fatalf("đọc lại key: %v", errĐọc)
	}
	if sau.UserID != "u_moi" {
		t.Errorf("chủ key là %q, muốn %q: câu UPDATE vẫn bỏ qua user_id", sau.UserID, "u_moi")
	}
}

// TestChuKeyRongThiGiuNguyen: chuỗi rỗng là "giữ chủ hiện tại", không phải
// "xoá chủ". Có đường gọi chỉ sửa vài trường, và một cột NOT NULL bị ghi rỗng
// thì key mất chủ - không đường nào đọc lại được nó.
func TestChuKeyRongThiGiuNguyen(t *testing.T) {
	db := dbThu(t)
	bíMật := []byte("0123456789abcdef0123456789abcdef")
	key, _, err := Create(db, bíMật, CreateInput{
		ID: "k2", UserID: "u_cu", Name: "key thử", ExpiresAt: NeverExpires,
	})
	if err != nil {
		t.Fatalf("tạo key: %v", err)
	}
	if errUp := Update(db, key.ID, CreateInput{
		UserID: "  ", Name: "tên mới", ExpiresAt: NeverExpires,
	}); errUp != nil {
		t.Fatalf("sửa tên: %v", errUp)
	}
	sau, errĐọc := ByID(db, key.ID)
	if errĐọc != nil {
		t.Fatalf("đọc lại key: %v", errĐọc)
	}
	if sau.UserID != "u_cu" {
		t.Errorf("chủ key thành %q, muốn giữ %q", sau.UserID, "u_cu")
	}
	if sau.Name != "tên mới" {
		t.Errorf("tên key là %q, muốn %q", sau.Name, "tên mới")
	}
}
