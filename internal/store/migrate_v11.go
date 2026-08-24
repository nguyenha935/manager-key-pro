package store

import (
	"fmt"
	"log"
)

// migrateV11 upgrades schema v10 -> v11 (2026-08-24). Chỉ SỬA NHÃN.
//
// no_tokens bị gắn cho request thật ra ĐÃ có kết quả.
//
// request.complete quyết định nhãn này bằng AnyTokensServed, nhưng hai hook đi
// trên hai hàng đợi khác nhau: complete CÓ THỂ về trước usage record cuối. Lúc
// đó chưa lượt nào có token, nên hàng bị đánh no_tokens; usage về sau ghi token
// vào attempt và cost vào hàng request, nhưng nhãn cũ không ai xoá.
//
// Hậu quả đo được trên DB thật: 37 hàng, trong đó có request 336.343 token và
// 1,69 credit đã thu, mà bảng log nói "Không có token".
//
// Hai chiều, cả hai chỉ đổi nhãn — cost/token/quota không đụng tới:
//  1. Có lượt gọi sinh token → xoá nhãn. Lỗi của từng lượt đã nằm ở
//     request_attempts, hàng request chỉ cần nói kết quả cuối.
//  2. succeeded, đã có attempt, không lượt nào sinh token, chưa có nhãn → gắn
//     no_tokens. Để hai nguồn không lệch nhau theo chiều ngược lại.
func (d *DB) migrateV11() error {
	resClear, errClear := d.sql.Exec(`
		UPDATE request_logs
		   SET error_code = NULL, error_type = NULL,
		       error_message = NULL, upstream_status = NULL
		 WHERE error_code = 'no_tokens'
		   AND EXISTS (SELECT 1 FROM request_attempts a
		                WHERE a.request_id = request_logs.request_id
		                  AND a.total_tokens > 0)`)
	if errClear != nil {
		return fmt.Errorf("migrate v11 clear wrong no_tokens: %w", errClear)
	}
	if n, errRows := resClear.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v11: xoa nhan no_tokens sai tren %d hang da co token", n)
	}

	resMark, errMark := d.sql.Exec(`
		UPDATE request_logs
		   SET error_code = 'no_tokens', error_type = 'empty'
		 WHERE outcome = 'succeeded'
		   AND COALESCE(error_code,'') = ''
		   AND EXISTS (SELECT 1 FROM request_attempts a
		                WHERE a.request_id = request_logs.request_id)
		   AND NOT EXISTS (SELECT 1 FROM request_attempts a
		                WHERE a.request_id = request_logs.request_id
		                  AND a.total_tokens > 0)`)
	if errMark != nil {
		return fmt.Errorf("migrate v11 mark empty successes: %w", errMark)
	}
	if n, errRows := resMark.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v11: danh dau %d hang khong lu­ot nao sinh token", n)
	}

	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 11 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v11 set version: %w", errVersion)
	}
	return nil
}
