package request

import (
	"encoding/json"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// Picked chạy ở hook request.intercept_after. Máy chủ bắn hook này MỘT LẦN CHO
// MỖI CREDENTIAL ĐƯỢC THỬ, không phải một lần cho mỗi request: một request đi
// qua ba credential thì hook nổ ba lần.
//
// Bản trước chép sai điều đó và chỉ ghi ở lần nổ đầu, nên hàng log nêu tên
// credential ĐẦU TIÊN trong khi request thật ra được credential cuối phục vụ.
// Đo trên máy thật: 200 request dùng từ hai credential trở lên, và 9 hàng có
// cột nhà cung cấp cãi lại chính credential hàng đó nêu tên.
//
// Vì vậy mỗi lần nổ đều ghi đè cả bốn cột: giá trị còn lại sau lần nổ cuối
// chính là credential đã phục vụ. Vế finalized_at IS NULL chặn một lần nổ tới
// muộn hạ cánh lên hàng đã chốt.
func (e *Engine) Picked(payload []byte) ([]byte, error) {
	var in InterceptPayload
	if err := json.Unmarshal(payload, &in); err != nil {
		return noChange, nil
	}
	f, ok := e.lookup(in.RequestID)
	if !ok {
		// Lượt model-router chạy lại cho model đích của một combo: mã request
		// lạ, mã request gốc là của request đang chạy. Xem lookupByTrace.
		if f, ok = e.lookupByTrace(in.TraceID); !ok {
			return noChange, nil
		}
	}
	authID := metaString(in.Metadata, metaSelectedAuthID)
	// Lượt đếm không ghi credential: cột Credential của nó nói "Không gọi ra
	// ngoài", và câu ấy đúng với lưu lượng thật. Đo ngày 2026-10-09: cả 18 log
	// gốc của lượt đếm máy chủ còn giữ không có lượt gọi nhà cung cấp nào, vì
	// máy chủ tự đếm khi credential không trỏ thẳng tới Anthropic. Ghi
	// credential vào đây còn kéo lượt đếm vào bảng thống kê theo credential.
	if authID == "" || f.Kind == KindCount {
		return noChange, nil
	}
	e.noteCredential(f, authID)
	return noChange, nil
}

// noteCredential ghi credential đang được thử vào bộ gom và vào hàng request.
func (e *Engine) noteCredential(f *flow, authID string) {
	provider := e.providerOf(authID)

	f.mu.Lock()
	f.SelectedAuthID = authID
	f.Provider = provider
	f.mu.Unlock()

	// Ghi xuống hàng request NGAY, không đợi tới lúc chốt.
	//
	// Bản ghi mức dùng của máy chủ tới qua một hàng đợi riêng và thường tới
	// TRƯỚC lúc chốt. Phép ghép mạnh nhất là so credential, nhưng nếu cột đó chỉ
	// được điền lúc chốt thì lúc ghép nó còn rỗng và phép ghép phải rơi xuống
	// đường yếu hơn. Đo trên máy thật: 147 trên 152 lượt gọi của một key không
	// ghép được về request nào, nên màn hình chuỗi lượt gọi của những request đó
	// trống trơn. Đó là lý do đường này tồn tại chứ không dồn hết vào lúc chốt.
	label, baseURL := e.authFacts(authID)

	f.mu.Lock()
	f.AuthLabel, f.AuthBaseURL = label, baseURL
	f.mu.Unlock()

	if _, err := e.DB.SQL().Exec(
		`UPDATE requests SET selected_auth_id = ?, auth_label = ?, auth_base_url = ?, auth_provider = ?
		  WHERE request_id = ? AND finalized_at IS NULL`,
		authID, label, baseURL, provider, f.RequestID); err != nil {
		logf("ghi credential đã chọn cho %s: %v", f.RequestID, err)
	}
}

// authFacts chụp nhãn và địa chỉ của credential để ghi vào hàng log.
//
// Nhãn là đúng nhãn của danh mục, rỗng thì để rỗng. Bản trước lấp nhãn rỗng
// bằng bốn ký tự cuối của mã băm, và màn hình gắn thêm "sk…" nên đuôi mã băm
// hiện ra như đuôi của api-key thật.
func (e *Engine) authFacts(authID string) (label, baseURL string) {
	_ = e.DB.SQL().QueryRow(
		`SELECT COALESCE(label, ''), COALESCE(base_url, '') FROM upstream_accounts WHERE id = ?`,
		authID).Scan(&label, &baseURL)
	return label, baseURL
}

// providerOf tìm tên nhà cung cấp của một credential.
//
// Hỏi danh mục trước, vì mã credential có HAI dạng: dạng
// "<nhà cung cấp>:<loại>:<mã>" và dạng tên tệp xác thực như
// "kiro-builder-id-d-0000000000-22222222.json". Dạng thứ hai không có dấu hai
// chấm nào, nên phép cắt chuỗi trả về nguyên tên tệp, và cột nhà cung cấp trên
// log hiện một chuỗi bốn mươi ký tự thay vì chữ "kiro". Đo ngay ở request thật
// đầu tiên chạy trọn vẹn.
//
// Không tra được thì mới cắt chuỗi, và cắt ở dấu hai chấm ĐẦU TIÊN vì phần mã ở
// cuối tự nó có thể chứa thêm dấu hai chấm.
func (e *Engine) providerOf(authID string) string {
	return e.settleProvider(authID, "")
}

// settleProvider là MỘT cách suy nhà cung cấp cho mọi đường chốt: tên này vừa
// ghi vào dòng chốt, vừa là khoá tra hệ số nhà cung cấp.
//
// Danh mục thắng, rồi tới tên máy chủ khai trong bản ghi mức dùng, cuối cùng
// mới cắt chuỗi. Bản trước để đường chốt lúc kết thúc hỏi danh mục còn đường
// bản ghi mức dùng lấy thẳng tên máy chủ khai, tức hai đường chốt tra hệ số
// bằng hai nguồn tên.
func (e *Engine) settleProvider(authID, reported string) string {
	var provider string
	if err := e.DB.SQL().QueryRow(
		`SELECT provider FROM upstream_accounts WHERE id = ?`, authID).Scan(&provider); err == nil &&
		provider != "" {
		return provider
	}
	if reported != "" && !plans.IsLegacyOwnFamily(reported) {
		return reported
	}
	if ownProv, ok := plans.ProviderFromOwnAuthID(authID); ok {
		return ownProv
	}
	if reported != "" {
		return reported
	}
	if i := strings.IndexByte(authID, ':'); i > 0 {
		return authID[:i]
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
	// Đọc hạn mức TRƯỚC cửa này, vì đây là khung DUY NHẤT của một luồng mang
	// tiêu đề thô của nhà cung cấp.
	if in.RequestID != "" && in.ChunkIndex < 0 {
		e.noteQuotaHeaders(in.RequestID, in.ResponseHeaders)
	}
	if in.RequestID == "" || in.ChunkIndex < 0 || len(in.Body) == 0 {
		return noChange, nil
	}
	f, ok := e.lookup(in.RequestID)
	// Lượt đếm không trả luồng. Gác vì khung cuối của luồng là đường dẫn tới
	// cửa tính tiền, và lượt đếm không bao giờ được đi tới đó.
	if !ok || f.Kind == KindCount {
		return noChange, nil
	}

	frame := string(in.Body)
	format := in.SourceFormat
	if format == "" {
		format = f.SourceFormat
	}

	f.mu.Lock()
	// Đã chốt, hoặc đã hẹn chốt và đang chờ bản ghi của máy chủ: số liệu đã
	// chốt theo khung cuối, khung tới sau không được đổi nó.
	if f.Finalized || f.Closing {
		f.mu.Unlock()
		return noChange, nil
	}
	if f.FirstChunkAt == 0 {
		f.FirstChunkAt = store.Now()
	}
	f.Frames++
	// Máy chủ chỉ đọc khung kế sau khi đã giao khung trước cho phần ghi ra khách,
	// nên khung này tới đây nghĩa là mọi nội dung ở các khung trước đã đi. Nội
	// dung của CHÍNH khung này thì chưa: máy chủ còn có thể loại nó sau hook.
	f.ContentSent = f.ContentSent || f.ServedChars > 0 || f.Delivered
	// Đếm trên khung GỐC, không trên bản đã cắt: bản cắt là thứ đem lưu, còn
	// bộ đếm phải đo đúng cái nhà cung cấp thật sự gửi.
	for _, p := range tokens.Payloads(frame) {
		f.ServedChars += tokens.ContentChars(p)
		f.Usage.Merge(p)
		f.Delivered = f.Delivered || tokens.HasMedia(p)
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
	e.noteQuotaHeaders(in.RequestID, in.ResponseHeaders)
	f, ok := e.lookup(in.RequestID)
	if !ok {
		// Mã request không có trong bộ nhớ. Một lượt liệt kê model đi qua đúng
		// đường này: máy chủ gọi hook response nhưng không hề gọi
		// request.intercept_before cho nó, nên không có hàng nào để gắn vào.
		// Việc lọc danh sách model xử lý TRƯỚC khi vào đây, ở ResponseAfter.
		return noChange, nil
	}
	// Lượt đếm token rẽ sang đường riêng và KHÔNG BAO GIỜ đi tới cửa tính
	// tiền. Thân của nó là một khung khai số token; bản trước từng đọc khung ấy
	// như lời khai mức dùng và tính tiền số token của một câu nhắc chưa hề được
	// gửi đi. Giờ con số ấy chỉ được ghi làm kết quả của phép đếm.
	if f.Kind == KindCount {
		e.countAnswered(f, in.StatusCode, in.Body)
		return noChange, nil
	}

	body := string(in.Body)
	f.mu.Lock()
	// Đã chốt, hoặc đã hẹn chốt và đang chờ bản ghi của máy chủ: số liệu đã
	// chốt theo khung cuối, khung tới sau không được đổi nó.
	if f.Finalized || f.Closing {
		f.mu.Unlock()
		return noChange, nil
	}
	if f.FirstChunkAt == 0 {
		f.FirstChunkAt = store.Now()
	}
	f.ServedChars += tokens.ContentChars(body)
	served := in.StatusCode < 400
	f.Delivered = served && isMedia(in.ResponseHeaders)
	for _, p := range tokens.Payloads(body) {
		f.Usage.Merge(p)
		f.Delivered = f.Delivered || (served && tokens.HasMedia(p))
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

// isMedia nói thân phản hồi là tệp tiếng hay ảnh, như câu trả lời của
// /v1/audio/speech. Bộ đếm ký tự không thấy gì trong tệp nhị phân. Video thì không,
// cùng lý do với tokens.HasMedia.
func isMedia(headers map[string][]string) bool {
	for name, values := range headers {
		if !strings.EqualFold(name, "Content-Type") || len(values) == 0 {
			continue
		}
		loại, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(values[0])), "/")
		return loại == "audio" || loại == "image"
	}
	return false
}
