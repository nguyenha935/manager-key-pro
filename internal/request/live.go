package request

import "github.com/nguyenha935/manager-key-pro/internal/outcome"

// LiveUsage là lời khai usageMetadata của MỘT lượt Gemini Live.
//
// Mỗi lượt khai đúng một lần, ở khung có turnComplete, và con số là của RIÊNG
// lượt ấy chứ không cộng dồn qua phiên. Đo ngày 2026-11-06 bằng khoá Gemini
// thật, gemini-3.8-live, một phiên hai lượt: lượt 1 promptTokenCount 548,
// lượt 2 là 593. Lượt sau lớn hơn vì ngữ cảnh của cả phiên được tính lại ở
// mỗi lượt, đúng cách Google tính tiền Live.
type LiveUsage struct {
	// Prompt là promptTokenCount, ĐÃ GỒM phần đệm (Cached), như mọi bề mặt
	// Gemini.
	Prompt int64
	// Cached là cachedContentTokenCount.
	Cached int64
	// ToolUsePrompt là toolUsePromptTokenCount: token của lời nhắc dùng công
	// cụ, nằm NGOÀI promptTokenCount và tính như chiều vào.
	ToolUsePrompt int64
	// Response là responseTokenCount. Live đặt tên khác generateContent
	// (candidatesTokenCount).
	Response int64
	// Thoughts là thoughtsTokenCount, nằm NGOÀI Response.
	Thoughts int64
}

// LiveResult là mọi thứ đường Live biết khi một lượt kết thúc.
type LiveResult struct {
	RequestID string
	// AuthID là credential của phiên, rỗng khi chưa nối được credential nào.
	AuthID string
	// Host là kết cục của lượt: succeeded khi nhà cung cấp báo lượt xong,
	// canceled khi khách đóng phiên giữa lượt, failed khi nhà cung cấp đóng
	// phiên với lỗi hoặc không nối được.
	Host       outcome.HostOutcome
	HTTPStatus int
	// Delivered: khách đã nhận nội dung của model trong lượt này (âm thanh,
	// chữ, lời gọi công cụ). Âm thanh không có ký tự nào cho bộ đếm, nên thiếu
	// cờ này một lượt đã phục vụ bị coi là chưa trả gì.
	Delivered bool
	// Usage nil nghĩa là nhà cung cấp chưa khai gì cho lượt này.
	Usage *LiveUsage
	// Bốn số đo của chính plugin, chỉ có khi Usage nil mà khách đã nhận nội dung:
	// token âm thanh ra, số ký tự chữ ra, ngữ cảnh phiên theo lời khai trước, và
	// số ký tự chữ khách gửi trong lượt.
	AudioTokens, TextChars, ContextTokens, InputChars int64
	// Refusal là mã chính plugin từ chối ở bước chọn credential.
	Refusal outcome.Code
	// Error là câu lỗi của nhà cung cấp hoặc của bước nối, rỗng khi thành công.
	Error string
	// FirstChunkAt là mốc (ms) khách nhận nội dung đầu tiên của lượt.
	FirstChunkAt int64
	// ResponseNote đi vào bản chụp phản hồi ở chế độ log đầy đủ: số token theo
	// từng phương thức và lời đọc của model. Không lưu âm thanh.
	ResponseNote string
	// UsageNote đi vào ghi chú của dòng chốt ở MỌI chế độ log: số token theo
	// phương thức. Bảng giá có một giá vào và một giá ra cho mỗi model, trong
	// khi nhà cung cấp tính âm thanh khác chữ; ghi chú để phần ấy nhìn thấy được.
	UsageNote string
}

// FinishLive chốt một lượt Live đã mở bằng AdmitDirect.
//
// Như FinishEmbed: lượt này không đi qua máy chủ nên không có bản ghi nào để
// chờ, và chính plugin là bên đã đọc lời khai của nhà cung cấp. Mọi thứ còn
// lại đi qua settle như mọi request khác.
//
// TỔNG KHÔNG ĐƯỢC ĐƯA VÀO. totalTokenCount của Live KHÔNG gồm thoughtsTokenCount
// (đo được: 548 + 25 = 573 trong khi khai thêm 32 token suy nghĩ), khác hẳn
// generateContent. Đưa nó vào thì đẳng thức của quy ước Gemini (vào + ra + suy
// luận) lệch, Classify coi bộ số là tự mâu thuẫn và cả lượt rơi vào khoản không
// tính tiền. Không có tổng thì các khoản được tin nguyên văn.
func (e *Engine) FinishLive(r LiveResult) {
	f, ok := e.lookup(r.RequestID)
	if !ok {
		return
	}
	if r.AuthID != "" {
		e.noteCredential(f, r.AuthID)
	}
	by := ByComplete
	f.mu.Lock()
	if u := r.Usage; u != nil {
		f.Usage.Input = u.Prompt + u.ToolUsePrompt
		f.Usage.CacheRead = u.Cached
		f.Usage.CacheWrite = 0
		f.Usage.Output = u.Response
		f.Usage.Reasoning = u.Thoughts
		f.Usage.Total = 0
		f.Usage.HaveInput = f.Usage.Input > 0 || u.Cached > 0
		f.Usage.HaveOutput = true
		// Phần đệm nằm TRONG token vào, như mọi bề mặt Gemini.
		f.Usage.SawSubset = true
		by = ByFinalFrame
	} else {
		f.ServedChars, f.RequestChars = r.TextChars, r.InputChars
		f.MeasuredInput, f.MeasuredOutput = r.ContextTokens, r.AudioTokens
	}
	f.Delivered = r.Delivered
	if r.FirstChunkAt > 0 && f.FirstChunkAt == 0 {
		f.FirstChunkAt = r.FirstChunkAt
	}
	if r.Refusal != "" && f.SchedulerRefusal == "" {
		f.SchedulerRefusal = r.Refusal
	}
	if f.LogMode == "full" {
		f.ResponseBuf = []byte(r.ResponseNote)
	}
	f.UsageNote = r.UsageNote
	f.mu.Unlock()

	host := r.Host
	if host == "" {
		host = outcome.HostFailed
	}
	e.settle(f, finalInput{By: by, Host: host, HTTPStatus: r.HTTPStatus, HostError: r.Error})
}
