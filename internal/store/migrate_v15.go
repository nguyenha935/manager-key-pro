package store

import (
	"fmt"
	"log"
)

// migrateV15 upgrades schema v14 -> v15 (2026-08-27). Chỉ SỬA NHÃN.
//
// "Thất bại / Client ngắt mà vẫn có token, vẫn có credit" (Cậu bắt lần hai).
// Q44 hạ failed→succeeded trong request.complete, nhưng usage record CÓ THỂ về
// SAU complete (hai hàng đợi khác nhau) — lúc complete chạy thì chưa có bằng
// chứng nào. Đo được 161 hàng đang mang outcome failed/rejected trong khi
// usage_records có bản ghi status='ok' mang token thật.
//
// Từ bản này AttachUsage tự sửa ngay khi usage tới, nên dữ liệu MỚI không tái
// sai. Migrate này dọn dữ liệu cũ: kết quả cuối theo BẰNG CHỨNG tiền/token,
// không theo câu lỗi của lượt đầu. 'canceled' KHÔNG bị đụng — client tự ngắt là
// sự thật khác, và Q23 đã chốt canceled vẫn tiêu token.
func (d *DB) migrateV15() error {
	res, errExec := d.sql.Exec(`
		UPDATE request_logs
		   SET outcome = 'succeeded',
		       error_code = 'retry_succeeded',
		       error_type = 'retry',
		       error_message = NULL,
		       upstream_status = NULL
		 WHERE outcome IN ('failed','rejected')
		   AND EXISTS (SELECT 1 FROM usage_records u
		                WHERE u.request_id = request_logs.request_id
		                  AND u.status = 'ok'
		                  AND u.input_tokens + u.output_tokens > 0)`)
	if errExec != nil {
		return fmt.Errorf("migrate v15 fix failed-with-usage: %w", errExec)
	}
	if n, errRows := res.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v15: sua %d hang failed nhung usage chung minh da phuc vu", n)
	}

	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 15 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v15 stamp version: %w", errVersion)
	}
	return nil
}
