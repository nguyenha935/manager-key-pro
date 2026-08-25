package store

import (
	"fmt"
	"strings"
)

// ListPagedInput carries every filter the log page supports. Zero values mean
// "no filter"; page is 1-based; page_size is clamped to [1,200].
type ListPagedInput struct {
	Page       int
	PageSize   int
	KeyID      string
	UserID     string
	Mode       string
	Provider   string
	Model      string // LIKE against model/alias
	Outcome    string
	Status     string // legacy v2 status column
	RequestID  string
	TraceID    string
	Account    string // upstream_account
	ErrorCode  string // mã lỗi đã phân loại (logging.Code*)
	FromMillis int64  // created_at >=
	ToMillis   int64  // created_at <
	// UnbilledOnly chỉ lấy lượt ĐÃ PHỤC VỤ (có token) mà không thu được tiền.
	// Đây là bộ lọc mà dòng "Cần xử lý" trên trang tổng quan trỏ tới; không có
	// nó thì admin không có đường nào xem danh sách đó.
	UnbilledOnly bool
}

// PagedLog is one row of the paged log view plus the server-computed display
// fields. KeyMasked and BaseURL are joined/computed here so no UI ever glues
// key parts or account metadata together itself (design §R11). KeyName is the
// human name the operator gave the key — the log must speak in the operator's
// vocabulary, not in generated ids.
type PagedLog struct {
	RequestLog
	KeyName   string
	KeyMasked string
	BaseURL   string
	// CredentialLabel là tên admin đã đặt cho credential CPA ("Kiro chính",
	// "Gorouter 2"…). Băm id của CPA là vô danh với con người, nên log phải gọi
	// credential bằng từ vựng của người vận hành, không phải bằng băm.
	CredentialLabel string
	// CredentialTail là 2 ký tự CUỐI của api-key (ghi lúc catalog import), để
	// hiển thị đúng dạng "sk******14" mà admin so khớp được key nào phục vụ.
	CredentialTail string
}

// ListPaged returns one page of logs, newest first, with the total row count
// for the same filter set.
func (r *RequestLogsRepo) ListPaged(in ListPagedInput) ([]PagedLog, int64, error) {
	where, args := logPageConds(in)
	cond := ""
	if len(where) > 0 {
		cond = " WHERE " + strings.Join(where, " AND ")
	}
	var total int64
	if errCount := r.db.sql.QueryRow(
		`SELECT COUNT(*) FROM request_logs l`+cond, args...).Scan(&total); errCount != nil {
		return nil, 0, fmt.Errorf("count logs: %w", errCount)
	}
	if in.PageSize <= 0 || in.PageSize > 200 {
		in.PageSize = 50
	}
	if in.Page <= 0 {
		in.Page = 1
	}
	offset := (in.Page - 1) * in.PageSize
	query := `SELECT ` + pagedLogColumns + `
		FROM request_logs l
		LEFT JOIN keys k ON k.id = l.key_id` + cond + `
		ORDER BY l.created_at DESC, l.id DESC
		LIMIT ? OFFSET ?`
	rows, errQuery := r.db.sql.Query(query, append(args, in.PageSize, offset)...)
	if errQuery != nil {
		return nil, 0, fmt.Errorf("query logs page: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]PagedLog, 0, in.PageSize)
	for rows.Next() {
		var item PagedLog
		if errScan := scanPagedLog(rows, &item); errScan != nil {
			return nil, 0, fmt.Errorf("scan log page: %w", errScan)
		}
		out = append(out, item)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, 0, fmt.Errorf("iterate log page: %w", errRows)
	}
	if errURLs := r.attachBaseURLs(out); errURLs != nil {
		return nil, 0, errURLs
	}
	return out, total, nil
}

func logPageConds(in ListPagedInput) ([]string, []any) {
	var conds []string
	var args []any
	if in.KeyID != "" {
		conds = append(conds, "l.key_id = ?")
		args = append(args, in.KeyID)
	}
	if in.UserID != "" {
		conds = append(conds, "l.user_id = ?")
		args = append(args, in.UserID)
	}
	if in.Mode != "" {
		conds = append(conds, "l.mode = ?")
		args = append(args, in.Mode)
	}
	if in.Provider != "" {
		conds = append(conds, "l.provider = ?")
		args = append(args, in.Provider)
	}
	if in.Model != "" {
		conds = append(conds, "(l.model LIKE ? OR l.alias LIKE ?)")
		args = append(args, "%"+in.Model+"%", "%"+in.Model+"%")
	}
	if in.Outcome != "" {
		conds = append(conds, "l.outcome = ?")
		args = append(args, in.Outcome)
	}
	if in.Status != "" {
		conds = append(conds, "l.status = ?")
		args = append(args, in.Status)
	}
	if in.RequestID != "" {
		conds = append(conds, "l.request_id = ?")
		args = append(args, in.RequestID)
	}
	if in.TraceID != "" {
		conds = append(conds, "l.trace_id = ?")
		args = append(args, in.TraceID)
	}
	if in.Account != "" {
		conds = append(conds, "l.upstream_account = ?")
		args = append(args, in.Account)
	}
	if in.FromMillis > 0 {
		conds = append(conds, "l.created_at >= ?")
		args = append(args, in.FromMillis)
	}
	if in.ToMillis > 0 {
		conds = append(conds, "l.created_at < ?")
		args = append(args, in.ToMillis)
	}
	if in.ErrorCode != "" {
		conds = append(conds, "l.error_code = ?")
		args = append(args, in.ErrorCode)
	}
	if in.UnbilledOnly {
		// "Đã phục vụ mà không thu được": có token thật, và usage_records của nó
		// không hàng nào billed. Đọc từ usage_records vì đó là bảng giữ cờ billed.
		conds = append(conds, `EXISTS (SELECT 1 FROM usage_records u
			WHERE u.request_id = l.request_id
			  AND u.input_tokens + u.output_tokens > 0
			  AND u.billed = 0)`)
	}
	return conds, args
}

// pagedLogColumns mirrors requestLogColumns with the l. aliases the JOIN
// needs, plus the masked key from the keys side. Keep in sync with
// requestLogColumns and scanRequestLog.
const pagedLogColumns = `l.id, COALESCE(l.request_id,''), COALESCE(l.trace_id,''),
	COALESCE(l.key_id,''), COALESCE(l.user_id,''), l.mode,
	COALESCE(l.model_requested, l.model, ''), COALESCE(l.model_served, l.model, ''),
	COALESCE(l.provider,''), COALESCE(l.source_format,''), l.stream,
	COALESCE(l.outcome,''), COALESCE(l.upstream_status,0), COALESCE(l.error_type,''),
	COALESCE(l.error_code,''), COALESCE(l.error_message,''),
	COALESCE(l.ttft_ms,0), COALESCE(l.latency_ms,0),
	l.input_tokens, l.output_tokens, l.reasoning_tokens, l.cached_tokens,
	l.cache_read_tokens, l.cache_creation_tokens, l.total_tokens, l.cost,
	l.quota_reserved, l.quota_charged, l.quota_refunded,
	COALESCE(l.key_package_id,''), COALESCE(l.alias,''), COALESCE(l.fallback_from,''),
	COALESCE(l.upstream_account,''),
	COALESCE(l.client_ip,''), COALESCE(l.request_context,''), COALESCE(l.response_body,''),
	COALESCE(l.started_at,0), COALESCE(l.completed_at,0), COALESCE(l.purge_after,0), l.created_at,
	COALESCE(NULLIF(k.name,''),'—'),
	CASE WHEN k.last4 IS NOT NULL AND k.last4 <> ''
		THEN COALESCE(k.prefix,'') || '******' || k.last4
		ELSE COALESCE(k.prefix,'') END`

func scanPagedLog(row interface{ Scan(...any) error }, out *PagedLog) error {
	return row.Scan(&out.ID, &out.RequestID, &out.TraceID,
		&out.KeyID, &out.UserID, &out.Mode,
		&out.ModelRequested, &out.ModelServed,
		&out.Provider, &out.SourceFormat, &out.Stream,
		&out.Outcome, &out.HTTPStatus, &out.ErrorType,
		&out.ErrorCode, &out.ErrorMessage,
		&out.TTFTMs, &out.LatencyMs,
		&out.InputTokens, &out.OutputTokens, &out.ReasoningTokens, &out.CachedTokens,
		&out.CacheReadTokens, &out.CacheCreationTokens, &out.TotalTokens, &out.Cost,
		&out.QuotaReserved, &out.QuotaCharged, &out.QuotaRefunded,
		&out.KeyPackageID, &out.Alias, &out.FallbackFrom, &out.UpstreamAccount,
		&out.ClientIP, &out.RequestExcerpt, &out.ResponseExcerpt,
		&out.StartedAt, &out.CompletedAt, &out.PurgeAfter, &out.CreatedAt,
		&out.KeyName, &out.KeyMasked)
}

// attachBaseURLs resolves each row's upstream account to its catalog base_url.
// The account id comes from the correlated usage_records row when there is
// one, falling back to request_logs' legacy v2 upstream_account column. Both
// the bare-auth-id and "provider:kind:id" forms map through the catalog's id.
// Two queries per page total, never row-wise.
func (r *RequestLogsRepo) attachBaseURLs(page []PagedLog) error {
	// Collect request ids whose account we need.
	requestIDs := make([]string, 0, len(page))
	haveLegacy := map[string]string{}
	for i := range page {
		if page[i].RequestID != "" {
			requestIDs = append(requestIDs, page[i].RequestID)
		}
	}
	if len(requestIDs) > 0 {
		placeholders := strings.TrimSuffix(strings.Repeat("?,", len(requestIDs)), ",")
		args := make([]any, 0, len(requestIDs))
		for _, id := range requestIDs {
			args = append(args, id)
		}
		rows, errQuery := r.db.sql.Query(
			`SELECT request_id, COALESCE(upstream_account,'') FROM usage_records
			 WHERE request_id IN (`+placeholders+`)`, args...)
		if errQuery != nil {
			return fmt.Errorf("query usage accounts: %w", errQuery)
		}
		for rows.Next() {
			var reqID, account string
			if errScan := rows.Scan(&reqID, &account); errScan != nil {
				rows.Close()
				return fmt.Errorf("scan usage account: %w", errScan)
			}
			if account != "" {
				haveLegacy[reqID] = account
			}
		}
		_ = rows.Close()
	}
	refs := make([]string, 0, len(page))
	seen := map[string]bool{}
	for i := range page {
		// Ưu tiên giá trị request_logs.upstream_account đã đọc từ DB: từ bản này
		// AttachUsage ghi thẳng vào đó. usage_records chỉ là đường dự phòng cho
		// hàng cũ (trước đây cột kia chỉ có giá trị ở 5/595 hàng).
		//
		// GIỮ NGUYÊN dạng đầy đủ "provider:kind:hash". Đó là dạng CPA đặt id và
		// cũng là dạng upstream_accounts.id lưu, nên cắt bớt vừa làm tra base_url
		// trượt hết vừa làm cột credential mất tiền tố provider.
		ref := strings.TrimSpace(page[i].UpstreamAccount)
		if ref == "" {
			ref = strings.TrimSpace(haveLegacy[page[i].RequestID])
		}
		page[i].UpstreamAccount = ref
		if ref == "" || seen[ref] {
			continue
		}
		seen[ref] = true
		refs = append(refs, ref)
	}
	if len(refs) == 0 {
		return nil
	}
	// Đọc CẢ BẢNG catalog (chục hàng, không phải nghìn) rồi khớp trong bộ nhớ theo
	// hai khoá: id đầy đủ và phần băm trơ. Hàng log cũ từng lưu dạng trơ, hàng mới
	// lưu dạng đầy đủ — một câu IN theo một dạng thì luôn trượt một nửa.
	rows, errQuery := r.db.sql.Query(
		`SELECT id, COALESCE(base_url,'') FROM upstream_accounts`)
	if errQuery != nil {
		return fmt.Errorf("query base urls: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	byID := map[string]string{}
	for rows.Next() {
		var id, baseURL string
		if errScan := rows.Scan(&id, &baseURL); errScan != nil {
			return fmt.Errorf("scan base url: %w", errScan)
		}
		byID[id] = baseURL
		if bare := bareAccountRef(id); bare != id {
			byID[bare] = baseURL
		}
	}
	if errRows := rows.Err(); errRows != nil {
		return fmt.Errorf("iterate base urls: %w", errRows)
	}
	labels := map[string]string{}
	tails := map[string]string{}
	if len(refs) > 0 {
		rows2, errMeta := r.db.sql.Query(
			`SELECT key, value FROM settings WHERE key LIKE 'upstream_label.%' OR key LIKE 'upstream_tail.%'`)
		if errMeta == nil {
			for rows2.Next() {
				var k, v string
				if errScan := rows2.Scan(&k, &v); errScan == nil && v != "" {
					switch {
					case strings.HasPrefix(k, "upstream_label."):
						labels[strings.TrimPrefix(k, "upstream_label.")] = v
					case strings.HasPrefix(k, "upstream_tail."):
						tails[strings.TrimPrefix(k, "upstream_tail.")] = v
					}
				}
			}
			_ = rows2.Close()
		}
	}
	for i := range page {
		ref := page[i].UpstreamAccount
		if url, ok := byID[ref]; ok {
			page[i].BaseURL = url
		} else {
			page[i].BaseURL = byID[bareAccountRef(ref)]
		}
		page[i].CredentialLabel = labels[ref]
		page[i].CredentialTail = tails[ref]
	}
	return nil
}

// bareAccountRef reduces "provider:kind:hash" to the bare hash, for matching
// legacy rows that stored only that part. It is NEVER used for display: the
// prefix is what tells an operator which provider served the call.
func bareAccountRef(ref string) string {
	ref = strings.TrimSpace(ref)
	if parts := strings.Split(ref, ":"); len(parts) == 3 {
		return parts[2]
	}
	return ref
}
