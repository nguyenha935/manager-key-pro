package store

import (
	"fmt"
	"log"
)

// migrateV31 thêm hai thứ, cả hai cho MỘT việc: làm cho "đã thu tiền request này
// chưa" trở thành một câu hỏi mà CƠ SỞ DỮ LIỆU trả lời, không phải câu hỏi mà hai
// đường tính tiền tự hỏi nhau rồi cùng trả lời "chưa".
//
//	usage_records.charged_units  số ĐƠN VỊ đã trừ vào gói cho hàng usage này
//	bảng charge_claims           một hàng cho mỗi request đã có ai đó nhận thu
//
// ── VÌ SAO CẦN, đo trên hệ thật ───────────────────────────────────────────────
//
// mkp có HAI đường tự quyết định thu tiền cho cùng một request:
//
//	usage.handle      → billing.Charge          (số của host)
//	request.complete  → chargeRecoveredRow      (số plugin tự đọc / tự đếm)
//
// Cả hai theo khuôn ĐỌC-RỒI-GHI: đọc xem bên kia thu chưa, thấy chưa thì thu. Giữa
// lúc đọc và lúc ghi, mỗi bên còn phải tra giá, settle hold, trừ gói — mấy chục
// milligiây. Nên hai bên đọc cùng một trạng thái "chưa ai thu" rồi cùng thu.
//
// Đo trên bản mkp ngày 2026-09-06 (từ 00:25:57), 28 hàng usage mang cả hai lần thu
// trên 27 request. Chia theo chiều:
//
//	21 hàng  plugin thu trước, usage host về sau — trễ tới 32 GIÂY
//	 6 hàng  usage host ĐÃ CÓ trước khi plugin thu, cách 8-107ms
//
// Sáu hàng sau là chỗ vế chặn hiện tại lẽ ra phải bắt: nó đã hỏi đúng bảng
// usage_records (bảng mà chính máy tính tiền ghi trong cùng giao dịch với việc trừ
// tiền), nhưng hỏi rồi mới ghi thì vẫn trượt. Hàng ac03e46d: host ghi lúc ...648990,
// plugin ghi lúc ...649039 — cách 49ms, và cột cost của hàng log mang 394.000 + 394.000.
//
// ── VÌ SAO charge_claims chứ không siết thêm câu hỏi ──────────────────────────
//
// Một vế chặn chặt hơn vẫn là một vế ĐỌC. Chỉ có một thứ trong SQLite phân xử được
// hai bên chạy song song mà không cần bên nào tin bên nào: một khoá CHÍNH. INSERT
// vào charge_claims thành công đúng MỘT lần cho mỗi request; bên trượt nhận
// RowsAffected = 0 và không thu. Đó không phải "kiểm tra tốt hơn", đó là đổi câu
// hỏi từ "bên kia thu chưa" (đọc, đua được) sang "tôi có phải người đầu tiên"
// (ghi, không đua được).
//
// KHOÁ CHỈ GÁC ĐƯỜNG ƯỚC LƯỢNG. Đường của host KHÔNG đi qua đây: một request bị CPA
// retry có nhiều lượt gọi, mỗi lượt một usage record với ref_id riêng
// ('usage:<rid>:<n>'), và cả ba lượt đều phải thu. Cho host giành khoá là chặn oan
// lượt thứ hai trở đi — đúng lớp lỗi đang sửa, chỉ đổi chiều. Vì vậy claimed_by
// hôm nay chỉ có một giá trị thật ('estimated'), và cột đó tồn tại để hàng dữ liệu
// tự nói ai đã giành, thay vì để người đọc phải suy từ chỗ gọi.
//
// ── VÌ SAO charged_units ──────────────────────────────────────────────────────
//
// Hàng usage hôm nay lưu TIỀN (cost, micro-credit) nhưng không lưu SỐ ĐƠN VỊ đã
// trừ vào gói. Hai con số đó khác nhau: gói đo bằng credit, token, hay REQUEST
// (dimension), và với gói dimension='request' thì một lượt gọi trừ đúng 1 đơn vị
// bất kể tiền là 394.000 hay 1.302.435 micro.
//
// Suy lại số đơn vị từ dimension là SUY: consumePackages có thể chỉ phủ được một
// phần (gói hết chỗ giữa đường), nên số thật đã trừ chỉ có chính lúc trừ mới biết.
// Ghi nó ngay lúc đó là điều kiện để bước hoàn ngược (làm sau, khi đã nghiên cứu kỹ
// hơn) hoàn về ĐÚNG số đã lấy, không phải một con số dựng lại.
//
// Cột này CHƯA có ai đọc trong bản này. Nó được thêm bây giờ vì nó phải được ghi
// từ lúc bắt đầu ghi mới có dữ liệu để dùng: thêm sau thì mọi hàng usage sinh giữa
// hai bản đều trống, và vế hoàn ngược lại phải suy đúng cái nó ra đời để khỏi suy.
func (d *DB) migrateV31() error {
	hasUnits, errCheck := d.columnExists("usage_records", "charged_units")
	if errCheck != nil {
		return fmt.Errorf("migrate v31 check usage_records.charged_units: %w", errCheck)
	}
	if !hasUnits {
		if _, errAdd := d.sql.Exec(
			`ALTER TABLE usage_records ADD COLUMN charged_units INTEGER NOT NULL DEFAULT 0`); errAdd != nil {
			return fmt.Errorf("migrate v31 add usage_records.charged_units: %w", errAdd)
		}
		log.Printf("[mkp] migrate v31: them cot usage_records.charged_units")
	}
	// Hàng CŨ để 0, không suy lại từ dimension. 0 ở đây đọc được đúng nghĩa "không
	// biết đã trừ bao nhiêu đơn vị", còn một con số suy ra thì đọc như số đo và vế
	// hoàn ngược sẽ hoàn theo nó.
	statements := []string{
		// request_id là KHOÁ CHÍNH, không phải một cột thường có index: đó chính là
		// vế phân xử. Một request chỉ có một hàng ở đây, và INSERT thứ hai thất bại.
		`CREATE TABLE IF NOT EXISTS charge_claims (
			request_id  TEXT PRIMARY KEY,
			claimed_by  TEXT NOT NULL,
			claimed_at  INTEGER NOT NULL
		)`,
		// Dọn theo tuổi cần một đường quét theo thời gian. Bảng này lớn cùng nhịp
		// với request_logs, và logging.Purge đã có TTL cho hàng log.
		`CREATE INDEX IF NOT EXISTS idx_charge_claims_time ON charge_claims(claimed_at)`,
	}
	for _, statement := range statements {
		if _, errExec := d.sql.Exec(statement); errExec != nil {
			return fmt.Errorf("migrate v31 (%s): %w", statement, errExec)
		}
	}
	log.Printf("[mkp] migrate v31: bang charge_claims san sang")
	if _, errStamp := d.sql.Exec(`UPDATE schema_meta SET version = 31 WHERE id = 1`); errStamp != nil {
		return fmt.Errorf("migrate v31 stamp: %w", errStamp)
	}
	return nil
}
