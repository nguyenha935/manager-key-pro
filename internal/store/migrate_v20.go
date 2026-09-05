package store

import (
	"fmt"
	"log"
)

// migrateV20 upgrades schema v19 -> v20 (2026-08-29). Thêm cột, không sửa dữ liệu.
//
// VÌ SAO CẦN CỘT RIÊNG cho token vào đọc lại được từ thân phản hồi, thay vì cộng
// thẳng vào input_tokens:
//
//  1. AttachUsage CỘNG DỒN token (`input_tokens = request_logs.input_tokens +
//     excluded.input_tokens`) vì một request có thể có nhiều usage record. Nếu
//     phép cứu ghi vào cùng cột đó thì một usage record về muộn sẽ cộng thêm lần
//     nữa, và hàng log báo gấp đôi token vào — sai theo hướng khó phát hiện nhất
//     vì con số vẫn "hợp lý".
//
//  2. Con số cứu được là SUY RA từ thân phản hồi, không phải do host khai. Giữ
//     nó ở cột riêng nghĩa là luôn trả lời được "số này ở đâu ra": input_tokens
//     là điều host nói, recovered_input_tokens là điều plugin đọc lại. Trộn hai
//     thứ vào một cột là mất vĩnh viễn khả năng đối chiếu — và chính phép đối
//     chiếu đó vừa phát hiện ra 24 hàng usage bị gán sai request.
//
//  3. Tiền KHÔNG đổi. cost đã tính khi usage record về; cứu token vào chỉ sửa
//     chỗ HIỂN THỊ khối lượng đã phục vụ. Cột riêng làm điều đó rõ ràng trong
//     schema, không phải chỉ trong lời hứa.
//
// recovery_state ghi ĐÃ XÉT hàng này chưa, để vòng dọn không đọc lại một hàng đã
// kết luận là không cứu được: rỗng = chưa xét, 'ok' = đã điền, 'none' = thân không
// khai token vào, 'ambiguous' = thân mang nhiều giá trị khác nhau (khung của nhiều
// lượt gọi trộn vào một hàng) nên không con số nào thuộc riêng hàng này.
//
// ALTER TABLE ADD COLUMN của SQLite là O(1) — chỉ ghi lại lược đồ, không chép
// bảng — nên hai câu này ĐƯỢC PHÉP nằm ở boot. (Khác hẳn Q49b: việc quét/UPDATE
// toàn bảng phải ở janitor, xem chú thích trong startJanitor.)
func (d *DB) migrateV20() error {
	hasTokens, errTokens := d.columnExists("request_logs", "recovered_input_tokens")
	if errTokens != nil {
		return fmt.Errorf("migrate v20 check recovered_input_tokens: %w", errTokens)
	}
	if !hasTokens {
		if _, errAdd := d.sql.Exec(
			`ALTER TABLE request_logs ADD COLUMN recovered_input_tokens INTEGER NOT NULL DEFAULT 0`,
		); errAdd != nil {
			return fmt.Errorf("migrate v20 add recovered_input_tokens: %w", errAdd)
		}
		log.Printf("[mkp] migrate v20: them cot recovered_input_tokens")
	}
	hasState, errState := d.columnExists("request_logs", "recovery_state")
	if errState != nil {
		return fmt.Errorf("migrate v20 check recovery_state: %w", errState)
	}
	if !hasState {
		if _, errAdd := d.sql.Exec(
			`ALTER TABLE request_logs ADD COLUMN recovery_state TEXT NOT NULL DEFAULT ''`,
		); errAdd != nil {
			return fmt.Errorf("migrate v20 add recovery_state: %w", errAdd)
		}
		log.Printf("[mkp] migrate v20: them cot recovery_state")
	}
	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 20 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v20 stamp version: %w", errVersion)
	}
	return nil
}
