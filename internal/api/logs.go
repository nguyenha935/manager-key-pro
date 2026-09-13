package api

import (
	"database/sql"
	"fmt"
	"strings"
)

// logRow là MỘT dòng log của người vận hành.
//
// Mọi con số tiền và token ở đây đọc từ khung nhìn request_view, tức từ bảng
// chốt tiền. Không màn hình nào được cộng lại từ nơi khác: bản trước để bốn cột
// tiền ở bốn bảng và mỗi màn hình đọc một cột, nên hai màn hình cạnh nhau nói
// hai con số.
type logRow struct {
	RequestID      string `json:"request_id"`
	StartedAt      int64  `json:"started_at"`
	FinalizedAt    *int64 `json:"finalized_at"`
	KeyID          string `json:"key_id"`
	UserID         string `json:"user_id"`
	Kind           string `json:"kind"`
	Stream         bool   `json:"stream"`
	ModelRequested string `json:"model_requested"`
	ModelResolved  string `json:"model_resolved"`
	Provider       string `json:"provider"`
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
	UncoveredMicro  int64  `json:"uncovered_micro"`
	// SettlementLines là số dòng đã chốt của request, tức số lượt đã tính tiền.
	SettlementLines int64  `json:"settlement_lines"`
	Outcome         string `json:"outcome"`
	ErrorCode       string `json:"error_code"`
	HTTPStatus      int    `json:"http_status"`
}

// logColumns là danh sách cột đọc từ request_view. Nó nằm ở một chỗ để câu đếm
// và câu liệt kê không thể đọc hai bề mặt khác nhau.
const logColumns = `request_id, started_at, finalized_at, key_id, user_id, kind, stream,
	model_requested, model_resolved, provider,
	uncached_input + cache_read + cache_write AS input_tokens,
	uncached_input, cache_read, cache_write, output_tokens, reasoning_tokens,
	total_tokens, token_source, token_quality,
	cost_micro, charged_micro, uncovered_micro, settlement_lines,
	outcome, error_code, http_status`

func scanLogRow(rows *sql.Rows) (logRow, error) {
	var (
		r      logRow
		stream int
	)
	errScan := rows.Scan(&r.RequestID, &r.StartedAt, &r.FinalizedAt, &r.KeyID, &r.UserID,
		&r.Kind, &stream, &r.ModelRequested, &r.ModelResolved, &r.Provider,
		&r.InputTokens, &r.UncachedInput, &r.CacheRead, &r.CacheWrite,
		&r.OutputTokens, &r.ReasoningTokens, &r.TotalTokens, &r.TokenSource, &r.TokenQuality,
		&r.CostMicro, &r.ChargedMicro, &r.UncoveredMicro, &r.SettlementLines,
		&r.Outcome, &r.ErrorCode, &r.HTTPStatus)
	if errScan != nil {
		return r, fmt.Errorf("đọc hàng log: %w", errScan)
	}
	r.Stream = stream != 0
	return r, nil
}

func queryLogRows(a *App, where string, args []any) ([]logRow, error) {
	rows, errQuery := a.DB.SQL().Query(
		`SELECT `+logColumns+` FROM request_view `+where, args...)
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
		{"key_id", "key_id"},
		{"user_id", "user_id"},
		{"outcome", "outcome"},
		{"error_code", "error_code"},
		{"model", "model_resolved"},
	} {
		if v := c.Str(f.param); v != "" {
			clauses = append(clauses, f.column+" = ?")
			args = append(args, v)
		}
	}
	if from := c.Int("from", 0); from > 0 {
		clauses = append(clauses, "started_at >= ?")
		args = append(args, from)
	}
	if to := c.Int("to", 0); to > 0 {
		clauses = append(clauses, "started_at <= ?")
		args = append(args, to)
	}
	where := ""
	if len(clauses) > 0 {
		where = " WHERE " + strings.Join(clauses, " AND ")
	}
	limit, offset := c.limit(100, 1000)
	args = append(args, limit, offset)

	list, errList := queryLogRows(a, where+" ORDER BY started_at DESC LIMIT ? OFFSET ?", args)
	if errList != nil {
		return nil, errList
	}
	return map[string]any{"logs": list}, nil
}

func logsInflight(a *App, c *Ctx) (any, error) {
	limit, _ := c.limit(100, 500)
	// finalized_at NULL là cách DUY NHẤT nói "đang chạy"; không cột nào khác
	// mang nghĩa đó.
	list, errList := queryLogRows(a,
		" WHERE finalized_at IS NULL ORDER BY started_at ASC LIMIT ?", []any{limit})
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
}

const attemptColumns = `id, request_id, attempt_key, key_id, auth_id, provider,
	executor_type, model, alias, failed, failure_status, failure_body,
	input, output, reasoning, cache_read, cache_creation, total,
	requested_at, latency_ms, ttft_ms, match_method, divergence_micro, received_at`

func queryAttempts(a *App, where string, args []any) ([]attemptRow, error) {
	rows, errQuery := a.DB.SQL().Query(
		`SELECT `+attemptColumns+` FROM attempts `+where, args...)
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
			&r.MatchMethod, &r.DivergenceMicro, &r.ReceivedAt); errScan != nil {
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
	AttemptKey             string  `json:"attempt_key"`
	Kind                   string  `json:"kind"`
	Model                  string  `json:"model"`
	AuthID                 string  `json:"auth_id"`
	Provider               string  `json:"provider"`
	UncachedInput          int64   `json:"uncached_input"`
	CacheRead              int64   `json:"cache_read"`
	CacheWrite             int64   `json:"cache_write"`
	Output                 int64   `json:"output"`
	Reasoning              int64   `json:"reasoning"`
	Unclassified           int64   `json:"unclassified"`
	TotalTokens            int64   `json:"total_tokens"`
	TokenSource            string  `json:"token_source"`
	TokenQuality           string  `json:"token_quality"`
	Multiplier             float64 `json:"multiplier"`
	CostMicro              int64   `json:"cost_micro"`
	ChargedWalletMicro     int64   `json:"charged_wallet_micro"`
	ChargedQuotaMicroEquiv int64   `json:"charged_quota_micro_equiv"`
	UncoveredMicro         int64   `json:"uncovered_micro"`
	UncoveredReason        string  `json:"uncovered_reason"`
	SettledAt              int64   `json:"settled_at"`
	SettledBy              string  `json:"settled_by"`
}

func logsAttempts(a *App, c *Ctx) (any, error) {
	requestID, errID := c.Require("request_id")
	if errID != nil {
		return nil, errID
	}
	attempts, errAttempts := queryAttempts(a,
		" WHERE request_id = ? ORDER BY requested_at ASC, id ASC", []any{requestID})
	if errAttempts != nil {
		return nil, errAttempts
	}
	rows, errQuery := a.DB.SQL().Query(`
		SELECT attempt_key, kind, model, auth_id, provider,
			uncached_input, cache_read, cache_write, output, reasoning, unclassified,
			total_tokens, token_source, token_quality, multiplier, cost_micro,
			charged_wallet_micro, charged_quota_micro_equiv,
			uncovered_micro, uncovered_reason, settled_at, settled_by
		  FROM settlements
		 WHERE request_id = ?
		 ORDER BY settled_at ASC`, requestID)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc dòng chốt: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	settlements := make([]settlementRow, 0, 4)
	for rows.Next() {
		var s settlementRow
		if errScan := rows.Scan(&s.AttemptKey, &s.Kind, &s.Model, &s.AuthID, &s.Provider,
			&s.UncachedInput, &s.CacheRead, &s.CacheWrite, &s.Output, &s.Reasoning,
			&s.Unclassified, &s.TotalTokens, &s.TokenSource, &s.TokenQuality,
			&s.Multiplier, &s.CostMicro, &s.ChargedWalletMicro, &s.ChargedQuotaMicroEquiv,
			&s.UncoveredMicro, &s.UncoveredReason, &s.SettledAt, &s.SettledBy); errScan != nil {
			return nil, fmt.Errorf("đọc hàng chốt: %w", errScan)
		}
		settlements = append(settlements, s)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt dòng chốt: %w", errRows)
	}
	return map[string]any{
		"request_id":  requestID,
		"attempts":    attempts,
		"settlements": settlements,
	}, nil
}

func logsOrphans(a *App, c *Ctx) (any, error) {
	limit, offset := c.limit(100, 500)
	// Lượt gọi không ghép được về request nào. Bản ghi mức dùng KHÔNG mang mã
	// request nên phép ghép có thể trượt; những hàng này là phần trượt đó, và
	// chúng phải nhìn thấy được chứ không nằm im.
	list, errList := queryAttempts(a,
		" WHERE request_id IS NULL ORDER BY received_at DESC LIMIT ? OFFSET ?",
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
		" WHERE divergence_micro IS NOT NULL AND divergence_micro <> 0"+
			" ORDER BY ABS(divergence_micro) DESC LIMIT ? OFFSET ?",
		[]any{limit, offset})
	if errList != nil {
		return nil, errList
	}
	return map[string]any{"divergences": list}, nil
}
