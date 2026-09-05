package plugin

import (
	"log"

	"github.com/nguyenha935/manager-key-pro/internal/billing"
	"github.com/nguyenha935/manager-key-pro/internal/logging"
	"github.com/nguyenha935/manager-key-pro/internal/store"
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
// Số tự đếm không phải số bịa: tỉ lệ byte/token đo từ chính hàng mà nhà cung cấp đó
// đã tự khai token (store.CalibrateBytesPerToken — kiro 3,646 từ 109 mẫu,
// openai-compatible-pix4k 2,428 từ 24 mẫu). Sai số vài phần trăm, và thu theo nó
// đúng hơn thu bằng 0 vô cùng.
//
// ĐI QUA internal/billing, KHÔNG viết một đường tính tiền thứ hai. Toàn bộ bậc
// thang tiền — giá theo model, hệ số theo credential và theo key, hold, settle
// nhiều cửa sổ, tràn ví, cờ billed, hàng usage_records — nằm trong đó. Một bản thứ
// hai sẽ lệch bản gốc ngay lần sửa giá đầu tiên, đúng bài học "một luật ở hai chỗ"
// đã ghi ở content_evidence.go.
//
// Cửa vào là billing.ChargeEstimated, khác billing.Charge ở đúng một bước — xem
// chú thích tại lời gọi bên dưới.

// chargeEstimatedUsage tính tiền cho một hàng vừa được TỰ ĐẾM.
//
// Gọi sau khi SaveEstimatedUsage ghi số thành công, nên tiền và token luôn cùng một
// nguồn. Không gọi cho hàng đã có số của host ĐÁNG TIN: guard trong
// SaveEstimatedUsage đã chặn, nên tới được đây nghĩa là không nguồn nào khác khai
// một con số qua được phép kiểm chéo (store.InputTokensPlausible).
func chargeEstimatedUsage(logRow store.RequestLog, est logging.EstimatedUsage) {
	if app == nil || logRow.RequestID == "" || !est.Any() {
		return
	}
	// Dựng một UsageRecord đúng như host sẽ gửi, chỉ khác ở NGUỒN của con số.
	//
	// Failed = false: tới được đây thì thân đã có bằng chứng nội dung (điều kiện của
	// nhánh tự đếm), tức lượt gọi ĐÃ phục vụ. Cache để 0 — đường tự đếm không đọc
	// được phần cache, và bịa ra một phần cache là thu tiền theo giá cache cho
	// token có thể là token tươi.
	rec := billing.UsageRecord{
		Provider: logRow.Provider,
		Model:    firstNonEmpty(logRow.ModelServed, logRow.ModelRequested),
		Alias:    logRow.Alias,
		APIKey:   logRow.KeyID,
		AuthID:   logRow.UpstreamAccount,
		Failed:   false,
	}
	// Estimation is allowed to recover/display the input for every served
	// response, but a failed/canceled request must not turn a speculative
	// request-size estimate into a large debit.  The only default-billable
	// evidence for those terminal outcomes is generated output.  Successful
	// requests may charge both dimensions; this is the conservative policy for
	// missing provider usage and prevents an early client cancel with an empty
	// delta from being charged hundreds of thousands of input tokens.
	if logRow.Outcome == "succeeded" {
		rec.Detail.InputTokens = est.InputTokens
	}
	rec.Detail.OutputTokens = est.OutputTokens
	rec.Detail.TotalTokens = est.InputTokens + est.OutputTokens

	// ĐI QUA billing.ChargeEstimated, KHÔNG qua billing.Charge.
	//
	// Khác nhau ở đúng MỘT bước: Charge phải đi TÌM chủ (claim một attempt) vì
	// pluginapi.UsageRecord của host không mang request_id. Đường này ĐÃ biết chủ —
	// nó xuất phát từ chính hàng log — nên bước tìm kiếm đó không chỉ dư, nó SAI:
	// attempt của request này thường đã bị usage 0-token của host claim mất, nên
	// Claim rơi về hàng đợi theo key và bắt attempt của một REQUEST KHÁC đang chạy
	// trên cùng credential.
	//
	// Đo trên hệ thật 2026-09-02, cả hai hậu quả:
	//   - 42 hàng có số tự đếm nằm trên attempt của request khác (hàng 83565 mang
	//     289.332 token trong khi attempt của chính nó ghi 72.929, hàng 83572 mang
	//     đúng cặp ngược lại);
	//   - 178 usage record thu 118.740.500 micro nằm ở ref 'usage:orphan:<ms>',
	//     không thuộc request nào — nên cờ billed đọc từ usage_records của chính hàng
	//     đã thu tiền vẫn ra 0, và badge "chưa thu được" hiện trên hàng đã thu đủ.
	result, errCharge := billing.ChargeEstimated(app.db, rec, logRow.RequestID)
	if errCharge != nil {
		log.Printf("[mkp] tinh tien so tu dem: %v", errCharge)
		return
	}
	charged := int64(0)
	for _, entry := range result.Charged {
		charged += entry.Amount
	}
	// Ghi TIỀN lên hàng log mà KHÔNG ghi lại token: token đã do SaveEstimatedUsage
	// ghi vào cột recovered_*, và AttachUsage cộng dồn input_tokens/output_tokens —
	// đi qua đó là hàng mang cả hai và đếm hai lần cùng một lượng, đúng đường đua đã
	// đo được ở hàng 39624 (in 159.358 VÀ cứu 117.508 cho cùng một lượt).
	if errCost := app.db.RequestLogs().SetEstimatedCost(logRow.RequestID,
		result.CostMicro, charged); errCost != nil {
		log.Printf("[mkp] ghi tien so tu dem: %v", errCost)
	}
}

// firstNonEmpty trả giá trị đầu tiên không rỗng.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
