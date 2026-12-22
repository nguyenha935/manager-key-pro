package pricing

import "testing"

// TestHeSoTenHoCuVanNhanVaoNguonRieng: bản trước gọi mọi nguồn embedding tự thêm
// là "mkp-embed"; nay mỗi nguồn một tên "mkp-embed-<mã>". Hệ số đặt cho tên cũ
// vẫn hiện là đang áp, nên nó phải thật sự được nhân.
func TestHeSoTenHoCuVanNhanVaoNguonRieng(t *testing.T) {
	db := newDB(t)
	for _, ten := range []string{"mkp-embed", "mkp-rerank", "mkp-live", "mkp-systemone"} {
		if err := SetMultiplier(db, ScopeProvider, ten, 2.5, ""); err != nil {
			t.Fatal(err)
		}
		if got := EffectiveMultiplier(db, ten+"-d6d6d6d6d6d6", "", ""); got != 2.5 {
			t.Errorf("%s: hệ số = %v, muốn 2,5 đặt cho cả họ", ten, got)
		}
	}
	// Hệ số đặt cho đúng một nguồn THAY hệ số của cả họ, không nhân chồng.
	if err := SetMultiplier(db, ScopeProvider, "mkp-embed-a1a1a1a1a1a1", 3, ""); err != nil {
		t.Fatal(err)
	}
	if got := EffectiveMultiplier(db, "mkp-embed-a1a1a1a1a1a1", "", ""); got != 3 {
		t.Errorf("nguồn có hệ số riêng: %v, muốn 3", got)
	}
	// Chỉ nguồn riêng mới có tên họ, và chỉ ở phạm vi nhà cung cấp.
	if err := SetMultiplier(db, ScopeProvider, "claude", 4, ""); err != nil {
		t.Fatal(err)
	}
	if got := EffectiveMultiplier(db, "claude-khac", "mkp-rerank-b2b2b2b2b2b2", ""); got != 1 {
		t.Errorf("hệ số lan sang tên không thuộc họ: %v, muốn 1", got)
	}
}
