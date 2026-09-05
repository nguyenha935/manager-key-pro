package store

import (
	"fmt"
	"log"
)

// migrateV14 upgrades schema v13 -> v14 (2026-08-26). Chỉ SỬA CỜ BILLED.
//
// Bảng log hiện dòng "chưa thu được" nhỏ dưới ô Model khi request CÓ token mà
// không usage record nào mang billed=1. Đo được 35 hàng (20-08 → 24-08) đúng
// tình trạng đó, trong đó có hàng đã tính chi phí thật:
//
//   - 6 hàng succeeded và 25 hàng failed/canceled mà hold ĐÃ 'settled' (tiền
//     trừ ngay lúc PlaceHold) nhưng khi usage record thứ hai của cùng request
//     về, nhánh holdAlreadyAccounted cho settledUnits=0 và Charged rỗng → cờ
//     billed của record đó ghi 0 dù quota đã bị trừ. Đây là cùng họ lỗi với
//     migrate v7 (cờ sai, số tiền đúng), chỉ khác đường đi.
//
// Sửa: bật billed=1 cho các usage record OK/failed mang token của request mà
// reservation đã 'settled' — bằng chứng quota đã trừ. Không đụng số tiền, chỉ
// đóng dấu lại cờ để bảng log thôi nói sai.
func (d *DB) migrateV14() error {
	res, errExec := d.sql.Exec(`
		UPDATE usage_records
		   SET billed = 1
		 WHERE billed = 0
		   AND input_tokens + output_tokens > 0
		   AND EXISTS (SELECT 1 FROM reservations r
		                WHERE r.reservation_id = usage_records.request_id
		                  AND r.status = 'settled')`)
	if errExec != nil {
		return fmt.Errorf("migrate v14 mark billed: %w", errExec)
	}
	if n, errRows := res.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v14: dong dau billed=1 cho %d usage record co hold da settled", n)
	}

	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 14 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v14 stamp version: %w", errVersion)
	}
	return nil
}
