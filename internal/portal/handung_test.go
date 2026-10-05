package portal

import (
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestMuaGoiChuKyCoHanDung đi đúng đường đã bán ra gói "dùng mãi" trên bản
// thật (Mint 50$, 2026-10-05): gói 3 ngày mà hạn mức đặt lại mỗi 24 giờ. Mua
// xong thì gói trên key phải hết hạn sau 3 ngày, không phải không bao giờ.
func TestMuaGoiChuKyCoHanDung(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoimuachuky", "matkhaurat-dai")

	pkg, errCreate := plans.CreatePackage(h.db, plans.Package{
		ID: newID("pkg"), Name: "Mint 50$", PriceCredit: 0, DurationDays: 3, Visible: true,
	})
	if errCreate != nil {
		t.Fatalf("tạo gói: %v", errCreate)
	}
	trần := int64(50_000_000)
	if err := plans.ReplaceWindows(h.db, pkg.ID, []plans.Window{{
		PackageID: pkg.ID, Dimension: plans.DimensionCredit, TotalAmount: &trần, WindowHours: 24,
	}}); err != nil {
		t.Fatalf("khai dòng hạn mức: %v", err)
	}

	trước := store.Now()
	status, body := h.call(c, "POST", "/me/orders",
		map[string]any{"package_id": pkg.ID, "kind": "new_key"}, nil)
	if status != http.StatusOK {
		t.Fatalf("mua gói trả %d: %v", status, body)
	}
	key, _ := body["key"].(map[string]any)
	keyID, _ := key["id"].(string)
	lines, errLines := plans.List(h.db, keyID)
	if errLines != nil || len(lines) != 1 {
		t.Fatalf("key mới có %d dòng (lỗi %v), mong 1", len(lines), errLines)
	}
	l := lines[0]
	ba := int64(3 * 24 * 60 * 60 * 1000)
	if l.QuotaMode != plans.ModeRolling {
		t.Fatalf("gói mỗi 24 giờ mà dòng gắn ra kiểu %q", l.QuotaMode)
	}
	if l.ValidUntil < trước+ba || l.ValidUntil > store.Now()+ba {
		t.Fatalf("gói 3 ngày mua xong có hạn dùng %d, mong khoảng %d", l.ValidUntil, trước+ba)
	}
}
