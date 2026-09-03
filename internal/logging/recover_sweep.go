package logging

import (
	"log"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// VÒNG CỨU TOKEN — HAI CÂU HỎI, HẾT.
//
//	1. Thân upstream có khai usage?  → dùng luôn con số đó, nhãn 'body'.
//	2. Không khai?                   → tự đếm từ request_bytes, nhãn 'estimated'.
//
// Mọi nhà cung cấp chỉ thuộc một trong hai nhánh đó. Không có nhánh thứ ba, nên
// không có cửa gác, không có kết luận âm để ghi, không có nhãn trung gian.
//
// BẢN TRƯỚC CÓ BA LUẬT KHÔNG THUỘC HAI CÂU HỎI TRÊN, và cả ba đều tự sinh ra lỗi:
//
//   - "phải lặng 60 giây sau khi đóng mới được kết luận" — con số 60 tự đặt ra,
//     không đo gì;
//   - "con trỏ luôn tiến" — đúng cho hàng đã kết luận, nhưng hàng bị luật trên
//     hoãn thì cũng bị bước qua, và con trỏ đi một chiều;
//   - "error_type = 'upstream' thì không đếm" — luật của 9Router ("upstream lỗi thì
//     miễn phí") áp lên một cột chứa RÁC: 10/12 hàng chết là outcome 'succeeded'
//     mà error_type 'upstream', vì vòng gán nhãn ghi mã lỗi của LƯỢT fallback lên
//     HÀNG request đã phục vụ xong.
//
// Hai luật đầu cộng lại làm 12 hàng chết vĩnh viễn (đo trên hệ thật 2026-09-01:
// succeeded, thân đã đóng, request_bytes 656.527–756.997, token hiện 0, chấm đỏ).
// Luật thứ ba loại hẳn 10 hàng khỏi đường tự đếm. Cả ba đã BỎ.
//
// Luật "upstream lỗi thì miễn phí" vẫn đúng và vẫn giữ, nhưng đọc ở chỗ đúng:
// HasContentEvidence trên thân ĐÃ LƯU — lượt nào chưa trả nội dung gì thì không
// đếm, bất kể nhãn. Nhãn có thể ra đời trước bằng chứng; thân thì không.

// recoverSweepBudget là trần thời gian một vòng janitor dành cho việc này.
const recoverSweepBudget = 10 * time.Second

// EstimatedRow là một hàng vòng dọn vừa TỰ ĐẾM, kèm con số nó đã ghi.
//
// Vì sao vòng dọn TRẢ VỀ chứ không tự tính tiền: internal/billing đã import
// internal/logging, nên gọi ngược lại là vòng tròn import. Tầng plugin (chỗ duy nhất
// import cả hai) làm việc thu tiền — cùng một hàm chargeEstimatedUsage mà hook dùng,
// nên không có hai đường tính tiền.
type EstimatedRow struct {
	LogRow store.RequestLog
	Usage  EstimatedUsage
}

// RecoverSweep chạy nhiều lô nhỏ cho tới khi hết việc hoặc hết thời gian.
//
// Nhiều giao dịch ngắn thay vì một câu quét cả bảng là bắt buộc: xem chú thích
// Q49b trong startJanitor (một câu toàn bảng giữ khoá ghi hàng phút, CPA không mở
// được cổng và cả hệ thống trả 502).
//
// Không còn EnsureRecoveryStandard/epoch: không có con trỏ thì không có gì phải
// đặt lại. Sửa luật cứu là hàng tự được xét lại ở vòng janitor kế tiếp.
func RecoverSweep(db *store.DB) (fixed, seen int, estimated []EstimatedRow) {
	deadline := time.Now().Add(recoverSweepBudget)
	for {
		gotFixed, gotSeen, gotEstimated := RecoverBatch(db)
		fixed += gotFixed
		seen += gotSeen
		estimated = append(estimated, gotEstimated...)
		// gotFixed == 0 là điều kiện dừng BẮT BUỘC, không chỉ gotSeen == 0: không
		// còn con trỏ nên một lô không sửa được gì sẽ trả về ĐÚNG tập hàng đó ở lô
		// sau, và vòng while sẽ đọc lại 200 thân phản hồi cho hết trần 10 giây.
		if gotSeen == 0 || gotFixed == 0 || time.Now().After(deadline) {
			return fixed, seen, estimated
		}
	}
}

// RecoverBatch xử lý MỘT lô. Trả về (đã sửa, đã xét).
func RecoverBatch(db *store.DB) (fixed, seen int, priced []EstimatedRow) {
	candidates, errList := db.RequestLogs().RecoveryCandidates(0)
	if errList != nil || len(candidates) == 0 {
		return 0, 0, nil
	}
	fromBody, estimated := 0, 0
	defer func() {
		if fromBody > 0 {
			log.Printf("[mkp] q61 doc token tu than upstream: %d hang", fromBody)
		}
		if estimated > 0 {
			log.Printf("[mkp] q61 tu dem token (upstream khong gui): %d hang", estimated)
		}
	}()
	for _, c := range candidates {
		seen++
		found := RecoverInputTokens(c.ResponseBody)

		// Token RA đi riêng: một thân có thể rõ ràng ở chiều này mà nhập nhằng ở
		// chiều kia (đo được 15 hàng mất 6.328 token ra).
		if !found.AmbiguousOutput && found.OutputTokens > 0 {
			if saved, errOut := db.RequestLogs().SaveRecoveredOutput(c.RequestID, found.OutputTokens); errOut == nil && saved {
				fixed++
			}
		}

		// NHÁNH 1 — upstream CÓ gửi token: dùng luôn, SAU KHI KIỂM CHÉO.
		//
		// found.Ambiguous nghĩa là thân chứa khung của NHIỀU lượt (CPA retry sang
		// credential khác vẫn nối tiếp vào cùng hàng), nên không con số nào thuộc
		// riêng hàng này và "lấy số lớn nhất" là đoán. Đo được 86/388 hàng có thân
		// mang hơn một giá trị input; ngược lại 330/330 hàng cứu được chỉ khai một
		// giá trị — chặn nhóm nhập nhằng không làm mất một hàng cứu được nào.
		//
		// store.InputTokensPlausible là vế MỚI, và nó là vế khiến "dùng luôn" không
		// còn nghĩa "tin không điều kiện": số khai lệch thước request_bytes quá ngưỡng
		// thì hàng rơi xuống nhánh 2 và được ĐẾM. Đo trên hệ thật 2026-09-02: 107 hàng
		// hermesgate đặt đúng khung {"prompt_tokens":20,"completion_tokens":5} vào
		// THÂN, nên đường đọc thân lấy lại y nguyên con số 20 cho một prompt 500.312
		// byte — cùng một con số giả, hai đường vào.
		if found.Total() > 0 && !found.Ambiguous &&
			store.InputTokensPlausible(c.RequestBytes, found.Total()) {
			if saved, errIn := db.RequestLogs().SaveRecoveredInput(store.RecoveredInput{
				RequestID:           c.RequestID,
				CacheSeparate:       found.CacheSeparate,
				InputTokens:         found.InputTokens,
				CacheReadTokens:     found.CacheReadTokens,
				CacheCreationTokens: found.CacheCreationTokens,
			}); errIn == nil && saved {
				fromBody++
				fixed++
			}
			continue
		}

		// NHÁNH 2 — upstream KHÔNG gửi token: tự đếm.
		//
		// Có thật và đo được: credential openai-compatibility:xpiki phục vụ 87/87
		// lượt với 0 token ở cả ba nguồn; hermesgate phục vụ claude-opus-5 với thân
		// đầy tool_calls mà grep 'prompt_tokens|input_tokens|completion_tokens' ra 0
		// lần. Không có nhánh này thì cột In của chúng hiện 0 vĩnh viễn.
		//
		// Điều kiện duy nhất: thân phải có NỘI DUNG ĐÃ PHỤC VỤ. Lượt chưa trả gì thì
		// chưa phục vụ, và tự đếm cho nó là tính tiền một việc chưa xảy ra — luật của
		// 9Router ("Upstream failures stay free however far they got"), đọc trên THÂN
		// chứ không trên nhãn.
		// found.Found một mình KHÔNG còn là cửa: thân có khai, nhưng con số nó khai vừa
		// bị kiểm chéo loại ở nhánh 1, và "thân đã trả lời rồi" cho một câu trả lời sai
		// nghĩa là hàng không bao giờ được đếm. Điều kiện đúng là "thân khai một con số
		// DÙNG ĐƯỢC".
		bodyUsable := found.Found &&
			store.InputTokensPlausible(c.RequestBytes, found.Total())
		if bodyUsable || c.RequestBytes <= 0 || !store.HasContentEvidence(c.ResponseBody) {
			continue
		}
		est := EstimateUsage(EstimateInput{
			RequestBytes:  c.RequestBytes,
			BytesPerToken: db.BytesPerTokenFor(c.Provider, c.Model),
			ResponseBody:  c.ResponseBody,
		})
		if !est.Any() {
			continue
		}
		if saved, errEst := db.RequestLogs().SaveEstimatedUsage(store.EstimatedUsageInput{
			RequestID:    c.RequestID,
			InputTokens:  est.InputTokens,
			OutputTokens: est.OutputTokens,
		}); errEst == nil && saved {
			estimated++
			fixed++
			// Hàng vừa đếm được phải được TÍNH TIỀN. Đọc lại hàng để tầng plugin có đủ
			// model/provider/credential mà bậc thang giá cần — ứng viên chỉ mang những
			// cột cần cho việc đếm.
			if logRow, errRow := db.RequestLogs().ByRequestID(c.RequestID); errRow == nil {
				priced = append(priced, EstimatedRow{LogRow: logRow, Usage: est})
			}
		}
	}
	return fixed, seen, priced
}
