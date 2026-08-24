package store

import (
	"fmt"
	"log"
)

// migrateV7 upgrades schema v6 -> v7 (2026-08-24). Chỉ SỬA DỮ LIỆU, không đổi
// cấu trúc — nên .so cũ vẫn chạy được trên DB v7.
//
// Nó dọn hậu quả của một lỗi tính tiền: với hold nhiều cửa sổ, Charge trộn hai
// đơn vị (out.UnitSpend là micro-credit còn SettleWindows trả Applied theo đơn vị
// từng cửa sổ), nên sau khi settle xong nó vẫn tưởng còn nợ, đem phần "còn lại"
// đi tràn ví, thất bại, rồi ghi usage_records với billed = 0 và source = NULL.
//
// Quota ĐÃ bị trừ đúng — reservation và reservation_packages đều settled — chỉ
// riêng cờ billed sai. Hậu quả: mọi thống kê lọc `WHERE billed = 1` đứng im ở
// những hàng cũ nhất, nên trang tổng quan hiện số liệu của mấy ngày trước trong
// khi request thật vẫn chạy.
//
// Điều kiện sửa (chặt, để không đóng dấu bừa lên hàng chưa từng được tính):
//   - hàng CÓ token (request thật sự được phục vụ), và
//   - có reservation đã 'settled' cho đúng request_id đó, và
//   - có ít nhất một dòng reservation_packages đã settled — tức hạn mức thật sự
//     đã bị trừ cho lượt gọi này.
//
// Hàng nào không thoả thì để nguyên: "phục vụ mà không thu được" là sự thật cần
// nhìn thấy, không phải thứ để migration che đi.
func (d *DB) migrateV7() error {
	res, errExec := d.sql.Exec(`
		UPDATE usage_records
		   SET billed = 1,
		       source = COALESCE(source, 'key_quota')
		 WHERE billed = 0
		   AND input_tokens + output_tokens > 0
		   AND request_id IS NOT NULL
		   AND EXISTS (SELECT 1 FROM reservations r
		                WHERE r.reservation_id = usage_records.request_id
		                  AND r.status = 'settled'
		                  AND r.source = 'key_quota')
		   AND EXISTS (SELECT 1 FROM reservation_packages rp
		                WHERE rp.reservation_id = usage_records.request_id
		                  AND rp.settled = 1)`)
	if errExec != nil {
		return fmt.Errorf("migrate v7 repair billed flag: %w", errExec)
	}
	if n, errRows := res.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v7: sua co billed cho %d hang usage_records da tru han muc", n)
	}

	// key_package_id cũng bị bỏ trống trên cùng nhóm hàng đó (packageID chỉ được
	// lấy từ out.Charged, mà nhánh này để Charged rỗng), nên báo cáo theo gói mất
	// đường quy về. Lấy lại từ dòng reservation_packages đầu tiên của request.
	resPkg, errPkg := d.sql.Exec(`
		UPDATE usage_records
		   SET key_package_id = (SELECT rp.key_package_id FROM reservation_packages rp
		                          WHERE rp.reservation_id = usage_records.request_id
		                          ORDER BY rp.key_package_id LIMIT 1)
		 WHERE key_package_id IS NULL
		   AND billed = 1
		   AND request_id IS NOT NULL
		   AND EXISTS (SELECT 1 FROM reservation_packages rp
		                WHERE rp.reservation_id = usage_records.request_id)`)
	if errPkg != nil {
		return fmt.Errorf("migrate v7 backfill key_package_id: %w", errPkg)
	}
	if n, errRows := resPkg.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v7: gan lai key_package_id cho %d hang usage_records", n)
	}

	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 7 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v7 set version: %w", errVersion)
	}
	return nil
}
