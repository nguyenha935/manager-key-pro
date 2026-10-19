package portal

import (
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
)

// TestDonHangVanHienSauKhiXoaKeyVaGoi đi đúng chuỗi trên bản thật ngày
// 2026-10-19: mua gói, xoá key (grant của nó mất theo), rồi xoá gói. Gói không
// còn grant nào nên hàng packages mất ngay và đơn còn lại không trỏ về gói hay
// key nào. Trang Đơn hàng của người mua phải vẫn hiện đơn ấy, kèm tên gói chụp
// lúc mua: gói đổi tên trước khi bị xoá cũng không làm đơn đổi theo.
func TestDonHangVanHienSauKhiXoaKeyVaGoi(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoimua", "matkhaurat-dai")
	userID := h.userID(c)
	pkg := h.makePackage("goi se xoa", 1_000_000)
	if _, err := account.Recharge(h.db, userID, 5_000_000, account.ReasonRecharge,
		"nap-thu", "test", account.ReferralConfig{}); err != nil {
		t.Fatalf("nạp ví: %v", err)
	}
	status, body := h.call(c, "POST", "/me/orders", map[string]any{"package_id": pkg.ID, "kind": "new_key"}, nil)
	if status != http.StatusOK {
		t.Fatalf("mua gói trả %d: %v", status, body)
	}
	key, _ := body["key"].(map[string]any)
	keyID, _ := key["id"].(string)
	var chụp string
	if err := h.db.SQL().QueryRow(`SELECT package_name FROM orders WHERE user_id = ?`, userID).Scan(&chụp); err != nil || chụp != "goi se xoa" {
		t.Fatalf("đơn vừa mua mang tên gói %q (%v), muốn tên lúc mua", chụp, err)
	}
	pkg.Name = "goi da doi ten"
	if err := plans.UpdateListing(h.db, pkg.ID, pkg); err != nil {
		t.Fatalf("đổi tên gói: %v", err)
	}
	if err := keys.Delete(h.db, keyID); err != nil {
		t.Fatalf("xoá key: %v", err)
	}
	if err := plans.MarkPurge(h.db, pkg.ID, 0); err != nil {
		t.Fatalf("xoá gói: %v", err)
	}
	var mấtLiênKết int
	if err := h.db.SQL().QueryRow(`SELECT COUNT(*) FROM orders WHERE user_id = ? AND package_id IS NULL AND key_id IS NULL`, userID).Scan(&mấtLiênKết); err != nil || mấtLiênKết != 1 {
		t.Fatalf("không dựng được đơn mất liên kết (%d hàng, lỗi %v)", mấtLiênKết, err)
	}

	status, orders := h.call(c, "GET", "/me/orders", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("trang Đơn hàng trả %d: %v", status, orders)
	}
	list, _ := orders["orders"].([]any)
	if len(list) != 1 {
		t.Fatalf("có %d đơn hàng, muốn 1: %v", len(list), orders)
	}
	o, _ := list[0].(map[string]any)
	if o["package_id"] != nil || o["package_name"] != "goi se xoa" || o["key_id"] != "" || o["status"] != "paid" {
		t.Errorf("đơn sau khi xoá key và gói: %v", o)
	}
}
