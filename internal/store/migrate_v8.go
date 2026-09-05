package store

import (
	"fmt"
	"log"
)

// migrateV8 upgrades schema v7 -> v8 (2026-08-24). Chỉ SỬA DỮ LIỆU, không đổi
// cấu trúc — .so cũ vẫn chạy được trên DB v8.
//
// Nó dọn hậu quả của hai lỗi đã sửa ở lớp Go:
//
//  1. request_logs.upstream_account gần như luôn NULL (5/595 hàng có giá trị) vì
//     AttachUsage không bao giờ ghi cột đó. Bảng log phải suy ra credential và
//     base_url qua usage_records, nên hàng nào chưa có usage là trống cả hai cột.
//     Ở đây lấy lại từ usage_records của cùng request.
//
//  2. request_logs.error_code NULL ở 495/501 hàng, và error_message lưu NGUYÊN
//     VĂN thân JSON của nhà cung cấp. Không thể phân loại lại chính xác trong
//     SQL, nhưng vẫn gán được mã cho những dấu hiệu rõ ràng nhất — đủ để bộ lọc
//     "mã lỗi" trên trang log có nghĩa với dữ liệu cũ.
//
// Không đụng vào cost/token: những cột đó đúng, chỉ nhãn là sai.
func (d *DB) migrateV8() error {
	// 1. Credential đã phục vụ, lấy từ usage_records.
	if res, errExec := d.sql.Exec(`
		UPDATE request_logs
		   SET upstream_account = (
		       SELECT u.upstream_account FROM usage_records u
		        WHERE u.request_id = request_logs.request_id
		          AND u.upstream_account IS NOT NULL AND u.upstream_account <> ''
		        ORDER BY u.id LIMIT 1)
		 WHERE (upstream_account IS NULL OR upstream_account = '')
		   AND request_id IS NOT NULL
		   AND EXISTS (SELECT 1 FROM usage_records u
		                WHERE u.request_id = request_logs.request_id
		                  AND u.upstream_account IS NOT NULL AND u.upstream_account <> '')`); errExec != nil {
		return fmt.Errorf("migrate v8 backfill upstream_account: %w", errExec)
	} else if n, errRows := res.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v8: gan lai credential cho %d hang log", n)
	}

	// 2. Mã lỗi cho dữ liệu cũ. Thứ tự khớp logging.ClassifyError:
	// auth_unavailable phải xét TRƯỚC cooldown, vì câu của CPA chứa cả chữ
	// "cooldown" trong khi nguyên nhân là hết credential.
	type rule struct{ code, like string }
	rules := []rule{
		{"client_canceled", "%context canceled%"},
		{"auth_unavailable", "%auth_unavailable%"},
		{"auth_unavailable", "%no auth available%"},
		{"model_cooldown", "%cooling down%"},
		{"upstream_credit", "%credit exhausted%"},
		{"upstream_model_disabled", "%model is disabled%"},
		{"upstream_model_disabled", "%no available channel for model%"},
		{"upstream_model_disabled", "%model_not_found%"},
		{"upstream_failing", "%upstream provider is failing%"},
		{"quota_exhausted", "%all quota packages%"},
	}
	total := int64(0)
	for _, r := range rules {
		res, errExec := d.sql.Exec(`
			UPDATE request_logs SET error_code = ?
			 WHERE (error_code IS NULL OR error_code = '')
			   AND error_message LIKE ?`, r.code, r.like)
		if errExec != nil {
			return fmt.Errorf("migrate v8 classify %s: %w", r.code, errExec)
		}
		if n, errRows := res.RowsAffected(); errRows == nil {
			total += n
		}
	}
	if total > 0 {
		log.Printf("[mkp] migrate v8: gan ma loi cho %d hang log cu", total)
	}

	// 3. Lượt không token và không lỗi: trước đây ghi outcome 'succeeded' trong
	// khi usage_records nói 'failed' — hai bảng nói ngược nhau. Gán mã no_tokens
	// để badge nói đúng "không có token" thay vì "thành công".
	if res, errExec := d.sql.Exec(`
		UPDATE request_logs SET error_code = 'no_tokens'
		 WHERE (error_code IS NULL OR error_code = '')
		   AND (error_message IS NULL OR error_message = '')
		   AND outcome = 'succeeded'
		   AND total_tokens = 0
		   AND EXISTS (SELECT 1 FROM usage_records u
		                WHERE u.request_id = request_logs.request_id
		                  AND u.input_tokens + u.output_tokens = 0
		                  AND u.status = 'failed')`); errExec != nil {
		return fmt.Errorf("migrate v8 mark no_tokens: %w", errExec)
	} else if n, errRows := res.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v8: danh dau no_tokens cho %d hang log", n)
	}

	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 8 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v8 set version: %w", errVersion)
	}
	return nil
}
