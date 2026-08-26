package store

import (
	"fmt"
	"log"
)

// migrateV12 upgrades schema v11 -> v12 (2026-08-26). Chỉ SỬA NHÃN.
//
// Mã model_disabled cũ nói SAI nguyên nhân: "Model bị tắt trên host CPA". Đo
// được sự thật (gọi thẳng kiro.pix4k.com, không qua CPA): chính upstream trả
// "model is disabled: <model>" HTTP 400 invalid_request_error — chuỗi này
// KHÔNG tồn tại trong binary của host. Nghĩa đúng: nhà cung cấp ngừng phục vụ
// model đó.
//
// Ba việc:
//  1. Đổi 273 hàng model_disabled -> upstream_model_disabled.
//  2. apiforcode diễn đạt cùng ý bằng câu khác ("No available channel for
//     model X" / code model_not_found) — những hàng đó đang mang nhãn
//     upstream_failing/upstream_other sai; gắn lại đúng mã.
//  3. ClassifyError (errcodes.go) đã đổi cùng lúc để dữ liệu mới không tái sai.
func (d *DB) migrateV12() error {
	resRename, errRename := d.sql.Exec(`
		UPDATE request_logs SET error_code = 'upstream_model_disabled'
		 WHERE error_code = 'model_disabled'`)
	if errRename != nil {
		return fmt.Errorf("migrate v12 rename model_disabled: %w", errRename)
	}
	if n, errRows := resRename.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v12: doi %d hang model_disabled -> upstream_model_disabled", n)
	}

	resRecode, errRecode := d.sql.Exec(`
		UPDATE request_logs SET error_code = 'upstream_model_disabled'
		 WHERE error_code IN ('upstream_failing', 'upstream_other')
		   AND (error_message LIKE '%no available channel for model%'
		    OR error_message LIKE '%model_not_found%')`)
	if errRecode != nil {
		return fmt.Errorf("migrate v12 recode channel errors: %w", errRecode)
	}
	if n2, errRows := resRecode.RowsAffected(); errRows == nil && n2 > 0 {
		log.Printf("[mkp] migrate v12: gan upstream_model_disabled cho %d hang channel/model_not_found", n2)
	}

	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 12 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v12 stamp version: %w", errVersion)
	}
	return nil
}
