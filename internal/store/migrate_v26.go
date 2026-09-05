package store

import (
	"fmt"
	"log"
)

// migrateV26 nâng schema v25 -> v26 (2026-09-01): XOÁ, không thêm.
//
// Bỏ cột recovery_state và ba khoá con trỏ. Đây là bản duy nhất trong chuỗi này
// làm bảng NHỎ đi, và lý do nằm ở chính những gì đo được trên hệ thật.
//
// 1. CỘT recovery_state MANG BA VIỆC MỘT LÚC — cửa gác của vòng cứu, kết luận về
// thân phản hồi, và ngầm là nhãn nguồn của con số. Chú thích của migrate_v24.go đã
// viết ra điều đó khi thêm cột usage_source để gánh việc thứ ba. Hai việc còn lại
// không cần một cột: cửa gác là chính các cột token (hàng có token thì tự rời tập
// ứng viên), còn "đã đọc thân rồi" thì đọc lại là rẻ và cho cùng kết quả.
//
// Giữ nó lại thì nó thành một lời khẳng định có thể ra đời TRƯỚC bằng chứng, và vì
// nó cũng là cửa gác nên lời khẳng định sai khoá luôn hàng đó. Ma trận trạng thái
// đo được ngay trước bản này có 13 tổ hợp cho một câu hỏi chỉ có HAI nhánh:
//
//	host/(rỗng) 15544   (rỗng)/(rỗng) 4921   host/superseded 3764   body/ok 511
//	(rỗng)/none 292     estimated/none 152   (rỗng)/superseded 113  host/none 54
//	body/ambiguous 37   host/skipped 31      host/ambiguous 27      body/superseded 22
//	estimated/(rỗng) 1
//
// 'host/none' (54 hàng) là vô nghĩa nhất: host ĐÃ khai token — hàng 76796 khai
// 186.185, hàng 76820 khai 197.277 — mà cột kia vẫn nói "đã đọc thân, thân không
// khai gì". Sau bản này còn ĐÚNG ba giá trị: host | body | estimated.
//
// 2. BA CON TRỎ BỊ BỎ. q52_recovery_cursor + q52_recovery_standard: con trỏ một
// chiều dùng cho câu hỏi "hàng này đếm được token chưa" — mà câu đó hôm nay là
// "chưa" và lát sau có thể là "được". Đo được 12 hàng chết vĩnh viễn vì con trỏ
// (81815) đã đi qua chúng: succeeded, thân đã đóng, request_bytes 656.527–756.997
// byte nằm sẵn, token hiện 0, chấm đỏ. q53_retry_label_cursor: vòng gán nhãn thử
// lại đã bị bỏ hẳn — ClassifyFinal sinh nhãn đó từ bằng chứng chuỗi attempt, và
// hai đường cùng ghi một cặp cột là lý do cùng một kết quả hiện hai nhãn khác nhau.
//
// KHÔNG có câu UPDATE toàn bảng nào ở đây: vòng cứu mới tự sửa dần theo lô, đúng
// bài học Q49b (một câu quét cả bảng giữ khoá ghi hàng phút, CPA không mở được cổng
// và cả hệ thống trả 502).
func (d *DB) migrateV26() error {
	hasState, errCheck := d.columnExists("request_logs", "recovery_state")
	if errCheck != nil {
		return fmt.Errorf("migrate v26 check recovery_state: %w", errCheck)
	}
	if hasState {
		// DROP COLUMN cần SQLite 3.35+; driver hiện tại là 3.53. Lỗi ở đây KHÔNG
		// được làm migration thất bại: cột thừa là vô hại (không mã nào còn đọc hay
		// ghi nó), còn trả lỗi thì plugin không boot được — đánh đổi sai hoàn toàn.
		if _, errDrop := d.sql.Exec(
			`ALTER TABLE request_logs DROP COLUMN recovery_state`,
		); errDrop != nil {
			log.Printf("[mkp] migrate v26: khong bo duoc cot recovery_state (%v) — de lai, khong con ma nao doc no", errDrop)
		} else {
			log.Printf("[mkp] migrate v26: bo cot recovery_state (mot cot ba viec)")
		}
	}
	// Khoá viết nguyên văn: hằng của chúng đã bị xoá cùng bộ máy con trỏ.
	for _, key := range []string{
		"q52_recovery_cursor",
		"q52_recovery_standard",
		"q53_retry_label_cursor",
	} {
		if _, errDel := d.sql.Exec(`DELETE FROM settings WHERE key = ?`, key); errDel != nil {
			return fmt.Errorf("migrate v26 delete %s: %w", key, errDel)
		}
	}
	log.Printf("[mkp] migrate v26: bo 3 con tro mot chieu (cua gac gio la dieu kien ung vien)")
	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 26 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v26 set version: %w", errVersion)
	}
	return nil
}
