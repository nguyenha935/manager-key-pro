package store

import (
	"database/sql"
	"fmt"
	"strings"
)

// RequestLog is the primary record of one model execution.
//
// The keying is worth stating precisely, because the ABI makes it easy to get
// wrong: request_id identifies one MODEL EXECUTION (the uuid CPA mints per
// tracker), while trace_id groups the executions of one inbound HTTP call. Most
// calls are 1:1, but image and video handlers, and the nested ExecuteModel
// callbacks, mint several request ids under one trace. trace_id is nullable
// because CPA only generates it for AI paths.
type RequestLog struct {
	ID                  int64
	RequestID           string
	TraceID             string
	KeyID               string
	UserID              string
	Mode                string
	ModelRequested      string
	ModelServed         string
	Provider            string
	SourceFormat        string
	Stream              bool
	Outcome             string
	HTTPStatus          int
	ErrorType           string
	ErrorCode           string
	ErrorMessage        string
	TTFTMs              int64
	LatencyMs           int64
	InputTokens         int64
	OutputTokens        int64
	ReasoningTokens     int64
	CachedTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	TotalTokens         int64
	Cost                int64
	QuotaReserved       int64
	QuotaCharged        int64
	QuotaRefunded       int64
	KeyPackageID        string
	Alias               string
	FallbackFrom        string
	// UpstreamAccount là credential CPA đã phục vụ request (id kiểu
	// "claude:apikey:fd74e9378020"). Từ bản này AttachUsage ghi thẳng vào hàng
	// log, nên bảng log không còn phải suy ra qua usage_records.
	UpstreamAccount string
	ClientIP        string
	RequestExcerpt  string
	ResponseExcerpt string
	StartedAt       int64
	CompletedAt     int64
	PurgeAfter      int64
	CreatedAt       int64

	// Display-only fields filled by AttachCredentialMeta (not DB columns):
	// /keys/state serves these structs straight to the panel, which names a
	// credential by api-key tail + endpoint, never by the raw CPA hash.
	BaseURL        string
	CredentialTail string
}

// RequestLogsRepo reads and writes the primary log rows.
type RequestLogsRepo struct{ db *DB }

// RequestLogs returns the repository handle.
func (d *DB) RequestLogs() *RequestLogsRepo { return &RequestLogsRepo{db: d} }

// OpenLogInput is what intercept_before knows when a request arrives.
type OpenLogInput struct {
	RequestID      string
	TraceID        string
	KeyID          string
	UserID         string
	Mode           string
	ModelRequested string
	SourceFormat   string
	Stream         bool
	ClientIP       string
	RequestExcerpt string // already redacted by the caller
	PurgeAfter     int64
}

// Open creates or refreshes the in-flight row for one model execution.
//
// Every write in this repo is an UPSERT on request_id because the hooks that feed
// it are unordered: usage.handle runs on a FIFO queue while request.complete is
// dispatched in its own goroutine, so the terminal update can arrive before the
// usage numbers. Whichever lands first creates the row.
func (r *RequestLogsRepo) Open(in OpenLogInput) error {
	if in.RequestID == "" {
		return fmt.Errorf("open log: request_id is required")
	}
	if in.Mode == "" {
		in.Mode = "standard"
	}
	now := Now()
	_, errExec := r.db.sql.Exec(`
		INSERT INTO request_logs (request_id, trace_id, key_id, user_id, mode,
			model_requested, source_format, stream, client_ip, request_context,
			outcome, started_at, purge_after, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'in_flight', ?, ?, ?)
		ON CONFLICT(request_id) DO UPDATE SET
			trace_id = COALESCE(excluded.trace_id, request_logs.trace_id),
			key_id = COALESCE(excluded.key_id, request_logs.key_id),
			user_id = COALESCE(excluded.user_id, request_logs.user_id),
			model_requested = COALESCE(excluded.model_requested, request_logs.model_requested),
			source_format = COALESCE(excluded.source_format, request_logs.source_format),
			stream = excluded.stream,
			client_ip = COALESCE(excluded.client_ip, request_logs.client_ip),
			request_context = COALESCE(excluded.request_context, request_logs.request_context),
			started_at = COALESCE(request_logs.started_at, excluded.started_at)`,
		in.RequestID, nullIfEmpty(in.TraceID), nullIfEmpty(in.KeyID), nullIfEmpty(in.UserID),
		in.Mode, nullIfEmpty(in.ModelRequested), nullIfEmpty(in.SourceFormat), boolToInt(in.Stream),
		nullIfEmpty(in.ClientIP), nullIfEmpty(in.RequestExcerpt), now,
		nullIfZero(in.PurgeAfter), now)
	if errExec != nil {
		return fmt.Errorf("open request log: %w", errExec)
	}
	return nil
}

// UsageUpdate carries the accounting numbers of one model execution.
type UsageUpdate struct {
	RequestID           string
	Provider            string
	ModelServed         string
	Alias               string
	KeyPackageID        string
	InputTokens         int64
	OutputTokens        int64
	ReasoningTokens     int64
	CachedTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	TotalTokens         int64
	Cost                int64
	QuotaCharged        int64
	QuotaRefunded       int64
	TTFTMs              int64
	LatencyMs           int64
	Status              string
	FallbackFrom        string
	// UpstreamAccount là credential CPA đã phục vụ lượt này. Trước đây cột này
	// không bao giờ được ghi từ đường usage (chỉ 5/595 hàng có giá trị), nên
	// bảng log phải đi vòng qua usage_records để lấy key + base_url — hàng nào
	// chưa có usage là mất cả hai.
	UpstreamAccount string
	// KHÔNG có trường lỗi ở đây, và đó là chủ đích.
	//
	// Lỗi của MỘT LƯỢT GỌI upstream thuộc request_attempts — bảng đó đã có
	// error_code/error_type/error_message/http_status và Claim() ghi vào đó. Lỗi
	// của CẢ REQUEST chỉ do request.complete ghi qua Finalize.
	//
	// Trước đây cả hai cùng ghi vào request_logs.error_*, nên một request bị CPA
	// retry (lượt 1 lỗi 502, lượt 3 thành công) mang mã lỗi của lượt 1 dù đã
	// thành công và trừ tiền. Vá bằng COALESCE/CASE là bắt CPA khớp với cấu trúc
	// của plugin; tách hai tầng là plugin bám theo CPA.
}

// AttachUsage folds one usage record into the primary row.
//
// Token counts ADD rather than replace: a single model execution can publish
// several usage records (PublishAdditionalModel bypasses the reporter's
// once-guard), and the primary row is meant to show the whole call.
func (r *RequestLogsRepo) AttachUsage(in UsageUpdate) error {
	if in.RequestID == "" {
		return nil
	}
	_, errExec := r.db.sql.Exec(`
		INSERT INTO request_logs (request_id, mode, provider, model_served, alias,
			key_package_id, input_tokens, output_tokens, reasoning_tokens, cached_tokens,
			cache_read_tokens, cache_creation_tokens, total_tokens, cost,
			quota_charged, quota_refunded, ttft_ms, latency_ms, status, fallback_from,
			upstream_account, created_at)
		VALUES (?, 'standard', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(request_id) DO UPDATE SET
			-- request.complete có thể về TRƯỚC usage record cuối (hai hook đi trên
			-- hai hàng đợi). Lúc đó AnyTokensServed chưa thấy token nào nên nó đánh
			-- no_tokens; usage về sau mới đem token thật tới. Nhãn đó ra đời trước
			-- số liệu, tức là sai — lượt gọi này vừa chứng minh điều ngược lại.
			-- Nhóm nhãn SUY RA KHI CHƯA CÓ DỮ LIỆU: cả ba sinh ra vì
			-- request.complete chạy trước usage record nên chưa thấy token nào.
			-- Usage này chứng minh ngược lại ⇒ xoá cả nhóm, không chỉ no_tokens.
			-- ('upstream_no_reply' từng để lại hàng succeeded/200 mang 194k token
			--  mà bảng log vẫn nói "upstream không trả lời".)
			error_code = CASE
			               WHEN request_logs.error_code IN ('no_tokens','upstream_no_reply')
			                    AND (excluded.total_tokens > 0 OR excluded.cost > 0)
			               THEN NULL
			               WHEN request_logs.outcome IN ('failed','rejected')
			                    AND (excluded.total_tokens > 0 OR excluded.cost > 0)
			               THEN 'retry_succeeded'
			               -- 'canceled' KHÔNG hạ thành succeeded (client thật sự đã
			               -- ngắt), nhưng phải phân biệt ngắt-khi-chưa-có-gì với
			               -- ngắt-SAU-KHI-đã-nhận-kết-quả: 173 hàng "Client ngắt"
			               -- đang mang 54 triệu token và 296 credit đã thu, đọc như
			               -- thể mất trắng.
			               WHEN request_logs.outcome = 'canceled'
			                    AND (excluded.total_tokens > 0 OR excluded.cost > 0)
			               THEN 'client_canceled_after_serve'
			               ELSE request_logs.error_code END,
			error_type = CASE
			               WHEN request_logs.error_code IN ('no_tokens','upstream_no_reply')
			                    AND (excluded.total_tokens > 0 OR excluded.cost > 0)
			               THEN NULL
			               WHEN request_logs.outcome IN ('failed','rejected')
			                    AND (excluded.total_tokens > 0 OR excluded.cost > 0)
			               THEN 'retry'
			               ELSE request_logs.error_type END,
			error_message = CASE WHEN request_logs.error_code IN ('no_tokens','upstream_no_reply')
			                          AND (excluded.total_tokens > 0 OR excluded.cost > 0)
			                     THEN NULL ELSE request_logs.error_message END,
			-- "Thất bại mà vẫn có token, vẫn có credit": request.complete có thể
			-- chạy TRƯỚC usage record (hai hàng đợi khác nhau), nên lúc đó nó chưa
			-- có bằng chứng nào để hạ kết quả. Usage này CHÍNH LÀ bằng chứng: một
			-- lượt đã phục vụ thật. Kết quả cuối theo tiền/token, không theo câu
			-- lỗi của lượt đầu. Chỉ đụng hàng đang failed/rejected — 'canceled' giữ
			-- nguyên vì client tự ngắt là sự thật khác.
			outcome = CASE WHEN request_logs.outcome IN ('failed','rejected')
			                    AND (excluded.total_tokens > 0 OR excluded.cost > 0)
			               THEN 'succeeded' ELSE request_logs.outcome END,
			upstream_status = CASE WHEN request_logs.outcome IN ('failed','rejected')
			                            AND (excluded.total_tokens > 0 OR excluded.cost > 0)
			                       THEN NULL ELSE request_logs.upstream_status END,
			upstream_account = COALESCE(excluded.upstream_account, request_logs.upstream_account),
			provider = COALESCE(excluded.provider, request_logs.provider),
			model_served = COALESCE(excluded.model_served, request_logs.model_served),
			alias = COALESCE(excluded.alias, request_logs.alias),
			key_package_id = COALESCE(excluded.key_package_id, request_logs.key_package_id),
			input_tokens = request_logs.input_tokens + excluded.input_tokens,
			output_tokens = request_logs.output_tokens + excluded.output_tokens,
			reasoning_tokens = request_logs.reasoning_tokens + excluded.reasoning_tokens,
			cached_tokens = request_logs.cached_tokens + excluded.cached_tokens,
			cache_read_tokens = request_logs.cache_read_tokens + excluded.cache_read_tokens,
			cache_creation_tokens = request_logs.cache_creation_tokens + excluded.cache_creation_tokens,
			total_tokens = request_logs.total_tokens + excluded.total_tokens,
			cost = request_logs.cost + excluded.cost,
			quota_charged = request_logs.quota_charged + excluded.quota_charged,
			quota_refunded = request_logs.quota_refunded + excluded.quota_refunded,
			ttft_ms = COALESCE(request_logs.ttft_ms, excluded.ttft_ms),
			latency_ms = COALESCE(excluded.latency_ms, request_logs.latency_ms),
			status = COALESCE(excluded.status, request_logs.status),
			fallback_from = COALESCE(excluded.fallback_from, request_logs.fallback_from)`,
		in.RequestID, nullIfEmpty(in.Provider), nullIfEmpty(in.ModelServed),
		nullIfEmpty(in.Alias), nullIfEmpty(in.KeyPackageID),
		in.InputTokens, in.OutputTokens, in.ReasoningTokens, in.CachedTokens,
		in.CacheReadTokens, in.CacheCreationTokens, in.TotalTokens, in.Cost,
		in.QuotaCharged, in.QuotaRefunded, nullIfZero(in.TTFTMs), nullIfZero(in.LatencyMs),
		nullIfEmpty(in.Status), nullIfEmpty(in.FallbackFrom),
		nullIfEmpty(in.UpstreamAccount), Now())
	if errExec != nil {
		return fmt.Errorf("attach usage to log: %w", errExec)
	}
	return nil
}

// FinalizeInput is what request.complete knows.
type FinalizeInput struct {
	RequestID    string
	Outcome      string
	HTTPStatus   int
	ErrorType    string
	ErrorCode    string
	ErrorMessage string // already redacted
	LatencyMs    int64
}

// Finalize records the terminal outcome of one model execution. It runs for
// successful calls too, so every row ends with a real outcome instead of being
// left at in_flight.
func (r *RequestLogsRepo) Finalize(in FinalizeInput) error {
	if in.RequestID == "" {
		return nil
	}
	now := Now()
	_, errExec := r.db.sql.Exec(`
		INSERT INTO request_logs (request_id, mode, outcome, upstream_status, error_type,
			error_code, error_message, latency_ms, completed_at, created_at)
		VALUES (?, 'standard', ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(request_id) DO UPDATE SET
			outcome = excluded.outcome,
			-- GHI ĐÈ, không COALESCE: Finalize là chủ duy nhất của error_* trên hàng
			-- request. Lỗi của từng lượt gọi nằm ở request_attempts, nên ở đây
			-- không có giá trị nào của bên khác cần giữ lại.
			--
			-- COALESCE ở đây từng là lý do một request bị CPA retry (lượt 1 lỗi 502,
			-- lượt 3 thành công) vẫn mang mã lỗi của lượt 1 dù đã thu tiền xong.
			upstream_status = NULLIF(excluded.upstream_status, 0),
			error_type = excluded.error_type,
			error_code = excluded.error_code,
			error_message = excluded.error_message,
			latency_ms = COALESCE(excluded.latency_ms, request_logs.latency_ms),
			completed_at = excluded.completed_at`,
		in.RequestID, nullIfEmpty(in.Outcome), in.HTTPStatus, nullIfEmpty(in.ErrorType),
		nullIfEmpty(in.ErrorCode), nullIfEmpty(in.ErrorMessage), nullIfZero(in.LatencyMs),
		now, now)
	if errExec != nil {
		return fmt.Errorf("finalize request log: %w", errExec)
	}
	return nil
}

// SetResponseBody stores the captured response body of a finished call.
// Full mode only — the column exists for it and the purge job blanks it.
func (r *RequestLogsRepo) SetResponseBody(requestID, body string) error {
	if requestID == "" || body == "" {
		return nil
	}
	_, errExec := r.db.sql.Exec(`
		UPDATE request_logs SET response_body = ? WHERE request_id = ?`,
		body, requestID)
	if errExec != nil {
		return fmt.Errorf("set response body: %w", errExec)
	}
	return nil
}

// responseBodyCap bounds the reassembled streaming body per row. It matches the
// capture ceiling used elsewhere; the SQL substr keeps a burst of chunks from
// overshooting it between appends.
const responseBodyCap = 64 * 1024

// AppendResponseBody reassembles a streamed response from its intercepted
// chunks, in arrival order. Streaming responses are line-oriented SSE frames,
// so newline-joining keeps them readable in the detail view.
func (r *RequestLogsRepo) AppendResponseBody(requestID, chunk string) error {
	if requestID == "" || chunk == "" {
		return nil
	}
	_, errExec := r.db.sql.Exec(`
		UPDATE request_logs SET response_body =
			substr(
				COALESCE(response_body,'')
				|| CASE WHEN COALESCE(response_body,'') = '' THEN '' ELSE char(10) END
				|| ?, 1, ?)
		WHERE request_id = ?`,
		chunk, responseBodyCap, requestID)
	if errExec != nil {
		return fmt.Errorf("append response body: %w", errExec)
	}
	return nil
}

// SetReserved records what admission held, for the per-key view.
func (r *RequestLogsRepo) SetReserved(requestID string, reserved int64, packageID string) error {
	if requestID == "" {
		return nil
	}
	if _, errExec := r.db.sql.Exec(`
		UPDATE request_logs SET quota_reserved = ?, key_package_id = COALESCE(?, key_package_id)
		WHERE request_id = ?`, reserved, nullIfEmpty(packageID), requestID); errExec != nil {
		return fmt.Errorf("set reserved: %w", errExec)
	}
	return nil
}

// KeyIDByRequest resolves which key owns an in-flight request.
func (r *RequestLogsRepo) KeyIDByRequest(requestID string) (string, error) {
	if requestID == "" {
		return "", ErrNotFound
	}
	var keyID sql.NullString
	errRow := r.db.sql.QueryRow(
		`SELECT key_id FROM request_logs WHERE request_id = ?`, requestID).Scan(&keyID)
	if errRow != nil {
		if errRow == sql.ErrNoRows {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("key id by request: %w", errRow)
	}
	if !keyID.Valid {
		return "", ErrNotFound
	}
	return keyID.String, nil
}

// ExcerptFor reads back the captured request body of one execution, for the
// full-mode log view.
func (r *RequestLogsRepo) ExcerptFor(requestID string) (string, error) {
	var excerpt sql.NullString
	errRow := r.db.sql.QueryRow(
		`SELECT request_context FROM request_logs WHERE request_id = ?`, requestID).Scan(&excerpt)
	if errRow != nil {
		if errRow == sql.ErrNoRows {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("read excerpt: %w", errRow)
	}
	if !excerpt.Valid {
		return "", nil
	}
	return excerpt.String, nil
}

const requestLogColumns = `id, COALESCE(request_id,''), COALESCE(trace_id,''),
	COALESCE(key_id,''), COALESCE(user_id,''), mode,
	COALESCE(model_requested, model, ''), COALESCE(model_served, model, ''),
	COALESCE(provider,''), COALESCE(source_format,''), stream,
	COALESCE(outcome,''), COALESCE(upstream_status,0), COALESCE(error_type,''),
	COALESCE(error_code,''), COALESCE(error_message,''),
	COALESCE(ttft_ms,0), COALESCE(latency_ms,0),
	input_tokens, output_tokens, reasoning_tokens, cached_tokens,
	cache_read_tokens, cache_creation_tokens, total_tokens, cost,
	quota_reserved, quota_charged, quota_refunded,
	COALESCE(key_package_id,''), COALESCE(alias,''), COALESCE(fallback_from,''),
	COALESCE(upstream_account,''),
	COALESCE(client_ip,''), COALESCE(request_context,''), COALESCE(response_body,''),
	COALESCE(started_at,0), COALESCE(completed_at,0), COALESCE(purge_after,0), created_at`

func scanRequestLog(row interface{ Scan(...any) error }) (RequestLog, error) {
	var l RequestLog
	var stream int
	if errScan := row.Scan(&l.ID, &l.RequestID, &l.TraceID, &l.KeyID, &l.UserID, &l.Mode,
		&l.ModelRequested, &l.ModelServed, &l.Provider, &l.SourceFormat, &stream,
		&l.Outcome, &l.HTTPStatus, &l.ErrorType, &l.ErrorCode, &l.ErrorMessage,
		&l.TTFTMs, &l.LatencyMs, &l.InputTokens, &l.OutputTokens, &l.ReasoningTokens,
		&l.CachedTokens, &l.CacheReadTokens, &l.CacheCreationTokens, &l.TotalTokens,
		&l.Cost, &l.QuotaReserved, &l.QuotaCharged, &l.QuotaRefunded, &l.KeyPackageID,
		&l.Alias, &l.FallbackFrom, &l.UpstreamAccount,
		&l.ClientIP, &l.RequestExcerpt, &l.ResponseExcerpt,
		&l.StartedAt, &l.CompletedAt, &l.PurgeAfter, &l.CreatedAt); errScan != nil {
		return RequestLog{}, errScan
	}
	l.Stream = stream == 1
	return l, nil
}

// ByRequestID loads one primary row.
func (r *RequestLogsRepo) ByRequestID(requestID string) (RequestLog, error) {
	logRow, errScan := scanRequestLog(r.db.sql.QueryRow(
		`SELECT `+requestLogColumns+` FROM request_logs WHERE request_id = ?`, requestID))
	if errScan != nil {
		if errScan == sql.ErrNoRows {
			return RequestLog{}, ErrNotFound
		}
		return RequestLog{}, fmt.Errorf("load request log: %w", errScan)
	}
	return logRow, nil
}

// AttachCredentialMeta fills BaseURL/CredentialTail for plain RequestLog rows
// using the same settings/catalog lookups as ListPaged's PagedLog attachment.
// /keys/state serves RequestLog directly, so without this its log table has no
// way to name a credential.
func (r *RequestLogsRepo) AttachCredentialMeta(logs []RequestLog) {
	if len(logs) == 0 {
		return
	}
	refs := make([]string, 0, len(logs))
	for i := range logs {
		if logs[i].UpstreamAccount != "" {
			refs = append(refs, logs[i].UpstreamAccount)
		}
	}
	if len(refs) == 0 {
		return
	}
	marks := strings.TrimSuffix(strings.Repeat("?,", len(refs)), ",")
	args := make([]any, 0, len(refs))
	for _, ref := range refs {
		args = append(args, ref)
	}
	baseByID := map[string]string{}
	if rows, errQuery := r.db.sql.Query(
		`SELECT id, COALESCE(base_url,'') FROM upstream_accounts WHERE id IN (`+marks+`)`,
		args...); errQuery == nil {
		for rows.Next() {
			var id, baseURL string
			if errScan := rows.Scan(&id, &baseURL); errScan == nil {
				baseByID[id] = baseURL
			}
		}
		_ = rows.Close()
	}
	tails := map[string]string{}
	if rows, errMeta := r.db.sql.Query(
		`SELECT key, value FROM settings WHERE key LIKE 'upstream_tail.%'`); errMeta == nil {
		for rows.Next() {
			var k, v string
			if errScan := rows.Scan(&k, &v); errScan != nil || v == "" {
				continue
			}
			tails[strings.TrimPrefix(k, "upstream_tail.")] = v
		}
		_ = rows.Close()
	}
	for i := range logs {
		ref := logs[i].UpstreamAccount
		logs[i].BaseURL = baseByID[ref]
		logs[i].CredentialTail = tails[ref]
	}
}

// ListByKey returns the newest executions for one key. Attempt rows are never
// returned here: the list shows one line per logical call, and the attempt chain
// belongs to the detail view.
func (r *RequestLogsRepo) ListByKey(keyID string, limit int) ([]RequestLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, errQuery := r.db.sql.Query(
		`SELECT `+requestLogColumns+` FROM request_logs
		 WHERE key_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`, keyID, limit)
	if errQuery != nil {
		return nil, fmt.Errorf("list logs by key: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]RequestLog, 0, limit)
	for rows.Next() {
		logRow, errScan := scanRequestLog(rows)
		if errScan != nil {
			return nil, fmt.Errorf("scan log: %w", errScan)
		}
		out = append(out, logRow)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate logs: %w", errRows)
	}
	return out, nil
}

// ListByTrace returns every model execution of one inbound HTTP call.
func (r *RequestLogsRepo) ListByTrace(traceID string) ([]RequestLog, error) {
	if traceID == "" {
		return nil, nil
	}
	rows, errQuery := r.db.sql.Query(
		`SELECT `+requestLogColumns+` FROM request_logs
		 WHERE trace_id = ? ORDER BY created_at ASC, id ASC`, traceID)
	if errQuery != nil {
		return nil, fmt.Errorf("list logs by trace: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]RequestLog, 0, 2)
	for rows.Next() {
		logRow, errScan := scanRequestLog(rows)
		if errScan != nil {
			return nil, fmt.Errorf("scan log: %w", errScan)
		}
		out = append(out, logRow)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate logs: %w", errRows)
	}
	return out, nil
}

// PurgeExpired clears expired full-mode CONTENT without deleting the rows.
//
// Deleting was the old behaviour and it is unsafe now: request_attempts point at
// these rows, so a delete would either cascade away billing history or orphan it.
// Blanking the customer content honours the retention promise while keeping the
// accounting intact.
func (r *RequestLogsRepo) PurgeExpired() (int64, error) {
	result, errExec := r.db.sql.Exec(`
		UPDATE request_logs
		SET request_context = NULL, response_body = NULL, upstream_body = NULL,
			purge_after = NULL
		WHERE purge_after IS NOT NULL AND purge_after < ?`, Now())
	if errExec != nil {
		return 0, fmt.Errorf("purge expired logs: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return 0, fmt.Errorf("purge rows affected: %w", errRows)
	}
	return affected, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
