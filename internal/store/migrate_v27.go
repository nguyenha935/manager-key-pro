package store

import (
	"fmt"
	"log"
)

// migrateV27 nâng schema v26 -> v27 (2026-09-02): DỌN HẬU QUẢ CỦA VIỆC TIN MỘT
// NGUỒN MÀ KHÔNG ĐỐI CHIẾU.
//
// Bản v27 không thêm cột nào. Nó sửa lại DỮ LIỆU mà ba lỗi cũ đã ghi sai, và cả ba
// đều cùng một gốc: một con số được tin vì nó đến từ đúng đường, không vì nó đúng.
//
// 1. HÀNG MANG SỐ KHAI KHÔNG THỂ ĐÚNG được mở lại cho vòng đếm.
//
// 107 hàng qua openai-compatible-hermesgate mang input_tokens = 20 cho request
// 457.000–506.312 byte — 25.315 byte một token, trong khi mọi tokenizer thật đo
// được trên bảng này nằm 0,33–5,31. Nhà cung cấp trả về một khung usage soạn sẵn
// {"completion_tokens":5,"prompt_tokens":20,"total_tokens":25} cho mọi request lớn.
// Vì cột input_tokens không còn bằng 0, ĐIỀU KIỆN ỨNG VIÊN của vòng cứu đọc "hàng
// này đã có số, xong việc", nên 45.720.591 byte prompt đứng vĩnh viễn ở 2.140 token
// và thu 136.982 micro thay vì ~68 credit.
//
// Migration này KHÔNG tự đếm lại — nó chỉ ĐẶT LẠI ba cột token của host về 0 để
// hàng trở lại tập ứng viên, rồi vòng cứu ở janitor đếm chúng bằng đúng đường mà
// hàng mới đi. Không có bản đếm thứ hai ở đây.
//
// Số khai KHÔNG BỊ MẤT: nó vẫn nằm nguyên ở usage_records và request_attempts —
// đúng chỗ của một con số per-attempt do host gửi.
//
// 2. TIỀN ĐÃ THU BỊ MỒ CÔI được trả về đúng request.
//
// Đường tự đếm gọi billing.Charge, mà hàm đó phải đi TÌM chủ (claim một attempt) vì
// usage record của host không mang request_id. Attempt của hàng tự đếm thường ĐÃ bị
// usage 0-token của host claim, nên Claim rơi về hàng đợi theo key và không khớp gì
// — 179 hàng usage thu 118.740.500 micro nằm ở ref 'usage:orphan:<ms>'. Cờ billed
// mà mọi trang đọc lấy từ usage_records THEO request_id, nên hàng đã thu đủ tiền
// vẫn hiện badge "chưa thu được".
//
// Ghép lại bằng bộ ba (input_tokens, output_tokens, cost) khớp CHÍNH XÁC một hàng
// log 'estimated': đo trên bảng thật, 179/179 hàng orphan có tiền khớp ĐÚNG MỘT
// hàng log, 0 hàng khớp hai hàng. Bộ ba đó là dấu vân tay đủ hẹp vì cost được tính
// từ chính hai con số kia qua bậc thang giá.
//
// 3. CON SỐ TỰ ĐẾM BỊ GÁN CHO REQUEST KHÁC được xoá khỏi attempt.
//
// Cùng một gốc với (2): khi Claim rơi về hàng đợi theo key, nó bắt attempt của một
// REQUEST KHÁC đang chạy trên cùng credential. Đo được 42 hàng — hàng 83565 mang
// 289.332 token trong khi attempt của chính nó ghi 72.929, và hàng 83572 mang đúng
// cặp ngược lại. Không dọn thì vòng tổng hợp của janitor thời đó
// (ReaggregateRequestLogs — ĐÃ XOÁ khỏi nguồn cùng janitor, đừng đi tìm) đổ con số
// suy ra đó lên hàng của người khác như thể host đã đo.
//
// Đường sinh của cả ba đã bịt ở bản này: store.InputTokensPlausible (kiểm chéo mọi
// con số vào), billing.ChargeEstimated (biết chủ thì không đi tìm chủ), và
// recordInput.notAttempt (số của hàng request không đội attempt_no của một lượt gọi).
func (d *DB) migrateV27() error {
	if errReopen := d.v27ReopenImplausibleRows(); errReopen != nil {
		return errReopen
	}
	if errAdopt := d.v27AdoptOrphanEstimateCharges(); errAdopt != nil {
		return errAdopt
	}
	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 27 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v27 set version: %w", errVersion)
	}
	return nil
}

// v27ReopenImplausibleRows đặt lại cột token của host trên hàng mang số khai giả.
//
// Phép so là CHÍNH implausibleInputSQL — không viết tay lại, nên migration và cửa
// gác của vòng cứu không thể lệch nhau.
//
// Chỉ đụng hàng mà số của host là số DUY NHẤT đang có (recovered_input_tokens = 0):
// hàng đã tự đếm rồi thì con số đúng đã nằm ở cột riêng và không có gì phải mở lại.
func (d *DB) v27ReopenImplausibleRows() error {
	res, errExec := d.sql.Exec(`
		UPDATE request_logs
		   SET input_tokens = 0,
		       cache_read_tokens = 0,
		       cache_creation_tokens = 0,
		       cached_tokens = 0,
		       total_tokens = COALESCE(output_tokens,0),
		       usage_source = NULL
		 WHERE COALESCE(recovered_input_tokens,0) = 0
		   AND ` + implausibleInputSQL())
	if errExec != nil {
		return fmt.Errorf("migrate v27 mo lai hang khai gia: %w", errExec)
	}
	if n, errRows := res.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v27: mo lai %d hang mang so khai khong the dung"+
			" (vong cuu se dem lai o janitor)", n)
	}
	return nil
}

// v27AdoptOrphanEstimateCharges dồn về MỘT phép: ghép mỗi hàng usage (có tiền, có
// token) với đúng MỘT hàng log 'estimated' cùng dấu vân tay (vào, ra, tiền), rồi
// ghi nó về request của hàng đó.
//
// DẤU VÂN TAY là bộ ba ĐÚNG (input_tokens, output_tokens, cost). Cost được tính từ
// chính hai con số kia qua bậc thang giá, nên bộ ba đủ hẹp: đo trên bảng thật,
// 206/206 dấu vân tay của nhóm 'estimated' có tiền là DUY NHẤT — không có hai hàng
// log cùng một bộ ba.
//
// MỘT CÂU, KHÔNG CON TRỎ: dạng correlated-subquery (một SELECT lồng cho mỗi hàng
// usage) quét 21.000 hàng log cho MỖI hàng usage trên DB 190MB và không kịp nổi
// trong trần 4 phút của bản chạy thử — đúng lớp lỗi Q49b (câu toàn bảng giữ khoá
// ghi, CPA không mở được cổng, cả hệ thống 502). Dạng UPDATE…FROM (SQLite 3.33+,
// driver hiện tại 3.53) lấy một lượt quét.
//
// Ba trạng thái của một hàng usage có tiền, một câu:
//
//   - mồ côi (request_id NULL)            → nhận chủ của dấu vân tay (179 hàng
//     thu 118.740.500 micro không thuộc request nào — cờ billed đọc theo request_id
//     nên hàng đã thu đủ vẫn hiện "chưa thu được");
//   - nằm trên request KHÁC dấu vân tay   → dời về đúng chủ (23 hàng: vé billed=1
//     ghi công cho người khác, hàng thật hiện "chưa thu được");
//   - đã đúng chỗ                         → không đụng (IS DISTINCT FROM).
//
// Sau khi ghép, hàng ĐÃ DỜI nhận attempt_no = 0 và ref_id = 'estimate:<rid>': nó
// không thuộc một lượt gọi upstream nào, và khoá chống-trùng phải là khoá của đường
// tự đếm (EstimateRefID) để một lần thu lại không tạo hàng thứ hai.
func (d *DB) v27AdoptOrphanEstimateCharges() error {
	res, errExec := d.sql.Exec(`
		WITH fp AS (
		    SELECT request_id, recovered_input_tokens AS it,
		           COALESCE(output_tokens,0) AS ot, COALESCE(cost,0) AS cost
		      FROM request_logs
		     WHERE COALESCE(usage_source,'') = 'estimated'
		),
		uni AS (
		    SELECT it, ot, cost, MIN(request_id) AS rid
		      FROM fp
		     GROUP BY it, ot, cost
		    HAVING COUNT(1) = 1
		)
		UPDATE usage_records
		   SET request_id = uni.rid,
		       ref_id = 'estimate:' || uni.rid,
		       attempt_no = 0
		  FROM uni
		 WHERE uni.it = usage_records.input_tokens
		   AND uni.ot = usage_records.output_tokens
		   AND uni.cost = usage_records.cost
		   AND usage_records.cost > 0
		   AND usage_records.request_id IS DISTINCT FROM uni.rid`)
	if errExec != nil {
		return fmt.Errorf("migrate v27 tra hang usage ve dung chu: %w", errExec)
	}
	if n, errRows := res.RowsAffected(); errRows == nil && n > 0 {
		log.Printf("[mkp] migrate v27: %d hang usage ve dung chu cua con so"+
			" (mo coi va sai chu, mot cau)", n)
	}
	return nil
}
