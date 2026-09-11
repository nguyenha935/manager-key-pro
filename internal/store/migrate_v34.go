package store

import (
	"fmt"
	"log"
)

// v34 — HÀNG SETTLEMENT PHẢI NÓI TIỀN ĐÃ RA TỪ NGUỒN NÀO, KHÔNG CHỈ BAO NHIÊU.
//
// cost_micro (v32) là số đáng giá; money_moved_micro (v33) là số đã dịch chuyển
// thật. Cả hai đều KHÔNG nói tiền lấy từ gói hạn mức hay từ ví. Trước bản này chỉ
// billing.Charge biết nguồn đó (nhánh settleHoldIn/consumePackages vs debitWallet)
// và nó ghi thẳng vào usage_records.source. Khi usage.handle thôi quyết tiền, cửa
// kết toán ở request.complete là chỗ duy nhất biết nguồn — nó phải lưu lại để hàng
// usage_records dán đúng cột source, vì bảng admin chia cost theo key_quota/wallet.
func (d *DB) migrateV34() error {
	hasSource, errCheck := d.columnExists("request_settlements", "payment_source")
	if errCheck != nil {
		return fmt.Errorf("migrate v34 check request_settlements.payment_source: %w", errCheck)
	}
	if !hasSource {
		if _, errAdd := d.sql.Exec(
			`ALTER TABLE request_settlements ADD COLUMN payment_source TEXT`); errAdd != nil {
			return fmt.Errorf("migrate v34 add request_settlements.payment_source: %w", errAdd)
		}
		log.Printf("[mkp] migrate v34: them cot request_settlements.payment_source")
	}
	if _, errStamp := d.sql.Exec(`UPDATE schema_meta SET version = 34 WHERE id = 1`); errStamp != nil {
		return fmt.Errorf("migrate v34 stamp: %w", errStamp)
	}
	return nil
}
