package store

import (
	"fmt"
	"log"
)

// migrateV22 nâng schema v21 -> v22 (2026-08-30).
//
// THÊM CỘT, không sửa dữ liệu: recovered_output_tokens — token RA plugin đọc lại
// được từ thân phản hồi, mô phỏng đúng khuôn recovered_input_tokens của v20.
//
// VÌ SAO PHẢI CỘT RIÊNG thay vì ghi thẳng vào output_tokens như bản đầu của phần
// token-ra này đã làm:
//
//  1. AttachUsage CỘNG DỒN token (`output_tokens = request_logs.output_tokens +
//     excluded.output_tokens`) vì một request có thể có nhiều usage record. Nếu
//     phép cứu ghi vào cùng cột đó thì usage về muộn sẽ cộng thêm lần nữa. Đây
//     không phải suy đoán: đo trên DB thật, 367 hàng có usage record về SAU
//     khi hàng log sinh (trễ trung bình ~1,2 giây) — tức đường đua này có thật
//     và chạy mỗi ngày. Với token vào, đúng lỗi này đã sinh ra hàng 39624 (in
//     159.358 VÀ cứu 117.508 cho cùng một lượt) và phải sửa bằng cột riêng.
//
//  2. Con số cứu được là SUY RA từ thân, không phải do host khai. Cột riêng giữ
//     cho output_tokens là "điều host nói" — phép đối chiếu hai nguồn là cách em
//     tìm ra 15 hàng mất token ra (6.328 token) và 24 usage bị gán sai request.
//
// Câu thứ hai đặt lại con trỏ q52: vòng cứu VỪA HỌC ĐỌC TOKEN RA, con trỏ đã đi
// hết bảng, không reset thì 15 hàng kia nằm sau lưng nó vĩnh viễn.
//
// CHI PHÍ BOOT: ALTER TABLE ADD COLUMN là O(1) (chỉ ghi lại lược đồ, không chép
// bảng — đo trên DB thật 145MB là 38ms), và một câu UPDATE trên bảng settings.
// Đúng luật Q49b: việc quét/UPDATE toàn bảng phải nằm ở janitor, không ở boot.
func (d *DB) migrateV22() error {
	hasOut, errOut := d.columnExists("request_logs", "recovered_output_tokens")
	if errOut != nil {
		return fmt.Errorf("migrate v22 check recovered_output_tokens: %w", errOut)
	}
	if !hasOut {
		if _, errAdd := d.sql.Exec(
			`ALTER TABLE request_logs ADD COLUMN recovered_output_tokens INTEGER NOT NULL DEFAULT 0`,
		); errAdd != nil {
			return fmt.Errorf("migrate v22 add recovered_output_tokens: %w", errAdd)
		}
		log.Printf("[mkp] migrate v22: them cot recovered_output_tokens")
	}
	if errCursor := d.Settings().SetInt("q52_recovery_cursor", +0); errCursor != nil {
		return fmt.Errorf("v22 reset recovery cursor: %w", errCursor)
	}
	if _, errStamp := d.sql.Exec(`UPDATE schema_meta SET version = 22 WHERE id = 1`); errStamp != nil {
		return fmt.Errorf("v22 stamp version: %w", errStamp)
	}
	return nil
}
