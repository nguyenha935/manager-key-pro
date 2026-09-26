package plans

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Bộ kiểm này canh VÒNG ĐỜI GÓI, một cơ chế chung cho mọi gói.
//
// Điểm phải giữ được, và nó là điểm dễ làm sai nhất: ẩn gói hay xoá gói KHÔNG
// được cắt ngay thứ khách đã trả tiền. Gói rời quầy, còn grant còn dùng được
// thì chạy tới khi cạn rồi mới tự mất.

func gieoGóiVàGrant(t *testing.T, db *store.DB, tên string, tổng int64) (Package, Group, string) {
	t.Helper()
	userID := seedKey(t, db, "k1")
	pkg, errPkg := CreatePackage(db, Package{Name: tên, Visible: true})
	if errPkg != nil {
		t.Fatalf("tạo gói: %v", errPkg)
	}
	group, errAttach := Attach(db, AttachInput{
		KeyID: "k1", UserID: userID, PackageID: pkg.ID, QuotaMode: ModeLifetime,
		Lines:     []Line{{Dimension: DimensionToken, TotalAmount: &tổng}},
		CreatedBy: "thu",
	})
	if errAttach != nil {
		t.Fatalf("gắn gói: %v", errAttach)
	}
	return pkg, group, userID
}

func TestSuaGoiSinhGoiMoiVaChoGoiCuNghiBan(t *testing.T) {
	db := newTestDB(t)
	cũ, errCũ := CreatePackage(db, Package{Name: "gói cũ", PriceCredit: 1000, Visible: true})
	if errCũ != nil {
		t.Fatalf("tạo gói: %v", errCũ)
	}
	tổng := int64(500)
	if err := ReplaceWindows(db, cũ.ID, []Window{
		{PackageID: cũ.ID, Dimension: DimensionToken, TotalAmount: &tổng}}); err != nil {
		t.Fatalf("dòng hạn mức gói cũ: %v", err)
	}

	tổngMới := int64(900)
	mới, errMới := ReplacePackage(db, cũ.ID,
		Package{Name: "gói mới", PriceCredit: 2000, Visible: true},
		[]Window{{Dimension: DimensionToken, TotalAmount: &tổngMới}},
		[]Credential{credThử("codex", 10)})
	if errMới != nil {
		t.Fatalf("sửa gói: %v", errMới)
	}

	if mới.ID == cũ.ID {
		t.Fatal("sửa gói phải sinh một gói MỚI, không ghi lại gói cũ")
	}
	if mới.ReplacesID != cũ.ID {
		t.Fatalf("gói mới trỏ về %q, muốn %q", mới.ReplacesID, cũ.ID)
	}
	if mới.RetiredAt != 0 || !mới.Visible {
		t.Fatalf("gói mới phải đang bán: retired_at=%d visible=%v", mới.RetiredAt, mới.Visible)
	}

	đọcCũ, errĐọc := GetPackage(db, cũ.ID)
	if errĐọc != nil {
		t.Fatalf("gói cũ phải còn tồn tại để grant của nó đọc được nội dung: %v", errĐọc)
	}
	if đọcCũ.RetiredAt == 0 {
		t.Fatal("gói cũ phải nghỉ bán")
	}
	if đọcCũ.Visible {
		t.Fatal("gói cũ phải rời quầy")
	}
	// NỘI DUNG gói cũ KHÔNG được đổi: đó là toàn bộ lý do "sửa là tạo mới".
	if đọcCũ.Name != "gói cũ" || đọcCũ.PriceCredit != 1000 {
		t.Fatalf("nội dung gói cũ bị đổi: %q giá %d", đọcCũ.Name, đọcCũ.PriceCredit)
	}
	dòngCũ, _ := ListWindows(db, cũ.ID)
	if len(dòngCũ) != 1 || dòngCũ[0].TotalAmount == nil || *dòngCũ[0].TotalAmount != 500 {
		t.Fatalf("dòng hạn mức gói cũ bị đụng: %+v", dòngCũ)
	}
	// Và gói mới mang trọn nội dung mới.
	dòngMới, _ := ListWindows(db, mới.ID)
	if len(dòngMới) != 1 || *dòngMới[0].TotalAmount != 900 {
		t.Fatalf("gói mới thiếu dòng hạn mức của nó: %+v", dòngMới)
	}
	credMới, _ := ListCredentials(db, mới.ID)
	if len(credMới) != 1 {
		t.Fatalf("gói mới thiếu tập credential: %+v", credMới)
	}
}

func TestAdminXoaMaGrantConDungDuocThiHangGoiChuaMat(t *testing.T) {
	db := newTestDB(t)
	pkg, group, _ := gieoGóiVàGrant(t, db, "gói còn hạn", 1000)

	if err := MarkPurge(db, pkg.ID, 0); err != nil {
		t.Fatalf("đánh dấu xoá: %v", err)
	}
	if _, errGet := GetPackage(db, pkg.ID); errGet != nil {
		t.Fatalf("hàng gói phải sống tới khi grant cuối chết: %v", errGet)
	}
	// Grant phải được đánh dấu tự xoá khi cạn, và KHÔNG bị cắt hạn mức.
	var tựXoá int
	var status string
	if err := db.SQL().QueryRow(
		`SELECT purge_on_exhaust, status FROM key_packages WHERE group_id = ?`,
		group.ID).Scan(&tựXoá, &status); err != nil {
		t.Fatalf("đọc grant: %v", err)
	}
	if tựXoá != 1 {
		t.Fatal("grant còn dùng được phải được đánh dấu tự xoá khi cạn")
	}
	if status != "active" {
		t.Fatalf("grant ở trạng thái %q, muốn active: xoá gói không được cắt thứ khách đã trả tiền", status)
	}
}

func TestGrantCanSauKhiAdminXoaThiTuMatKeoCaHangGoi(t *testing.T) {
	db := newTestDB(t)
	pkg, group, _ := gieoGóiVàGrant(t, db, "gói sẽ cạn", 100)

	if err := MarkPurge(db, pkg.ID, 0); err != nil {
		t.Fatalf("đánh dấu xoá: %v", err)
	}
	// Dùng cạn hạn mức, rồi để MarkStates đóng dấu và kích lượt quét.
	if _, err := db.SQL().Exec(
		`UPDATE key_packages SET used_amount = 100 WHERE group_id = ?`, group.ID); err != nil {
		t.Fatalf("dùng cạn: %v", err)
	}
	// Đúng thứ tự của bản chạy: MarkStates đóng dấu trong giao dịch tiền, rồi
	// lượt quét chạy SAU giao dịch đó trong giao dịch riêng. Hai bước, vì một
	// lỗi của lượt quét không được phép làm hỏng phép chốt tiền.
	if err := MarkStates(db, "k1", store.Now()); err != nil {
		t.Fatalf("tính lại trạng thái: %v", err)
	}
	if err := SweepPurgedForKey(db, "k1"); err != nil {
		t.Fatalf("quét gói chờ xoá: %v", err)
	}

	var còn int
	if err := db.SQL().QueryRow(
		`SELECT COUNT(*) FROM key_packages WHERE group_id = ?`, group.ID).Scan(&còn); err != nil {
		t.Fatalf("đếm grant: %v", err)
	}
	if còn != 0 {
		t.Fatal("grant đã cạn của một gói đang chờ xoá phải tự mất")
	}
	if _, errGet := GetPackage(db, pkg.ID); errGet == nil {
		t.Fatal("hàng gói phải mất theo, vì nó là thứ mất CUỐI CÙNG")
	}
}

func TestKhongXoaGrantDangGiuCho(t *testing.T) {
	db := newTestDB(t)
	pkg, group, userID := gieoGóiVàGrant(t, db, "gói đang giữ chỗ", 100)

	var grantID string
	if err := db.SQL().QueryRow(
		`SELECT id FROM key_packages WHERE group_id = ?`, group.ID).Scan(&grantID); err != nil {
		t.Fatalf("đọc mã grant: %v", err)
	}
	// Một lượt đang bay: hàng giữ chỗ còn mở, và một dòng giữ chỗ trỏ vào grant.
	// holds có khoá ngoại tới requests nên phải có hàng request trước.
	if _, err := db.SQL().Exec(`
		INSERT INTO requests (request_id, key_id, user_id, started_at)
		VALUES ('r-bay', 'k1', ?, ?)`, userID, store.Now()); err != nil {
		t.Fatalf("gieo hàng request: %v", err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO holds (request_id, key_id, user_id, model, source, group_id,
			wallet_micro, status, created_at)
		VALUES ('r-bay', 'k1', ?, 'm', 'key_quota', ?, 0, 'open', ?)`,
		userID, group.ID, store.Now()); err != nil {
		t.Fatalf("gieo hàng giữ chỗ: %v", err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO hold_lines (request_id, key_package_id, dimension, amount)
		VALUES ('r-bay', ?, 'token', 10)`, grantID); err != nil {
		t.Fatalf("gieo dòng giữ chỗ: %v", err)
	}

	if err := MarkPurge(db, pkg.ID, 0); err != nil {
		t.Fatalf("đánh dấu xoá: %v", err)
	}
	if _, err := db.SQL().Exec(
		`UPDATE key_packages SET used_amount = 100 WHERE id = ?`, grantID); err != nil {
		t.Fatalf("dùng cạn: %v", err)
	}
	if err := MarkStates(db, "k1", store.Now()); err != nil {
		t.Fatalf("tính lại trạng thái: %v", err)
	}
	if err := SweepPurgedForKey(db, "k1"); err != nil {
		t.Fatalf("quét gói chờ xoá: %v", err)
	}

	// Grant PHẢI còn: hold_lines có ON DELETE CASCADE tới key_packages, nên xoá
	// grant lúc này sẽ cuốn theo dòng giữ chỗ và phép hoàn hạn mức của lượt
	// đang bay mất đích để hoàn về.
	var còn int
	if err := db.SQL().QueryRow(
		`SELECT COUNT(*) FROM key_packages WHERE id = ?`, grantID).Scan(&còn); err != nil {
		t.Fatalf("đếm grant: %v", err)
	}
	if còn != 1 {
		t.Fatal("không được xoá grant đang giữ chỗ cho một lượt đang bay")
	}
	var dòng int
	if err := db.SQL().QueryRow(
		`SELECT COUNT(*) FROM hold_lines WHERE request_id = 'r-bay'`).Scan(&dòng); err != nil {
		t.Fatalf("đếm dòng giữ chỗ: %v", err)
	}
	if dòng != 1 {
		t.Fatal("dòng giữ chỗ bị cuốn theo, tức phép hoàn hạn mức đã mất đích")
	}
}

func TestQuetDinhKyDonGoiChoXoaKhongConGrant(t *testing.T) {
	db := newTestDB(t)
	pkg, group, _ := gieoGóiVàGrant(t, db, "gói mồ côi", 100)
	// Gỡ grant bằng tay, mô phỏng ca không key nào kích MarkStates nữa.
	if _, err := db.SQL().Exec(
		`DELETE FROM key_packages WHERE group_id = ?`, group.ID); err != nil {
		t.Fatalf("gỡ grant: %v", err)
	}
	if _, err := db.SQL().Exec(
		`UPDATE packages SET purge_at = ?, visible = 0 WHERE id = ?`,
		store.Now(), pkg.ID); err != nil {
		t.Fatalf("đánh dấu chờ xoá: %v", err)
	}

	mất, errSweep := SweepPurged(db, store.Now())
	if errSweep != nil {
		t.Fatalf("quét: %v", errSweep)
	}
	if mất != 1 {
		t.Fatalf("lượt quét báo xoá %d gói, muốn 1", mất)
	}
	if _, errGet := GetPackage(db, pkg.ID); errGet == nil {
		t.Fatal("gói chờ xoá không còn grant nào phải mất ở lượt quét định kỳ")
	}
}

// TestGoiPresetSaiBiTuChoiNgayLucTao canh một lỗ đã đo được hậu quả: preset
// của gói không được canh, nên một gói khai binding_mode "mixed" thì MỌI lượt
// mua nó trả 500 ở bước sinh key, sau khi đã trừ tiền, và người mua chỉ thấy
// "hệ thống đang trục trặc".
func TestGoiPresetSaiBiTuChoiNgayLucTao(t *testing.T) {
	db := newTestDB(t)
	ca := []struct {
		tên string
		gói Package
	}{
		{"chế độ log lạ", Package{Name: "a", LogMode: "che-do-la"}},
		{"cách gán credential lạ", Package{Name: "b", BindingMode: "mixed"}},
		{"chiến lược lạ", Package{Name: "c", BindingMode: "plugin", BindingStrategy: "ngau-nhien"}},
	}
	for _, c := range ca {
		t.Run(c.tên, func(t *testing.T) {
			if _, err := CreatePackage(db, c.gói); err == nil {
				t.Error("gói mang preset lạ mà vẫn tạo được")
			}
		})
	}
	// Và preset hợp lệ vẫn phải qua, kể cả rỗng (gói không có ý kiến).
	for _, gói := range []Package{
		{Name: "d"},
		{Name: "e", LogMode: "full", BindingMode: "plugin", BindingStrategy: "round-robin"},
	} {
		if _, err := CreatePackage(db, gói); err != nil {
			t.Errorf("gói %q mang preset hợp lệ mà bị chặn: %v", gói.Name, err)
		}
	}
}
