package store

import (
	"fmt"
	"log"
)

// v21 dọn hậu quả của hai lỗi gán nhãn, và chỉ làm việc O(1) ở boot.
//
// Bài học Q49b: mọi việc quét cả bảng phải nằm ở janitor, không nằm ở boot —
// đặt nó ở migrate v18 đã giữ khoá ghi hơn 4 phút, CPA không mở được cổng và cả
// hệ thống trả 502. Ở đây chỉ có hai câu UPDATE trên settings (một hàng mỗi
// câu), việc quét thật do janitor làm theo lô.
func (d *DB) migrateV21() error {
	// 1. Đưa con trỏ cứu token vào về 0 để lô sau xét lại từ đầu.
	//
	// Cần thiết vì điều kiện lọc VỪA ĐỔI (bỏ "phải có token ra"): 68 hàng có
	// token vào thật nằm rải rác cả TRƯỚC con trỏ hiện tại (35491), nên không
	// reset thì chúng nằm sau lưng con trỏ và không bao giờ được xét lại.
	//
	// Việc xét lại là vô hại: recovery_state đã ghi ('ok'/'none'/'ambiguous'/
	// 'skipped') tự loại hàng đã xử lý ra khỏi câu SQL, nên lô chỉ đọc đúng
	// những hàng chưa từng kết luận.
	// Khoá settings viết NGUYÊN VĂN, không qua hằng: hai con trỏ này đã bị BỎ ở
	// bản v26 nên hằng của chúng không còn tồn tại. Migration là BẢN GHI LỊCH SỬ —
	// nó phải làm đúng việc nó đã làm hôm đó, kể cả khi thứ nó chạm sau này bị xoá.
	if errCursor := d.Settings().SetInt("q52_recovery_cursor", 0); errCursor != nil {
		return fmt.Errorf("v21 reset recovery cursor: %w", errCursor)
	}
	log.Printf("[mkp] migrate v21: dat lai con tro cuu token vao (loc da doi: khong con doi token ra)")

	// 2. Con trỏ gán nhãn thử lại bắt đầu từ 0 — bảng chưa từng được gán theo
	// chuỗi attempt thật.
	if errCursor := d.Settings().SetInt("q53_retry_label_cursor", 0); errCursor != nil {
		return fmt.Errorf("v21 reset retry label cursor: %w", errCursor)
	}

	// 3. Xoá nhãn retry_succeeded đã gán SAI.
	//
	// Chỉ xoá hàng KHÔNG có chuỗi thử lại thật (không có attempt failed nào
	// trước attempt succeeded đầu tiên). Đo được 23/24 hàng thuộc loại này: một
	// attempt duy nhất, outcome succeeded, không mã lỗi — nhãn bịa ra một lần
	// thử lại chưa từng xảy ra. Hàng thử lại thật giữ nguyên nhãn.
	//
	// Câu này chạm tối đa vài chục hàng (lọc theo error_code có
	// idx_reqlog_outcome), không phải quét cả bảng.
	result, errExec := d.sql.Exec(`
		UPDATE request_logs
		   SET error_code = NULL, error_type = NULL
		 WHERE error_code = 'retry_succeeded'
		   AND NOT EXISTS (
		       SELECT 1 FROM request_attempts f
		        WHERE f.request_id = request_logs.request_id
		          AND f.outcome = 'failed'
		          AND f.attempt_no < (
		              SELECT MIN(s.attempt_no) FROM request_attempts s
		               WHERE s.request_id = request_logs.request_id
		                 AND s.outcome = 'succeeded'))`)
	if errExec != nil {
		return fmt.Errorf("v21 clear bogus retry labels: %w", errExec)
	}
	if affected, errRows := result.RowsAffected(); errRows == nil && affected > 0 {
		log.Printf("[mkp] migrate v21: xoa %d nhan 'thu lai' gan sai (khong co chuoi thu lai that)", affected)
	}

	// Việc chữa total_tokens của những hàng ĐÃ cứu ở bản trước KHÔNG nằm ở đây:
	// câu đó là SCAN request_logs (đo được 4,1 giây trên DB thật 145MB), tức đúng
	// lớp lỗi Q49b — boot chỉ được làm việc tức thời. Nó nằm ở DeriveAttemptTotals,
	// chạy MỘT LẦN sau khi các vòng dọn theo lô đã đuổi kịp (cổng
	// q49_backfill_final_done), rồi thôi.

	if _, errStamp := d.sql.Exec(`UPDATE schema_meta SET version = 21 WHERE id = 1`); errStamp != nil {
		return fmt.Errorf("v21 stamp version: %w", errStamp)
	}
	return nil
}
