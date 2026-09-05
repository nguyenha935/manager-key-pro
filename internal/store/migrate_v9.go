package store

import (
	"fmt"
	"log"
)

// migrateV9 upgrades schema v8 -> v9 (2026-08-24). Chỉ SỬA DỮ LIỆU.
//
// Dọn hậu quả của một lỗi vừa sửa ở AttachUsage/Finalize: một request có nhiều
// attempt (host retry sang credential khác) thì attempt đầu lỗi 502/500 rồi
// attempt cuối thành công. Câu UPSERT dùng
// `error_code = COALESCE(excluded.error_code, request_logs.error_code)` —
// COALESCE giữ giá trị ĐẦU TIÊN khác NULL, nên mã lỗi của attempt đầu dính lại
// vĩnh viễn dù request đã thành công và đã trừ tiền.
//
// Hậu quả admin nhìn thấy: log báo "Thất bại · upstream đang lỗi" cho những
// request thật sự thành công với 200K-600K token và cost 1-3 triệu micro đã bị
// trừ. Đo được 8 hàng như thế trên DB thật ngay sau khi deploy Q25.
//
// Điều kiện xoá (chặt): outcome = 'succeeded', CÓ token, và KHÔNG phải
// 'no_tokens' (mã đó nói đúng rằng lượt gọi không sinh token nào).
func (d *DB) migrateV9() error {
	res, errExec := d.sql.Exec(`
		UPDATE request_logs
		   SET error_code = NULL, error_type = NULL,
		       error_message = NULL, upstream_status = NULL
		 WHERE outcome = 'succeeded'
		   AND total_tokens > 0
		   AND COALESCE(error_code,'') <> ''
		   AND COALESCE(error_code,'') <> 'no_tokens'`)
	if errExec != nil {
		return fmt.Errorf("migrate v9 clear stale error marks: %w", errExec)
	}
	if n, errRows := res.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v9: xoa dau loi sai tren %d hang log da thanh cong", n)
	}

	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 9 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v9 set version: %w", errVersion)
	}
	return nil
}
