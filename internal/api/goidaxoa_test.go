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
//
// Hai đơn: "moi" mang tên chụp lúc mua, "cu" ghi trước khi có cột ấy. Gói đổi
// tên rồi bị xoá: đơn mới vẫn nói đúng tên lúc mua, đơn cũ thì chỉ còn tên của
// gói khi gói còn đó.
func TestDonHangCuaGoiDaXoaVanDocDuoc(t *testing.T) {
	app := newTestApp(t)
	u, err := account.Create(app.DB, account.CreateUserInput{Username: "nguoimua"})
	if err != nil {
		t.Fatal(err)
	}
	pkg, err := plans.CreatePackage(app.DB, plans.Package{ID: "pkg-xoa", Name: "ten luc mua", PriceCredit: 100, Visible: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range []struct{ id, name string }{{"moi", "ten luc mua"}, {"cu", ""}} {
		if _, err := app.DB.SQL().Exec(`
			INSERT INTO orders (id, user_id, package_id, package_name, key_id, kind, price_credit, status, created_at)
			VALUES (?, ?, ?, ?, NULL, 'new_key', 100, 'paid', ?)`, o.id, u.ID, pkg.ID, o.name, store.Now()); err != nil {
			t.Fatal(err)
		}
	}
	pkg.Name = "ten moi"
	if err := plans.UpdateListing(app.DB, pkg.ID, pkg); err != nil {
		t.Fatal(err)
	}
	đọc := func() map[string]map[string]any {
		t.Helper()
		status, body := call(t, app, "GET", "/orders", nil)
		if status != http.StatusOK {
			t.Fatalf("danh sách đơn hàng trả %d: %s", status, body)
		}
		var out struct {
			Orders []map[string]any `json:"orders"`
		}
		if err := json.Unmarshal(body, &out); err != nil || len(out.Orders) != 2 {
			t.Fatalf("thân trả %s, lỗi %v", body, err)
		}
		m := map[string]map[string]any{}
		for _, o := range out.Orders {
			m[o["id"].(string)] = o
		}
		return m
	}
	trước := đọc()
	if trước["moi"]["package_name"] != "ten luc mua" || trước["cu"]["package_name"] != "ten moi" {
		t.Errorf("gói còn, đã đổi tên: đơn mới %v, đơn cũ %v", trước["moi"]["package_name"], trước["cu"]["package_name"])
	}

	if err := plans.MarkPurge(app.DB, pkg.ID, 0); err != nil {
		t.Fatal(err)
	}
	var mấtLiênKết int
	if err := app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM orders WHERE package_id IS NULL`).Scan(&mấtLiênKết); err != nil || mấtLiênKết != 2 {
		t.Fatalf("không dựng được đơn mất liên kết gói (%d hàng, lỗi %v)", mấtLiênKết, err)
	}
	sau := đọc()
	if o := sau["moi"]; o["package_id"] != nil || o["package_name"] != "ten luc mua" || o["key_id"] != nil || o["status"] != "paid" {
		t.Errorf("đơn mới của gói đã xoá: %v", o)
	}
	if o := sau["cu"]; o["package_id"] != nil || o["package_name"] != "" {
		t.Errorf("đơn cũ của gói đã xoá: %v", o)
	}
}
