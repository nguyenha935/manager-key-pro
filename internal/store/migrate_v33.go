package store

import (
	"fmt"
	"log"
)

// v33 — HÀNG SETTLEMENT PHẢI NÓI ĐÃ THU ĐƯỢC BAO NHIÊU, KHÔNG CHỈ NỢ BAO NHIÊU.
//
// cost_micro là số request ĐÁNG GIÁ. Nó không nói tiền đã vào túi chưa: đường host
// gọi billing.Charge trước rồi mới Settle, và Charge có thể thu được 0 (gói cạn,
// key tắt tràn ví), thu một phần (gói còn ít), hoặc thu đủ. Bản v32 gắn cờ "đã
// thu" cho cả đường host, nên khi nguồn hạng cao hơn về sau, cửa HOÀN theo
// cost_micro của hàng cũ — hoàn cả phần chưa bao giờ thu.
//
// money_moved_micro là số ĐÃ DỊCH CHUYỂN THẬT quy về micro-credit, cộng dồn qua các
// lượt gọi cùng hạng, trừ đi khi hoàn. Hoàn khi bị thay thế đọc cột này.
func (d *DB) migrateV33() error {
	hasMoved, errCheck := d.columnExists("request_settlements", "money_moved_micro")
	if errCheck != nil {
		return fmt.Errorf("migrate v33 check request_settlements.money_moved_micro: %w", errCheck)
	}
	if !hasMoved {
		if _, errAdd := d.sql.Exec(
			`ALTER TABLE request_settlements ADD COLUMN money_moved_micro INTEGER NOT NULL DEFAULT 0`); errAdd != nil {
			return fmt.Errorf("migrate v33 add request_settlements.money_moved_micro: %w", errAdd)
		}
		log.Printf("[mkp] migrate v33: them cot request_settlements.money_moved_micro")
	}
	// Hàng cũ để 0: "không biết đã thu bao nhiêu" đọc đúng hơn một con số chép từ
	// cost_micro — Cậu đã chốt không hoàn, không thu bù cho dữ liệu thử nghiệm cũ.
	if _, errStamp := d.sql.Exec(`UPDATE schema_meta SET version = 33 WHERE id = 1`); errStamp != nil {
		return fmt.Errorf("migrate v33 stamp: %w", errStamp)
	}
	return nil
}
