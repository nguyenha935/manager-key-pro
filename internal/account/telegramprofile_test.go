package account

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Danh tính Telegram: trang quản lý và trang người dùng hiện @username thay
// cho một con số, và phải theo kịp khi người dùng đổi username.

func TestDanhTinhTelegramGhiDeBangBanMoiNhat(t *testing.T) {
	db := openDB(t)
	const id int64 = 900001
	if err := SaveTelegramProfile(db, TelegramProfile{TelegramID: id, Username: "@ten_cu", FirstName: "Bảo", LastName: "An"}); err != nil {
		t.Fatalf("ghi lần đầu: %v", err)
	}
	if err := SaveTelegramProfile(db, TelegramProfile{TelegramID: id, Username: "ten_moi", FirstName: "Bảo"}); err != nil {
		t.Fatalf("ghi đè: %v", err)
	}
	hồSơ, err := TelegramProfiles(db, []int64{id, 900002})
	if err != nil {
		t.Fatalf("đọc: %v", err)
	}
	p, có := hồSơ[id]
	if !có || p.Username != "ten_moi" || p.Name() != "Bảo" || p.CheckedAt == 0 {
		t.Fatalf("danh tính sau khi đổi username = %+v (thấy %v)", p, có)
	}
	if _, có := hồSơ[900002]; có {
		t.Fatal("mã chưa có hàng mà vẫn có trong kết quả")
	}
}

// TestDanhTinhCanSoatChiGomMaDangGan: người chỉ bấm Start mà không vào tài
// khoản nào thì không cần biết họ là ai; mã đang gắn mà chưa có danh tính,
// hay danh tính cũ, thì cần soát, cũ nhất trước.
func TestDanhTinhCanSoatChiGomMaDangGan(t *testing.T) {
	db := openDB(t)
	gắn := func(tên string, id int64) {
		mustCreate(t, db, CreateUserInput{Username: tên, TelegramID: &id})
	}
	gắn("chuaco", 910001)
	gắn("cu", 910002)
	gắn("moi", 910003)
	if err := SaveTelegramProfile(db, TelegramProfile{TelegramID: 910002, Username: "cu"}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().Exec(`UPDATE telegram_profiles SET checked_at = 1 WHERE telegram_id = 910002`); err != nil {
		t.Fatal(err)
	}
	if err := SaveTelegramProfile(db, TelegramProfile{TelegramID: 910003, Username: "moi"}); err != nil {
		t.Fatal(err)
	}
	// Người lạ: có danh tính nhưng không gắn với tài khoản nào.
	if err := TouchTelegramProfile(db, 910009); err != nil {
		t.Fatal(err)
	}

	ids, err := StaleTelegramIDs(db, store.Now()-60_000, 10)
	if err != nil {
		t.Fatalf("đọc mã cần soát: %v", err)
	}
	if len(ids) != 2 || ids[0] != 910001 || ids[1] != 910002 {
		t.Fatalf("mã cần soát = %v, muốn [910001 910002]", ids)
	}
}

// TestTimNguoiDungTheoTelegram: ô tìm ghi "telegram" thì phải tìm được theo
// @username, tên hiện và mã số Telegram.
func TestTimNguoiDungTheoTelegram(t *testing.T) {
	db := openDB(t)
	id := int64(920001)
	u := mustCreate(t, db, CreateUserInput{Username: "tg920001", TelegramID: &id})
	mustCreate(t, db, CreateUserInput{Username: "nguoikhac"})
	if err := SaveTelegramProfile(db, TelegramProfile{TelegramID: id, Username: "bao_an", FirstName: "Bảo", LastName: "An"}); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"@bao_an", "bao_an", "Bảo An", "920001"} {
		list, err := List(db, ListFilter{Q: q, Limit: 10})
		if err != nil {
			t.Fatalf("tìm %q: %v", q, err)
		}
		if len(list) != 1 || list[0].ID != u.ID {
			t.Errorf("tìm %q ra %d người, muốn đúng tg920001", q, len(list))
		}
	}
}
