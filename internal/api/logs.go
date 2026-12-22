package api

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// logRow là MỘT dòng log của người vận hành.
//
// Mọi con số tiền và token ở đây đọc từ khung nhìn request_view, tức từ bảng
// chốt tiền. Không màn hình nào được cộng lại từ nơi khác: bản trước để bốn cột
// tiền ở bốn bảng và mỗi màn hình đọc một cột, nên hai màn hình cạnh nhau nói
// hai con số.
type logRow struct {
	RequestID   string `json:"request_id"`
	TraceID     string `json:"trace_id"`
	StartedAt   int64  `json:"started_at"`
	FinalizedAt *int64 `json:"finalized_at"`
	KeyID       string `json:"key_id"`
	UserID      string `json:"user_id"`
	Kind        string `json:"kind"`
	Stream      bool   `json:"stream"`
	// SourceFormat là định dạng trình khách đã gọi. Có mặt ở đây vì nó là một
	// nửa khoá tra tỷ lệ ký tự trên token, và màn hình phải nói được tỷ lệ nào
	// đã dùng cho chính lượt này.
	SourceFormat   string `json:"source_format"`
	ModelRequested string `json:"model_requested"`
	ModelResolved  string `json:"model_resolved"`
	// ModelCloaked là tên nguỵ trang client gửi, rỗng khi client gọi bằng
	// tên thật. Nó chỉ để nhìn: mọi phép canh đã chạy trên tên đã giải.
	ModelCloaked string `json:"model_cloaked"`
	Provider     string `json:"provider"`
	// InputTokens gộp ba khoản đầu vào KHÔNG chồng lấn của dòng đã chốt, cộng
	// ngay trong câu truy vấn trên request_view. Ba khoản đi kèm bên dưới để
	// màn hình chi tiết không phải hỏi lại.
	InputTokens     int64  `json:"input_tokens"`
	UncachedInput   int64  `json:"uncached_input"`
	CacheRead       int64  `json:"cache_read"`
	CacheWrite      int64  `json:"cache_write"`
	OutputTokens    int64  `json:"output_tokens"`
	ReasoningTokens int64  `json:"reasoning_tokens"`
	TotalTokens     int64  `json:"total_tokens"`
	TokenSource     string `json:"token_source"`
	TokenQuality    string `json:"token_quality"`
	CostMicro       int64  `json:"cost_micro"`
	ChargedMicro    int64  `json:"charged_micro"`
	ChargedWallet   int64  `json:"charged_wallet_micro"`
	ChargedQuota    int64  `json:"charged_quota_micro"`
	UncoveredMicro  int64  `json:"uncovered_micro"`
	// LatencyMs là từ lúc nhận tới lúc chốt; TTFTMs là tới khung đầu tiên. Cả
	// hai bằng 0 khi request chưa xong hoặc không có khung nào.
	LatencyMs int64  `json:"latency_ms"`
	TTFTMs    int64  `json:"ttft_ms"`
	ClientIP  string `json:"client_ip"`
	// AttemptCount là số lượt gọi máy chủ đã báo cho request này.
	AttemptCount int64 `json:"attempt_count"`
	// SettlementLines là số dòng đã chốt của request, tức số lượt đã tính tiền.
	SettlementLines int64  `json:"settlement_lines"`
	Outcome         string `json:"outcome"`
	ErrorCode       string `json:"error_code"`
	ErrorDetail     string `json:"error_detail"`
	HTTPStatus      int    `json:"http_status"`
	// CountTokens là kết quả của lượt đếm token: số token máy chủ trả lời.
	// Rỗng ở mọi lượt chat, ở lượt đếm lỗi, và ở lượt đếm ghi trước khi plugin
	// lưu kết quả đếm. Nó không phải token đã tính tiền: lượt đếm không tính.
	CountTokens *int64 `json:"count_tokens"`

	// Ba trường dưới đây nói bằng từ vựng của người vận hành thay vì bằng băm.
	//
	// Mã key và mã credential đều là băm, và không ai đọc được băm để biết đó là
	// cái nào. Tên key do admin đặt, bốn số cuối của chuỗi key, nhãn và địa chỉ
	// của credential — đó mới là thứ nhận ra được. Chúng nối ngay trong câu truy
	// vấn chứ không tra thêm ở màn hình: bản trước để màn hình tự tra và nó phải
	// tải một bảng danh mục ở MỖI lần đổi trang.
	KeyName     string `json:"key_name"`
	KeyLast4    string `json:"key_last4"`
	UserName    string `json:"user_name"`
	AuthID      string `json:"auth_id"`
	AuthLabel   string `json:"auth_label"`
	AuthBaseURL string `json:"auth_base_url"`

	// Ba nguồn số cho cùng một lượt, để MỖI dòng log tự đối chiếu được:
	//  - plugin tự đếm từ độ dài thật (~4 ký tự một token), không cần lưu thân;
	//  - nhà cung cấp khai trong khung usage của chính phản hồi (cột token ở
	//    trên, khi token_source = upstream) — đây là số được tính tiền;
	//  - máy chủ gửi qua đường usage riêng, sau khi request đã xong.
	// Hai số sau lệch nhau là dấu hiệu ghép sai hoặc nhà cung cấp khai hai
	// kiểu; số thứ nhất là thước độc lập để biết bên nào đáng tin.
	EstInput   int64 `json:"est_input"`
	EstOutput  int64 `json:"est_output"`
	HostInput  int64 `json:"host_input"`
	HostOutput int64 `json:"host_output"`
	HostTotal  int64 `json:"host_total"`
	// HostCached là phần đệm máy chủ khai, để so chéo được theo TỪNG KHOẢN chứ
	// không chỉ theo tổng.
	HostCached int64 `json:"host_cached"`
	// HostMatched: đã có usage của máy chủ ghép vào request này hay chưa.
	HostMatched bool `json:"host_matched"`
	// HostMatch là cách lượt gọi ấy đã được ghép (attempts.match_method), để
	// màn hình nói đúng bằng chứng thay vì một nhãn viết sẵn.
	HostMatch string `json:"host_match"`
	// SentModel là tên gửi nhà cung cấp ở lượt gọi ấy. Nó khác model_resolved
	// khi người vận hành khai một tên gọi khác cho model ấy trong cấu hình máy
	// chủ; tiền vẫn tính theo model_resolved.
	SentModel string `json:"sent_model"`
	// ResponseModel là tên model nhà cung cấp tự khai trong phản hồi của lượt
	// ấy, rỗng khi không khai hoặc máy chủ cũ hơn v7.3.17.
	ResponseModel string `json:"response_model"`
}

// logColumns là danh sách cột đọc từ request_view. Nó nằm ở một chỗ để câu đếm
// và câu liệt kê không thể đọc hai bề mặt khác nhau.
const logColumns = `v.request_id, COALESCE(v.trace_id, ''), v.started_at, v.finalized_at, v.key_id, v.user_id, v.kind, v.stream,
	v.model_requested, v.model_resolved, COALESCE(v.model_cloaked, ''), v.provider,
	v.uncached_input + v.cache_read + v.cache_write AS input_tokens,
	v.uncached_input, v.cache_read, v.cache_write, v.output_tokens, v.reasoning_tokens,
	v.total_tokens, v.token_source, v.token_quality,
	v.cost_micro, v.charged_micro, v.charged_wallet_micro, v.charged_quota_micro, v.uncovered_micro,
	CASE WHEN v.finalized_at IS NULL THEN 0 ELSE v.finalized_at - v.started_at END,
	CASE WHEN v.first_chunk_at > 0 THEN v.first_chunk_at - v.started_at ELSE 0 END,
	v.client_ip,
	(SELECT COUNT(*) FROM attempts t WHERE t.request_id = v.request_id),
	v.settlement_lines,
	v.outcome, v.error_code, v.error_detail, v.http_status,
	v.key_name, v.key_last4, v.user_name,
	v.selected_auth_id, v.auth_label, v.auth_base_url,
	v.source_format, v.request_chars, v.served_chars,
	COALESCE(h.input, 0), COALESCE(h.output, 0), COALESCE(h.total, 0), COALESCE(h.cached, 0),
	h.id IS NOT NULL, COALESCE(h.match_method, ''),
	COALESCE(h.model, ''), COALESCE(x.response_model, ''),
	(SELECT c.input_tokens FROM request_count_results c WHERE c.request_id = v.request_id)`

// logFrom: hàng log đọc từ khung nhìn và KHÔNG nối bảng sống nào. Tên key,
// tên người dùng, nhãn credential đều là bản chụp nằm sẵn trong hàng, nên xoá
// key, xoá người dùng hay xoá credential ở máy chủ không đổi một chữ trên log.
const logFrom = `FROM request_view v `

// logServed nối lượt gọi mà các cột host_* và tên gửi nhà cung cấp đọc từ.
//
// Chọn theo request.ServedOrder, tức đúng lượt đường chốt tiền coi là đã phục
// vụ. Request chưa có lượt ghép theo mã request gốc thì là lượt thành công mở
// sau cùng, và host_match nói rõ nó được ghép bằng cách nào. Bản trước mỗi cột
// tự chọn "lượt thành công tới sau cùng", nên hàng log và modal có thể đọc từ
// một lượt khác lượt đã tính tiền.
const logServed = `LEFT JOIN attempts h ON h.id = (SELECT id FROM attempts
		WHERE request_id = v.request_id AND failed = 0 ` + request.ServedOrder + ` LIMIT 1)
	LEFT JOIN attempt_traces x ON x.attempt_id = h.id `

func scanLogRow(rows *sql.Rows) (logRow, error) {
	var (
		r            logRow
		stream       int
		hostMatched  int
		sourceFormat string
		requestChars int64
		servedChars  int64
	)
	errScan := rows.Scan(&r.RequestID, &r.TraceID, &r.StartedAt, &r.FinalizedAt, &r.KeyID, &r.UserID,
		&r.Kind, &stream, &r.ModelRequested, &r.ModelResolved, &r.ModelCloaked, &r.Provider,
		&r.InputTokens, &r.UncachedInput, &r.CacheRead, &r.CacheWrite,
		&r.OutputTokens, &r.ReasoningTokens, &r.TotalTokens, &r.TokenSource, &r.TokenQuality,
		&r.CostMicro, &r.ChargedMicro, &r.ChargedWallet, &r.ChargedQuota, &r.UncoveredMicro,
		&r.LatencyMs, &r.TTFTMs, &r.ClientIP, &r.AttemptCount, &r.SettlementLines,
		&r.Outcome, &r.ErrorCode, &r.ErrorDetail, &r.HTTPStatus,
		&r.KeyName, &r.KeyLast4, &r.UserName, &r.AuthID, &r.AuthLabel, &r.AuthBaseURL,
		&sourceFormat, &requestChars, &servedChars,
		&r.HostInput, &r.HostOutput, &r.HostTotal, &r.HostCached, &hostMatched, &r.HostMatch,
		&r.SentModel, &r.ResponseModel, &r.CountTokens)
	if errScan != nil {
		return r, fmt.Errorf("đọc hàng log: %w", errScan)
	}
	r.Stream = stream != 0
	r.HostMatched = hostMatched != 0
	// Hai cột ước lượng tính bằng CHÍNH hàm mà đường chốt tiền dùng, theo đúng
	// tỷ lệ của định dạng trình khách này. Bản trước để câu SQL tự chia cho 4,
	// nên sửa tỷ lệ ở gói tokens không làm màn hình đổi theo: đúng kiểu hai
	// bảng đọc hai công thức mà gói ấy sinh ra để chấm dứt.
	r.SourceFormat = sourceFormat
	r.EstInput = tokens.EstimateFrom(requestChars, sourceFormat, r.ModelResolved, false)
	r.EstOutput = tokens.EstimateFrom(servedChars, sourceFormat, r.ModelResolved, true)
	return r, nil
}

func queryLogRows(a *App, where string, args []any) ([]logRow, error) {
	rows, errQuery := a.DB.SQL().Query(
		`SELECT `+logColumns+` `+logFrom+logServed+where, args...)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc log: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]logRow, 0, 64)
	for rows.Next() {
		r, errScan := scanLogRow(rows)
		if errScan != nil {
			return nil, errScan
		}
		out = append(out, r)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt log: %w", errRows)
	}
	return out, nil
}

func logsList(a *App, c *Ctx) (any, error) {
	var (
		clauses []string
		args    []any
	)
	for _, f := range []struct {
		param  string
		column string
	}{
		{"key_id", "v.key_id"},
		{"user_id", "v.user_id"},
		{"outcome", "v.outcome"},
		{"error_code", "v.error_code"},
		{"provider", "v.provider"},
		{"auth_id", "v.selected_auth_id"},
		{"request_id", "v.request_id"},
		{"kind", "v.kind"},
	} {
		if v := c.Str(f.param); v != "" {
			clauses = append(clauses, f.column+" = ?")
			args = append(args, v)
		}
	}
	// Model khớp cả tên client gọi lẫn tên model đã phục vụ, như bộ lọc của
	// trang báo cáo (usage.Where). Lọc riêng model_resolved thì gõ một bí danh
	// chỉ ra các lượt hỏng: lượt thành công đã mang tên model thật.
	if v := c.Str("model"); v != "" {
		clauses = append(clauses, "(v.model_requested = ? OR v.model_resolved = ?)")
		args = append(args, v, v)
	}
	// Tìm theo chữ người vận hành gõ: tên key, bốn số cuối, tên người dùng.
	if q := strings.TrimSpace(c.Str("q")); q != "" {
		clauses = append(clauses, "(v.key_name LIKE ? OR v.key_last4 = ? OR v.user_name LIKE ? OR v.request_id = ?)")
		args = append(args, "%"+q+"%", q, "%"+q+"%", q)
	}
	if v := c.Str("http_status"); v != "" {
		clauses = append(clauses, "v.http_status = ?")
		args = append(args, v)
	}
	// Bộ lọc tiền: đã thu ở đâu, hay chưa thu được.
	switch c.Str("charged") {
	case "quota":
		clauses = append(clauses, "v.charged_quota_micro > 0")
	case "wallet":
		clauses = append(clauses, "v.charged_wallet_micro > 0")
	case "unbilled":
		clauses = append(clauses, "v.uncovered_micro > 0")
	}
	switch c.Str("token_source") {
	case "upstream", "estimated":
		clauses = append(clauses, "v.token_source = ?")
		args = append(args, c.Str("token_source"))
	}
	if c.Str("cache") == "1" {
		clauses = append(clauses, "v.cache_read > 0")
	}
	if c.Str("running") == "1" {
		clauses = append(clauses, "v.finalized_at IS NULL")
	}
	if from := c.Int("from", 0); from > 0 {
		clauses = append(clauses, "v.started_at >= ?")
		args = append(args, from)
	}
	if to := c.Int("to", 0); to > 0 {
		clauses = append(clauses, "v.started_at <= ?")
		args = append(args, to)
	}
	where := ""
	if len(clauses) > 0 {
		where = " WHERE " + strings.Join(clauses, " AND ")
	}
	limit, offset := c.limit(100, 1000)
	args = append(args, limit, offset)

	list, errList := queryLogRows(a, where+" ORDER BY v.started_at DESC LIMIT ? OFFSET ?", args)
	if errList != nil {
		return nil, errList
	}
	// Tổng theo cùng bộ lọc, để phân trang nói "trang 3 trên 12" thay vì mò.
	var total int64
	if err := a.DB.SQL().QueryRow(`SELECT COUNT(*) `+logFrom+where, args[:len(args)-2]...).Scan(&total); err != nil {
		return nil, fmt.Errorf("đếm log: %w", err)
	}
	settings, errSettings := readSettings(a)
	if errSettings != nil {
		return nil, errSettings
	}
	global := settings[settingLogModeGlobal]
	if global == "" {
		global = logModeNormal
	}
	return map[string]any{
		"logs": list, "total": total,
		"global_mode": global, "full_retention_hours": settings["full_log_retention_hours"],
	}, nil
}

func logsInflight(a *App, c *Ctx) (any, error) {
	limit, _ := c.limit(100, 500)
	// finalized_at NULL là cách DUY NHẤT nói "đang chạy"; không cột nào khác
	// mang nghĩa đó.
	list, errList := queryLogRows(a,
		" WHERE v.finalized_at IS NULL ORDER BY v.started_at ASC LIMIT ?", []any{limit})
	if errList != nil {
		return nil, errList
	}
	inflight := 0
	if a.InFlight != nil {
		inflight = a.InFlight()
	}
	return map[string]any{"logs": list, "in_memory": inflight}, nil
}

// attemptRow là một lượt gọi nhà cung cấp.
type attemptRow struct {
	ID              int64   `json:"id"`
	RequestID       *string `json:"request_id"`
	AttemptKey      string  `json:"attempt_key"`
	KeyID           string  `json:"key_id"`
	AuthID          string  `json:"auth_id"`
	Provider        string  `json:"provider"`
	ExecutorType    string  `json:"executor_type"`
	Model           string  `json:"model"`
	Alias           string  `json:"alias"`
	Failed          bool    `json:"failed"`
	FailureStatus   int     `json:"failure_status"`
	FailureBody     string  `json:"failure_body"`
	Input           int64   `json:"input"`
	Output          int64   `json:"output"`
	Reasoning       int64   `json:"reasoning"`
	CacheRead       int64   `json:"cache_read"`
	CacheCreation   int64   `json:"cache_creation"`
	Total           int64   `json:"total"`
	RequestedAt     int64   `json:"requested_at"`
	LatencyMs       int64   `json:"latency_ms"`
	TTFTMs          int64   `json:"ttft_ms"`
	MatchMethod     string  `json:"match_method"`
	DivergenceMicro *int64  `json:"divergence_micro"`
	ReceivedAt      int64   `json:"received_at"`

	// Nhãn và địa chỉ của credential, nối sẵn: mã credential là băm, và một
	// chuỗi băm trên màn hình không giúp ai nhận ra credential nào đang hỏng.
	AuthLabel   string `json:"auth_label"`
	AuthBaseURL string `json:"auth_base_url"`

	// Verdict và CostMicro chỉ có ở màn hình chi tiết một request, xem
	// attributeAttempts. Hai danh sách lượt mồ côi và lượt lệch để trống.
	Verdict   string `json:"verdict,omitempty"`
	CostMicro int64  `json:"cost_micro"`
}

// unrecordedCall là lời gọi đã lên tới nhà cung cấp mà máy chủ KHÔNG gửi bản
// ghi mức dùng nào, dựng từ chính hàng request.
//
// Bảng attempts chỉ sinh từ bản ghi của máy chủ, và máy chủ không gửi bản ghi
// cho luồng bị huỷ giữa chừng. Đo ngày 2026-09-26: 17 request lên tới nhà cung
// cấp mà không có lượt gọi nào (11 đứt sau khi có chữ, 2 cắt vì khởi động lại,
// 1 khách huỷ), và 0 bản ghi mồ côi trong cùng khoảng, tức không có gì để ghép.
// Modal từng nói "Không ghi nhận lượt gọi nào" cho một request đã chạy và đã
// thu tiền. Plugin vẫn biết credential đã chọn, mốc thời gian, mã HTTP và lời
// báo lỗi, nên nó trình bày chúng thành một lượt gọi mang nhãn không có bản
// ghi, và KHÔNG ghi hàng giả nào vào attempts.
type unrecordedCall struct {
	AuthID      string `json:"auth_id"`
	AuthLabel   string `json:"auth_label"`
	AuthBaseURL string `json:"auth_base_url"`
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	LatencyMs   int64  `json:"latency_ms"`
	TTFTMs      int64  `json:"ttft_ms"`
	HTTPStatus  int    `json:"http_status"`
	ErrorDetail string `json:"error_detail"`
	// CostMicro là tiền của dòng chốt mức request, tức tiền của chính lời gọi
	// này: không còn lượt nào khác để chia.
	CostMicro int64 `json:"cost_micro"`
}

// unrecordedOf dựng lời gọi không có bản ghi, hoặc nil khi request có bản ghi
// hoặc chưa từng lên tới nhà cung cấp (chặn ở cổng, lượt đếm token).
func unrecordedOf(l logRow, attempts []attemptRow, unattached int64) *unrecordedCall {
	if len(attempts) > 0 || l.AuthID == "" {
		return nil
	}
	return &unrecordedCall{
		AuthID: l.AuthID, AuthLabel: l.AuthLabel, AuthBaseURL: l.AuthBaseURL,
		Provider: l.Provider, Model: l.ModelResolved,
		LatencyMs: l.LatencyMs, TTFTMs: l.TTFTMs,
		HTTPStatus: l.HTTPStatus, ErrorDetail: l.ErrorDetail,
		CostMicro: unattached,
	}
}

// Kết quả của một lượt gọi trong chuỗi của một request.
const (
	// verdictRequest: lượt mang kết quả của chính request, tức lượt đã phục
	// vụ hoặc lượt mà dòng thu chiều vào tính từ. Màn hình vẽ nó bằng đúng kết
	// quả của request, nên hai chỗ không thể nói hai điều.
	verdictRequest = "request"
	// verdictInterrupted: lượt hỏng trên credential khác nhưng đã trả chữ, có
	// dòng chốt riêng.
	verdictInterrupted = "interrupted"
	// verdictFailed: lời gọi lên nhà cung cấp hỏng, không trả chữ nào.
	verdictFailed = "failed"
	// verdictUnused: lời gọi thành công nhưng một lượt khác mới là lượt mang
	// kết quả của request.
	verdictUnused = "unused"
	// verdictUnlinked: lời gọi thành công, nhưng request không có lượt nào
	// ghép chắc chắn nên không nói được lượt này có phải lượt đã phục vụ không.
	// Đo ngày 2026-09-25: từ 18:00 không request nào rơi vào ca này; nó là log
	// cũ hơn, hoặc một bản ghi của máy chủ không mang mã request gốc.
	verdictUnlinked = "unlinked"
)

const attemptColumns = `t.id, t.request_id, t.attempt_key, t.key_id, t.auth_id, t.provider,
	t.executor_type, t.model, t.alias, t.failed, t.failure_status, t.failure_body,
	t.input, t.output, t.reasoning, t.cache_read, t.cache_creation, t.total,
	t.requested_at, t.latency_ms, t.ttft_ms, t.match_method, t.divergence_micro, t.received_at,
	COALESCE(a.label, ''), COALESCE(a.base_url, '')`

// attemptFrom nối trái sang danh mục credential: một credential đã biến mất
// khỏi mọi nguồn không được làm biến mất luôn lượt gọi đã đi qua nó.
const attemptFrom = `FROM attempts t LEFT JOIN upstream_accounts a ON a.id = t.auth_id `

func queryAttempts(a *App, where string, args []any) ([]attemptRow, error) {
	rows, errQuery := a.DB.SQL().Query(
		`SELECT `+attemptColumns+` `+attemptFrom+where, args...)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc lượt gọi: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]attemptRow, 0, 16)
	for rows.Next() {
		var (
			r      attemptRow
			failed int
		)
		if errScan := rows.Scan(&r.ID, &r.RequestID, &r.AttemptKey, &r.KeyID, &r.AuthID,
			&r.Provider, &r.ExecutorType, &r.Model, &r.Alias, &failed, &r.FailureStatus,
			&r.FailureBody, &r.Input, &r.Output, &r.Reasoning, &r.CacheRead,
			&r.CacheCreation, &r.Total, &r.RequestedAt, &r.LatencyMs, &r.TTFTMs,
			&r.MatchMethod, &r.DivergenceMicro, &r.ReceivedAt,
			&r.AuthLabel, &r.AuthBaseURL); errScan != nil {
			return nil, fmt.Errorf("đọc hàng lượt gọi: %w", errScan)
		}
		r.Failed = failed != 0
		out = append(out, r)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt lượt gọi: %w", errRows)
	}
	return out, nil
}

// settlementRow là một dòng chốt tiền. Đây là nguồn DUY NHẤT của con số tiền
// trên màn hình chuỗi lượt gọi.
type settlementRow struct {
	AttemptKey    string `json:"attempt_key"`
	Kind          string `json:"kind"`
	Model         string `json:"model"`
	AuthID        string `json:"auth_id"`
	Provider      string `json:"provider"`
	UncachedInput int64  `json:"uncached_input"`
	CacheRead     int64  `json:"cache_read"`
	CacheWrite    int64  `json:"cache_write"`
	Output        int64  `json:"output"`
	Reasoning     int64  `json:"reasoning"`
	Unclassified  int64  `json:"unclassified"`
	TotalTokens   int64  `json:"total_tokens"`
	TokenSource   string `json:"token_source"`
	TokenQuality  string `json:"token_quality"`
	// TokenNote là VÌ SAO con số token của dòng này ra như vậy. Rỗng nghĩa
	// không có gì phải giải thích.
	TokenNote  string  `json:"token_note,omitempty"`
	Multiplier float64 `json:"multiplier"`
	// PriceTier là bậc giá của request dài đã tính cho dòng này, đọc từ ảnh chụp
	// đơn giá. nil là tính theo giá thường.
	PriceTier              *pricing.PriceTier `json:"price_tier,omitempty"`
	CostMicro              int64              `json:"cost_micro"`
	ChargedWalletMicro     int64              `json:"charged_wallet_micro"`
	ChargedQuotaMicroEquiv int64              `json:"charged_quota_micro_equiv"`
	UncoveredMicro         int64              `json:"uncovered_micro"`
	UncoveredReason        string             `json:"uncovered_reason"`
	SettledAt              int64              `json:"settled_at"`
	SettledBy              string             `json:"settled_by"`
	// AttemptID là lượt gọi dòng này tính từ, 0 khi dòng chốt ở mức request.
	AttemptID int64 `json:"attempt_id"`
}

func logsAttempts(a *App, c *Ctx) (any, error) {
	// Dạng lô: một bảng log hỏi chuỗi lượt gọi của cả trang bằng MỘT lời gọi,
	// trả về theo từng request. Năm mươi lời gọi cho một bảng là năm mươi
	// vòng đi về chỉ để vẽ một con số "n lượt".
	if ids := c.Str("request_ids"); ids != "" {
		chains := map[string][]attemptRow{}
		for _, id := range strings.Split(ids, ",") {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			list, errList := queryAttempts(a,
				" WHERE t.request_id = ? ORDER BY t.requested_at ASC, t.id ASC", []any{id})
			if errList != nil {
				return nil, errList
			}
			chains[id] = list
		}
		return map[string]any{"chains": chains}, nil
	}
	requestID, errID := c.Require("request_id")
	if errID != nil {
		return nil, errID
	}
	// Hàng log của chính request đi kèm chứ không bắt màn hình hỏi lần nữa: màn
	// hình chi tiết mở ra từ nhiều chỗ, và mỗi chỗ giữ sẵn một hàng log của
	// riêng nó là ba bản sao có thể lệch nhau.
	logs, errLog := queryLogRows(a, " WHERE v.request_id = ?", []any{requestID})
	if errLog != nil {
		return nil, errLog
	}
	if len(logs) == 0 {
		return nil, store.ErrNotFound
	}
	bodies, errBodies := requestBodies(a, requestID)
	if errBodies != nil {
		return nil, errBodies
	}
	attempts, errAttempts := queryAttempts(a,
		" WHERE t.request_id = ? ORDER BY t.requested_at ASC, t.id ASC", []any{requestID})
	if errAttempts != nil {
		return nil, errAttempts
	}
	rows, errQuery := a.DB.SQL().Query(`
		SELECT attempt_key, kind, model, auth_id, provider,
			uncached_input, cache_read, cache_write, output, reasoning, unclassified,
			total_tokens, token_source, token_quality, token_note, multiplier, cost_micro,
			charged_wallet_micro, charged_quota_micro_equiv,
			uncovered_micro, uncovered_reason, settled_at, settled_by, rate_json
		  FROM settlements
		 WHERE request_id = ?
		 ORDER BY settled_at ASC`, requestID)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc dòng chốt: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	settlements := make([]settlementRow, 0, 4)
	for rows.Next() {
		var (
			s        settlementRow
			rateJSON string
		)
		if errScan := rows.Scan(&s.AttemptKey, &s.Kind, &s.Model, &s.AuthID, &s.Provider,
			&s.UncachedInput, &s.CacheRead, &s.CacheWrite, &s.Output, &s.Reasoning,
			&s.Unclassified, &s.TotalTokens, &s.TokenSource, &s.TokenQuality, &s.TokenNote,
			&s.Multiplier, &s.CostMicro, &s.ChargedWalletMicro, &s.ChargedQuotaMicroEquiv,
			&s.UncoveredMicro, &s.UncoveredReason, &s.SettledAt, &s.SettledBy, &rateJSON); errScan != nil {
			return nil, fmt.Errorf("đọc hàng chốt: %w", errScan)
		}
		if rate, ok := pricing.ParseSnapshot(rateJSON); ok {
			s.PriceTier = rate.Applied
		}
		settlements = append(settlements, s)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt dòng chốt: %w", errRows)
	}
	at, errAt := request.Attribute(a.DB, requestID)
	if errAt != nil {
		return nil, errAt
	}
	unattached := attributeAttempts(attempts, settlements, at)
	// TỶ LỆ CỦA CHÍNH LƯỢT NÀY đi kèm câu trả lời.
	//
	// Hàng "Plugin đếm" là ký tự chia cho một tỷ lệ, và trước bản này màn hình
	// không nói tỷ lệ ấy là bao nhiêu hay đến từ đâu - người đọc thấy hai con
	// số lệch nhau mà không có đường nào biết vì sao. Đọc bằng ĐÚNG hàm mà
	// đường chốt tiền đọc, nên con số trên màn hình là con số đã dùng thật.
	// ĐÚNG khoá mà hai cột est_* đã dùng: ModelResolved, không lùi về
	// ModelRequested. Lùi khác đi là hiện một tỷ lệ khác tỷ lệ đã tính.
	model := logs[0].ModelResolved
	tyLe := tokens.RatioFor(logs[0].SourceFormat, model)
	banDo := tokens.CurrentState()
	return map[string]any{
		"request_id":        requestID,
		"log":               logs[0],
		"bodies":            bodies,
		"attempts":          attempts,
		"settlements":       settlements,
		"served_attempt_id": at.Served,
		"unattached_micro":  unattached,
		"unrecorded_call":   unrecordedOf(logs[0], attempts, unattached),
		"ratio": map[string]any{
			"input":         tyLe.Input,
			"output":        tyLe.Output,
			"input_source":  nguonTyLe(tyLe.InputSource, tyLe.Source),
			"output_source": nguonTyLe(tyLe.OutputSource, tyLe.Source),
			"samples":       banDo.Samples[model+"|"+logs[0].SourceFormat],
			"key":           model + "|" + logs[0].SourceFormat,
		},
	}, nil
}

// nguonTyLe chọn chữ nói nguồn của MOT chieu, lùi về nguồn chung của cặp rồi
// tới chữ mặc định.
//
// Rỗng ở đây không phải thiếu dữ liệu mà là một câu trả lời: con số ấy là hằng
// số trong mã, chưa từng được đo. Nói ra mặt còn hơn để một ô trống.
func nguonTyLe(chieu, cap string) string {
	if chieu != "" {
		return chieu
	}
	if cap != "" {
		return cap
	}
	return "mặc định dựng trong mã, chưa đo lại được"
}

// requestBodies trả nội dung đã lưu của một request, hoặc rỗng khi chế độ ghi
// log của key không lưu nội dung.
//
// Thiếu hàng KHÔNG phải lỗi: chỉ chế độ đầy đủ mới lưu, và đó là mặc định tắt.
func requestBodies(a *App, requestID string) (map[string]string, error) {
	var req, res string
	err := a.DB.SQL().QueryRow(
		`SELECT COALESCE(request_excerpt, ''), COALESCE(response_excerpt, '')
		   FROM request_bodies WHERE request_id = ?`, requestID).Scan(&req, &res)
	if errors.Is(err, sql.ErrNoRows) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("đọc nội dung request: %w", err)
	}
	return map[string]string{"request": req, "response": res}, nil
}

// attributeAttempts đặt tiền và kết quả lên từng lượt gọi theo Attribution, và
// trả phần tiền của những dòng chốt không gắn được về lượt nào.
//
// Bất biến: tổng cost_micro của các lượt cộng phần trả về bằng cost_micro của
// request, vì cả hai đều là tổng các dòng chốt.
func attributeAttempts(attempts []attemptRow, settlements []settlementRow, at request.Attribution) int64 {
	index := make(map[int64]int, len(attempts))
	for i := range attempts {
		index[attempts[i].ID] = i
	}
	carrier := map[int64]bool{}
	own := map[int64]bool{}
	if _, ok := index[at.Served]; ok {
		carrier[at.Served] = true
	}
	var unattached int64
	for i := range settlements {
		s := &settlements[i]
		id, linked := at.Lines[s.AttemptKey]
		idx, shown := index[id]
		if !linked || !shown {
			unattached += s.CostMicro
			continue
		}
		s.AttemptID = id
		attempts[idx].CostMicro += s.CostMicro
		switch {
		case s.Kind == money.KindTool:
			// Tiền của công cụ nằm trên lượt gọi đã chạy nó, và không nói gì về kết
			// quả của lượt ấy.
		case s.AttemptKey == money.AttemptKeyServed || s.AttemptKey == money.AttemptKeyConsumed:
			carrier[id] = true
		default:
			own[id] = true
		}
	}
	for i := range attempts {
		a := &attempts[i]
		switch {
		case own[a.ID]:
			a.Verdict = verdictInterrupted
		case carrier[a.ID]:
			a.Verdict = verdictRequest
		case a.Failed:
			a.Verdict = verdictFailed
		case len(carrier) > 0:
			a.Verdict = verdictUnused
		default:
			a.Verdict = verdictUnlinked
		}
	}
	return unattached
}

func logsOrphans(a *App, c *Ctx) (any, error) {
	limit, offset := c.limit(100, 500)
	// Lượt gọi không ghép được về request nào. Bản ghi mức dùng KHÔNG mang mã
	// request nên phép ghép có thể trượt; những hàng này là phần trượt đó, và
	// chúng phải nhìn thấy được chứ không nằm im.
	list, errList := queryAttempts(a,
		" WHERE t.request_id IS NULL ORDER BY t.received_at DESC LIMIT ? OFFSET ?",
		[]any{limit, offset})
	if errList != nil {
		return nil, errList
	}
	return map[string]any{"orphans": list}, nil
}

func logsDivergences(a *App, c *Ctx) (any, error) {
	limit, offset := c.limit(100, 500)
	// Độ lệch giữa số nhà cung cấp khai và số đã chốt. Nó được GHI chứ không
	// sửa tiền, nên màn hình này là chỗ duy nhất nó lộ ra.
	list, errList := queryAttempts(a,
		" WHERE t.divergence_micro IS NOT NULL AND t.divergence_micro <> 0"+
			" ORDER BY ABS(t.divergence_micro) DESC LIMIT ? OFFSET ?",
		[]any{limit, offset})
	if errList != nil {
		return nil, errList
	}
	return map[string]any{"divergences": list}, nil
}
