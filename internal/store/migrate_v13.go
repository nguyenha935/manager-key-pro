package store

import (
	"fmt"
	"log"
)

// migrateV13 upgrades schema v12 -> v13 (2026-08-26). Chỉ SỬA NHÃN.
//
// Q43 đặt tên upstream_model_disabled — vẫn là PHÁN quá câu gốc của upstream:
// cùng một câu "model is disabled" có thể là ngừng phục vụ lẫn quá tải tạm
// thời, plugin không đọc được ý định của họ. Q44 đổi thành
// upstream_model_rejected (upstream TỪ CHỐI model — đúng điều duy nhất câu lỗi
// nói được), và tách hai nguyên nhân trước đây bị gộp sai:
//   - connection_broken: đứt kết nối GIỮA lúc nhận response
//     ("read: connection reset by peer") — token có thể đã sinh một phần, nên
//     đây không phải "upstream đang lỗi".
//   - upstream_overloaded: 503 mà câu chữ KHÔNG nói gì về auth
//     ("Endpoint is unavailable") — trước đây classifyStatus đoán mò thành
//     auth_unavailable.
func (d *DB) migrateV13() error {
	resRename, errRename := d.sql.Exec(`
		UPDATE request_logs SET error_code = 'upstream_model_rejected'
		 WHERE error_code IN ('model_disabled', 'upstream_model_disabled')`)
	if errRename != nil {
		return fmt.Errorf("migrate v13 rename: %w", errRename)
	}
	if n, errRows := resRename.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v13: doi %d hang -> upstream_model_rejected", n)
	}

	resBroken, errBroken := d.sql.Exec(`
		UPDATE request_logs SET error_code = 'connection_broken'
		 WHERE error_code IN ('upstream_failing', 'upstream_other', 'no_tokens')
		   AND (error_message LIKE '%connection reset by peer%'
		     OR error_message LIKE '%broken pipe%'
		     OR error_message LIKE '%unexpected EOF%')`)
	if errBroken != nil {
		return fmt.Errorf("migrate v13 recode broken: %w", errBroken)
	}
	if n2, errRows := resBroken.RowsAffected(); errRows == nil && n2 > 0 {
		log.Printf("[mkp] migrate v13: gan connection_broken cho %d hang dut ket noi", n2)
	}

	resOverload, errOverload := d.sql.Exec(`
		UPDATE request_logs SET error_code = 'upstream_overloaded'
		 WHERE error_code = 'auth_unavailable'
		   AND error_message NOT LIKE '%auth_unavailable%'
		   AND error_message NOT LIKE '%no auth available%'`)
	if errOverload != nil {
		return fmt.Errorf("migrate v13 recode overloaded: %w", errOverload)
	}
	if n3, errRows := resOverload.RowsAffected(); errRows == nil && n3 > 0 {
		log.Printf("[mkp] migrate v13: gan upstream_overloaded cho %d hang 503 khong phai auth", n3)
	}

	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 13 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v13 stamp version: %w", errVersion)
	}
	return nil
}
