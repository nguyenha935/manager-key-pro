package store

import (
	"fmt"
	"log"
)

// v35 — DỌN BẢNG request_settlement_attempts ĐÃ THÀNH MỒ CÔI.
//
// Bảng này (v32) là mốc chống-phát-lại cho addWithinRank: một request retry có
// nhiều lượt upstream cùng hạng, mỗi lượt publish một usage record, và khoá
// (request_id, attempt_no) phân biệt "lượt thứ hai" với "phát lại lượt thứ nhất".
//
// Nó chỉ có nghĩa khi usage.handle còn quyết tiền và nộp từng lượt host (AttemptNo
// > 0) vào cửa. Sau khi hạ usage.handle xuống vai bằng chứng, cửa kết toán chỉ còn
// MỘT người gọi — settleRecoveredRow, luôn AttemptNo=0 — nên addWithinRank không
// bao giờ chạy và bảng này không còn được ghi hay đọc ở đâu. DROP để sổ không giữ
// một bảng chết mà tầng đọc sau tưởng còn sống.
//
// request_settlements KHÔNG đụng tới: cột source_rank vẫn mang nhãn estimated/body
// trên đường sống, money_moved_micro vẫn ghi cho hiển thị/đối soát.
func (d *DB) migrateV35() error {
	if _, errDrop := d.sql.Exec(`DROP TABLE IF EXISTS request_settlement_attempts`); errDrop != nil {
		return fmt.Errorf("migrate v35 drop request_settlement_attempts: %w", errDrop)
	}
	log.Printf("[mkp] migrate v35: da xoa bang request_settlement_attempts (mo coi)")
	if _, errStamp := d.sql.Exec(`UPDATE schema_meta SET version = 35 WHERE id = 1`); errStamp != nil {
		return fmt.Errorf("migrate v35 stamp: %w", errStamp)
	}
	return nil
}
