package plans

import (
	"database/sql"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestDongDaTatVanHienVaKhongChan: bấm "Tắt dòng này" trên trang key.
//
// Bản trước dùng chung một hàm gom nhóm cho cổng chặn và cho màn hình, nên dòng
// đã tắt biến khỏi trang và nút "Bật lại dòng" không còn chỗ nào để bấm (đo
// trên bản sao dữ liệu 2026-12-20). Ba điều phải cùng đúng: màn hình còn thấy
// dòng, dòng ấy không làm gói đọc ra "bị chặn", và cổng chặn vẫn bỏ qua nó.
func TestDongDaTatVanHienVaKhongChan(t *testing.T) {
	db := newTestDB(t)
	keyID := "k-tat"
	userID := seedKey(t, db, keyID)
	group, errAttach := Attach(db, AttachInput{
		KeyID: keyID, UserID: userID, QuotaMode: ModeRolling,
		Lines: []Line{
			{Dimension: DimensionToken, TotalAmount: amount(1000), WindowHours: 1},
			{Dimension: DimensionToken, TotalAmount: amount(0), WindowHours: 24},
		},
	})
	if errAttach != nil {
		t.Fatalf("gắn gói: %v", errAttach)
	}
	// Dòng trần 0 chặn cả gói; tắt nó thì gói phải phục vụ lại.
	var chặn string
	for _, m := range group.Members {
		if m.WindowHours == 24 {
			chặn = m.ID
		}
	}
	if errSet := SetStatus(db, chặn, StatusDisabled); errSet != nil {
		t.Fatalf("tắt dòng: %v", errSet)
	}
	now := store.Now()
	facts := KeyFacts{ID: keyID, Status: "active", ExpiresAt: -1}

	view, errView := BuildView(db, facts, now)
	if errView != nil {
		t.Fatalf("dựng view: %v", errView)
	}
	if len(view.Plans) != 1 || len(view.Plans[0].Lines) != 2 {
		t.Fatalf("màn hình phải còn 1 gói 2 dòng, được %+v", view.Plans)
	}
	var thấy bool
	for _, l := range view.Plans[0].Lines {
		if l.ID == chặn {
			thấy = true
			if l.Status != StatusDisabled || l.StatusLabel != PlanDisabled || l.Blocking {
				t.Fatalf("dòng đã tắt hiện sai: %+v", l)
			}
		}
	}
	if !thấy {
		t.Fatal("dòng đã tắt biến khỏi màn hình")
	}
	if view.Plans[0].State != PlanServing || view.State != StateActive {
		t.Fatalf("gói còn dòng hiệu lực phải đang dùng, được gói %q key %q", view.Plans[0].State, view.State)
	}
	// Đường danh sách đi cùng một phép.
	views, errViews := ReadViews(db, []KeyFacts{facts}, now)
	if errViews != nil {
		t.Fatalf("đọc view danh sách: %v", errViews)
	}
	if got := views[keyID]; len(got.Plans) != 1 || len(got.Plans[0].Lines) != 2 || got.State != StateActive {
		t.Fatalf("view danh sách lệch view trang key: %+v", got)
	}
	// Cổng chặn không thấy dòng đã tắt.
	chain, errChain := Chain(db, keyID)
	if errChain != nil {
		t.Fatalf("đọc chuỗi: %v", errChain)
	}
	if len(chain) != 1 || len(chain[0].Members) != 1 || chain[0].BlockingLine(now) != nil {
		t.Fatalf("cổng chặn phải còn đúng 1 dòng hiệu lực và không chặn, được %+v", chain)
	}

	// Tắt nốt dòng còn lại: gói vẫn hiện để bật lại, nhưng không phục vụ.
	for _, m := range group.Members {
		if m.ID != chặn {
			if errSet := SetStatus(db, m.ID, StatusDisabled); errSet != nil {
				t.Fatalf("tắt dòng thứ hai: %v", errSet)
			}
		}
	}
	view, errView = BuildView(db, facts, now)
	if errView != nil {
		t.Fatalf("dựng view lần hai: %v", errView)
	}
	if len(view.Plans) != 1 || view.Plans[0].State != PlanDisabled || view.ServingPlan != "" {
		t.Fatalf("gói tắt hết dòng phải còn trên màn hình với nhãn %q, được %+v", PlanDisabled, view.Plans)
	}
	if view.State != StateNoPackage {
		t.Fatalf("key chỉ còn gói đã tắt phải đọc %q như cổng chặn thấy, được %q", StateNoPackage, view.State)
	}
	if chain, _ = Chain(db, keyID); len(chain) != 0 {
		t.Fatalf("cổng chặn còn thấy %d nhóm sau khi tắt hết dòng", len(chain))
	}
}

// gieoGrant gắn một gói vào một key riêng rồi đặt trạng thái từng dòng, theo
// đúng thứ tự khai.
func gieoGrant(t *testing.T, db *store.DB, pkgID, keyID string, dòng []Line, trạngThái ...string) Group {
	t.Helper()
	userID := seedKey(t, db, keyID)
	group, err := Attach(db, AttachInput{
		KeyID: keyID, UserID: userID, PackageID: pkgID, QuotaMode: ModeLifetime,
		Lines: dòng, CreatedBy: "thu",
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, st := range trạngThái {
		if _, err := db.SQL().Exec(`UPDATE key_packages SET status = ? WHERE group_id = ? AND dimension = ?`,
			st, group.ID, dòng[i].Dimension); err != nil {
			t.Fatal(err)
		}
	}
	return group
}

// TestXoaGoiGiuGrantConDongDangPhucVu: người vận hành tắt một dòng của key rồi
// về sau xoá gói. Dòng đã tắt không canh lượt nào nên nhóm vẫn phục vụ, và bản
// trước coi nó là dòng chặn nên xoá luôn phần khách đã trả tiền.
func TestXoaGoiGiuGrantConDongDangPhucVu(t *testing.T) {
	db := newTestDB(t)
	pkg, err := CreatePackage(db, Package{Name: "hai dòng", Visible: true})
	if err != nil {
		t.Fatal(err)
	}
	group := gieoGrant(t, db, pkg.ID, "k1", []Line{
		{Dimension: DimensionToken, TotalAmount: amount(100)},
		{Dimension: DimensionCredit, TotalAmount: amount(1000)},
	}, StatusDisabled, StatusActive)

	sống, xám, err := GrantCounts(db, pkg.ID)
	if err != nil {
		t.Fatal(err)
	}
	if sống != 2 || xám != 0 {
		t.Errorf("hộp xoá báo %d dòng còn phục vụ, %d dòng mất ngay; muốn 2 và 0", sống, xám)
	}
	if err := MarkPurge(db, pkg.ID, 0); err != nil {
		t.Fatal(err)
	}
	chain, err := EligibleChain(db, "k1", store.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(chain) != 1 {
		t.Fatalf("xoá gói làm key mất phần còn dùng được: còn %d nhóm phục vụ, muốn 1", len(chain))
	}
	// Dòng còn lại cạn thì không dòng nào phục vụ nữa: nhóm và gói phải đi hết.
	if _, err := db.SQL().Exec(`UPDATE key_packages SET used_amount = total_amount WHERE group_id = ? AND status = 'active'`, group.ID); err != nil {
		t.Fatal(err)
	}
	if err := MarkStates(db, "k1", store.Now()); err != nil {
		t.Fatal(err)
	}
	if err := SweepPurgedForKey(db, "k1"); err != nil {
		t.Fatal(err)
	}
	if n := đếmDòngNhóm(t, db, group.ID); n != 0 {
		t.Errorf("dòng cuối đã cạn mà grant còn %d dòng", n)
	}
	if _, err := GetPackage(db, pkg.ID); err == nil {
		t.Error("grant cuối đã mất mà hàng gói còn")
	}
}

// TestXoaGoiDonGrantDaXamTuTruoc: grant đã xám TRƯỚC lúc bấm xoá phải mất ngay,
// đúng lời hộp xoá hứa. Bản trước chỉ đánh cờ cho dòng chưa xám mà câu xoá lại
// đòi cờ ấy, nên gói nằm mãi ở "đang chờ xoá".
func TestXoaGoiDonGrantDaXamTuTruoc(t *testing.T) {
	một := []Line{{Dimension: DimensionToken, TotalAmount: amount(100)}}
	hai := append(một, Line{Dimension: DimensionCredit, TotalAmount: amount(1000)})
	for _, ca := range []struct {
		tên       string
		dòng      []Line
		trạngThái []string
	}{
		{"đã cạn", một, []string{StatusExhausted}},
		{"đã hết hạn", một, []string{StatusExpired}},
		{"chủ key đã bỏ", một, []string{StatusRemoved}},
		{"đã tắt mọi dòng", hai, []string{StatusDisabled, StatusDisabled}},
		{"dòng chung cạn cạnh dòng còn chỗ", hai, []string{StatusExhausted, StatusActive}},
	} {
		t.Run(ca.tên, func(t *testing.T) {
			db := newTestDB(t)
			pkg, err := CreatePackage(db, Package{Name: "gói cũ", Visible: true})
			if err != nil {
				t.Fatal(err)
			}
			group := gieoGrant(t, db, pkg.ID, "k1", ca.dòng, ca.trạngThái...)
			sống, xám, err := GrantCounts(db, pkg.ID)
			if err != nil {
				t.Fatal(err)
			}
			if sống != 0 || xám != len(ca.dòng) {
				t.Errorf("hộp xoá báo %d dòng còn phục vụ, %d dòng mất ngay; muốn 0 và %d", sống, xám, len(ca.dòng))
			}
			if err := MarkPurge(db, pkg.ID, 0); err != nil {
				t.Fatal(err)
			}
			if n := đếmDòngNhóm(t, db, group.ID); n != 0 {
				t.Errorf("grant đã xám còn %d dòng sau khi xoá gói", n)
			}
			if _, err := GetPackage(db, pkg.ID); err == nil {
				t.Error("không còn grant nào mà hàng gói vẫn nằm ở đang chờ xoá")
			}
		})
	}
}

// TestGoiKetTuBanTruocDuocDonODinhKy: gói xoá bằng bản trước để lại dòng xám
// không mang cờ. Lượt quét định kỳ phải dọn được cả chúng.
func TestGoiKetTuBanTruocDuocDonODinhKy(t *testing.T) {
	db := newTestDB(t)
	pkg, err := CreatePackage(db, Package{Name: "gói kẹt", Visible: true})
	if err != nil {
		t.Fatal(err)
	}
	gieoGrant(t, db, pkg.ID, "k1", []Line{{Dimension: DimensionToken, TotalAmount: amount(100)}}, StatusExhausted)
	if _, err := db.SQL().Exec(`UPDATE packages SET retired_at = 1, purge_at = 1, visible = 0 WHERE id = ?`, pkg.ID); err != nil {
		t.Fatal(err)
	}
	n, err := SweepPurged(db)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("lượt quét dọn %d gói kẹt, muốn 1", n)
	}
}

// TestHaTranDongTheoKyKhongLamMatGoi: hạ trần của dòng theo kỳ xuống đúng bằng phần đã
// dùng thì kỳ này hết chỗ, còn kỳ sau vẫn mở. Xoá gói lúc ấy không được cắt grant.
func TestHaTranDongTheoKyKhongLamMatGoi(t *testing.T) {
	db := newTestDB(t)
	pkg, err := CreatePackage(db, Package{Name: "mỗi ngày", Visible: true})
	if err != nil {
		t.Fatal(err)
	}
	group, err := Attach(db, AttachInput{
		KeyID: "k1", UserID: seedKey(t, db, "k1"), PackageID: pkg.ID, QuotaMode: ModeRolling, CreatedBy: "thu",
		Lines: []Line{{Dimension: DimensionRequest, TotalAmount: amount(100), WindowHours: 24}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var id string
	if err := db.SQL().QueryRow(`SELECT id FROM key_packages WHERE group_id = ?`, group.ID).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := db.Tx(func(tx *sql.Tx) error { _, err := ConsumeTx(tx, id, 40); return err }); err != nil {
		t.Fatal(err)
	}
	if err := Replenish(db, id, -60, "admin"); err != nil {
		t.Fatal(err)
	}
	var trạngThái string
	if err := db.SQL().QueryRow(`SELECT status FROM key_packages WHERE id = ?`, id).Scan(&trạngThái); err != nil || trạngThái != StatusAwaitingRenewal {
		t.Fatalf("dòng theo kỳ hết chỗ mang trạng thái %q (%v), muốn chờ kỳ sau", trạngThái, err)
	}
	if err := MarkPurge(db, pkg.ID, 0); err != nil {
		t.Fatal(err)
	}
	if n := đếmDòngNhóm(t, db, group.ID); n != 1 {
		t.Errorf("xoá gói cắt mất grant còn mở ở kỳ sau: còn %d dòng", n)
	}
}
