package request

import (
	"encoding/json"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// Picked chạy ở hook request.intercept_after. Máy chủ bắn hook này ĐÚNG MỘT
// LẦN cho mỗi request, sau khi đã chọn xong credential.
//
// Nó không ghi cơ sở dữ liệu. Việc duy nhất của nó là nhớ credential đã chọn,
// vì đó là thứ duy nhất nối một request với các bản ghi mức dùng về sau, và
// những bản ghi đó KHÔNG mang mã request.
func (e *Engine) Picked(payload []byte) ([]byte, error) {
	var in InterceptPayload
	if err := json.Unmarshal(payload, &in); err != nil {
		return noChange, nil
	}
	f, ok := e.lookup(in.RequestID)
	if !ok {
		return noChange, nil
	}
	authID := metaString(in.Metadata, metaSelectedAuthID)
	if authID == "" {
		return noChange, nil
	}
	f.mu.Lock()
	f.SelectedAuthID = authID
	f.Provider = providerOf(authID)
	f.mu.Unlock()
	return noChange, nil
}

// providerOf lấy phần nhà cung cấp từ mã credential dạng
// "<nhà cung cấp>:<loại>:<mã>".
//
// Cắt ở dấu hai chấm ĐẦU TIÊN, vì phần mã ở cuối tự nó có thể chứa thêm dấu
// hai chấm.
func providerOf(authID string) string {
	for i := 0; i < len(authID); i++ {
		if authID[i] == ':' {
			return authID[:i]
		}
	}
	return authID
}

// Chunk chạy ở hook response.intercept_stream_chunk, cho từng khung của luồng.
//
// Hook này ĐỒNG BỘ và chỉ đọc: máy chủ gọi nó rồi mới ghi khung cho trình
// khách. Đó là điều làm cho việc chốt tiền tại khung cuối trở nên đúng nhịp:
// khi người dùng nhận được khung cuối thì tiền đã chốt xong rồi.
//
// Khung tới đây ĐÃ ĐƯỢC DỊCH sang định dạng trình khách, nên quy ước bộ nhớ
// đệm phải đọc từ chính khung chứ không tra theo tên nhà cung cấp.
func (e *Engine) Chunk(payload []byte) ([]byte, error) {
	var in ChunkPayload
	if err := json.Unmarshal(payload, &in); err != nil {
		return noChange, nil
	}
	// ChunkIndex âm là lời gọi mở đầu: nó mang tiêu đề, không mang nội dung.
	if in.RequestID == "" || in.ChunkIndex < 0 || len(in.Body) == 0 {
		return noChange, nil
	}
	f, ok := e.lookup(in.RequestID)
	if !ok {
		return noChange, nil
	}

	frame := string(in.Body)
	format := in.SourceFormat
	if format == "" {
		format = f.SourceFormat
	}

	f.mu.Lock()
	if f.Finalized {
		f.mu.Unlock()
		return noChange, nil
	}
	if f.FirstChunkAt == 0 {
		f.FirstChunkAt = store.Now()
	}
	f.Frames++
	// Đếm trên khung GỐC, không trên bản đã cắt: bản cắt là thứ đem lưu, còn
	// bộ đếm phải đo đúng cái nhà cung cấp thật sự gửi.
	for _, p := range tokens.Payloads(frame) {
		f.ServedChars += tokens.ContentChars(p)
		f.Usage.Merge(p)
	}
	if f.LogMode == "full" && len(f.ResponseBuf) < maxExcerpt {
		f.ResponseBuf = append(f.ResponseBuf, in.Body...)
	}
	final := tokens.IsFinalChunk(format, frame)
	f.mu.Unlock()

	if final {
		// Khung kết thúc. Chốt NGAY TẠI ĐÂY, trước khi máy chủ ghi khung này
		// cho trình khách. Đây là bản lề của toàn bộ kiến trúc: mọi con số cần
		// để tính tiền đã có đủ, nên không còn gì phải làm ở nhịp sau.
		e.finalize(f, finalInput{By: ByFinalFrame, Host: outcome.HostSucceeded})
	}
	return noChange, nil
}

// Body chạy ở hook response.intercept_after, cho phản hồi không phải luồng.
//
// Ở đường này thân tới một lần và đầy đủ, nên chốt luôn.
func (e *Engine) Body(payload []byte) ([]byte, error) {
	var in InterceptPayload
	if err := json.Unmarshal(payload, &in); err != nil {
		return noChange, nil
	}
	f, ok := e.lookup(in.RequestID)
	if !ok {
		return noChange, nil
	}
	// Lượt đếm token đã đóng từ cửa vào và không đi qua đây. Bản trước không
	// gác, nên hook này đọc thân của lượt đếm, mà thân đó chính là một khung
	// khai số token, rồi tính tiền số token của một câu nhắc chưa hề được gửi
	// đi. Đó đúng là chuyện lượt đếm tự trừ tiền của người dùng.
	if f.Kind == KindCount {
		return noChange, nil
	}

	body := string(in.Body)
	f.mu.Lock()
	if f.Finalized {
		f.mu.Unlock()
		return noChange, nil
	}
	if f.FirstChunkAt == 0 {
		f.FirstChunkAt = store.Now()
	}
	f.ServedChars += tokens.ContentChars(body)
	for _, p := range tokens.Payloads(body) {
		f.Usage.Merge(p)
	}
	f.mu.Unlock()

	host := outcome.HostSucceeded
	if in.StatusCode >= 400 {
		host = outcome.HostFailed
	}
	e.finalize(f, finalInput{
		By: ByBody, Host: host, HTTPStatus: in.StatusCode, Body: body,
	})
	return noChange, nil
}
