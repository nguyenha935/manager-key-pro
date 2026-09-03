package store

import (
	"fmt"
	"log"
)

// migrateV24 nâng schema v23 -> v24 (2026-09-01).
//
// MỘT cột: usage_source — NGUỒN của con số token, đi kèm chính con số đó.
//
// VÌ SAO CẦN, và vì sao recovery_state không làm được việc này: cột đó đang mang
// BA việc cùng lúc — cửa gác của vòng cứu (rỗng = còn phải xét), kết luận về thân
// ('none'/'ambiguous' = đã đọc thân rồi), và ngầm là nhãn nguồn ('ok' = số đọc
// lại từ thân). Một cột ba việc thì không thể vừa ghi một con số ƯỚC LƯỢNG vừa
// nói rõ đó là ước lượng: nhãn nào cũng đã có nghĩa khác.
//
// Khuôn lấy từ 9Router (patch của anh Hà, zzzz-api-key-management-and-quota):
// usageSource ghi "provider-usage" | "token-estimated" vào DB, hiện lên UI ở
// RequestDetailsTab, và cờ estimated được giữ xuyên qua normalize/merge/canonical
// vì "estimated is provenance, not a token field" (usageTracking.js). Không có
// nhãn thì admin không phân biệt được số thật với số suy ra, và một con số suy ra
// không có nhãn là một lời nói dối im lặng.
//
// Bốn giá trị, đúng bằng số cách mkp có thể biết một con số:
//
//	'' (rỗng)   chưa kết luận gì — hàng còn đang chờ, hoặc hàng cũ trước bản này
//	'host'      đường usage của host mang số về (usage_records → AttachUsage)
//	'body'      plugin đọc lại từ thân phản hồi upstream gửi (vòng cứu Q52)
//	'estimated' không nguồn nào báo, plugin TỰ ĐẾM từ thân + request_context
//
// Thứ tự tin cậy giảm dần, và nó là thứ tự MỘT CHIỀU: đã có 'host' thì không bao
// giờ hạ xuống 'body'/'estimated'.
//
// Hàng CŨ được đóng dấu ngay trong migration, suy ra từ những cột đã có — không
// đoán: recovery_state='ok' nghĩa là chính vòng cứu đã ghi số đó từ thân, còn
// hàng có token mà không phải vậy thì số đến từ host.
func (d *DB) migrateV24() error {
	hasSource, errCheck := d.columnExists("request_logs", "usage_source")
	if errCheck != nil {
		return fmt.Errorf("migrate v24 check usage_source: %w", errCheck)
	}
	if hasSource {
		// Cột đã có (bản trước chạy nửa đường, hoặc DB mới dựng từ schema đủ): vẫn
		// PHẢI đóng dấu phiên bản. Trả nil sớm mà không đóng dấu thì schema_meta
		// đứng ở 23 vĩnh viễn và migration này chạy lại mỗi lần boot — hai câu
		// UPDATE toàn bảng mỗi lần khởi động, đúng lỗi Q49b đã đo (khoá ghi hàng
		// phút, CPA trả 502).
		if _, errStamp := d.sql.Exec(`UPDATE schema_meta SET version = 24 WHERE id = 1`); errStamp != nil {
			return fmt.Errorf("migrate v24 set version: %w", errStamp)
		}
		return nil
	}
	if _, errAdd := d.sql.Exec(
		`ALTER TABLE request_logs ADD COLUMN usage_source TEXT`,
	); errAdd != nil {
		return fmt.Errorf("migrate v24 add usage_source: %w", errAdd)
	}
	log.Printf("[mkp] migrate v24: them cot usage_source (nguon cua con so token)")

	// Đóng dấu 'body' TRƯỚC: điều kiện của nó hẹp hơn và chắc chắn hơn (chính vòng
	// cứu đã ghi cột recovered_input_tokens), nên câu sau chỉ còn phải xét phần còn
	// lại. Làm ngược thứ tự thì câu 'host' quét cả nhóm này rồi câu 'body' phải ghi
	// đè — hai câu tranh nhau một hàng.
	resBody, errBody := d.sql.Exec(`
		UPDATE request_logs SET usage_source = 'body'
		 WHERE usage_source IS NULL
		   AND COALESCE(recovered_input_tokens,0) + COALESCE(recovered_output_tokens,0) > 0`)
	if errBody != nil {
		return fmt.Errorf("migrate v24 dong dau body: %w", errBody)
	}
	if n, errRows := resBody.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v24: %d hang co so doc lai tu than -> usage_source='body'", n)
	}

	resHost, errHost := d.sql.Exec(`
		UPDATE request_logs SET usage_source = 'host'
		 WHERE usage_source IS NULL
		   AND COALESCE(input_tokens,0) + COALESCE(output_tokens,0)
		       + COALESCE(cache_read_tokens,0) + COALESCE(cache_creation_tokens,0) > 0`)
	if errHost != nil {
		return fmt.Errorf("migrate v24 dong dau host: %w", errHost)
	}
	if n, errRows := resHost.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v24: %d hang co so cua host -> usage_source='host'", n)
	}
	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 24 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v24 set version: %w", errVersion)
	}
	return nil
}
