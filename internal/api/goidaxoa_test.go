package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestDonHangCuaGoiDaXoaVanDocDuoc dựng lại lỗi ngày 2026-10-19: xoá một gói
// mà không còn grant nào thì hàng packages mất ngay, đơn hàng của nó còn lại
// với package_id NULL, và danh sách đơn hàng báo lỗi "converting NULL to
// string" cho cả trang thay vì hiện đơn ấy.
func TestDonHangCuaGoiDaXoaVanDocDuoc(t *testing.T) {
	app := newTestApp(t)
	u, err := account.Create(app.DB, account.CreateUserInput{Username: "nguoimua"})
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := plans.CreatePackage(app.DB, plans.Package{ID: "pkg-xoa", Name: "goi se xoa", PriceCredit: 100, Visible: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO orders (id, user_id, package_id, key_id, kind, price_credit, status, created_at)
		VALUES ('o1', ?, ?, NULL, 'new_key', 100, 'paid', ?)`, u.ID, pkg.ID, store.Now()); err != nil {
		t.Fatal(err)
	}
	if err := plans.MarkPurge(app.DB, pkg.ID, 0); err != nil {
		t.Fatal(err)
	}
	var mấtLiênKết int
	if err := app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM orders WHERE id = 'o1' AND package_id IS NULL`).Scan(&mấtLiênKết); err != nil || mấtLiênKết != 1 {
		t.Fatalf("không dựng được đơn mất liên kết gói (%d hàng, lỗi %v)", mấtLiênKết, err)
	}

	status, body := call(t, app, "GET", "/orders", nil)
	if status != http.StatusOK {
		t.Fatalf("danh sách đơn hàng trả %d: %s", status, body)
	}
	var out struct {
		Orders []map[string]any `json:"orders"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Orders) != 1 {
		t.Fatalf("thân trả %s, lỗi %v", body, err)
	}
	o := out.Orders[0]
	if o["package_id"] != nil || o["package_name"] != "" || o["key_id"] != nil || o["status"] != "paid" {
		t.Errorf("đơn của gói đã xoá: %v", o)
	}
}
