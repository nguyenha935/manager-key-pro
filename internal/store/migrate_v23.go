package store

import (
	"fmt"
	"log"
)

// migrateV23 nâng schema v22 -> v23 (2026-08-31).
//
// CẮT VÒNG TRÒN BẰNG CHỨNG. Đây là gốc của hai hàm bù đang tồn tại chỉ để chữa
// hậu quả của nó:
//
//	ApplyRelabel GHI ĐÈ request_logs.error_message bằng câu do PLUGIN sinh
//	("không lượt gọi nào sinh token"…), còn evidenceOf lại ĐỌC đúng cột đó làm
//	"câu lỗi của host" — bậc 4 của chuẩn phân loại, và với hàng có lượt cuối
//	'abandoned' thì đó là nguồn DUY NHẤT còn lại. Nên lần gán nhãn thứ hai đọc
//	bằng chứng mà chính lần thứ nhất đã xoá.
//
// Hậu quả đo được (bản sao DB thật, trước bản này): vòng cửa sổ không có chặn một
// hướng sửa đúng 2 hàng cần sửa nhưng LÀM SAI 18 hàng khác. Cái chặn một hướng
// (recentUpgradeOnly) và danh sách câu-của-plugin (isPluginPhrase) đều sinh ra để
// bù, và doc comment của chính recentUpgradeOnly gọi việc sửa gốc là "việc lớn
// hơn".
//
// Việc lớn hơn đó là cột này: host_error_message chỉ được ghi MỘT LẦN, bởi đường
// của host (Finalize), và không vòng dọn nào ghi vào nó. error_message vẫn là câu
// HIỂN THỊ (plugin viết, được phép đổi); host_error_message là BẰNG CHỨNG (host
// viết, bất biến). Hai việc khác nhau, từ nay hai cột khác nhau.
//
// CHI PHÍ BOOT — đúng luật Q49b (mọi việc quét bảng phải nằm ở janitor):
//   - ALTER TABLE ADD COLUMN: ghi lại lược đồ, không chép bảng (đo trên bản sao
//     DB thật 351MB: 45ms).
//   - Xoá câu do billing tự viết trên request_attempts: câu này là bản thứ hai
//     của cùng lỗi, ở tầng lượt gọi. 85 hàng trên 26.477, đo được 13ms.
//   - Việc điền host_error_message cho 19.812 hàng cũ KHÔNG làm ở đây: nó nằm
//     trong RelabelCandidates, theo đúng lô mà vòng gán nhãn đang đọc.
func (d *DB) migrateV23() error {
	hasHostError, errCheck := d.columnExists("request_logs", "host_error_message")
	if errCheck != nil {
		return fmt.Errorf("migrate v23 check host_error_message: %w", errCheck)
	}
	if !hasHostError {
		if _, errAdd := d.sql.Exec(
			`ALTER TABLE request_logs ADD COLUMN host_error_message TEXT`,
		); errAdd != nil {
			return fmt.Errorf("migrate v23 add host_error_message: %w", errAdd)
		}
		log.Printf("[mkp] migrate v23: them cot host_error_message (cau loi cua host, bat bien)")
	}

	// BẰNG CHỨNG THỨ HAI cần cột riêng: "thân phản hồi ĐÃ TỪNG có nội dung".
	//
	// Bậc 7 của chuẩn phân loại (usage_missing) đọc thân phản hồi. Nhưng thân là dữ
	// liệu KHÁCH HÀNG và Purge xoá nó khi hết TTL — đo trên DB thật 2026-08-31:
	// 15.971/20.240 hàng mode=full đã bị xoá thân. Nên bằng chứng biến mất theo lịch
	// giữ dữ liệu, và mỗi lần gán nhãn lại sau đó sẽ HẠ usage_missing xuống
	// no_tokens: một chẩn đoán cụ thể ("upstream đã trả nội dung, token bị mất ở
	// đường usage") thành "không nguồn nào biết".
	//
	// Trước bản này lỗi bị che vì con trỏ gán nhãn đi một chiều — hàng đã xét không
	// bao giờ được xét lại. Bản này cho vòng cửa sổ đi HAI CHIỀU nên nó lộ ra ngay:
	// chạy thử trên bản sao DB thật, 40 hàng usage_missing bị hạ, cả 40 đều đã mất
	// thân. Cùng cơ chế đe doạ 356 hàng upstream_no_reply.
	//
	// Cột này giữ KẾT LUẬN VỀ THÂN, không giữ thân: một số 0/1 không phải dữ liệu
	// khách hàng nên nó được phép sống lâu hơn TTL. PurgeExpired đóng dấu nó NGAY
	// TRONG câu xoá, nên không có khoảng thời gian nào bằng chứng đã mất mà dấu chưa
	// kịp đóng.
	hasFlag, errFlag := d.columnExists("request_logs", "had_response_content")
	if errFlag != nil {
		return fmt.Errorf("migrate v23 check had_response_content: %w", errFlag)
	}
	if !hasFlag {
		if _, errAdd := d.sql.Exec(
			`ALTER TABLE request_logs ADD COLUMN had_response_content INTEGER`,
		); errAdd != nil {
			return fmt.Errorf("migrate v23 add had_response_content: %w", errAdd)
		}
		log.Printf("[mkp] migrate v23: them cot had_response_content (ket luan ve than, song lau hon TTL)")
	}

	// Dựng lại dấu cho hàng ĐÃ MẤT THÂN TỪ TRƯỚC.
	//
	// Với những hàng đó chỉ còn một dấu vết của việc "đã thấy nội dung": chính nhãn
	// usage_missing. Nhãn đó CHỈ được đặt khi ResponseHasContent đúng — không có
	// đường nào khác dẫn tới bậc 7 — nên nó là một bản ghi trung thực của phép quan
	// sát, không phải một suy luận.
	//
	// Đây là phép dựng lại MỘT LẦN, ở migration, và có chủ đích khác hẳn việc đọc
	// kết luận làm bằng chứng: từ nay dấu do PurgeExpired đóng từ thân THẬT, còn câu
	// này chỉ vá phần lịch sử mà bằng chứng đã bị xoá trước khi có cột. Hàng còn thân
	// KHÔNG bị chạm — bằng chứng thật vẫn ở đó và được đọc trực tiếp.
	//
	// Rẻ: lọc theo error_code trên 20.291 hàng, đo được 13ms.
	resFlag, errMark := d.sql.Exec(`
		UPDATE request_logs SET had_response_content = 1
		 WHERE had_response_content IS NULL
		   AND COALESCE(response_body,'') = ''
		   AND error_code = 'usage_missing'`)
	if errMark != nil {
		return fmt.Errorf("v23 reconstruct content flag: %w", errMark)
	}
	if affected, errRows := resFlag.RowsAffected(); errRows == nil && affected > 0 {
		log.Printf("[mkp] migrate v23: dung lai dau 'than da tung co noi dung' cho %d hang mat than",
			affected)
	}

	// Câu do CHÍNH plugin viết lên LƯỢT GỌI, xoá tại gốc.
	//
	// billing.Charge ghi "upstream trả về mà không có token nào" vào
	// request_attempts.error_message kèm error_code='no_tokens'. Câu đó không mang
	// thông tin nào (mã đã nói đủ) nhưng bậc 3 của chuẩn ĐỌC câu lỗi lượt cuối
	// bằng ClassifyError, không khớp luật từ khoá nào nên trả về upstream_other —
	// BỊA ra một lỗi upstream chưa từng có. Trước bản này việc đó được chặn bằng
	// một danh sách câu (isPluginPhrase) ở tầng phân loại; giờ đường sinh đã bịt
	// (charge.go không viết câu nữa) nên chỉ còn dọn phần đã ghi.
	res, errClear := d.sql.Exec(`
		UPDATE request_attempts SET error_message = NULL
		 WHERE error_message = 'upstream trả về mà không có token nào'`)
	if errClear != nil {
		return fmt.Errorf("v23 clear plugin phrase on attempts: %w", errClear)
	}
	if affected, errRows := res.RowsAffected(); errRows == nil && affected > 0 {
		log.Printf("[mkp] migrate v23: xoa cau do plugin tu viet tren %d luot goi", affected)
	}

	// Đưa con trỏ cứu token về 0, vì ĐIỀU KIỆN LỌC vừa đổi.
	//
	// recoveryCandidateWhere nay coi 'superseded' là "chưa có kết luận về thân":
	// nhãn đó không nói gì về thân phản hồi, nó chỉ ghi rằng số của host đã thay thế
	// phần cứu — và khi số đó đi mất (Claim ghép sai rồi backfill chuyển usage về
	// chủ đúng) thì nhãn khoá cửa cứu lại vĩnh viễn.
	//
	// Không reset thì việc nới điều kiện vô nghĩa: đo trên DB thật 2026-08-31, con
	// trỏ đang ở 64810 còn 484 hàng cần xét nằm ở id 33998–58874, tức TOÀN BỘ nằm
	// sau lưng nó. Con trỏ đi một chiều nên không vòng nào quay lại.
	//
	// Xét lại là vô hại và có trần: recovery_state đã ghi ('none'/'ambiguous'/
	// 'skipped') tự loại hàng đã kết luận ra khỏi câu SQL, guard trong
	// SaveRecoveredInput kiểm lại lần nữa lúc GHI, và vòng chạy theo lô 100 hàng với
	// trần 10 giây mỗi nhịp janitor.
	// Khoá settings viết NGUYÊN VĂN, không qua hằng: hai con trỏ này đã bị BỎ ở
	// bản v26 nên hằng của chúng không còn tồn tại. Migration là BẢN GHI LỊCH SỬ —
	// nó phải làm đúng việc nó đã làm hôm đó, kể cả khi thứ nó chạm sau này bị xoá.
	if errCursor := d.Settings().SetInt("q52_recovery_cursor", 0); errCursor != nil {
		return fmt.Errorf("v23 reset recovery cursor: %w", errCursor)
	}
	log.Printf("[mkp] migrate v23: dat lai con tro cuu token (loc da doi: 'superseded' duoc xet lai)")

	if _, errStamp := d.sql.Exec(`UPDATE schema_meta SET version = 23 WHERE id = 1`); errStamp != nil {
		return fmt.Errorf("v23 stamp version: %w", errStamp)
	}
	return nil
}
