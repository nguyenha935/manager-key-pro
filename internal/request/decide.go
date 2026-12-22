package request

import "github.com/nguyenha935/manager-key-pro/internal/outcome"

// DecideResult là mọi thứ đường System One biết sau khi đã gọi nhà cung cấp.
type DecideResult struct {
	RequestID string
	// AuthID là nguồn của lượt gọi cuối, rỗng khi chưa gọi ai.
	AuthID string
	// HTTPStatus là mã đã trả cho người gọi.
	HTTPStatus int
	// Delivered: người gọi đã nhận câu trả lời.
	Delivered bool
	// Canceled: khách đóng kết nối trước khi có kết quả, xem ClientGone.
	Canceled bool
	// InputTokens và OutputTokens là usage.input_tokens và usage.output_tokens
	// nhà cung cấp khai, chỉ có nghĩa khi UsageReported. Đo ngày 2026-11-23 trên
	// OpenCode với jev-1.13-free: 290 vào, 23 ra; không có tổng, không có phần
	// đệm. Không khai thì hàm chốt ước lượng từ độ dài yêu cầu và ghi rõ là ước
	// lượng.
	InputTokens   int64
	OutputTokens  int64
	UsageReported bool
	// Refusal là mã chính plugin từ chối ở bước chọn nguồn.
	Refusal outcome.Code
	// Error là câu lỗi của nhà cung cấp hoặc của bước gọi, rỗng khi thành công.
	Error string
	// ResponseNote đi vào bản chụp phản hồi ở chế độ log đầy đủ.
	ResponseNote string
}

// FinishDecide chốt một lượt System One đã mở bằng AdmitDirect.
//
// Như FinishEmbed: lượt này không đi qua máy chủ nên không có bản ghi nào để
// chờ, và chính plugin là bên đã đọc lời khai của nhà cung cấp.
//
// Không đưa tổng vào, như FinishLive: nhà cung cấp không khai tổng, và một tổng
// tự cộng chỉ nhắc lại hai khoản đã có.
func (e *Engine) FinishDecide(r DecideResult) {
	f, ok := e.lookup(r.RequestID)
	if !ok {
		return
	}
	if r.AuthID != "" {
		e.noteCredential(f, r.AuthID)
	}
	f.mu.Lock()
	if r.UsageReported {
		f.Usage.Input, f.Usage.Output = r.InputTokens, r.OutputTokens
		f.Usage.Total = 0
		f.Usage.HaveInput, f.Usage.HaveOutput = true, true
		// Không có phần đệm nào: token vào là MỘT khoản.
		f.Usage.SawSubset = true
	}
	f.Delivered = r.Delivered
	if r.Refusal != "" && f.SchedulerRefusal == "" {
		f.SchedulerRefusal = r.Refusal
	}
	if f.LogMode == "full" {
		f.ResponseBuf = []byte(r.ResponseNote)
	}
	f.mu.Unlock()

	host := outcome.HostSucceeded
	switch {
	case r.Canceled:
		host = outcome.HostCanceled
	case !r.Delivered:
		host = outcome.HostFailed
	}
	e.settle(f, finalInput{By: ByBody, Host: host, HTTPStatus: r.HTTPStatus, HostError: r.Error})
}
