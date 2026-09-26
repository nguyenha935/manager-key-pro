package plans

import (
	"errors"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Bộ kiểm này canh ĐIỀU KIỆN BÁN, và hai phép kiểm đầu là hai bẫy NULL mà bản
// thiết kế đã ghi ra để tránh. Cả hai đều là lỗi lặng: không ai thấy lỗi, chỉ
// thấy gói không bán được hoặc bán quá số.

func gieoNgườiVàGói(t *testing.T, db *store.DB, p Package) (Package, string) {
	t.Helper()
	userID := seedKey(t, db, "k1")
	pkg, errPkg := CreatePackage(db, p)
	if errPkg != nil {
		t.Fatalf("tạo gói: %v", errPkg)
	}
	return pkg, userID
}

func gieoĐơn(t *testing.T, db *store.DB, id, userID, packageID, status string) {
	t.Helper()
	if _, err := db.SQL().Exec(`
		INSERT INTO orders (id, user_id, package_id, kind, price_credit, status, created_at)
		VALUES (?, ?, ?, 'new_key', 0, ?, ?)`,
		id, userID, packageID, status, store.Now()); err != nil {
		t.Fatalf("gieo đơn %s: %v", id, err)
	}
}

// TestGioiHanVoHanKhongChanAiCa là bẫy NULL thứ nhất: `bought < NULL` trả NULL
// tức falsy, nên một phép so trong SQL sẽ chặn SẠCH mọi gói vô hạn — đúng
// nhóm gói phổ biến nhất.
func TestGioiHanVoHanKhongChanAiCa(t *testing.T) {
	db := newTestDB(t)
	pkg, userID := gieoNgườiVàGói(t, db, Package{Name: "gói vô hạn", Visible: true})
	if pkg.MaxPerUser != nil || pkg.StockTotal != nil {
		t.Fatalf("gói mới phải có hai giới hạn NULL, đang là %v và %v",
			pkg.MaxPerUser, pkg.StockTotal)
	}
	gieoĐơn(t, db, "ord1", userID, pkg.ID, "paid")
	gieoĐơn(t, db, "ord2", userID, pkg.ID, "paid")
	if err := CanSell(db, pkg, userID, store.Now()); err != nil {
		t.Fatalf("gói vô hạn mà bị chặn ở lượt thứ ba: %v", err)
	}
}

// TestGioiHanBangKhongChanCaNguoiDauTien là bẫy NULL thứ hai: 0 phải nghĩa
// "ngừng bán", khác hẳn NULL nghĩa "vô hạn".
func TestGioiHanBangKhongChanCaNguoiDauTien(t *testing.T) {
	db := newTestDB(t)
	không := int64(0)
	pkg, userID := gieoNgườiVàGói(t, db, Package{
		Name: "gói không bán", Visible: true, MaxPerUser: &không})
	err := CanSell(db, pkg, userID, store.Now())
	if err == nil {
		t.Fatal("max_per_user = 0 mà người đầu tiên vẫn mua được")
	}
	if !errors.Is(err, ErrNotForSale) {
		t.Fatalf("lỗi %v không gói ErrNotForSale nên tuyến sẽ trả 500 thay vì 404", err)
	}
}

func TestHetLuotCuaNguoiNayKhongChanNguoiKhac(t *testing.T) {
	db := newTestDB(t)
	một := int64(1)
	pkg, userID := gieoNgườiVàGói(t, db, Package{
		Name: "gói một lượt", Visible: true, MaxPerUser: &một})
	gieoĐơn(t, db, "ord1", userID, pkg.ID, "paid")
	if err := CanSell(db, pkg, userID, store.Now()); err == nil {
		t.Fatal("người đã mua đủ lượt mà vẫn mua thêm được")
	}
	// Người khác phải mua được: hết lượt là chuyện của TỪNG người.
	if _, err := db.SQL().Exec(`
		INSERT INTO users (id, username, referral_code, created_at)
		VALUES ('u2', 'nguoi-khac', 'REF2', ?)`, store.Now()); err != nil {
		t.Fatalf("gieo người thứ hai: %v", err)
	}
	if err := CanSell(db, pkg, "u2", store.Now()); err != nil {
		t.Fatalf("người khác bị chặn oan vì lượt của người thứ nhất: %v", err)
	}
}

func TestHetSuatBanThiChanMoiNguoiVaGoiTuRoiQuay(t *testing.T) {
	db := newTestDB(t)
	một := int64(1)
	pkg, userID := gieoNgườiVàGói(t, db, Package{
		Name: "gói một suất", Visible: true, StockTotal: &một})
	gieoĐơn(t, db, "ord1", userID, pkg.ID, "paid")

	if err := CanSell(db, pkg, userID, store.Now()); err == nil {
		t.Fatal("gói hết suất mà vẫn bán được")
	}
	nghỉ, errRetire := RetireIfSoldOut(db, pkg.ID, store.Now())
	if errRetire != nil {
		t.Fatalf("kiểm điều kiện bán: %v", errRetire)
	}
	if !nghỉ {
		t.Fatal("gói hết suất phải tự rời quầy")
	}
	sau, _ := GetPackage(db, pkg.ID)
	if sau.RetiredAt == 0 || sau.Visible {
		t.Fatalf("gói vẫn trên quầy: retired_at=%d visible=%v", sau.RetiredAt, sau.Visible)
	}
}

// TestHoanTienNhaLaiSuat canh lý do KHÔNG có cột `sold`: hai cột đếm là hai
// nguồn sự thật cho cùng một con số, và cột đếm rò tồn kho khi hoàn tiền —
// tiền hoàn mà suất không nhả, người mua bị khoá oan vĩnh viễn.
func TestHoanTienNhaLaiSuat(t *testing.T) {
	db := newTestDB(t)
	một := int64(1)
	pkg, userID := gieoNgườiVàGói(t, db, Package{
		Name: "gói một suất", Visible: true, StockTotal: &một})
	gieoĐơn(t, db, "ord1", userID, pkg.ID, "paid")
	if err := CanSell(db, pkg, userID, store.Now()); err == nil {
		t.Fatal("gói hết suất mà vẫn bán được")
	}
	if _, err := db.SQL().Exec(
		`UPDATE orders SET status = 'refunded' WHERE id = 'ord1'`); err != nil {
		t.Fatalf("hoàn đơn: %v", err)
	}
	if err := CanSell(db, pkg, userID, store.Now()); err != nil {
		t.Fatalf("đơn đã hoàn mà suất không nhả lại: %v", err)
	}
}

func TestHetGioBanThiChan(t *testing.T) {
	db := newTestDB(t)
	now := store.Now()
	pkg, userID := gieoNgườiVàGói(t, db, Package{
		Name: "gói có hạn bán", Visible: true, SellUntil: now - 1000})
	if err := CanSell(db, pkg, userID, now); err == nil {
		t.Fatal("gói đã qua mốc bán mà vẫn bán được")
	}
	// Và trước mốc thì bán được. Tạo gói THẲNG chứ không gọi lại hàm gieo:
	// seedKey dựng một người dùng mang mã giới thiệu cố định, nên gọi hai lần
	// là vi phạm ràng buộc duy nhất.
	pkg2, errPkg2 := CreatePackage(db, Package{
		Name: "gói còn hạn bán", Visible: true, SellUntil: now + 3600_000})
	if errPkg2 != nil {
		t.Fatalf("tạo gói thứ hai: %v", errPkg2)
	}
	if err := CanSell(db, pkg2, userID, now); err != nil {
		t.Fatalf("gói còn trong hạn bán mà bị chặn: %v", err)
	}
}

func TestGoiDaNgungBanThiKhongBanDuocNua(t *testing.T) {
	db := newTestDB(t)
	pkg, userID := gieoNgườiVàGói(t, db, Package{Name: "gói sẽ ngừng", Visible: true})
	if err := RetirePackage(db, pkg.ID, store.Now()); err != nil {
		t.Fatalf("cho ngừng bán: %v", err)
	}
	sau, _ := GetPackage(db, pkg.ID)
	if err := CanSell(db, sau, userID, store.Now()); err == nil {
		t.Fatal("gói đã ngừng bán mà vẫn bán được")
	}
}
