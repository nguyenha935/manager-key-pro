package store

import (
	"fmt"
	"log"
)

// migrateV19 upgrades schema v18 -> v19 (2026-08-29). Chỉ SỬA NHÃN, không đổi cột.
//
// Hai mã đã bỏ (model_disabled, upstream_model_disabled) được migrate v12/v13 đổi
// tên TRONG request_logs, nhưng KHÔNG trong request_attempts. Chừng nào nhãn của
// một request còn được suy ra từ chính hàng log thì không ai thấy. Từ Q51 nhãn nói
// theo LƯỢT FALLBACK CUỐI, tức đọc request_attempts.error_code — nên mã cũ leo
// ngược lên hàng log: đo được 16 hàng quay về 'model_disabled' ngay sau vòng gán
// nhãn đầu tiên, một mã mà bảng dịch của UI không có nên nó in ra chuỗi thô.
//
// logging.CanonicalCode đã chặn đường đó ở tầng phân loại. Migration này dọn dữ
// liệu để hai nguồn không còn kể hai chuyện — một câu UPDATE trên 18 hàng, đo
// được 69ms trên DB thật, nên nó ĐƯỢC PHÉP nằm ở boot (khác hẳn Q49b: việc quét
// toàn bảng phải ở janitor).
//
// Việc bắt vòng gán nhãn chạy lại KHÔNG nằm ở đây: nó là việc của
// SettingRelabelStandard, số phiên bản bộ luật mà janitor tự so mỗi vòng. Đặt nó ở
// migration nghĩa là mỗi lần sửa luật lại phải thêm một migration chỉ để ghi số 0.
func (d *DB) migrateV19() error {
	resCodes, errCodes := d.sql.Exec(`
		UPDATE request_attempts SET error_code = 'upstream_model_rejected'
		 WHERE error_code IN ('model_disabled', 'upstream_model_disabled')`)
	if errCodes != nil {
		return fmt.Errorf("migrate v19 rename attempt codes: %w", errCodes)
	}
	renamed, _ := resCodes.RowsAffected()

	resLogs, errLogs := d.sql.Exec(`
		UPDATE request_logs SET error_code = 'upstream_model_rejected'
		 WHERE error_code IN ('model_disabled', 'upstream_model_disabled')`)
	if errLogs != nil {
		return fmt.Errorf("migrate v19 rename log codes: %w", errLogs)
	}
	renamedLogs, _ := resLogs.RowsAffected()
	if renamed > 0 || renamedLogs > 0 {
		log.Printf("[mkp] migrate v19: doi %d luot goi + %d hang log -> upstream_model_rejected",
			renamed, renamedLogs)
	}

	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 19 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v19 stamp version: %w", errVersion)
	}
	return nil
}
