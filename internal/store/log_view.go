package store

import (
	"fmt"
	"strings"
)

// LogView là HÌNH DẠNG DUY NHẤT của một hàng log khi rời khỏi tầng store.
//
// Vì sao nó tồn tại: trước bản này mỗi trang tự định nghĩa hàng log của mình.
// /logs viết một struct `row` cục bộ (snake_case) kèm một phép join billed riêng;
// /keys/state trả store.RequestLog TRẦN (PascalCase, không có billed nào);
// /usage/analytics tự dựng map[string]any từ SQL thô rồi lấy quota_charged làm cờ
// "đã thu". Ba hình dạng cho cùng một dòng log, nên:
//
//   - trang key map `billed: l.Billed` vào một field KHÔNG TỒN TẠI → nhãn "chưa
//     thu được" chưa bao giờ hiện, kể cả trên lượt thật sự chưa thu;
//   - Tổng quan đọc quota_charged, thứ chỉ đếm phần tiêu VƯỢT hold, nên dán
//     "chưa thu được" lên 1908/1926 request đã thu tiền đúng;
//   - modal chi tiết phải mang một helper đọc cả hai lối viết
//     (`f(o,'snake','Pascal')`) vì nó nhận dữ liệu từ hai endpoint khác dạng.
//
// Mọi field ở đây đều có json tag snake_case. Trang nào cần ít hơn thì ẨN CỘT ở
// UI, không định nghĩa lại hàng.
type LogView struct {
	ID        int64  `json:"id"`
	RequestID string `json:"request_id"`
	TraceID   string `json:"trace_id"`
	KeyID     string `json:"key_id"`
	KeyName   string `json:"key_name"`
	KeyMasked string `json:"key_masked"`
	UserID    string `json:"user_id"`
	Mode      string `json:"mode"`
	// Model là tên model để HIỆN, chọn theo bậc thang ở displayModel: model đã
	// phục vụ → alias → model client yêu cầu. ModelConfirmed nói nó thuộc bậc
	// nào. Cả hai giá trị gốc vẫn được trả riêng (ModelRequested, Alias) cho
	// trường hợp cần đối chiếu.
	Model          string `json:"model"`
	ModelRequested string `json:"model_requested"`
	Alias          string `json:"alias"`
	// ModelConfirmed nói Model là model upstream ĐÃ PHỤC VỤ (true) hay chỉ là
	// model client YÊU CẦU / alias (false, vì lượt gọi chưa xong hoặc không có
	// usage record nào về). Bảng log cần phân biệt hai thứ đó: cột Model trống
	// trên 1215 hàng là vì chúng chỉ có model_requested, và ô trống đọc như mất
	// dữ liệu chứ không như "chưa xác nhận".
	ModelConfirmed      bool   `json:"model_confirmed"`
	Provider            string `json:"provider"`
	InputTokens         int64  `json:"input_tokens"`
	OutputTokens        int64  `json:"output_tokens"`
	ReasoningTokens     int64  `json:"reasoning_tokens"`
	CacheReadTokens     int64  `json:"cache_read_tokens"`
	CacheCreationTokens int64  `json:"cache_creation_tokens"`
	TotalTokens         int64  `json:"total_tokens"`
	// RecoveredInputTokens là token VÀO plugin ĐỌC LẠI từ thân phản hồi vì đường
	// usage của host không mang nó về. Trả riêng để UI nói được nguồn của con số
	// ("đọc từ phản hồi") thay vì trộn im lặng vào input_tokens.
	RecoveredInputTokens int64 `json:"recovered_input_tokens"`

	// UsageSource là NGUỒN của con số token trên hàng này: 'host' (đường usage
	// của host mang về), 'body' (plugin đọc lại từ thân phản hồi), 'estimated'
	// (không nguồn nào báo, plugin tự đếm), hoặc rỗng (chưa kết luận).
	//
	// Nó đi CÙNG con số ra tới UI vì một con số suy ra mà không có nhãn là một
	// lời nói dối im lặng — admin không phân biệt được số upstream đo với số
	// plugin tính. Khuôn lấy từ usageSource của 9Router.
	UsageSource string `json:"usage_source,omitempty"`
	// RecoveredOutputTokens: token RA đọc lại được, cùng nguồn và cùng lý do như
	// RecoveredInputTokens. output_tokens của hàng đã GỒM phần này (SaveRecovered
	// Output ghi cả hai cột) — trả riêng để modal ghi chú nguồn như token vào.
	RecoveredOutputTokens int64  `json:"recovered_output_tokens"`
	Cost                  int64  `json:"cost"`
	Outcome               string `json:"outcome"`
	HTTPStatus            int    `json:"upstream_status"`
	ErrorType             string `json:"error_type"`
	ErrorCode             string `json:"error_code"`
	// ErrorMessage đã là câu tóm tắt (logging.ErrorSummary bóc vỏ JSON của
	// upstream trước khi lưu), không còn là khối JSON thô.
	ErrorMessage string `json:"error_message"`
	// Billed: request này có thu được tiền hay không, đọc từ usage_records.billed
	// — bảng GIỮ cờ đó. Đây là câu trả lời duy nhất cho câu hỏi "đã thu chưa";
	// quota_charged KHÔNG phải câu trả lời đó (nó chỉ đếm phần tiêu vượt hold).
	Billed          bool   `json:"billed"`
	QuotaCharged    int64  `json:"quota_charged"`
	UpstreamAccount string `json:"upstream_account"`
	BaseURL         string `json:"base_url"`
	CredentialTail  string `json:"credential_tail"`
	LatencyMs       int64  `json:"latency_ms"`
	TTFTMs          int64  `json:"ttft_ms"`
	KeyPackageID    string `json:"key_package_id"`
	// AttemptCount / AttemptsServed cho phép hàng log tự nói "request này đã
	// fallback mấy lượt, mấy lượt sinh token" mà KHÔNG cần gọi thêm
	// /logs/attempts. Nút "N lượt gọi" trên mọi bảng đọc hai số này.
	AttemptCount   int `json:"attempt_count"`
	AttemptsServed int `json:"attempts_served"`
	// ParentFinished nói request cha đã kết thúc chưa, để badge không gọi một
	// lượt treo là "đang chạy" khi request của nó đã xong.
	ParentFinished bool  `json:"parent_finished"`
	StartedAt      int64 `json:"started_at"`
	CompletedAt    int64 `json:"completed_at"`
	CreatedAt      int64 `json:"created_at"`
	// RequestExcerpt / ResponseExcerpt chỉ có ở chế độ log full và chỉ được trả
	// cho modal chi tiết, không trả cho bảng — thân request có nội dung khách.
	RequestExcerpt  string `json:"request_context,omitempty"`
	ResponseExcerpt string `json:"response_body,omitempty"`
}

// displayModel chọn tên model để hiện, theo BẬC THANG chắc chắn giảm dần:
// model upstream đã phục vụ → alias client gọi → model client yêu cầu.
//
// Vì sao cần bậc thang: model_served chỉ được ghi khi usage record về
// (AttachUsage). Request đang chạy, request lỗi trước khi chọn được credential,
// và mọi request bị từ chối ở cửa admission KHÔNG BAO GIỜ có nó — đo trên DB
// thật: 1215/11480 hàng có model_requested mà không có model_served. Trước bản
// này cột Model của chúng hiện "—", đọc như hệ thống mất dữ liệu, trong khi tên
// model client gọi vẫn nằm ngay trên hàng đó.
//
// Trả thêm cờ confirmed để UI nói được "đây là model đã phục vụ" khác với "đây
// là model được yêu cầu, chưa biết ai phục vụ".
func displayModel(l RequestLog) (name string, confirmed bool) {
	if served := strings.TrimSpace(l.ModelServed); served != "" {
		return served, true
	}
	if alias := strings.TrimSpace(l.Alias); alias != "" {
		return alias, false
	}
	return strings.TrimSpace(l.ModelRequested), false
}

// logViewOf dựng LogView từ một RequestLog đã được AttachDisplayMeta điền.
// Nội dung request/response KHÔNG vào đây: bảng log không hiện chúng, và trả
// chúng cho mọi hàng là gửi nội dung khách hàng qua mạng vô cớ.
func logViewOf(l RequestLog) LogView {
	model, confirmed := displayModel(l)
	return LogView{
		ID: l.ID, RequestID: l.RequestID, TraceID: l.TraceID,
		KeyID: l.KeyID, UserID: l.UserID, Mode: l.Mode,
		Model: model, ModelRequested: l.ModelRequested, Alias: l.Alias,
		ModelConfirmed:        confirmed,
		Provider:              l.Provider,
		InputTokens:           l.InputTokens,
		OutputTokens:          l.OutputTokens,
		ReasoningTokens:       l.ReasoningTokens,
		CacheReadTokens:       l.CacheReadTokens,
		CacheCreationTokens:   l.CacheCreationTokens,
		TotalTokens:           l.TotalTokens,
		RecoveredInputTokens:  l.RecoveredInputTokens,
		UsageSource:           l.UsageSource,
		RecoveredOutputTokens: l.RecoveredOutputTokens,
		Cost:                  l.Cost,
		Outcome:               l.Outcome,
		HTTPStatus:            l.HTTPStatus,
		ErrorType:             l.ErrorType,
		ErrorCode:             l.ErrorCode,
		ErrorMessage:          l.ErrorMessage,
		Billed:                l.Billed,
		QuotaCharged:          l.QuotaCharged,
		UpstreamAccount:       l.UpstreamAccount,
		BaseURL:               l.BaseURL,
		CredentialTail:        l.CredentialTail,
		LatencyMs:             l.LatencyMs,
		TTFTMs:                l.TTFTMs,
		KeyPackageID:          l.KeyPackageID,
		ParentFinished:        l.CompletedAt > 0,
		StartedAt:             l.StartedAt,
		CompletedAt:           l.CompletedAt,
		CreatedAt:             l.CreatedAt,
	}
}

// BuildLogViews là đường DUY NHẤT biến hàng DB thành hàng UI: nó điền display
// meta (credential + cờ billed) rồi đếm lượt gọi, cả hai theo lô.
//
// Gọi nó ở MỌI endpoint trả log. Không endpoint nào được tự dựng hàng log nữa.
func (r *RequestLogsRepo) BuildLogViews(logs []RequestLog) []LogView {
	r.AttachDisplayMeta(logs)
	out := make([]LogView, 0, len(logs))
	for i := range logs {
		out = append(out, logViewOf(logs[i]))
	}
	r.attachAttemptCounts(out)
	return out
}

// BuildLogViewsFromPaged làm cùng việc cho hàng của ListPaged, thêm tên key và
// dạng che mà chỉ câu JOIN đó cấp được.
func (r *RequestLogsRepo) BuildLogViewsFromPaged(page []PagedLog) []LogView {
	embedded := make([]RequestLog, len(page))
	for i := range page {
		embedded[i] = page[i].RequestLog
	}
	out := r.BuildLogViews(embedded)
	for i := range out {
		out[i].KeyName = page[i].KeyName
		out[i].KeyMasked = page[i].KeyMasked
	}
	return out
}

// attachAttemptCounts đếm số lượt gọi và số lượt SINH TOKEN của mỗi request
// bằng MỘT câu cho cả lô.
func (r *RequestLogsRepo) attachAttemptCounts(views []LogView) {
	if len(views) == 0 {
		return
	}
	ids := make([]any, 0, len(views))
	marks := make([]string, 0, len(views))
	for i := range views {
		if views[i].RequestID != "" {
			ids = append(ids, views[i].RequestID)
			marks = append(marks, "?")
		}
	}
	if len(ids) == 0 {
		return
	}
	type counts struct{ total, served int }
	byRequest := map[string]counts{}
	rows, errQuery := r.db.sql.Query(
		`SELECT request_id, COUNT(1),
		        SUM(CASE WHEN COALESCE(total_tokens,0) > 0 THEN 1 ELSE 0 END)
		   FROM request_attempts
		  WHERE request_id IN (`+strings.Join(marks, ",")+`)
		  GROUP BY request_id`, ids...)
	if errQuery != nil {
		return
	}
	for rows.Next() {
		var id string
		var total, served int
		if errScan := rows.Scan(&id, &total, &served); errScan != nil {
			continue
		}
		byRequest[id] = counts{total: total, served: served}
	}
	_ = rows.Close()
	for i := range views {
		c := byRequest[views[i].RequestID]
		views[i].AttemptCount = c.total
		views[i].AttemptsServed = c.served
	}
}

// RecentLogViews trả N request ĐÃ KẾT THÚC mới nhất TOÀN BẢNG, dạng LogView.
//
// Không lọc theo mốc thời gian đang xem: chọn mốc 1 giờ mà lần gọi cuối là hôm
// qua thì bảng rỗng, người xem tưởng trang lỗi chứ không hiểu là do mốc.
//
// KHÔNG trả hàng 'in_flight'. Bảng Tổng quan là bảng KẾT QUẢ: mỗi hàng nói một
// request đã xong tốn bao nhiêu và kết cục thế nào. Một hàng chưa có kết quả thì
// mọi ô của nó đều rỗng (0 token, 0 tiền, không mã lỗi) và nó nằm ở ĐẦU bảng vì
// mới nhất — tức chiếm đúng chỗ dễ thấy nhất để nói "không có gì". Tệ hơn: hàng
// in_flight KHÔNG BAO GIỜ tự biến mất khi request chết mà request.complete không
// tới (đo trên DB thật: 10 hàng treo, cũ nhất từ 19-08), nên nó đứng đó vĩnh
// viễn như một request đang chạy suốt mười ngày. Số request đang chạy thật đã có
// chỗ riêng: chỉ số 'inflight' của khối live.
func (r *RequestLogsRepo) RecentLogViews(limit int) ([]LogView, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	rows, errQuery := r.db.sql.Query(
		`SELECT `+requestLogColumns+` FROM request_logs
		  WHERE request_id IS NOT NULL AND request_id <> ''
		    AND COALESCE(outcome,'') NOT IN ('', 'in_flight')
		  ORDER BY id DESC LIMIT ?`, limit)
	if errQuery != nil {
		return nil, fmt.Errorf("query recent logs: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	logs := make([]RequestLog, 0, limit)
	for rows.Next() {
		logRow, errScan := scanRequestLog(rows)
		if errScan != nil {
			return nil, fmt.Errorf("scan recent log: %w", errScan)
		}
		logs = append(logs, logRow)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate recent logs: %w", errRows)
	}
	views := r.BuildLogViews(logs)
	// Tên key: bảng Tổng quan không hiện cột Key, nhưng modal mở từ đó có hiện,
	// nên vẫn điền để một hàng LogView luôn tự đủ nghĩa.
	r.attachKeyNames(views)
	return views, nil
}

// attachKeyNames điền tên key + dạng che cho các LogView không đến từ ListPaged
// (chỗ đó đã có sẵn nhờ JOIN).
func (r *RequestLogsRepo) attachKeyNames(views []LogView) {
	if len(views) == 0 {
		return
	}
	ids := make([]any, 0, len(views))
	marks := make([]string, 0, len(views))
	seen := map[string]bool{}
	for i := range views {
		if views[i].KeyID != "" && !seen[views[i].KeyID] {
			seen[views[i].KeyID] = true
			ids = append(ids, views[i].KeyID)
			marks = append(marks, "?")
		}
	}
	if len(ids) == 0 {
		return
	}
	type keyMeta struct{ name, masked string }
	byID := map[string]keyMeta{}
	rows, errQuery := r.db.sql.Query(
		`SELECT id, COALESCE(NULLIF(name,''),'—'),
		        CASE WHEN last4 IS NOT NULL AND last4 <> ''
		             THEN COALESCE(prefix,'') || '******' || last4
		             ELSE COALESCE(prefix,'') END
		   FROM keys WHERE id IN (`+strings.Join(marks, ",")+`)`, ids...)
	if errQuery != nil {
		return
	}
	for rows.Next() {
		var id, name, masked string
		if errScan := rows.Scan(&id, &name, &masked); errScan != nil {
			continue
		}
		byID[id] = keyMeta{name: name, masked: masked}
	}
	_ = rows.Close()
	for i := range views {
		meta := byID[views[i].KeyID]
		views[i].KeyName = meta.name
		views[i].KeyMasked = meta.masked
	}
}

// LogViewDetail dựng LogView cho MỘT hàng, KÈM nội dung request/response.
//
// Bảng log không nhận hai field đó (trả thân request của mọi hàng là gửi nội
// dung khách hàng qua mạng vô cớ), nhưng modal chi tiết thì cần — nên chỗ duy
// nhất mở chúng ra là đây, cho đúng một hàng mà admin đã bấm vào.
func (r *RequestLogsRepo) LogViewDetail(l RequestLog) LogView {
	views := r.BuildLogViews([]RequestLog{l})
	if len(views) == 0 {
		return LogView{}
	}
	r.attachKeyNames(views)
	views[0].RequestExcerpt = l.RequestExcerpt
	views[0].ResponseExcerpt = l.ResponseExcerpt
	return views[0]
}
