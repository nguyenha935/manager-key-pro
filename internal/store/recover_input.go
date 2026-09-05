package store

import (
	"fmt"
)

// ĐIỀU KIỆN ỨNG VIÊN LÀ CỬA GÁC — không có con trỏ, không có cột trạng thái.
//
// VÌ SAO BỎ CON TRỎ. Con trỏ một chiều hợp lý cho câu hỏi "đã đi hết bảng chưa" —
// một việc xong là xong. Nó SAI cho câu hỏi "hàng này đếm được token chưa", vì câu
// đó hôm nay là "chưa" mà lát sau có thể là "được": thân dài thêm, usage của host
// về muộn, hàng đóng muộn. Con trỏ đi qua rồi thì câu trả lời đóng băng ở "chưa"
// VĨNH VIỄN, và không có dòng lỗi nào để đọc.
//
// Đo trên hệ thật 2026-09-01, ngay sau khi bản trước lên: 12 hàng outcome
// 'succeeded', thân đã đóng, thân KHÔNG khai usage, request_bytes có sẵn
// 656.527–756.997 byte (tức 164.131–189.249 token) — tất cả hiện 0 token và chấm
// đỏ, vì con trỏ (81815) đã đi qua chúng trong lúc một luật khác đang hoãn việc
// kết luận. Hai luật do cùng một bản thêm vào, và chúng khoá nhau.
//
// LUẬT MỚI: một hàng rời tập ứng viên vì NÓ ĐÃ CÓ TOKEN, không vì một con trỏ nhớ
// rằng đã đọc nó. Hàng nào đếm được thì tự rời ngay lượt đầu; hàng nào chưa thì
// lượt sau xét lại. Không còn trạng thái nào để lệch, không còn hàng nào bị bước
// qua.
//
// TẬP NÀY TỰ CẠN, không phình: hàng có request_bytes > 0 đếm được ngay lượt đầu
// nên rời tập; hàng cả hai nguồn đều rỗng thì Purge xoá response_body sau TTL và
// nó cũng rời. Phần dư duy nhất là nhóm cũ sinh trước cột request_bytes.
//
// VÌ SAO BỎ CỘT recovery_state. Chú thích của chính migrate_v24.go đã viết: cột đó
// mang BA việc — cửa gác của vòng dọn, kết luận về thân, và ngầm là nhãn nguồn.
// Việc thứ ba đã có cột riêng (usage_source, v24). Việc thứ nhất là điều kiện dưới
// đây. Việc thứ hai KHÔNG cần lưu: đọc lại thân là rẻ và cho cùng kết quả, còn lưu
// nó lại thì nó thành một lời khẳng định có thể ra đời TRƯỚC bằng chứng — đúng lớp
// lỗi đã sinh ra 292 hàng 'none' oan và 54 hàng vừa mang 'host' vừa mang 'none'
// cùng lúc. Ma trận trạng thái đo được trước bản này có 13 tổ hợp cho một câu hỏi
// chỉ có hai nhánh.

// RecoveryCandidate là một hàng cần thử đọc lại token vào, kèm đúng thứ cần để
// quyết định.
type RecoveryCandidate struct {
	LogID     int64
	RequestID string
	// ResponseBody là thân upstream đã trả. NHÁNH 1: nếu nó khai usage thì dùng
	// luôn con số đó.
	ResponseBody string
	// RequestBytes là ĐỘ DÀI THẬT của thân request (cột request_bytes, v25), đo ở
	// intercept_before trước mọi phép cắt. NHÁNH 2: thân không khai thì tự đếm từ
	// đây.
	//
	// Là CON SỐ, không phải thân đã lưu: cột request_context bị capExcerpt chặn ở
	// 32KB, nên chia độ dài của nó cho 4 là đo CÁI TRẦN chứ không đo prompt — cả
	// 164 hàng ước lượng trên hệ thật ghi đúng một giá trị 8.195, trong khi replay
	// parser lên thân của 9 hàng trong nhóm ra 36.575 → 266.637 token.
	RequestBytes int64
	// Provider để chọn tỉ lệ byte/token đã hiệu chuẩn cho chính nhà cung cấp đó.
	// Đo trên hệ thật: kiro 3,67 byte/token, openai-compatible-pix4k 2,58 — một
	// hằng số 4 cho tất cả là đếm thiếu ~15% ở nhóm đầu.
	Provider string
	// Model là bậc DỰ PHÒNG của tỉ lệ, và nó là bậc duy nhất phục vụ được nhóm cần
	// đếm nhất: nhà cung cấp không bao giờ khai token thì không bao giờ có mẫu hiệu
	// chuẩn của chính nó (hermesgate: 503 hàng tự đếm, 0 mẫu). Tỉ lệ byte/token là
	// thuộc tính của tokenizer, và tokenizer thuộc model — xem BytesPerTokenFor.
	Model string
}

// recoveryCandidateWhere là ĐIỀU KIỆN DUY NHẤT định nghĩa "hàng còn việc cứu".
//
// Một chuỗi dùng cho cả RecoveryCandidates và RecoveryPending, vì hai câu đó phải
// nói cùng một chuyện: Pending gác việc gọi Candidates trong janitor, nên hai điều
// kiện lệch nhau nghĩa là Pending chốt "xong" trong khi Candidates vẫn còn hàng —
// vòng cứu không bao giờ chạy và không có lỗi nào để đọc.
//
// completed_at > 0 là vế duy nhất về thời gian, và nó KHÔNG phải cửa gác: hàng
// chưa đóng chỉ đơn giản chưa tới lượt, và vì không còn con trỏ nào bước qua nó
// thì lượt sau nó vẫn ở đây. Bản trước thêm một khoảng "phải lặng 60 giây" — con
// số đó em tự đặt ra, không đo gì, và chính nó cộng với con trỏ làm 12 hàng chết.
//
// Không đòi "đã có token RA": nhóm cần cứu nhất là upstream nhận prompt, tính tiền
// token vào, rồi không trả lời (đo được 68 hàng, thân là usage-node trần kiểu
// {"input_tokens":22902} dài 21 byte).
//
// "CHƯA CÓ SỐ" GỒM CẢ "CÓ MỘT SỐ KHÔNG THỂ ĐÚNG". Một hàng rời tập vì nó đã có
// con số ĐÁNG TIN, không vì có một con số. Đo trên hệ thật 2026-09-02: 107 hàng
// hermesgate mang input_tokens = 20 cho request 500.312 byte — cột không còn bằng
// 0 nên cả vòng cứu lẫn hook đều coi là "xong", và 45.720.591 byte prompt đứng
// vĩnh viễn ở 2.140 token. Xem store.InputTokensPlausible để biết ngưỡng đo ở đâu.
//
// var chứ không const: vế cuối do implausibleInputSQL() sinh ra từ chính hằng số
// ngưỡng, nên luật không có bản viết tay thứ hai để lệch.
var recoveryCandidateWhere = `
	   AND COALESCE(completed_at,0) > 0
	   AND ((COALESCE(input_tokens,0) = 0
	         AND COALESCE(cache_read_tokens,0) = 0
	         AND COALESCE(cache_creation_tokens,0) = 0
	         AND COALESCE(recovered_input_tokens,0) = 0)
	        OR (COALESCE(recovered_input_tokens,0) = 0 AND ` + implausibleInputSQL() + `))
	   AND (COALESCE(response_body,'') <> '' OR COALESCE(request_bytes,0) > 0)`

// recoverBatchLimit là số hàng mỗi lô khi không truyền limit.
const recoverBatchLimit = 200

// RecoveryCandidates đọc một lô hàng cần cứu token vào, HÀNG MỚI NHẤT TRƯỚC.
//
// ORDER BY id DESC vì đó là hàng admin đang xem: một hàng vừa sinh mà cột In trống
// là thứ nhìn thấy ngay, còn hàng tuần trước thì không. Cùng khuôn
// RelabelRecentCandidates — vòng gán nhãn cửa sổ mới đã chạy KHÔNG con trỏ từ lâu,
// và đó là bằng chứng trong chính hệ này rằng mô hình không-con-trỏ hoạt động, chứ
// không phải một phỏng đoán.
func (r *RequestLogsRepo) RecoveryCandidates(limit int) ([]RecoveryCandidate, error) {
	if limit <= 0 || limit > 500 {
		limit = recoverBatchLimit
	}
	rows, errQuery := r.db.sql.Query(`
		SELECT id, COALESCE(request_id,''), COALESCE(response_body,''),
		       COALESCE(request_bytes,0), COALESCE(provider,''),
		       COALESCE(NULLIF(model_served,''), NULLIF(model_requested,''), '')
		  FROM request_logs
		 WHERE request_id IS NOT NULL`+recoveryCandidateWhere+`
		 ORDER BY id DESC LIMIT ?`, limit)
	if errQuery != nil {
		return nil, fmt.Errorf("query recovery candidates: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]RecoveryCandidate, 0, limit)
	for rows.Next() {
		var c RecoveryCandidate
		if errScan := rows.Scan(&c.LogID, &c.RequestID, &c.ResponseBody,
			&c.RequestBytes, &c.Provider, &c.Model); errScan != nil {
			return nil, fmt.Errorf("scan recovery candidate: %w", errScan)
		}
		out = append(out, c)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate recovery candidates: %w", errRows)
	}
	return out, nil
}

// RecoveryPending đếm số hàng còn việc cứu.
//
// Janitor dùng nó để thôi đọc khi không còn việc. Nó thay cho RecoveryDone +
// RecoveryStandardStale của bản trước: hai hàm đó tồn tại CHỈ vì có con trỏ và có
// epoch để đặt lại con trỏ — mà cổng !RecoveryDone() lại chính là thứ khoá việc
// đặt lại đó, một vòng tròn phải thêm hàm thứ hai để phá. Không còn con trỏ thì
// không còn vòng tròn ấy.
func (r *RequestLogsRepo) RecoveryPending() int64 {
	var remaining int64
	if errRow := r.db.sql.QueryRow(`
		SELECT COUNT(1) FROM request_logs
		 WHERE request_id IS NOT NULL` + recoveryCandidateWhere).Scan(&remaining); errRow != nil {
		return 0
	}
	return remaining
}
