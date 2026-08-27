package store

import (
	"fmt"
	"log"
)

// migrateV17 upgrades schema v16 -> v17 (2026-08-27). Chỉ SỬA NHÃN.
//
// Hai nhãn nói sai kết quả, cả hai do request.complete chạy TRƯỚC usage record
// nên lúc gắn nhãn chưa có token nào để đối chiếu:
//
//  1. upstream_no_reply trên hàng ĐÃ phục vụ: đo được hàng succeeded/200 mang
//     194.482 token và 0,98 credit mà bảng log nói "upstream không trả lời".
//     AttachUsage trước đây chỉ dọn 'no_tokens', bỏ sót nhãn này.
//
//  2. client_canceled trên hàng ĐÃ phục vụ: 173 hàng mang tổng 54.085.928 token
//     và 296,67 credit. Client thật sự đã ngắt — nhưng ngắt SAU khi nhận kết
//     quả là hành vi bình thường của client stream, khác hẳn ngắt khi chưa có
//     gì. Gộp hai chuyện vào một nhãn làm admin đọc hàng 197k token mà tưởng
//     mất trắng, và đó cũng là lý do "req thành công ngay lượt đầu vẫn hiển thị
//     client ngắt".
func (d *DB) migrateV17() error {
	resNoReply, errNoReply := d.sql.Exec(`
		UPDATE request_logs
		   SET error_code = NULL, error_type = NULL, error_message = NULL
		 WHERE error_code = 'upstream_no_reply'
		   AND (input_tokens + output_tokens > 0 OR cost > 0)`)
	if errNoReply != nil {
		return fmt.Errorf("migrate v17 clear no_reply: %w", errNoReply)
	}
	if n, errRows := resNoReply.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v17: xoa nhan upstream_no_reply sai tren %d hang da co token", n)
	}

	resCanceled, errCanceled := d.sql.Exec(`
		UPDATE request_logs
		   SET error_code = 'client_canceled_after_serve'
		 WHERE error_code = 'client_canceled'
		   AND (input_tokens + output_tokens > 0 OR cost > 0)`)
	if errCanceled != nil {
		return fmt.Errorf("migrate v17 split canceled: %w", errCanceled)
	}
	if n2, errRows := resCanceled.RowsAffected(); errRows == nil && n2 > 0 {
		log.Printf("[mkp] migrate v17: %d hang client_canceled da phuc vu -> client_canceled_after_serve", n2)
	}

	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 17 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v17 stamp version: %w", errVersion)
	}
	return nil
}
