package store

import (
	"path/filepath"
	"testing"
)

// Một hàng key_packages trỏ tới key ĐÃ BIẾN MẤT không được coi là hạn mức sống.
//
// Vì sao FK không đủ: ON DELETE CASCADE chỉ chạy khi hàng keys bị xoá qua một
// kết nối bật foreign_keys. Đo trên DB thật 2026-09-04, đúng một hàng
// (kpkg_dmjr22jpse6kdf5c, tạo 21/8) trỏ tới một key không còn tồn tại, và
// audit_log KHÔNG có key.delete cho key đó — nó mất ngoài đường plugin, nên
// cascade không có cơ hội chạy. PRAGMA foreign_key_check thấy vi phạm.
//
// Nguy hiểm ở chỗ hàng đó status='active': Eligible là đường cổng chặn đọc để
// quyết định request có đi được không.
func TestOrphanPackageIsNotServableQuota(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "orphan.db"))
	seedKeyForLog(t, db, "k_live", "u_live")

	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, errExec := db.SQL().Exec(q, args...); errExec != nil {
			t.Fatalf("seed: %v", errExec)
		}
	}
	// Gói của key CÒN SỐNG: phải luôn thấy.
	mustExec(`INSERT INTO key_packages
		(id, key_id, user_id, quota_mode, dimension, total_amount, used_amount, priority, status, created_at, updated_at)
		VALUES ('kp_live', 'k_live', 'u_live', 'lifetime', 'token', 1000, 0, 100, 'active', 1, 1)`)
	// Gói MỒ CÔI: chèn với foreign_keys tắt, đúng cách hàng thật đã lọt vào DB.
	mustExec(`PRAGMA foreign_keys = OFF`)
	mustExec(`INSERT INTO key_packages
		(id, key_id, user_id, quota_mode, dimension, total_amount, used_amount, priority, status, created_at, updated_at)
		VALUES ('kp_orphan', 'k_da_bien_mat', 'u_live', 'lifetime', 'token', 1000, 0, 10, 'active', 1, 1)`)
	mustExec(`PRAGMA foreign_keys = ON`)

	// Đúng cách hàng mồ côi được nhìn thấy trước bản sửa: hỏi theo key_id của nó.
	orphans, errOrphan := db.KeyPackages().ListByKey("k_da_bien_mat")
	if errOrphan != nil {
		t.Fatalf("ListByKey: %v", errOrphan)
	}
	if len(orphans) != 0 {
		t.Errorf("ListByKey tra %d hang cho key khong ton tai — hang mo coi van hien ra nhu goi that", len(orphans))
	}
	servable, errEligible := db.KeyPackages().Eligible("k_da_bien_mat", Now())
	if errEligible != nil {
		t.Fatalf("Eligible: %v", errEligible)
	}
	if len(servable) != 0 {
		t.Errorf("Eligible tra %d hang cho key khong ton tai — day la han muc song cua mot key da mat", len(servable))
	}

	// Và vế còn lại: key thật KHÔNG được bị lọc oan.
	live, errLive := db.KeyPackages().ListByKey("k_live")
	if errLive != nil {
		t.Fatalf("ListByKey key that: %v", errLive)
	}
	if len(live) != 1 {
		t.Fatalf("goi cua key that bi loc oan: muon 1 hang, co %d", len(live))
	}
	liveServable, errLiveEligible := db.KeyPackages().Eligible("k_live", Now())
	if errLiveEligible != nil {
		t.Fatalf("Eligible key that: %v", errLiveEligible)
	}
	if len(liveServable) != 1 {
		t.Errorf("goi cua key that khong con phuc vu duoc: %d hang", len(liveServable))
	}
}
