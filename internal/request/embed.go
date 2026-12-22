package request

import "github.com/nguyenha935/manager-key-pro/internal/outcome"

// EmbedResult là mọi thứ đường embeddings biết sau khi đã gọi nhà cung cấp.
type EmbedResult struct {
	RequestID string
	// AuthID là credential của lượt gọi cuối, rỗng khi chưa gọi ai.
	AuthID string
	// HTTPStatus là mã đã trả cho người gọi.
	HTTPStatus int
	// Delivered: người gọi đã nhận vector.
	Delivered bool
	// Canceled: khách đóng kết nối trước khi có kết quả, xem ClientGone.
	Canceled bool
	// InputTokens là số token vào nhà cung cấp khai, chỉ có nghĩa khi
	// UsageReported. Không khai thì hàm chốt ước lượng từ độ dài yêu cầu và
	// ghi rõ là ước lượng.
	InputTokens   int64
	UsageReported bool
	// Refusal là mã chính plugin từ chối ở bước chọn credential.
	Refusal outcome.Code
	// Error là câu lỗi của nhà cung cấp hoặc của bước gọi, rỗng khi thành công.
	Error string
	// ResponseNote đi vào bản chụp phản hồi ở chế độ log đầy đủ. Không lưu
	// nguyên mảng vector: hàng nghìn số thực vô nghĩa với người đọc log.
	ResponseNote string
}

// FinishEmbed chốt một lượt embeddings đã mở bằng AdmitDirect.
//
// Không chờ bản ghi của máy chủ như lượt chat: lượt này không đi qua máy chủ,
// nên không có bản ghi nào để chờ, và chính plugin là bên đã đọc lời khai của
// nhà cung cấp. Mọi thứ còn lại đi qua settle như mọi request khác.
func (e *Engine) FinishEmbed(r EmbedResult) {
	f, ok := e.lookup(r.RequestID)
	if !ok {
		return
	}
	if r.AuthID != "" {
		e.noteCredential(f, r.AuthID)
	}
	f.mu.Lock()
	if r.UsageReported {
		f.Usage.Input, f.Usage.Total, f.Usage.HaveInput = r.InputTokens, r.InputTokens, true
		// Token vào của embeddings là MỘT khoản, không có phần đệm nào, và
		// nhà cung cấp khai nó theo lối OpenAI và Gemini.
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
