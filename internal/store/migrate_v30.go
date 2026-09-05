package store

import (
	"fmt"
	"log"
)

// migrateV30 thêm bốn cột, tất cả cho MỘT việc: đếm token được ngay khi lượt gọi
// kết thúc, và biết hàng này có phải một lượt gọi thật hay không.
//
//	request_path         đường HTTP host nhận (CPA gửi sẵn, mkp chưa bao giờ đọc)
//	request_kind         'chat' hay 'count_tokens' — phân loại RÚT RA từ đường đó
//	request_chars        SỐ KÝ TỰ của thân request, đếm ở intercept_before
//	served_content_chars số ký tự nội dung upstream ĐÃ TRẢ, cộng dồn theo từng khung
//
// VÌ SAO request_kind. /v1/messages/count_tokens là một lượt gọi ĐẾM: nó không
// sinh token, không có usage record, và host báo succeeded. mkp không phân biệt
// được nên hàng của nó: (1) bị kết luận 'failed/upstream_no_reply' — đo 2026-09-05:
// 80/86 hàng; (2) tệ hơn, attempt của nó nằm trong hàng đợi Claim và ĐÃ ăn usage
// của request khác — 6 hàng count mang 66.703 token vào và 2,019 credit cho một
// thân 22.559 byte (0,34 byte/token, bất khả).
//
// VÌ SAO request_chars chứ không dùng request_bytes đã có. 9Router đếm tạm bằng
// JSON.stringify(body).length / 4 — length của JS là số ĐƠN VỊ MÃ, không phải byte.
// Với thân toàn ASCII hai con số bằng nhau, nhưng một ký tự tiếng Việt là 3 byte và
// 1 ký tự: đo bằng byte thì mọi prompt tiếng Việt bị đếm phồng gần gấp ba.
// request_bytes vẫn giữ nguyên vai trò THƯỚC KIỂM CHÉO (InputTokensPlausible), nó
// chỉ không còn là nguồn của phép chia.
//
// VÌ SAO served_content_chars. Chiều RA đang đếm bằng cách đọc lại cột
// response_body, mà cột đó bị chặn ở 64KB (đầu 32 + đuôi 32). Mọi stream dài hơn
// thế bị đếm thiếu đúng phần giữa đã cắt, và cắt càng nhiều thì thiếu càng nhiều —
// sai số một chiều, luôn về phía thất thu. Cộng dồn ngay lúc khung đi qua thì con
// số không phụ thuộc trần lưu trữ.
//
// Cột này được cộng TRONG CÙNG câu UPDATE nối thân (AppendResponseBody), không
// bằng một câu riêng: mỗi khung SSE là một lần giành khoá ghi SQLite, và đường nối
// thân đã là nguồn nghẽn khoá lớn nhất của plugin (đo 2026-09-05: 2,767ms mỗi lần
// ở mức trần, ~917 nghìn lần trong 15 ngày). Thêm một câu nữa là nhân đôi nó.
func (d *DB) migrateV30() error {
	columns := []struct{ table, name, typ string }{
		{"request_logs", "request_path", "TEXT"},
		{"request_logs", "request_kind", "TEXT"},
		{"request_logs", "request_chars", "INTEGER NOT NULL DEFAULT 0"},
		{"request_logs", "served_content_chars", "INTEGER NOT NULL DEFAULT 0"},
	}
	for _, c := range columns {
		has, errCheck := d.columnExists(c.table, c.name)
		if errCheck != nil {
			return fmt.Errorf("migrate v30 check %s.%s: %w", c.table, c.name, errCheck)
		}
		if has {
			continue
		}
		if _, errAdd := d.sql.Exec("ALTER TABLE " + c.table + " ADD COLUMN " + c.name + " " + c.typ); errAdd != nil {
			return fmt.Errorf("migrate v30 add %s.%s: %w", c.table, c.name, errAdd)
		}
		log.Printf("[mkp] migrate v30: them cot %s.%s", c.table, c.name)
	}
	// Hàng CŨ không có số ký tự nào để điền — không có bản lưu nào của thân
	// nguyên vẹn. Điền bằng request_bytes là dựng một con số suy ra rồi để mọi
	// tầng sau đọc nó như số đo. Để 0: bậc đếm có nhánh dự phòng đọc
	// request_bytes đúng cho những hàng đó, và nhánh ấy tự tắt khi cột có số.
	if _, errStamp := d.sql.Exec(`UPDATE schema_meta SET version = 30 WHERE id = 1`); errStamp != nil {
		return fmt.Errorf("migrate v30 stamp: %w", errStamp)
	}
	return nil
}
