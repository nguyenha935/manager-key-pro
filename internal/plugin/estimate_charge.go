package plugin

import (
	"log"

	"github.com/nguyenha935/manager-key-pro/internal/billing"
)

// TỰ ĐẾM RỒI PHẢI THU TIỀN — bậc cuối của bậc thang, và nó cũng là bậc TÍNH TIỀN.
//
// Bản trước ghi số tự đếm vào cột recovered_* rồi dừng ở đó, với lý do lấy từ
// 9Router: "9Router chỉ thu tiền số ước lượng khi key bật cờ opt-in, mkp chưa có cờ
// đó nên số ước lượng CHỈ để hiển thị". Lý do đó bỏ qua hậu quả đo được: nhà cung
// cấp openai-compatible-hermesgate KHÔNG BAO GIỜ gửi token (thân đầy tool_calls,
// grep 'prompt_tokens|completion_tokens' ra 0 lần), nên MỌI request qua nó miễn phí
// — 405 hàng estimated trên hệ thật 2026-09-01 đều cost = 0, quota_charged = 0. Đó
// không phải "chưa hỗ trợ", đó là THẤT THU, và nó lớn dần theo lưu lượng.
//
// Số tự đếm không phải số bịa: nó là phép của 9Router — ~4 ký tự một token, đo trên
// thân request thật (xem logging.CharsPerToken, kèm số đo sai số trên 4.750 hàng
// thật). Sai số vài chục phần trăm, và thu theo nó đúng hơn thu bằng 0 vô cùng.
//
// ĐI QUA internal/billing, KHÔNG viết một đường tính tiền thứ hai. Toàn bộ bậc
// thang tiền — giá theo model, hệ số theo credential và theo key, hold, settle
// nhiều cửa sổ, tràn ví, cờ billed, hàng usage_records — nằm trong đó. Một bản thứ
// hai sẽ lệch bản gốc ngay lần sửa giá đầu tiên, đúng bài học "một luật ở hai chỗ"
// đã ghi ở content_evidence.go.
//
// Cửa vào là billing.ChargeEstimated, khác billing.Charge ở đúng MỘT bước: Charge
// phải đi TÌM chủ (claim một attempt) vì UsageRecord của host không mang request_id.
// Đường này ĐÃ biết chủ — nó xuất phát từ chính hàng log — nên bước tìm kiếm đó
// không chỉ dư mà SAI: attempt của request này thường đã bị usage 0-token của host
// claim mất, nên Claim rơi về hàng đợi theo key và bắt attempt của một REQUEST KHÁC
// đang chạy trên cùng credential. Đo 2026-09-02: 42 hàng có số tự đếm nằm trên
// attempt của request khác, và 178 usage record thu 118.740.500 micro nằm ở ref
// 'usage:orphan:<ms>' không thuộc request nào.
//
// CHỈ CÓ MỘT CỬA: chargeRecoveredRow ở cuối file, gọi từ đúng MỘT chỗ —
// request.complete, sau khi kết quả đã chốt. Không còn vòng janitor nào gọi nó.

// firstNonEmpty trả giá trị đầu tiên không rỗng.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// chargeRecoveredRow là CỬA TÍNH TIỀN DUY NHẤT cho token plugin tự đọc/tự đếm.
//
// Gọi từ request.complete, SAU Finalize. Đây là chỗ duy nhất, và không còn vòng dọn
// nào gọi lại nó: mọi request đi qua complete đúng một lần, nên "đếm xong rồi thu
// xong" là một chuỗi khép kín trong chính lượt gọi đó.
//
// VÌ SAO PHẢI TÁCH KHỎI CHỖ ĐỌC SỐ. Bản trước tính tiền ngay trong recoverInputTokens,
// tức NGAY LÚC đọc được số — và lúc đó hàng CHƯA có kết quả: handleComplete gọi
// recoverInputTokens TRƯỚC Finalize (cố ý: bậc phân loại coi token là bằng chứng đã
// phục vụ), còn handleResponseAfter thì chạy giữa dòng. Cửa tiền lại gác bằng
// `outcome == "succeeded"` để không thu token vào của một lượt ngắt sớm. Hai vế đó
// mâu thuẫn nhau, nên việc có thu được token VÀO hay không phụ thuộc HOOK NÀO VỀ
// TRƯỚC — một cuộc đua.
//
// Đo trên hệ thật 2026-09-05: 32 hàng chỉ thu được token RA (126.440 micro) trong khi
// 633 hàng cùng loại thu cả hai chiều (440.610.919 micro). Cùng một luật, hai kết quả,
// và không có dòng lỗi nào để đọc.
//
// Giờ: đọc số là một việc (recoverInputTokens, chạy sớm để màn hình đúng ngay), tính
// tiền là một việc khác chạy SAU KHI kết quả đã chốt. Một chỗ, một lần, đọc từ chính
// các cột đã ghi.
func chargeRecoveredRow(requestID string) {
	if app == nil || requestID == "" {
		return
	}
	row, errRow := app.db.RequestLogs().ByRequestID(requestID)
	if errRow != nil {
		return
	}
	// Số của HOST có đường tiền riêng (billing.Charge qua usage.handle). Cửa này chỉ
	// phục vụ số plugin tự đọc ('body') và tự đếm ('estimated').
	if row.UsageSource != "body" && row.UsageSource != "estimated" {
		return
	}
	// Đã thu rồi thì thôi. Vế này là vế RẺ; ref_id duy nhất ('estimate:<rid>') ở
	// usage_records vẫn đứng sau.
	if row.Cost > 0 {
		return
	}
	// Giành quyền bằng MỘT INSERT có request_id là khoá chính. Không hỏi rồi mới
	// ghi nữa: câu hỏi cũ đã trượt 6 lần trong 8-107ms vì đường host chạy song song.
	claimed, errClaim := app.db.ChargeClaims().ClaimForEstimate(requestID)
	if errClaim != nil {
		log.Printf("[mkp] tranh quyen tinh tien uoc luong: %v", errClaim)
		return
	}
	if !claimed {
		return
	}
	releaseClaim := true
	defer func() {
		if releaseClaim {
			if errRelease := app.db.ChargeClaims().ReleaseClaim(requestID); errRelease != nil {
				log.Printf("[mkp] bo quyen tinh tien uoc luong: %v", errRelease)
			}
		}
	}()
	// HỎI usage_records, KHÔNG CHỈ HỎI HÀNG LOG. Đây là vế chống THU HAI LẦN, và nó
	// bắt buộc vì hai đường tiền cập nhật hai bảng ở hai thời điểm khác nhau.
	//
	// Đường của host: billing.Charge ghi hàng usage_records TRƯỚC, rồi handleUsage mới
	// gọi AttachUsage để cập nhật cột cost/usage_source của hàng log. Giữa hai bước đó
	// có một khoảng, và cửa này chạy đúng trong khoảng đó thì nó đọc hàng log và thấy
	// "chưa ai thu" — trong khi tiền đã trừ xong rồi.
	//
	// Đo trên hệ thật 2026-09-05, hàng 4e10d384 sinh SAU khi bản mới đã lên: hàng của
	// host ghi lúc ...289443 (125.721 token vào, 943.170 micro), hàng ước lượng ghi lúc
	// ...289489 — cách nhau 46 MILIGIÂY, và hàng log cuối cùng mang cost 943.432, tức
	// tổng của cả hai. Trên 30 ngày: 270 request bị thu hai lần theo đúng chiều này,
	// 156.398.509 micro.
	//
	// Hỏi usage_records thì hết khoảng đó: đó là bảng mà CHÍNH máy tính tiền ghi, và
	// nó ghi trong cùng giao dịch với việc trừ tiền.
	var hostCharged int64
	if errRow := app.db.SQL().QueryRow(`
		SELECT COUNT(1) FROM usage_records
		 WHERE request_id = ? AND ref_id LIKE 'usage:%'
		   AND (cost > 0 OR input_tokens > 0 OR output_tokens > 0)`,
		requestID).Scan(&hostCharged); errRow != nil {
		// Không đọc được thì KHÔNG thu, và đây là chỗ CHẤP NHẬN MẤT: không còn vòng
		// dọn nào xét lại hàng này ở nhịp sau, nên một lỗi đọc ở đây là một request
		// không thu được tiền, vĩnh viễn. Đổi chiều thì tệ hơn — thu khi chưa biết
		// host đã thu chưa là thu hai lần vào ví của người dùng.
		log.Printf("[mkp] kiem hang thu cua host: %v", errRow)
		return
	}
	if hostCharged > 0 {
		return
	}
	out := row.OutputTokens
	if row.RecoveredOutputTokens > out {
		out = row.RecoveredOutputTokens
	}
	in := row.RecoveredInputTokens
	if in <= 0 && out <= 0 {
		return
	}
	rec := billing.UsageRecord{
		Provider: row.Provider,
		Model:    firstNonEmpty(row.ModelServed, row.ModelRequested),
		Alias:    row.Alias,
		APIKey:   row.KeyID,
		AuthID:   row.UpstreamAccount,
		Failed:   false,
	}
	// TOKEN VÀO CHỈ THU KHI LƯỢT GỌI ĐÃ PHỤC VỤ, và giờ câu hỏi này có câu trả lời
	// XÁC ĐỊNH vì cửa chạy sau Finalize. Một lượt ngắt sớm để lại một prompt lớn và
	// một khung rỗng; thu cả prompt cho nó là biến một request thất bại thành một
	// khoản nợ lớn.
	if row.Outcome == "succeeded" {
		rec.Detail.InputTokens = in
		rec.Detail.CacheReadTokens = row.CacheReadTokens
		rec.Detail.CacheCreationTokens = row.CacheCreationTokens
		// recovered_input_tokens ĐÃ GỘP cache theo đúng quy ước của hình dạng đọc được
		// (xem SaveRecoveredInput), nên với tầng giá nó là hình dạng TẬP CON: cache là
		// một phần của input, và được tính theo giá cache.
		rec.Semantics = string(billing.SemanticsCacheSubset)
	}
	rec.Detail.OutputTokens = out
	rec.Detail.TotalTokens = rec.Detail.InputTokens + out
	result, errCharge := billing.ChargeEstimated(app.db, rec, requestID)
	if errCharge != nil {
		log.Printf("[mkp] tinh tien so tu doc: %v", errCharge)
		return
	}
	charged := int64(0)
	for _, entry := range result.Charged {
		charged += entry.Amount
	}
	if errCost := app.db.RequestLogs().SetRecoveredCost(requestID, row.UsageSource,
		result.CostMicro, charged); errCost != nil {
		log.Printf("[mkp] ghi tien so tu doc: %v", errCost)
		return
	}
	// Chỉ giữ claim sau khi hàng usage đã được ghi và hàng log đã dán cost. Nếu
	// giữa đường thất bại, release cho phép chính request này thử lại trong cùng
	// lượt; không có vòng dọn nào thử hộ sau này.
	releaseClaim = false
}
