package store

import (
	"database/sql"
	"fmt"
	"strings"
)

// RequestAttempt is one upstream attempt inside a single model execution.
//
// Attempts are pre-registered by the intercept_after hook, which knows the
// credential CPA picked (Metadata["selected_auth_id"]) but not the token counts.
// The usage.handle hook later claims one and fills in the numbers. That split is
// deliberate: pluginapi.UsageRecord carries no request id, so the only reliable
// link is a row that was already waiting for it.
type RequestAttempt struct {
	ID                  int64
	RequestID           string // empty for an orphan (unclaimable) row
	AttemptNo           int
	KeyID               string
	Provider            string
	UpstreamAccount     string
	Model               string
	UpstreamModel       string
	StartedAt           int64
	EndedAt             int64
	DurationMs          int64
	HTTPStatus          int
	Outcome             string
	ErrorCode           string
	ErrorType           string
	ErrorMessage        string
	UpstreamBodyExcerpt string
	InputTokens         int64
	OutputTokens        int64
	ReasoningTokens     int64
	CachedTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	TotalTokens         int64
	Cost                int64
	IsFinal             bool
	ClaimedAt           int64
	CreatedAt           int64

	// Display-only fields filled by AttachCredentialMeta (not DB columns): the
	// attempt modal names a credential by api-key tail + endpoint, never by the
	// opaque hash CPA generated.
	CredentialTail string
	BaseURL        string
}

// RequestAttemptsRepo reads and writes per-attempt rows.
type RequestAttemptsRepo struct{ db *DB }

// RequestAttempts returns the repository handle.
func (d *DB) RequestAttempts() *RequestAttemptsRepo { return &RequestAttemptsRepo{db: d} }

// RegisterAttemptInput is what intercept_after knows before the call is made.
type RegisterAttemptInput struct {
	RequestID       string
	KeyID           string
	Provider        string
	UpstreamAccount string // Metadata["selected_auth_id"]; may be empty
	Model           string
	UpstreamModel   string
	StartedAt       int64
}

// Register records an attempt that is about to run and returns its attempt_no.
//
// attempt_no is derived inside a transaction with MAX(...)+1 rather than from an
// in-memory counter, so a lost cache or a restart cannot produce a duplicate. The
// unique index on (request_id, attempt_no) is the backstop.
func (r *RequestAttemptsRepo) Register(input RegisterAttemptInput) (attemptNo int, err error) {
	if input.RequestID == "" {
		return 0, fmt.Errorf("register attempt: request_id is required")
	}
	if input.StartedAt == 0 {
		input.StartedAt = Now()
	}
	errTx := r.db.Tx(func(tx *sql.Tx) error {
		var next int
		if errRow := tx.QueryRow(
			`SELECT COALESCE(MAX(attempt_no), 0) + 1 FROM request_attempts WHERE request_id = ?`,
			input.RequestID).Scan(&next); errRow != nil {
			return fmt.Errorf("next attempt_no: %w", errRow)
		}
		if _, errExec := tx.Exec(`
			INSERT INTO request_attempts (request_id, attempt_no, key_id, provider, upstream_account,
				model, upstream_model, started_at, outcome, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'in_flight', ?)`,
			input.RequestID, next, nullIfEmpty(input.KeyID), nullIfEmpty(input.Provider),
			nullIfEmpty(input.UpstreamAccount), nullIfEmpty(input.Model),
			nullIfEmpty(input.UpstreamModel), input.StartedAt, Now()); errExec != nil {
			return fmt.Errorf("insert attempt: %w", errExec)
		}
		attemptNo = next
		return nil
	})
	if errTx != nil {
		return 0, errTx
	}
	return attemptNo, nil
}

// AttemptUsage carries the numbers a usage record contributes to an attempt.
type AttemptUsage struct {
	Provider            string
	Model               string
	HTTPStatus          int
	Outcome             string
	ErrorCode           string
	ErrorType           string
	ErrorMessage        string
	UpstreamBodyExcerpt string
	InputTokens         int64
	OutputTokens        int64
	ReasoningTokens     int64
	CachedTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	TotalTokens         int64
	Cost                int64
	TTFTMs              int64
	LatencyMs           int64
	EndedAt             int64
	// RequestedAt là mốc CPA MỞ lượt gọi này (UsageRecord.RequestedAt, đặt ở
	// runtime/executor/helps/usage_helpers.go khi reporter được tạo). Đây là khoá
	// ghép duy nhất đúng: host không gửi request_id trong usage.handle, nhưng mốc
	// bắt đầu của một lượt gọi là RIÊNG của lượt đó, còn (key_id, credential) thì
	// không — nhiều request cùng key và cùng credential chạy song song.
	//
	// 0 = host không gửi; Claim khi đó quay về hàng đợi cũ.
	RequestedAt int64
}

// Claim attaches a usage record to the unclaimed attempt of the given key whose
// upstream_account matches AND whose started_at sits within ±2s of usageStartMs.
//
// Background: host CPA không gửi request_id trong usage.handle (xác minh ở
// cliproxyapi-src/sdk/pluginapi/types.go:1317), nên plugin phải ghép usage ↔ attempt
// theo (key_id, upstream_account) + lấy "oldest unclaimed". Trước Q49 con đo được
// trên DB thật: 3.872 / 9.216 cặp gán SAI (670 triệu token, 4.018 credit rơi vào
// request sai chủ) vì nhiều request cùng key+credential chạy song song, còn host
// chỉ gửi credential chứ không gửi request id.
//
// Mỏ vàng: UsageRecord mang RequestedAt (per-attempt, runtime/executor/helps
// /usage_helpers.go:71), còn attempt.started_at (plugin đặt ở intercept_after)
// cũng là per-attempt. Hai mốc lệch nhau < 500ms trong 95% cặp. Ghép theo mốc
// bắt đầu thuộc cửa sổ ±2s là duy nhất trong ~93% cặp. Còn lại rơi về hàng
// đợi cũ (an toàn, không tệ hơn trước).
//
// usageStartMs = 0 nghĩa là host không gửi RequestedAt (đường in-executor retry):
// Claim rơi về hàng đợi cũ ngay. Cũng rơi về cũ nếu không tìm được attempt
// nào trong ±2s — vẫn tốt hơn là bỏ qua vì host vẫn sẽ gọi RecordOrphan nếu
// ok=false.
//
// Returns ok=false khi không match. Caller phải gọi RecordOrphan — số liệu là
// tiền thật, không được đoán.
func (r *RequestAttemptsRepo) Claim(keyID, upstreamAccount string, usage AttemptUsage, usageStartMs int64) (requestID string, attemptNo int, ok bool, err error) {
	if keyID == "" {
		return "", 0, false, nil
	}
	if usage.EndedAt == 0 {
		usage.EndedAt = Now()
	}
	errTx := r.db.Tx(func(tx *sql.Tx) error {
		// Match on the credential when we have one; otherwise fall back to the
		// key's own queue, which is still bounded by claimed_at IS NULL.
		var (
			id        int64
			startedAt sql.NullInt64
			foundReq  sql.NullString
			foundNo   int
		)
		// Ưu tiên attempt của request CÒN ĐANG CHẠY: sắp những attempt mà
		// request_logs chưa có kết thúc lên trước. Không có ORDER BY này thì một
		// attempt không bao giờ sinh usage sẽ chặn đầu hàng đợi vĩnh viễn, và mọi
		// usage sau đó claim sai request — hold của request vừa xong bị bỏ lại
		// 'open' tới khi janitor dọn sau 15 phút.
		const stillRunning = `
			CASE WHEN EXISTS (SELECT 1 FROM request_logs rl
			                   WHERE rl.request_id = a.request_id
			                     AND rl.outcome IS NOT NULL
			                     AND rl.outcome <> 'in_flight')
			     THEN 1 ELSE 0 END`

		var query string
		var queryArgs []any
		if usageStartMs > 0 {
			// Có mốc bắt đầu từ CPA (UsageRecord.RequestedAt). Ưu tiên 1: tìm
			// attempt cùng key + cùng credential + started_at trong ±2s. ORDER BY
			// theo khoảng cách thời gian, attempt_no là tie-break (cùng pha
			// intercept_after thì attempt nhỏ hơn đến trước).
			query = `
				SELECT a.id, a.request_id, a.attempt_no, a.started_at FROM request_attempts a
				WHERE a.key_id = ? AND a.claimed_at IS NULL AND a.upstream_account IS ?
				  AND a.started_at BETWEEN ? AND ?
				ORDER BY ` + stillRunning + ` ASC,
				         ABS(a.started_at - ?) ASC,
				         a.attempt_no ASC, a.id ASC LIMIT 1`
			queryArgs = []any{keyID, nullIfEmpty(upstreamAccount),
				usageStartMs - 2000, usageStartMs + 2000, usageStartMs}
		} else {
			query = `
				SELECT a.id, a.request_id, a.attempt_no, a.started_at FROM request_attempts a
				WHERE a.key_id = ? AND a.claimed_at IS NULL AND a.upstream_account IS ?
				ORDER BY ` + stillRunning + ` ASC, a.attempt_no ASC, a.id ASC LIMIT 1`
			queryArgs = []any{keyID, nullIfEmpty(upstreamAccount)}
		}
		errRow := tx.QueryRow(query, queryArgs...).
			Scan(&id, &foundReq, &foundNo, &startedAt)
		if errRow == sql.ErrNoRows {
			if usageStartMs > 0 {
				// Có mốc bắt đầu nhưng cửa sổ ±2s rỗng: thử rộng hơn ±30s trước
				// khi rơi hẳn về hàng đợi cũ. Cửa sổ này đo được ~5% cặp — chủ
				// yếu do intercept_after (T1) đến SAU lúc CPA bắt đầu lượt gọi
				// (T0) hơn 2s khi stream bị host can thiệp; vẫn an toàn vì match
				// (key, credential) đã hẹp rồi.
				errRow = tx.QueryRow(`
					SELECT a.id, a.request_id, a.attempt_no, a.started_at FROM request_attempts a
					WHERE a.key_id = ? AND a.claimed_at IS NULL AND a.upstream_account IS ?
					  AND a.started_at BETWEEN ? AND ?
					ORDER BY `+stillRunning+` ASC,
					         ABS(a.started_at - ?) ASC,
					         a.attempt_no ASC, a.id ASC LIMIT 1`,
					keyID, nullIfEmpty(upstreamAccount),
					usageStartMs-30000, usageStartMs+30000, usageStartMs).
					Scan(&id, &foundReq, &foundNo, &startedAt)
			}
			if errRow == sql.ErrNoRows {
				// Rơi về hàng đợi cũ: ưu tiên attempt của request còn chạy,
				// không có cửa sổ thời gian. Vẫn hạn chế theo (key, credential)
				// trước, rồi mới tới key-only.
				errRow = tx.QueryRow(`
					SELECT a.id, a.request_id, a.attempt_no, a.started_at FROM request_attempts a
					WHERE a.key_id = ? AND a.claimed_at IS NULL AND a.upstream_account IS ?
					ORDER BY `+stillRunning+` ASC, a.attempt_no ASC, a.id ASC LIMIT 1`,
					keyID, nullIfEmpty(upstreamAccount)).
					Scan(&id, &foundReq, &foundNo, &startedAt)
				if errRow == sql.ErrNoRows {
					// Không có attempt cho credential đó (in-executor retry,
					// Antigravity credits path): thử theo key.
					errRow = tx.QueryRow(`
						SELECT a.id, a.request_id, a.attempt_no, a.started_at FROM request_attempts a
						WHERE a.key_id = ? AND a.claimed_at IS NULL
						ORDER BY `+stillRunning+` ASC, a.attempt_no ASC, a.id ASC LIMIT 1`, keyID).
						Scan(&id, &foundReq, &foundNo, &startedAt)
				}
			}
		}
		if errRow != nil {
			if errRow == sql.ErrNoRows {
				return nil // ok stays false
			}
			return fmt.Errorf("find claimable attempt: %w", errRow)
		}

		duration := int64(0)
		if startedAt.Valid && startedAt.Int64 > 0 && usage.EndedAt > startedAt.Int64 {
			duration = usage.EndedAt - startedAt.Int64
		}

		// claimed_at IS NULL in the WHERE clause makes the claim itself atomic:
		// two usage records cannot take the same attempt.
		result, errExec := tx.Exec(`
			UPDATE request_attempts SET
				claimed_at = ?, ended_at = ?, duration_ms = ?,
				provider = COALESCE(NULLIF(?, ''), provider),
				model = COALESCE(NULLIF(?, ''), model),
				http_status = ?, outcome = ?, error_code = ?, error_type = ?,
				error_message = ?, upstream_body_excerpt = ?,
				input_tokens = ?, output_tokens = ?, reasoning_tokens = ?,
				cached_tokens = ?, cache_read_tokens = ?, cache_creation_tokens = ?,
				total_tokens = ?, cost = ?,
				usage_requested_at = COALESCE(NULLIF(?, 0), usage_requested_at)
			WHERE id = ? AND claimed_at IS NULL`,
			Now(), usage.EndedAt, duration,
			usage.Provider, usage.Model,
			usage.HTTPStatus, nullIfEmpty(usage.Outcome), nullIfEmpty(usage.ErrorCode),
			nullIfEmpty(usage.ErrorType), nullIfEmpty(usage.ErrorMessage),
			nullIfEmpty(usage.UpstreamBodyExcerpt),
			usage.InputTokens, usage.OutputTokens, usage.ReasoningTokens,
			usage.CachedTokens, usage.CacheReadTokens, usage.CacheCreationTokens,
			usage.TotalTokens, usage.Cost,
			usageStartMs, id)
		if errExec != nil {
			return fmt.Errorf("claim attempt: %w", errExec)
		}
		affected, errRows := result.RowsAffected()
		if errRows != nil {
			return fmt.Errorf("claim rows affected: %w", errRows)
		}
		if affected == 0 {
			return nil // someone claimed it first; ok stays false
		}
		if foundReq.Valid {
			requestID = foundReq.String
		}
		attemptNo = foundNo
		ok = true
		return nil
	})
	if errTx != nil {
		return "", 0, false, errTx
	}
	return requestID, attemptNo, ok, nil
}

// AnyTokensServed cho biết request này có LƯỢT GỌI NÀO sinh token hay không.
//
// request.complete cần nó để phân biệt hai thứ CPA đều gọi là 'succeeded':
// request thật sự có kết quả, và request mà mọi lượt gọi đều trả rỗng (CPA retry
// hết credential rồi trả về). Cái sau không phải lỗi của ai, nhưng cũng không
// phải thành công — hàng log phải nói rõ là không có kết quả nào.
//
// Đọc từ request_attempts vì bảng đó giữ token của từng lượt và được ghi ngay ở
// Claim, nên câu trả lời có sẵn không phụ thuộc thứ tự hook.
func (r *RequestAttemptsRepo) AnyTokensServed(requestID string) (bool, error) {
	if requestID == "" {
		return false, nil
	}
	var n int64
	if errRow := r.db.sql.QueryRow(`
		SELECT COUNT(1) FROM request_attempts
		 WHERE request_id = ? AND total_tokens > 0`, requestID).Scan(&n); errRow != nil {
		return false, fmt.Errorf("count served attempts: %w", errRow)
	}
	return n > 0, nil
}

// RecordOrphan stores a usage record that could not be matched to any registered
// attempt. It is never dropped: the row carries token counts and cost that must
// stay auditable even when correlation failed.
func (r *RequestAttemptsRepo) RecordOrphan(keyID, upstreamAccount string, usage AttemptUsage,
	usageStartMs int64) error {
	if usage.EndedAt == 0 {
		usage.EndedAt = Now()
	}
	now := Now()
	// started_at của hàng orphan lấy theo mốc CPA mở lượt gọi khi có — nhờ vậy
	// một lần dọn về sau vẫn ghép được nó với request thật nếu attempt xuất hiện
	// muộn. Không có mốc thì giữ nguyên hành vi cũ (dùng ended_at).
	startedAt := usage.EndedAt
	if usageStartMs > 0 {
		startedAt = usageStartMs
	}
	if _, errExec := r.db.sql.Exec(`
		INSERT INTO request_attempts (request_id, attempt_no, key_id, provider, upstream_account,
			model, started_at, ended_at, http_status, outcome, error_code, error_type,
			error_message, upstream_body_excerpt,
			input_tokens, output_tokens, reasoning_tokens, cached_tokens,
			cache_read_tokens, cache_creation_tokens, total_tokens, cost,
			is_final, claimed_at, created_at, usage_requested_at)
		VALUES (NULL, 0, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?, ?)`,
		nullIfEmpty(keyID), nullIfEmpty(usage.Provider), nullIfEmpty(upstreamAccount),
		nullIfEmpty(usage.Model), startedAt, usage.EndedAt,
		usage.HTTPStatus, nullIfEmpty(usage.Outcome), nullIfEmpty(usage.ErrorCode),
		nullIfEmpty(usage.ErrorType), nullIfEmpty(usage.ErrorMessage),
		nullIfEmpty(usage.UpstreamBodyExcerpt),
		usage.InputTokens, usage.OutputTokens, usage.ReasoningTokens, usage.CachedTokens,
		usage.CacheReadTokens, usage.CacheCreationTokens, usage.TotalTokens, usage.Cost,
		now, now, nullIfZero(usageStartMs)); errExec != nil {
		return fmt.Errorf("record orphan attempt: %w", errExec)
	}
	return nil
}

// MarkFinal flags which attempt ended the request, so the UI can show the
// fallback chain and which link finally succeeded.
func (r *RequestAttemptsRepo) MarkFinal(requestID string, attemptNo int) error {
	if requestID == "" {
		return nil
	}
	if _, errExec := r.db.sql.Exec(`
		UPDATE request_attempts SET is_final = CASE WHEN attempt_no = ? THEN 1 ELSE 0 END
		WHERE request_id = ?`, attemptNo, requestID); errExec != nil {
		return fmt.Errorf("mark final attempt: %w", errExec)
	}
	return nil
}

const requestAttemptColumns = `id, COALESCE(request_id,''), attempt_no, COALESCE(key_id,''),
	COALESCE(provider,''), COALESCE(upstream_account,''), COALESCE(model,''),
	COALESCE(upstream_model,''), COALESCE(started_at,0), COALESCE(ended_at,0),
	COALESCE(duration_ms,0), COALESCE(http_status,0), COALESCE(outcome,''),
	COALESCE(error_code,''), COALESCE(error_type,''), COALESCE(error_message,''),
	COALESCE(upstream_body_excerpt,''), input_tokens, output_tokens, reasoning_tokens,
	cached_tokens, cache_read_tokens, cache_creation_tokens, total_tokens, cost,
	is_final, COALESCE(claimed_at,0), created_at`

func scanRequestAttempt(row interface{ Scan(...any) error }) (RequestAttempt, error) {
	var a RequestAttempt
	var isFinal int
	if errScan := row.Scan(&a.ID, &a.RequestID, &a.AttemptNo, &a.KeyID, &a.Provider,
		&a.UpstreamAccount, &a.Model, &a.UpstreamModel, &a.StartedAt, &a.EndedAt,
		&a.DurationMs, &a.HTTPStatus, &a.Outcome, &a.ErrorCode, &a.ErrorType,
		&a.ErrorMessage, &a.UpstreamBodyExcerpt, &a.InputTokens, &a.OutputTokens,
		&a.ReasoningTokens, &a.CachedTokens, &a.CacheReadTokens, &a.CacheCreationTokens,
		&a.TotalTokens, &a.Cost, &isFinal, &a.ClaimedAt, &a.CreatedAt); errScan != nil {
		return RequestAttempt{}, errScan
	}
	a.IsFinal = isFinal == 1
	return a, nil
}

// ListByRequest returns the attempt chain for one model execution, in order.
// AttachCredentialMeta fills CredentialTail/BaseURL for plain attempt rows from
// the same settings/catalog lookups the log page uses. The attempt modal serves
// these structs straight to the panel.
func (r *RequestAttemptsRepo) AttachCredentialMeta(attempts []RequestAttempt) {
	if len(attempts) == 0 {
		return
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
	refs := make([]string, 0, len(attempts))
	for i := range attempts {
		if attempts[i].UpstreamAccount != "" {
			refs = append(refs, attempts[i].UpstreamAccount)
		}
	}
	baseByID := map[string]string{}
	if len(refs) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(refs)), ",")
		args := make([]any, 0, len(refs))
		for _, ref := range refs {
			args = append(args, ref)
		}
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
	}
	for i := range attempts {
		ref := attempts[i].UpstreamAccount
		attempts[i].CredentialTail = tails[ref]
		attempts[i].BaseURL = baseByID[ref]
	}
}

// LastAttemptOutcome trả (outcome, httpStatus, errorMessage) của lượt gọi
// cuối cùng của request. Khi một request "succeeded" mà không lượt nào sinh
// token, lượt cuối là MANH MỐI DUY NHẤT nói vì sao: 502 trang lỗi Cloudflare,
// đứt kết nối… Hàng log phải mang nguyên nhân đó thay vì chỉ "không token".
type LastAttempt struct {
	Outcome      string
	HTTPStatus   int
	ErrorMessage string
}

func (r *RequestAttemptsRepo) LastAttempt(requestID string) (LastAttempt, bool) {
	if requestID == "" {
		return LastAttempt{}, false
	}
	var last LastAttempt
	var msg sql.NullString
	errRow := r.db.sql.QueryRow(`
		SELECT COALESCE(outcome,''), COALESCE(http_status,0), error_message
		  FROM request_attempts WHERE request_id = ?
		 ORDER BY attempt_no DESC LIMIT 1`, requestID).
		Scan(&last.Outcome, &last.HTTPStatus, &msg)
	if errRow != nil {
		return LastAttempt{}, false
	}
	if msg.Valid {
		last.ErrorMessage = msg.String
	}
	return last, true
}

func (r *RequestAttemptsRepo) ListByRequest(requestID string) ([]RequestAttempt, error) {
	rows, errQuery := r.db.sql.Query(
		`SELECT `+requestAttemptColumns+` FROM request_attempts
		 WHERE request_id = ? ORDER BY attempt_no ASC`, requestID)
	if errQuery != nil {
		return nil, fmt.Errorf("list attempts: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]RequestAttempt, 0, 4)
	for rows.Next() {
		attempt, errScan := scanRequestAttempt(rows)
		if errScan != nil {
			return nil, fmt.Errorf("scan attempt: %w", errScan)
		}
		out = append(out, attempt)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate attempts: %w", errRows)
	}
	return out, nil
}

// ListByRequests returns the attempt chains of many requests in ONE query, keyed
// by request id. The log page renders every row's retry chain, so it needs the
// whole page's chains at once — one round-trip instead of one query per row.
func (r *RequestAttemptsRepo) ListByRequests(requestIDs []string) (map[string][]RequestAttempt, error) {
	out := make(map[string][]RequestAttempt, len(requestIDs))
	if len(requestIDs) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(requestIDs)), ",")
	args := make([]any, 0, len(requestIDs))
	for _, id := range requestIDs {
		args = append(args, id)
	}
	rows, errQuery := r.db.sql.Query(
		`SELECT `+requestAttemptColumns+` FROM request_attempts
		 WHERE request_id IN (`+placeholders+`) ORDER BY request_id ASC, attempt_no ASC`, args...)
	if errQuery != nil {
		return nil, fmt.Errorf("list attempts of many requests: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		attempt, errScan := scanRequestAttempt(rows)
		if errScan != nil {
			return nil, fmt.Errorf("scan attempt: %w", errScan)
		}
		out[attempt.RequestID] = append(out[attempt.RequestID], attempt)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate attempts of many requests: %w", errRows)
	}
	return out, nil
}

// ListOrphans returns unmatched usage rows for reconciliation, newest first.
func (r *RequestAttemptsRepo) ListOrphans(limit int) ([]RequestAttempt, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, errQuery := r.db.sql.Query(
		`SELECT `+requestAttemptColumns+` FROM request_attempts
		 WHERE request_id IS NULL ORDER BY created_at DESC LIMIT ?`, limit)
	if errQuery != nil {
		return nil, fmt.Errorf("list orphan attempts: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]RequestAttempt, 0, limit)
	for rows.Next() {
		attempt, errScan := scanRequestAttempt(rows)
		if errScan != nil {
			return nil, fmt.Errorf("scan orphan attempt: %w", errScan)
		}
		out = append(out, attempt)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate orphan attempts: %w", errRows)
	}
	return out, nil
}

// DistinctModels lists the distinct model names seen across attempts with
// any token usage, most recent first. The pricing page uses it to surface
// models nobody prices.
func (r *RequestAttemptsRepo) DistinctModels() ([]string, error) {
	rows, errQuery := r.db.sql.Query(
		`SELECT DISTINCT model FROM request_attempts
		 WHERE model <> '' AND (input_tokens > 0 OR output_tokens > 0)`)
	if errQuery != nil {
		return nil, fmt.Errorf("distinct models: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]string, 0, 16)
	for rows.Next() {
		var model string
		if errScan := rows.Scan(&model); errScan != nil {
			return nil, fmt.Errorf("scan model: %w", errScan)
		}
		out = append(out, model)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate models: %w", errRows)
	}
	return out, nil
}

// ExpireStaleInFlight closes attempts that were registered but never claimed, so
// they stop shadowing later usage records. Attempts that fire no usage record at
// all are normal: CPA has upstream paths that never publish one.
func (r *RequestAttemptsRepo) ExpireStaleInFlight(olderThanMs int64) (int64, error) {
	cutoff := Now() - olderThanMs
	result, errExec := r.db.sql.Exec(`
		UPDATE request_attempts
		SET outcome = 'abandoned', claimed_at = ?
		WHERE claimed_at IS NULL AND created_at < ?`, Now(), cutoff)
	if errExec != nil {
		return 0, fmt.Errorf("expire stale attempts: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return 0, fmt.Errorf("expire stale rows affected: %w", errRows)
	}
	return affected, nil
}
