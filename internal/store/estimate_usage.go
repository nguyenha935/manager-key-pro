package store

import (
	"database/sql"
	"fmt"
)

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
// Cửa kết toán (request_settlements) là nguồn chuẩn: cost_micro của nó là số đã
// chốt của CẢ request. SET thẳng — không cộng — đè lại con số CỘNG DỒN trung gian
// mà AttachUsage vừa ghi, đưa cột hiển thị về đúng sổ cái. Gọi SAU AttachUsage
// (host ghi nhãn/token xong).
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

// PasteUsageSettlement dán số tiền ĐÃ CHỐT của cửa kết toán lên usage_records VÀ
// request_attempts, HỘI TỤ giữa hai goroutine không ràng buộc thứ tự.
//
// VÌ SAO CẦN: sau khi usage.handle thôi quyết tiền, các hàng usage_records của một
// request mang cost=0/source=NULL. Nhưng trang thống kê (analytics, portal) tính
// TIỀN bằng SUM(usage_records.cost), và bảng admin chia cost theo source. Nên số đã
// chốt ở request_settlements phải được DÁN xuống các hàng đó — đúng MỘT LẦN cho cả
// request, không nhân theo số lượt.
//
// HỘI TỤ: cả handleUsage (sau khi ghi hàng) VÀ settleRecoveredRow (sau khi Settle)
// đều gọi hàm này. Ai chạy trước mà thiếu vế kia (chưa có settlement, hoặc chưa có
// hàng phục vụ) → no-op; ai chạy sau cùng có đủ cả hai → dán đúng. Idempotent, bất
// biến thứ tự.
//
// HÀNG CHUẨN = lượt đã PHỤC VỤ (input+output>0) có attempt_no LỚN NHẤT — khớp lượt
// cuối mà MarkFinal chọn. Nó nhận TRỌN tổng; mọi hàng phục vụ khác về 0. Hàng
// failed/0-token giữ nguyên (billed=0). Retry trickle: MAX(attempt_no) tính lại mỗi
// lần nên hàng chuẩn dời sang lượt mới nhất, lượt cũ re-zero. Orphan (request_id
// NULL) không khớp.
func (r *RequestLogsRepo) PasteUsageSettlement(requestID string) (bool, error) {
	if requestID == "" {
		return false, nil
	}
	var costMicro int64
	var paymentSource string
	errRead := r.db.sql.QueryRow(
		`SELECT cost_micro, COALESCE(payment_source,'')
		   FROM request_settlements WHERE request_id = ?`, requestID).
		Scan(&costMicro, &paymentSource)
	if errRead == sql.ErrNoRows {
		return false, nil // chưa chốt tiền — vế kia sẽ dán khi settlement về
	}
	if errRead != nil {
		return false, fmt.Errorf("read settlement for paste: %w", errRead)
	}
	applied := false
	errTx := r.db.Tx(func(tx *sql.Tx) error {
		const servedFilter = `request_id = ? AND input_tokens + output_tokens > 0`
		const maxServed = `(SELECT MAX(attempt_no) FROM usage_records WHERE ` + servedFilter + `)`
		res, errCanon := tx.Exec(`
			UPDATE usage_records SET cost = ?, source = NULLIF(?, ''), billed = 1
			 WHERE `+servedFilter+` AND attempt_no = `+maxServed,
			costMicro, paymentSource, requestID, requestID)
		if errCanon != nil {
			return fmt.Errorf("paste canonical usage cost: %w", errCanon)
		}
		affected, errRows := res.RowsAffected()
		if errRows != nil {
			return fmt.Errorf("paste canonical rows: %w", errRows)
		}
		applied = affected > 0
		if _, errZero := tx.Exec(`
			UPDATE usage_records SET cost = 0, source = NULLIF(?, ''), billed = 1
			 WHERE `+servedFilter+` AND attempt_no <> `+maxServed,
			paymentSource, requestID, requestID); errZero != nil {
			return fmt.Errorf("zero other usage cost: %w", errZero)
		}
		// request_attempts.cost ĐI CÙNG LUẬT, VÌ NÓ CŨNG LÀ CỘT HIỂN THỊ TIỀN.
		//
		// Cột này do Claim ghi (request_attempts_repo.go:281) bằng giá host ĐÁNG LẼ thu
		// — con số tính từ số host khai, trước khi qua cửa kết toán. Sau khi host thôi
		// quyết tiền, không vế nào chỉnh lại nó, nên portal "Chuỗi lượt gọi"
		// (portal/key_logs.go:89,201 đọc thẳng a.Cost) hiển thị một con số KHÁC HẲN sổ
		// cái. Đo trên hệ thật: req 46027617 sổ cái 4.125, attempt 705.885 — gấp 171 lần,
		// đúng chỗ Cậu bắt "chuỗi lượt gọi hiển thị giá cao hơn mọi nơi khác".
		//
		// Cùng luật, cùng transaction: lượt PHỤC VỤ mới nhất nhận trọn tổng, các lượt
		// phục vụ khác về 0, lượt lỗi/0-token giữ nguyên 0. Nên cộng cost của cả chuỗi
		// luôn ra đúng cost_micro, bất kể chuỗi dài bao nhiêu.
		const attemptServed = `request_id = ? AND input_tokens + output_tokens > 0`
		const maxAttempt = `(SELECT MAX(attempt_no) FROM request_attempts WHERE ` + attemptServed + `)`
		if _, errAttempt := tx.Exec(`
			UPDATE request_attempts SET cost = ?
			 WHERE `+attemptServed+` AND attempt_no = `+maxAttempt,
			costMicro, requestID, requestID); errAttempt != nil {
			return fmt.Errorf("paste canonical attempt cost: %w", errAttempt)
		}
		if _, errZeroAttempt := tx.Exec(`
			UPDATE request_attempts SET cost = 0
			 WHERE `+attemptServed+` AND attempt_no <> `+maxAttempt,
			requestID, requestID); errZeroAttempt != nil {
			return fmt.Errorf("zero other attempt cost: %w", errZeroAttempt)
		}
		return nil
	})
	if errTx != nil {
		return false, errTx
	}
	return applied, nil
}

// SynthesizeUsageRow sinh MỘT hàng usage_records attempt_no=0 khi host im lặng.
//
// VÌ SAO: ~5% request kết thúc mà usage.handle KHÔNG hề về (host đọc không ra khung
// usage), nên không có hàng nào để PasteUsageSettlement dán. Không có hàng thì
// SUM(usage_records.cost) của request đó = 0 dù tiền đã trừ thật — badge "chưa thu
// được" trên request đã thu đủ. settleRecoveredRow gọi hàm này khi đếm được 0 hàng,
// dựng bằng chứng từ chính hàng log (token đã cứu/đọc) rồi để PasteUsageSettlement
// dán số. Host về sau (nếu có) đè qua MAX(attempt_no) vì nó đánh số từ 1.
//
// attempt_no=0 an toàn: Register đánh số từ 1, nên hàng này không đè lượt gọi có chủ
// nào và cũng không bị lượt nào đè cho tới khi host thật về.
//
// TỰ GÁC bằng NOT EXISTS: chỉ sinh khi CHƯA có hàng phục vụ nào (host im lặng).
// Nếu host đã ghi một hàng có token thì sinh thêm là nhân đôi token — ref_id riêng
// nên ON CONFLICT không chặn được ca đó, phải gác bằng chính điều kiện "chưa có
// bằng chứng". Idempotent: gọi lại sau khi host về không sinh thêm.
func (r *RequestLogsRepo) SynthesizeUsageRow(requestID string) (bool, error) {
	if requestID == "" {
		return false, nil
	}
	res, errExec := r.db.sql.Exec(`
		INSERT INTO usage_records (
			key_id, user_id, provider, model, requested_name, upstream_account,
			input_tokens, output_tokens, reasoning_tokens, cached_tokens,
			cache_read_tokens, cache_creation_tokens,
			cost, source, billed, client_request_id, request_id, ref_id,
			attempt_no, status, created_at
		)
		SELECT key_id, user_id, provider,
		       COALESCE(NULLIF(model_served,''), model_requested), alias, upstream_account,
		       CASE WHEN COALESCE(recovered_input_tokens,0) > 0
		            THEN recovered_input_tokens ELSE COALESCE(input_tokens,0) END,
		       CASE WHEN COALESCE(recovered_output_tokens,0) > COALESCE(output_tokens,0)
		            THEN recovered_output_tokens ELSE COALESCE(output_tokens,0) END,
		       COALESCE(reasoning_tokens,0), COALESCE(cached_tokens,0),
		       COALESCE(cache_read_tokens,0), COALESCE(cache_creation_tokens,0),
		       0, NULL, 0, request_id, request_id, 'usage:' || request_id || ':0',
		       0, 'ok', ?
		  FROM request_logs
		 WHERE request_id = ?
		   AND NOT EXISTS (SELECT 1 FROM usage_records
		                    WHERE request_id = ? AND input_tokens + output_tokens > 0)
		ON CONFLICT(ref_id) DO NOTHING`,
		Now(), requestID, requestID)
	if errExec != nil {
		return false, fmt.Errorf("synthesize usage row: %w", errExec)
	}
	affected, errRows := res.RowsAffected()
	if errRows != nil {
		return false, fmt.Errorf("synthesize usage rows: %w", errRows)
	}
	return affected > 0, nil
}
