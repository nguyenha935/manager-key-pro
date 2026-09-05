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
// Mọi field có json tag snake_case, CÙNG lối viết với store.LogView. Không có
// tag thì encoding/json trả PascalCase, và modal chi tiết phải mang một helper
// đọc cả hai lối viết cho từng field (`f(o,'error_code','ErrorCode')`) vì nó
// nhận hàng từ hai endpoint khác dạng — chính chỗ một lỗi chính tả trong tên
// Pascal biến thành ô trống im lặng.
type RequestAttempt struct {
	ID                  int64  `json:"id"`
	RequestID           string `json:"request_id"` // empty for an orphan (unclaimable) row
	AttemptNo           int    `json:"attempt_no"`
	KeyID               string `json:"key_id"`
	Provider            string `json:"provider"`
	UpstreamAccount     string `json:"upstream_account"`
	Model               string `json:"model"`
	UpstreamModel       string `json:"upstream_model"`
	StartedAt           int64  `json:"started_at"`
	EndedAt             int64  `json:"ended_at"`
	DurationMs          int64  `json:"duration_ms"`
	HTTPStatus          int    `json:"http_status"`
	Outcome             string `json:"outcome"`
	ErrorCode           string `json:"error_code"`
	ErrorType           string `json:"error_type"`
	ErrorMessage        string `json:"error_message"`
	UpstreamBodyExcerpt string `json:"upstream_body_excerpt"`
	InputTokens         int64  `json:"input_tokens"`
	OutputTokens        int64  `json:"output_tokens"`
	ReasoningTokens     int64  `json:"reasoning_tokens"`
	CachedTokens        int64  `json:"cached_tokens"`
	CacheReadTokens     int64  `json:"cache_read_tokens"`
	CacheCreationTokens int64  `json:"cache_creation_tokens"`
	TotalTokens         int64  `json:"total_tokens"`
	Cost                int64  `json:"cost"`
	IsFinal             bool   `json:"is_final"`
	ClaimedAt           int64  `json:"claimed_at"`
	CreatedAt           int64  `json:"created_at"`
	UpstreamServed      bool   `json:"upstream_served"`

	// Display-only fields filled by AttachCredentialMeta (not DB columns): the
	// attempt modal names a credential by api-key tail + endpoint, never by the
	// opaque hash CPA generated.
	CredentialTail string `json:"credential_tail"`
	BaseURL        string `json:"base_url"`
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
			// KHÔNG nới cửa sổ. Bản đầu nới ±30s và cửa sổ đó đủ rộng để bắt
			// attempt của REQUEST KHÁC đang chạy song song trên cùng credential —
			// đo được 9 hàng bị dồn token đi rồi mất 1.974.146 token / 9,90
			// credit. Cửa sổ ±2s rỗng thì đi thẳng về hàng đợi cũ: hành vi đó có
			// thể gán nhầm (lỗi cũ) nhưng không TẠO RA mất số.
			{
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
				upstream_served = CASE WHEN ? > 0 OR ? <> '' THEN 1 ELSE upstream_served END,
				input_tokens = ?, output_tokens = ?, reasoning_tokens = ?,
				cached_tokens = ?, cache_read_tokens = ?, cache_creation_tokens = ?,
				total_tokens = ?, cost = ?,
				usage_requested_at = COALESCE(NULLIF(?, 0), usage_requested_at)
			WHERE id = ? AND claimed_at IS NULL`,
			Now(), usage.EndedAt, duration,
			usage.Provider, usage.Model,
			usage.HTTPStatus, nullIfEmpty(usage.Outcome), nullIfEmpty(usage.ErrorCode),
			nullIfEmpty(usage.ErrorType), nullIfEmpty(usage.ErrorMessage),
			nullIfEmpty(usage.UpstreamBodyExcerpt), usage.TotalTokens, usage.UpstreamBodyExcerpt,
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
		// KHÔNG dọn cột recovered_* của hàng log ở đây.
		//
		// Bản Q58 có một khối UPDATE request_logs đúng chỗ này, với lý do "usage về
		// muộn không đi qua AttachUsage". Lý do đó SAI: hooks.handleUsage gọi
		// billing.Charge (→ Claim) rồi NGAY SAU đó gọi AttachUsage với cùng
		// requestID mà Claim vừa trả về, nên mọi usage nhận diện được request đều
		// đi qua AttachUsage.
		//
		// Và khối đó TẠO RA đúng lỗi nó định chữa: nó xoá recovered_* TRƯỚC khi
		// AttachUsage chạy, nên vế trừ của AttachUsage (`- CASE WHEN
		// excluded.input_tokens > 0 THEN recovered_input_tokens`) đọc được 0 và
		// không trừ gì — token vào tổng HAI LẦN. Đó là lý do janitor bản trước
		// phải chạy một vòng dọn total mỗi nhịp và vẫn thấy hàng mới mỗi lần;
		// vòng dọn đó đã bỏ khi bịt đường sinh này.
		//
		// Nó còn mở một đường MẤT TRẮNG số liệu: lỗi ở UPDATE này rollback cả phép
		// ghi token vào request_attempts phía trên, rồi billing.Charge return sớm
		// ở nhánh errClaim nên không chạy RecordOrphan cũng không chạy recordUsage
		// — token và tiền của lượt đó không vào bất cứ đâu.
		//
		// Chủ duy nhất của việc "host đã khai nên bỏ phần cứu" là AttachUsage.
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

// AnyOutputServed reports whether any observed attempt produced output or
// reasoning tokens. Input-only usage is deliberately excluded.
func (r *RequestAttemptsRepo) AnyOutputServed(requestID string) (bool, error) {
	if strings.TrimSpace(requestID) == "" {
		return false, nil
	}
	var count int64
	if err := r.db.sql.QueryRow(`
		SELECT COUNT(1) FROM request_attempts
		 WHERE request_id = ? AND (COALESCE(output_tokens,0) > 0 OR COALESCE(reasoning_tokens,0) > 0)`, requestID).Scan(&count); err != nil {
		return false, fmt.Errorf("count served attempts: %w", err)
	}
	return count > 0, nil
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
// MarkFinal đánh dấu LƯỢT CUỐI của chuỗi — và "lượt cuối" chỉ có MỘT định nghĩa:
// lượt có attempt_no lớn nhất.
//
// BẢN TRƯỚC ĐÁNH DẤU LƯỢT ĐÃ SINH TIỀN (attempt mà Claim vừa bắt), và đó là hai
// khái niệm khác nhau bị nhồi vào một cột. Hậu quả đo trên hệ thật 2026-09-05: 157
// request có "lượt cuối theo attempt_no" khác "lượt cuối theo cột is_final". Trạng
// thái ngoài của hàng log đọc LastAttempt (ORDER BY attempt_no DESC) còn modal chi
// tiết tô đậm hàng is_final — nên đúng 157 request hiện trạng thái ngoài của một
// lượt và tô đậm một lượt khác. Đó chính là "trạng thái bên ngoài với các chuỗi lượt
// gọi bên trong bị lệch" anh Hà bắt.
//
// Câu hỏi "lượt nào sinh ra tiền" KHÔNG mất: nó đã có câu trả lời riêng trên chính
// hàng attempt — claimed_at khác NULL và các cột token/cost khác 0. Không cần một
// cột thứ hai nói cùng chuyện, và một cột nói hai chuyện thì luôn có một chuyện sai.
//
// Tham số attemptNo giữ lại để lời gọi đọc được ý định, nhưng câu lệnh KHÔNG dùng
// nó: nếu dùng thì định nghĩa lại phụ thuộc người gọi, và đó đúng là cái vừa bỏ.
func (r *RequestAttemptsRepo) MarkFinal(requestID string, attemptNo int) error {
	if requestID == "" {
		return nil
	}
	if _, errExec := r.db.sql.Exec(`
		UPDATE request_attempts
		   SET is_final = CASE WHEN attempt_no = (
		           SELECT MAX(attempt_no) FROM request_attempts WHERE request_id = ?
		       ) THEN 1 ELSE 0 END
		 WHERE request_id = ?`, requestID, requestID); errExec != nil {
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
	is_final, COALESCE(claimed_at,0), created_at, COALESCE(upstream_served,0)`

func scanRequestAttempt(row interface{ Scan(...any) error }) (RequestAttempt, error) {
	var a RequestAttempt
	var isFinal int
	if errScan := row.Scan(&a.ID, &a.RequestID, &a.AttemptNo, &a.KeyID, &a.Provider,
		&a.UpstreamAccount, &a.Model, &a.UpstreamModel, &a.StartedAt, &a.EndedAt,
		&a.DurationMs, &a.HTTPStatus, &a.Outcome, &a.ErrorCode, &a.ErrorType,
		&a.ErrorMessage, &a.UpstreamBodyExcerpt, &a.InputTokens, &a.OutputTokens,
		&a.ReasoningTokens, &a.CachedTokens, &a.CacheReadTokens, &a.CacheCreationTokens,
		&a.TotalTokens, &a.Cost, &isFinal, &a.ClaimedAt, &a.CreatedAt, &a.UpstreamServed); errScan != nil {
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
	// ErrorCode là mã của CHÍNH lượt cuối, nếu Claim đã ghi được. Nó là bậc đầu
	// tiên của chuẩn phân loại: kết quả của request nói theo lượt fallback CUỐI.
	ErrorCode string
	// AttemptNo cho biết lượt cuối là lượt thứ mấy — dùng để phân biệt "thất bại
	// ngay lượt đầu" với "đã thử nhiều credential mới thất bại".
	AttemptNo int
	// TotalTokens của lượt cuối: có token thì request ĐÃ được phục vụ, bất kể
	// câu chữ của bất kỳ lượt nào.
	TotalTokens int64
}

func (r *RequestAttemptsRepo) LastAttempt(requestID string) (LastAttempt, bool) {
	if requestID == "" {
		return LastAttempt{}, false
	}
	var last LastAttempt
	var msg, code sql.NullString
	errRow := r.db.sql.QueryRow(`
		SELECT COALESCE(outcome,''), COALESCE(http_status,0), error_message, error_code,
		       COALESCE(attempt_no,0), COALESCE(total_tokens,0)
		  FROM request_attempts WHERE request_id = ?
		 ORDER BY attempt_no DESC LIMIT 1`, requestID).
		Scan(&last.Outcome, &last.HTTPStatus, &msg, &code, &last.AttemptNo, &last.TotalTokens)
	if errRow != nil {
		return LastAttempt{}, false
	}
	if msg.Valid {
		last.ErrorMessage = msg.String
	}
	if code.Valid {
		last.ErrorCode = code.String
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
	now := Now()
	// ended_at + duration_ms được điền luôn.
	//
	// Không điền thì bảng "Chuỗi attempt" của modal hiện "—" ở cột Latency trên
	// đúng những lượt hay gặp nhất: đo trên DB thật 349/1076 lượt gần đây là
	// 'abandoned' và chỉ 2 trong số đó có duration. Lượt bị bỏ giữa đường VẪN
	// chiếm thời gian thật — nó mở kết nối rồi bị CPA thôi không dùng nữa — nên
	// khoảng cách từ started_at tới lúc đóng là con số đúng để nói "lượt này treo
	// bao lâu trước khi bị bỏ".
	//
	// COALESCE(started_at, created_at): hàng cũ có thể thiếu started_at.
	// Hai điều kiện đóng, KHÔNG chỉ một:
	//
	//  (a) quá tuổi (trần 15 phút) — dùng khi chưa biết gì về request cha;
	//  (b) request CHA đã có kết quả cuối — lúc đó không còn gì để chờ nữa.
	//
	// Có (b) vì trần 15 phút quá dài để HIỂN THỊ: mở modal trong khoảng đó thì
	// chuỗi attempt hiện "đang xử lý" cho một request đã xong từ lâu (đúng hiện
	// tượng đo được ở hàng 38487 và các hàng usage_missing). Trần 15 phút vẫn
	// giữ nguyên cho nhánh (a) — nó cố ý cao hơn cuộc gọi upstream chậm nhất để
	// không bao giờ đóng oan một lượt đang stream thật, và nhánh (b) không phá
	// tính chất đó: log cha đã đóng thì lượt này chắc chắn không còn stream.
	result, errExec := r.db.sql.Exec(`
		UPDATE request_attempts
		SET outcome = 'abandoned', claimed_at = ?, ended_at = ?,
		    duration_ms = CASE
		                    WHEN COALESCE(started_at, created_at) > 0
		                     AND ? > COALESCE(started_at, created_at)
		                    THEN ? - COALESCE(started_at, created_at)
		                    ELSE duration_ms END
		WHERE claimed_at IS NULL
		  AND (created_at < ?
		       OR EXISTS (SELECT 1 FROM request_logs rl
		                   WHERE rl.request_id = request_attempts.request_id
		                     AND COALESCE(rl.outcome,'') NOT IN ('', 'in_flight')))`,
		now, now, now, now, cutoff)
	if errExec != nil {
		return 0, fmt.Errorf("expire stale attempts: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return 0, fmt.Errorf("expire stale rows affected: %w", errRows)
	}
	return affected, nil
}

// HadFailedAttemptBeforeServe: chuỗi attempt của request này CÓ một lượt 'failed'
// trước lượt thành công đầu tiên hay không.
//
// Đây là bằng chứng duy nhất hợp lệ cho nhãn "thử lại thành công". Đọc từ
// request_attempts vì chỉ ở đó mới thấy được CHUỖI — HostOutcome của CPA và lượt
// cuối đều không nói được điều này, và suy từ chúng đã cho ra 23/24 nhãn sai
// (hàng chỉ có ĐÚNG MỘT attempt succeeded vẫn bị gán "thử lại", nên modal mở ra
// không có log lỗi nào để hiện).
//
// attempt_no đáng tin cho việc so sánh thứ tự: đo trên DB thật 6499/6499 lượt
// khớp đúng thứ tự thời gian. Ngược lại ended_at KHÔNG đáng tin (1090 lượt trong
// các chuỗi nhiều lượt để trống), nên đừng dùng mốc thời gian ở đây.
func (r *RequestAttemptsRepo) HadFailedAttemptBeforeServe(requestID string) (bool, error) {
	if requestID == "" {
		return false, nil
	}
	var found int
	if errRow := r.db.sql.QueryRow(`
		SELECT EXISTS (
		    SELECT 1 FROM request_attempts f
		     WHERE f.request_id = ?
		       AND f.outcome = 'failed'
		       AND f.attempt_no < (
		           SELECT MIN(s.attempt_no) FROM request_attempts s
		            WHERE s.request_id = ? AND s.outcome = 'succeeded'))`,
		requestID, requestID).Scan(&found); errRow != nil {
		return false, fmt.Errorf("check failed attempt before serve: %w", errRow)
	}
	return found == 1, nil
}

// CredentialOutcomes là số lượt gọi upstream ĐÃ KẾT LUẬN của một credential.
type CredentialOutcomes struct {
	Succeeded int64 `json:"succeeded"`
	Failed    int64 `json:"failed"`
}

// OutcomeCountsByCredential đếm lượt gọi upstream theo từng credential, để bảng
// credential ở trang bảng giá nói được credential nào đang hỏng.
//
// ĐẾM THEO LƯỢT (request_attempts) CHỨ KHÔNG THEO REQUEST (request_logs), có chủ
// đích: cột này nằm trong bảng credential nên nó phải đánh giá CREDENTIAL. Một
// request được lượt retry thứ hai phục vụ thành công vẫn là một lần credential
// thứ nhất hỏng — theo request_logs thì lần hỏng đó biến mất, và credential tồi
// trông y như credential tốt.
//
// 'abandoned' KHÔNG được tính vào vế nào.
//
// Đó là trạng thái SỔ SÁCH của plugin, không phải phán quyết của upstream:
// ExpireStaleInFlight đóng một lượt thành 'abandoned' khi lượt đó đăng ký rồi
// không usage record nào nhận, và chính ghi chú của hàm đó nói rõ CPA có đường
// upstream không bao giờ phát usage. Tính nó thành lỗi là bắt credential chịu
// tội cho chỗ plugin thiếu số. Đo trên DB thật 2026-09-05: credential
// claude:apikey:47615d85c637 có 396 lượt 'abandoned' trên 2.673 — tính vào là
// vống tỷ lệ lỗi từ 34% lên 44%, tức nhìn vào bảng sẽ đi thay một credential
// đang chạy được.
//
// GROUP BY trên CỘT THÔ, không bọc COALESCE: dạng bọc làm SQLite quét toàn bảng
// (SCAN + TEMP B-TREE), dạng này dùng idx_attempts_claim(upstream_account,...)
// — đo được SEARCH USING INDEX, 0,03s trên 52.034 hàng.
//
// Con số là "xa nhất mà request_attempts còn giữ", không phải từ lúc khai sinh:
// janitor có dọn hàng cũ nên chúng sẽ tụt khi tới hạn dọn.
func (r *RequestAttemptsRepo) OutcomeCountsByCredential() (map[string]CredentialOutcomes, error) {
	rows, errQuery := r.db.sql.Query(`
		SELECT upstream_account,
		       SUM(CASE WHEN outcome = 'succeeded' THEN 1 ELSE 0 END),
		       SUM(CASE WHEN outcome = 'failed'    THEN 1 ELSE 0 END)
		FROM request_attempts
		WHERE upstream_account IS NOT NULL AND upstream_account <> ''
		GROUP BY upstream_account`)
	if errQuery != nil {
		return nil, fmt.Errorf("outcome counts by credential: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]CredentialOutcomes, 16)
	for rows.Next() {
		var id string
		var counts CredentialOutcomes
		if errScan := rows.Scan(&id, &counts.Succeeded, &counts.Failed); errScan != nil {
			return nil, fmt.Errorf("scan credential outcomes: %w", errScan)
		}
		out[id] = counts
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate credential outcomes: %w", errRows)
	}
	return out, nil
}
