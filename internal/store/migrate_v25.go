package store

import (
	"fmt"
	"log"
)

// migrateV25 nâng schema v24 -> v25 (2026-09-01).
//
// MỘT cột: request_bytes — ĐỘ DÀI THẬT của thân request, đo TRƯỚC khi cắt.
//
// VÌ SAO CẦN, và vì sao request_context không làm được việc này: cột đó là bản
// LƯU ĐỂ HIỂN THỊ và bị capExcerpt chặn ở 32KB (logging.MaxBodyCapture). Đường
// tự đếm lại lấy chính chuỗi đã cắt đó chia 4, nên với mọi prompt vượt trần nó
// không đo prompt — nó đo CÁI TRẦN.
//
// Đo trên hệ thật 2026-09-01, và đây là con số làm lộ ra lỗi: TẤT CẢ 164 hàng
// mang usage_source='estimated' ghi ĐÚNG MỘT giá trị 8.195 token vào — không một
// hàng nào khác — dù thân phản hồi của chúng trải từ 207 tới 65.579 byte. 8.195
// không phải ước lượng của bất kỳ prompt nào: 32.768 byte trần + 14 byte nhãn
// "…[truncated]" = 32.782, chia 4 đúng bằng 8.195. Và 160/164 hàng đó có
// request_context bị cắt thật, 4 hàng còn lại không lưu thân request nào.
//
// Chạy lại parser hiện tại lên thân của 9 hàng trong nhóm: 36.575 / 75.760 /
// 76.774 / 84.618 / 104.324 / 113.651 / 147.863 / 152.972 / 266.637 token vào,
// tất cả sạch và không nhập nhằng — trung bình 118.796 so với 8.195 đang hiển
// thị, tức thấp hơn thật khoảng 14 lần. Mọi lượt Claude Code đều vượt trần nên
// cả nhóm bị đóng đinh ở đúng con số đó.
//
// Cột này giữ số đo, không giữ nội dung: ước lượng theo khuôn 9Router
// (estimateInputTokens: JSON.stringify(body).length / 4) chỉ cần ĐỘ DÀI. Nên
// bảng log không phải lưu thêm một byte nội dung khách hàng nào để đo đủ 100%
// context, và trần 32KB của request_context giữ nguyên cho việc hiển thị.
//
// Hàng CŨ được điền từ chính request_context, nhưng CHỈ khi chuỗi đó chưa bị
// cắt: khi đó độ dài đã lưu ĐÚNG BẰNG độ dài gốc. Hàng đã bị cắt thì độ dài
// gốc đã bị bỏ đi trước khi có cột này và không nguồn nào giữ lại — điền
// 32.782 cho chúng là ghi lại đúng con số sai vào một cột mới.
func (d *DB) migrateV25() error {
	hasBytes, errCheck := d.columnExists("request_logs", "request_bytes")
	if errCheck != nil {
		return fmt.Errorf("migrate v25 check request_bytes: %w", errCheck)
	}
	if hasBytes {
		// Cột đã có: vẫn PHẢI đóng dấu phiên bản, cùng lý do đã ghi ở v24 —
		// trả nil sớm mà không đóng dấu thì migration này chạy lại mỗi lần boot.
		if _, errStamp := d.sql.Exec(`UPDATE schema_meta SET version = 25 WHERE id = 1`); errStamp != nil {
			return fmt.Errorf("migrate v25 set version: %w", errStamp)
		}
		return nil
	}
	if _, errAdd := d.sql.Exec(
		`ALTER TABLE request_logs ADD COLUMN request_bytes INTEGER NOT NULL DEFAULT 0`,
	); errAdd != nil {
		return fmt.Errorf("migrate v25 add request_bytes: %w", errAdd)
	}
	log.Printf("[mkp] migrate v25: them cot request_bytes (do dai that cua than request)")

	// Điền cho hàng còn thân CHƯA bị cắt. Nhãn cắt do logging.capExcerpt gắn vào
	// cuối chuỗi; hàng nào không mang nó thì chuỗi đã lưu là chuỗi nguyên vẹn.
	//
	// LENGTH(CAST(... AS BLOB)) đếm BYTE; LENGTH() trên TEXT đếm KÝ TỰ. Hai con số
	// khác nhau thật trên dữ liệu này: 4.522/4.551 hàng có thân chứa ký tự
	// ngoài ASCII, và hàng lệch nhất có 1,12 byte một ký tự. Cột này là bản ghi của
	// len(body) trong Go — một số BYTE — nên hai đường điền phải đếm cùng một thứ,
	// nếu không hàng cũ và hàng mới mang hai đơn vị dưới cùng một tên cột.
	res, errFill := d.sql.Exec(`
		UPDATE request_logs SET request_bytes = LENGTH(CAST(request_context AS BLOB))
		 WHERE COALESCE(request_bytes,0) = 0
		   AND COALESCE(request_context,'') <> ''
		   AND request_context NOT LIKE '%` + requestTruncMarker + `'`)
	if errFill != nil {
		return fmt.Errorf("migrate v25 dien request_bytes: %w", errFill)
	}
	if n, errRows := res.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v25: %d hang co than request nguyen ven -> request_bytes", n)
	}
	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 25 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v25 set version: %w", errVersion)
	}
	return nil
}
