package store

import (
	"path/filepath"
	"testing"
)

// Xoá key TỪNG CÓ ĐƠN HÀNG đã trả tiền.
//
// orders.key_id là FK TRẦN — không cascade, không SET NULL — trong khi
// key_packages và reservations đều ON DELETE CASCADE. SQLite mặc định RESTRICT
// nên bảng đơn là thứ DUY NHẤT chặn DELETE FROM keys. Đo trên DB thật
// 2026-09-04: đúng 2 key có đơn (ord paid từ 19/8) là 2 key admin không xoá
// được từ trang Key, mã lỗi trả về là "FOREIGN KEY constraint failed".
//
// Ý định của schema (comment "key created, or key renewed") là đơn sống lâu hơn
// key để tính doanh thu — nên cách đúng là NGẮT liên kết rồi xoá key, chứ không
// phải xoá đơn hay thêm cascade.
func TestDeleteKeyKeepsPaidOrderHistory(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "delkey.db"))
	seedKeyForLog(t, db, "k_del", "u_del")

	// Đơn đã trả tiền gắn với key, gói gắn với key, hold đang mở — đủ mọi loại
	// hàng con mà thao tác xoá key thật sự gặp.
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, errExec := db.SQL().Exec(q, args...); errExec != nil {
			t.Fatalf("seed: %v", errExec)
		}
	}
	mustExec(`INSERT INTO packages (id, name, quota_kind, quota_scope, quota_amount, price_credit, created_at)
		VALUES ('pkg_d', 'gói', 'credit', 'lifetime', 1000, 1000, 1)`)
	mustExec(`INSERT INTO orders (id, user_id, package_id, key_id, kind, price_credit, status, created_at)
		VALUES ('ord_d', 'u_del', 'pkg_d', 'k_del', 'new_key', 1000, 'paid', 1)`)
	mustExec(`INSERT INTO key_packages
		(id, key_id, user_id, package_id, quota_mode, dimension, total_amount, used_amount, priority, status, created_at, updated_at)
		VALUES ('kpkg_d', 'k_del', 'u_del', 'pkg_d', 'lifetime', 'credit', 100, 0, 100, 'active', 1, 1)`)
	mustExec(`INSERT INTO reservations
		(reservation_id, key_id, user_id, model, hold, source, status, created_at)
		VALUES ('res_d', 'k_del', 'u_del', 'm', 1, 'key_quota', 'open', 1)`)

	if errDel := db.Keys().DeleteWithOrderHistory("k_del"); errDel != nil {
		t.Fatalf("xoa key co don hang: %v", errDel)
	}

	// Key bay.
	var n int
	_ = db.SQL().QueryRow(`SELECT COUNT(1) FROM keys WHERE id = 'k_del'`).Scan(&n)
	if n != 0 {
		t.Error("key van con sau khi xoa")
	}
	// ĐƠN VẪN CÒN — doanh thu không được mất theo key — và key_id đã ngắt.
	var ordKey any
	var ordCount int
	_ = db.SQL().QueryRow(
		`SELECT key_id, COUNT(1) FROM orders WHERE id = 'ord_d'`).Scan(&ordKey, &ordCount)
	if ordCount != 1 {
		t.Fatalf("don hang da mat: con %d hang", ordCount)
	}
	if ordKey != nil {
		t.Errorf("orders.key_id van tro key da xoa: %v", ordKey)
	}
	// Gói của key và hold mở tự theo key (ON DELETE CASCADE).
	for table := range map[string]struct{}{"key_packages": {}, "reservations": {}} {
		_ = db.SQL().QueryRow(`SELECT COUNT(1) FROM ` + table + ` WHERE key_id = 'k_del'`).Scan(&n)
		if n != 0 {
			t.Errorf("%s van con %d hang tro key da xoa", table, n)
		}
	}
}

// Bản Delete cũ (trần) phải VẪN nổ trên đúng ca này — đó là bằng chứng lỗi thật
// chứ không phải phỏng đoán, và là lý do endpoint đổi sang DeleteWithOrderHistory.
func TestPlainDeleteStillBlockedByOrderFK(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "delkey2.db"))
	seedKeyForLog(t, db, "k_fk", "u_fk")
	// orders.package_id NOT NULL: đơn nào cũng thuộc một gói, kể cả khi đích
	// xoá là FK key_id.
	if _, errExec := db.SQL().Exec(`INSERT INTO packages
		(id, name, quota_kind, quota_scope, quota_amount, price_credit, created_at)
		VALUES ('pkg_fk', 'goi', 'credit', 'lifetime', 1, 1, 1)`); errExec != nil {
		t.Fatalf("seed package: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO orders
		(id, user_id, package_id, key_id, kind, price_credit, status, created_at)
		VALUES ('ord_fk', 'u_fk', 'pkg_fk', 'k_fk', 'new_key', 1, 'paid', 1)`); errExec != nil {
		t.Fatalf("seed order: %v", errExec)
	}
	if errDel := db.Keys().Delete("k_fk"); errDel == nil {
		t.Fatal("Delete trần phải nổ FK trên key có đơn — nếu xanh thì lỗi đã biến mất, test này mất tác dụng giữ chỗ")
	}
}

// Key KHÔNG có đơn: xoá như cũ, và id không tồn tại thì ErrNotFound để endpoint
// trả 404 đúng.
func TestDeleteWithOrderHistoryNotFound(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "delkey3.db"))
	if errDel := db.Keys().DeleteWithOrderHistory("key_khong_co"); errDel == nil || !IsNotFound(errDel) {
		t.Fatalf("phai tra ErrNotFound, thuc te: %v", errDel)
	}
}
