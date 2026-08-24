package store

import (
	"database/sql"
	"fmt"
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
	// Lỗi của chính lượt gọi này, đã phân loại thành mã ổn định.
	HTTPStatus   int
	ErrorCode    string
	ErrorType    string
	ErrorMessage string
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
			upstream_account, upstream_status, error_code, error_type, error_message, created_at)
		VALUES (?, 'standard', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(request_id) DO UPDATE SET
			upstream_account = COALESCE(excluded.upstream_account, request_logs.upstream_account),
			-- Lượt thành công XOÁ dấu lỗi của các attempt đã bị retry qua.
			-- COALESCE giữ giá trị đầu tiên khác NULL, nên nếu không có nhánh này
			-- thì mã lỗi của attempt 1 (502) dính lại dù attempt 3 đã thành công
			-- và đã trừ tiền — log nói lỗi trong khi thực tế thu tiền thành công.
			upstream_status = CASE WHEN excluded.status = 'ok'
				THEN NULLIF(excluded.upstream_status, 0)
				ELSE COALESCE(NULLIF(excluded.upstream_status, 0), request_logs.upstream_status) END,
			error_code = CASE WHEN excluded.status = 'ok'
				THEN excluded.error_code
				ELSE COALESCE(excluded.error_code, request_logs.error_code) END,
			error_type = CASE WHEN excluded.status = 'ok'
				THEN excluded.error_type
				ELSE COALESCE(excluded.error_type, request_logs.error_type) END,
			error_message = CASE WHEN excluded.status = 'ok'
				THEN excluded.error_message
				ELSE COALESCE(excluded.error_message, request_logs.error_message) END,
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
		nullIfEmpty(in.UpstreamAccount), in.HTTPStatus,
		nullIfEmpty(in.ErrorCode), nullIfEmpty(in.ErrorType), nullIfEmpty(in.ErrorMessage), Now())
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
			-- Request kết thúc THÀNH CÔNG thì xoá dấu lỗi của các attempt đã bị
			-- retry qua. COALESCE giữ giá trị đầu tiên khác NULL, nên không có
			-- nhánh này thì một request retry-rồi-thành-công vẫn mang mã lỗi 502
			-- của lượt đầu — log nói lỗi trong khi thực tế đã thu tiền thành công.
			-- Trường hợp 'no_tokens' là ngoại lệ: nó do handleUsage đặt và nói
			-- đúng rằng lượt đó không sinh token nào.
			upstream_status = CASE WHEN excluded.outcome = 'succeeded'
					AND COALESCE(request_logs.error_code,'') <> 'no_tokens'
				THEN NULL
				ELSE COALESCE(NULLIF(excluded.upstream_status, 0), request_logs.upstream_status) END,
			error_type = CASE WHEN excluded.outcome = 'succeeded'
					AND COALESCE(request_logs.error_code,'') <> 'no_tokens'
				THEN NULL
				ELSE COALESCE(excluded.error_type, request_logs.error_type) END,
			error_code = CASE WHEN excluded.outcome = 'succeeded'
					AND COALESCE(request_logs.error_code,'') <> 'no_tokens'
				THEN NULL
				ELSE COALESCE(excluded.error_code, request_logs.error_code) END,
			error_message = CASE WHEN excluded.outcome = 'succeeded'
					AND COALESCE(request_logs.error_code,'') <> 'no_tokens'
				THEN NULL
				ELSE COALESCE(excluded.error_message, request_logs.error_message) END,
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
