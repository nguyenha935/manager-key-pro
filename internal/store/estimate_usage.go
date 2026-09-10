package store

import "fmt"

// EstimatedUsageInput là kết quả một lần TỰ ĐẾM token, sẵn sàng để ghi.
type EstimatedUsageInput struct {
	RequestID    string
	InputTokens  int64
	OutputTokens int64
}

// SaveEstimatedUsage ghi con số plugin TỰ ĐẾM, kèm nhãn nguồn 'estimated'.
//
// VÌ SAO GHI VÀO CỘT recovered_* CHỨ KHÔNG VÀO input_tokens/output_tokens: hai
// cột đó là chỗ AttachUsage cộng dồn số của host. Ghi chung một chỗ thì khi usage
// của host về muộn, hàng mang cả hai và đếm hai lần — đúng đường đua đã đo được ở
// phần cứu token (hàng 39624: in 159.358 VÀ cứu 117.508 cho cùng một lượt). Cột
// riêng thì AttachUsage xoá phần ước lượng bằng đúng hai vế trừ nó đã có.
//
// GUARD Ở LÚC GHI, không chỉ ở lúc chọn ứng viên: usage của host có thể về giữa
// lúc đọc và lúc ghi. Mọi cột token phải đang bằng 0 — kể cả recovered_*, vì phần
// cứu đọc từ thân upstream ĐÁNG TIN HƠN một con số chia 4.
//
// NGOẠI LỆ DUY NHẤT: hàng mà số khai KHÔNG THỂ ĐÚNG. Bậc thang tin cậy
// host > thân > tự đếm chỉ có nghĩa giữa những con số ĐO ĐƯỢC; một con số lệch
// thước request_bytes 4.700 lần không phải số đo nên nó không có bậc nào trong
// thang đó. Đo trên hệ thật 2026-09-02: 107 hàng hermesgate mang input_tokens=20
// cho request 500.312 byte, và vì cột không còn bằng 0, guard cũ khoá luôn đường
// đếm — 45.720.591 byte prompt đứng vĩnh viễn ở 2.140 token. Xem
// InputTokensPlausible để biết ngưỡng 40 byte/token đo ở đâu.
//
// Số khai KHÔNG BỊ MẤT: nó vẫn nằm nguyên ở usage_records và request_attempts —
// đúng chỗ của một con số PER-ATTEMPT do host gửi. Hàng request thì mang con số
// đáng tin, cùng khuôn "mã lỗi của một lượt không được đeo lên hàng request".
//
// Nhãn 'estimated' là điều kiện để tầng tiền phân biệt: 9Router chỉ thu tiền số
// ước lượng khi key bật cờ opt-in (creditPricing.js, CREDIT_SOURCE.TOKEN_ESTIMATED
// + chargeEstimated). mkp chưa có cờ đó nên số ước lượng CHỈ để hiển thị: nó
// không đi vào cost, và bậc thang tiền coi hàng này là 'unpriced' — credit 0
// nhưng token vẫn được ghi, đúng bậc 5 của khuôn đó.
func (r *RequestLogsRepo) SaveEstimatedUsage(in EstimatedUsageInput) (bool, error) {
	if in.RequestID == "" || (in.InputTokens <= 0 && in.OutputTokens <= 0) {
		return false, nil
	}
	// GUARD CHỈ HỎI VỀ CHIỀU VÀO, và đó là chủ đích: chiều RA có vế bảo vệ riêng ngay
	// trong câu (outExpr chỉ ghi khi output_tokens đang là 0), nên đòi thêm
	// "output_tokens = 0" ở WHERE chỉ khoá oan.
	//
	// Nó ĐÃ khoá oan, đo được: nhóm khai giả khai CẢ HAI chiều trong một khung
	// ("prompt_tokens":20,"completion_tokens":5), nên hàng có output_tokens = 5 của
	// host. Với vế cũ, hàng đó không thoả nhánh "mọi cột bằng 0" (output khác 0), và
	// sau khi migrate v27 dọn cột vào thì cũng không còn thoả nhánh implausible
	// (total − output = 0, không còn tỉ lệ nào để so) — tức 107 hàng vừa được mở lại
	// sẽ không bao giờ được ghi.
	//
	// TOKEN RA CHỈ ĐIỀN KHOẢNG TRỐNG, KHÔNG THAY SỐ ĐÃ CÓ.
	//
	// Chiều VÀO có thước ĐỘC LẬP (request_bytes) nên số khai giả bị loại được.
	// Chiều RA thì KHÔNG có thước nào ngoài chính thân phản hồi đã lưu, mà thân đó
	// bị capExcerpt chặn — đếm trên một thân đã cắt là đếm thiếu. Nên hàng nào đã
	// có token ra thì con số đó được giữ.
	//
	// Có thật và đo được: nhóm hermesgate khai 20/5 trong CÙNG một khung usage. Con
	// số 5 cho 17 byte nội dung là hợp lý; chỉ con số 20 cho 500.312 byte prompt là
	// giả. Thay cả hai là bỏ một số đo đúng để lấy một số suy ra.
	const outExpr = `CASE WHEN COALESCE(output_tokens,0) = 0 AND ? > 0
		                      THEN ? ELSE COALESCE(output_tokens,0) END`
	result, errExec := r.db.sql.Exec(`
		UPDATE request_logs
		   SET recovered_input_tokens = ?,
		       recovered_output_tokens = CASE WHEN COALESCE(output_tokens,0) = 0 AND ? > 0
		                                     THEN ?
		                                     ELSE COALESCE(recovered_output_tokens,0) END,
		       -- Cột thành phần của số khai BỊ LOẠI phải được dọn, không để lẫn với số
		       -- đếm: totalInTokens ở UI và mọi phép tổng đọc chúng như số của host, nên
		       -- để lại 20 ở input_tokens là cột In hiện 20 dù đã đếm ra 125.000.
		       input_tokens = 0,
		       cache_read_tokens = 0,
		       cache_creation_tokens = 0,
		       output_tokens = `+outExpr+`,
		       total_tokens = ? + `+outExpr+`,
		       usage_source = 'estimated'
		 WHERE request_id = ?
		   AND COALESCE(recovered_input_tokens,0) = 0
		   AND ((COALESCE(input_tokens,0) = 0
		         AND COALESCE(cache_read_tokens,0) = 0
		         AND COALESCE(cache_creation_tokens,0) = 0)
		        OR `+implausibleInputSQL()+`)`,
		in.InputTokens,
		in.OutputTokens, in.OutputTokens,
		in.OutputTokens, in.OutputTokens,
		in.InputTokens, in.OutputTokens, in.OutputTokens,
		in.RequestID)
	if errExec != nil {
		return false, fmt.Errorf("save estimated usage: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return false, fmt.Errorf("save estimated usage rows: %w", errRows)
	}
	return affected > 0, nil
}

// SetEstimatedCost ghi TIỀN cho một hàng đã được tự đếm.
//
// Tách khỏi AttachUsage vì AttachUsage CỘNG DỒN cột token: token của hàng này đã do
// SaveEstimatedUsage ghi vào recovered_*, nên đi qua đó là hàng mang cả hai con số
// cho cùng một lượng và đếm hai lần (đường đua đo được ở hàng 39624: in 159.358 VÀ
// cứu 117.508 cho cùng một lượt).
//
// Guard usage_source = 'estimated': nếu số của host về giữa lúc tính tiền thì
// AttachUsage đã ghi tiền THẬT của nó và nâng nhãn lên 'host' — ghi đè ở đây là thay
// một con số đo được bằng một con số suy ra.
func (r *RequestLogsRepo) SetRecoveredCost(requestID, source string, costMicro, quotaCharged int64) error {
	if requestID == "" {
		return nil
	}
	// NGUỒN NÀO THU TIỀN THÌ GUARD THEO ĐÚNG NGUỒN ĐÓ.
	//
	// Bản trước chốt cứng 'estimated', nên khi nhánh ĐỌC TỪ THÂN bắt đầu thu tiền
	// (hàng mang nhãn 'body') thì câu này không khớp hàng nào: tiền đã trừ vào ví
	// nhưng cột cost của hàng log vẫn 0, và badge "chưa thu được" hiện trên hàng đã
	// thu đủ — đúng lớp lỗi đã đo được ở 178 usage record ref 'usage:orphan:*'.
	if source == "" {
		source = "estimated"
	}
	if _, errExec := r.db.sql.Exec(`
		UPDATE request_logs
		   SET cost = ?, quota_charged = ?
		 WHERE request_id = ?
		   AND COALESCE(usage_source,'') = ?`,
		costMicro, quotaCharged, requestID, source); errExec != nil {
		return fmt.Errorf("set recovered cost: %w", errExec)
	}
	return nil
}

// SetSettledCost dán số tiền ĐÃ CHỐT của cửa kết toán lên cột hiển thị.
//
// request_logs.cost là thứ dashboard, trang key và log tổng đọc — nhưng nó đi qua
// HAI vế ghi khác ngữ nghĩa: SetRecoveredCost SET số ước lượng, AttachUsage CỘNG
// DỒN số host. Không vế nào gỡ số ước lượng khi host thắng, nên cột đọng lại
// est + host — đúng motif 1.073 hàng đôi, sống ở cột hiển thị (đo bằng probe:
// settlement 84000 mà cột hiển thị 84555).
//
// Cửa kết toán (request_settlements) là nguồn chuẩn: nó THAY số theo hạng và tự
// cộng dồn retry qua addWithinRank, nên cost_micro của nó là số đúng của CẢ
// request. SET thẳng — không cộng — đè lại con số CỘNG DỒN trung gian mà
// AttachUsage vừa ghi, đưa cột hiển thị về đúng sổ cái. Gọi SAU AttachUsage (host
// ghi nhãn/token xong) và chỉ trên đường host, nơi Settle vừa chốt hạng cao nhất.
func (r *RequestLogsRepo) SetSettledCost(requestID string, costMicro int64) error {
	if requestID == "" {
		return nil
	}
	if _, errExec := r.db.sql.Exec(
		`UPDATE request_logs SET cost = ? WHERE request_id = ?`,
		costMicro, requestID); errExec != nil {
		return fmt.Errorf("set settled cost: %w", errExec)
	}
	return nil
}
