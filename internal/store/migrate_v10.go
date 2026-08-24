package store

import (
	"fmt"
	"log"
)

// migrateV10 upgrades schema v9 -> v10 (2026-08-24). Chỉ SỬA DỮ LIỆU.
//
// Dọn NỐT hậu quả của lỗi trộn tầng, mà migrateV9 cố tình bỏ sót vì điều kiện
// `total_tokens > 0`.
//
// Gốc của lỗi: CPA retry sang credential khác khi một lượt gọi upstream lỗi — đó
// là việc đúng của một router. Nhưng plugin cho cả hai tầng ghi vào cùng một ô
// `request_logs.error_code`: hook usage.handle ghi lỗi của LƯỢT GỌI, hook
// request.complete ghi kết quả của REQUEST. Ô bị tranh nhau, và mã lỗi của lượt
// đầu dính lại dù request đã kết thúc thành công.
//
// v9 chỉ xoá dấu lỗi khi `total_tokens > 0` — giả định "thành công thì phải có
// token". Sai: CPA vẫn báo `succeeded` cho request mà mọi lượt gọi đều không sinh
// token (retry hết credential rồi trả rỗng). 38 hàng như thế còn lại trên DB
// thật, mang mã `upstream_failing` trong khi outcome là `succeeded`.
//
// Mã đúng cho chúng là `no_tokens`: request kết thúc mà không có kết quả nào. Đó
// là sự thật, còn `upstream_failing` là mã của một lượt gọi đã bị retry qua.
//
// Từ bản này AttachUsage không ghi error_* lên hàng request nữa, nên nhóm dữ liệu
// này không thể sinh thêm.
func (d *DB) migrateV10() error {
	// 1. succeeded + 0 token + mang mã lỗi của lượt gọi → đổi thành no_tokens.
	res, errExec := d.sql.Exec(`
		UPDATE request_logs
		   SET error_code = 'no_tokens',
		       error_type = 'empty',
		       error_message = NULL,
		       upstream_status = NULL
		 WHERE outcome = 'succeeded'
		   AND total_tokens = 0
		   AND COALESCE(error_code,'') <> ''
		   AND COALESCE(error_code,'') <> 'no_tokens'`)
	if errExec != nil {
		return fmt.Errorf("migrate v10 relabel zero-token successes: %w", errExec)
	}
	if n, errRows := res.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v10: doi %d hang succeeded-0-token sang no_tokens", n)
	}

	// 1b. Hàng đã mang mã no_tokens nhưng error_type còn là 'upstream' (do bản cũ
	// ghi): chuẩn hoá về 'empty'. Không có gì "upstream" ở một lượt gọi mà upstream
	// trả về bình thường nhưng rỗng.
	resType, errType := d.sql.Exec(`
		UPDATE request_logs
		   SET error_type = 'empty', error_message = NULL, upstream_status = NULL
		 WHERE error_code = 'no_tokens'
		   AND COALESCE(error_type,'') <> 'empty'`)
	if errType != nil {
		return fmt.Errorf("migrate v10 normalise no_tokens type: %w", errType)
	}
	if n, errRows := resType.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v10: chuan hoa error_type cho %d hang no_tokens", n)
	}

	// 2. Bất kỳ hàng succeeded nào còn mang mã lỗi khác no_tokens: xoá.
	// v9 đã làm cho nhóm có token; câu này bắt phần còn lại (ví dụ hàng có token
	// nhưng cost = 0 do model chưa có giá).
	resRest, errRest := d.sql.Exec(`
		UPDATE request_logs
		   SET error_code = NULL, error_type = NULL,
		       error_message = NULL, upstream_status = NULL
		 WHERE outcome = 'succeeded'
		   AND COALESCE(error_code,'') <> ''
		   AND COALESCE(error_code,'') <> 'no_tokens'`)
	if errRest != nil {
		return fmt.Errorf("migrate v10 clear remaining marks: %w", errRest)
	}
	if n, errRows := resRest.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v10: xoa dau loi con lai tren %d hang succeeded", n)
	}

	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 10 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v10 set version: %w", errVersion)
	}
	return nil
}
