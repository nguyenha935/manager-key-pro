package plans

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// DỌN GÓI CHỜ XOÁ THEO CẢ NHÓM. Bản trước xoá từng dòng đã xám, nên grant nhiều
// dòng mất đúng dòng đang chặn rồi phục vụ tiếp bằng các dòng còn lại.
func gieoNhómHaiDòng(t *testing.T, db *store.DB, phạmVi Line) (Package, Group) {
	t.Helper()
	userID := seedKey(t, db, "k1")
	pkg, err := CreatePackage(db, Package{Name: "hai dòng", Visible: true})
	if err != nil {
		t.Fatal(err)
	}
	tổng := int64(100)
	group, err := Attach(db, AttachInput{
		KeyID: "k1", UserID: userID, PackageID: pkg.ID, QuotaMode: ModeLifetime,
		Lines:     []Line{{Dimension: DimensionToken, TotalAmount: &tổng}, phạmVi},
		CreatedBy: "thu",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := MarkPurge(db, pkg.ID, 0); err != nil {
		t.Fatal(err)
	}
	return pkg, group
}

func đếmDòngNhóm(t *testing.T, db *store.DB, groupID string) int {
	t.Helper()
	var n int
	if err := db.SQL().QueryRow(`SELECT COUNT(*) FROM key_packages WHERE group_id = ?`, groupID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestDongChungCanThiDonCaNhom(t *testing.T) {
	db := newTestDB(t)
	riêng := int64(1_000_000)
	_, group := gieoNhómHaiDòng(t, db, Line{Dimension: DimensionCredit, TotalAmount: &riêng,
		ScopeModels: []string{"claude-opus-*"}})
	if _, err := db.SQL().Exec(`UPDATE key_packages SET used_amount = 100 WHERE group_id = ? AND scope_models = ''`, group.ID); err != nil {
		t.Fatal(err)
	}
	if err := MarkStates(db, "k1", store.Now()); err != nil {
		t.Fatal(err)
	}
	if err := SweepPurgedForKey(db, "k1"); err != nil {
		t.Fatal(err)
	}
	if n := đếmDòngNhóm(t, db, group.ID); n != 0 {
		t.Fatalf("dòng chung đã cạn mà nhóm còn %d dòng: dòng đang chặn mất, dòng kia phục vụ tiếp", n)
	}
}

func TestDongCoPhamViCanThiKhongDonNhom(t *testing.T) {
	db := newTestDB(t)
	riêng := int64(10)
	_, group := gieoNhómHaiDòng(t, db, Line{Dimension: DimensionCredit, TotalAmount: &riêng,
		ScopeModels: []string{"claude-opus-*"}})
	if _, err := db.SQL().Exec(`UPDATE key_packages SET used_amount = 10 WHERE group_id = ? AND scope_models <> ''`, group.ID); err != nil {
		t.Fatal(err)
	}
	if err := MarkStates(db, "k1", store.Now()); err != nil {
		t.Fatal(err)
	}
	if err := SweepPurgedForKey(db, "k1"); err != nil {
		t.Fatal(err)
	}
	if n := đếmDòngNhóm(t, db, group.ID); n != 2 {
		t.Fatalf("chỉ dòng opus cạn mà nhóm còn %d dòng, muốn giữ đủ 2: nhóm vẫn phục vụ model khác", n)
	}
}
