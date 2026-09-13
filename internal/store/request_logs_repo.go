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
	// RecoveredInputTokens là token VÀO plugin đọc lại được từ thân phản hồi khi
	// đường usage của host không mang nó về (xem logging/usage_recovery.go).
	// Cột RIÊNG, không cộng vào InputTokens: AttachUsage cộng dồn cột đó, nên ghi
	// chung một chỗ là mở đường cho việc đếm hai lần khi usage về muộn.
	RecoveredInputTokens int64
	// RecoveredOutputTokens là token RA đọc lại được — cùng khuôn và cùng lý do
	// như RecoveredInputTokens. Bản đầu của phần token-ra ghi thẳng vào
	// OutputTokens; đo được 367 hàng có usage về sau khi log sinh nên đường đua
	// "cứu rồi host lại cộng" là thật, không phải lý thuyết.
	RecoveredOutputTokens int64
	// RecoveredCacheReadTokens / RecoveredCacheCreationTokens là MARKER cho phần
	// CACHE plugin cứu được. SaveRecoveredInput ghi cache THẲNG vào hai cột chung
	// CacheReadTokens/CacheCreationTokens (để hiển thị ngay khi host im lặng) VÀ
	// ghi số đó vào hai marker này. AttachUsage cộng số host rồi trừ marker đúng
	// một lần — cùng khuôn RecoveredOutputTokens. Không có marker thì host về muộn
	// cộng dồn lên số cứu -> cache gấp đôi (đo 1.761 hàng trên hệ thật).
	RecoveredCacheReadTokens     int64
	RecoveredCacheCreationTokens int64
	// UsageSource: '' | host | body | estimated — xem migrate_v24.go.
	UsageSource   string
	Cost          int64
	QuotaReserved int64
	QuotaCharged  int64
	QuotaRefunded int64
	KeyPackageID  string
	Alias         string
	FallbackFrom  string
	// UpstreamAccount là credential CPA đã phục vụ request (id kiểu
	// "claude:apikey:fd74e9378020"). Từ bản này AttachUsage ghi thẳng vào hàng
	// log, nên bảng log không còn phải suy ra qua usage_records.
	UpstreamAccount string
	ClientIP        string
	RequestExcerpt  string
	ResponseExcerpt string
	// RequestBytes là ĐỘ DÀI THẬT của thân request (cột request_bytes, v25). Cần ở
	// đây vì hook request.complete tự đếm ngay trên đường phục vụ — không đợi janitor.
	RequestBytes int64
	// RequestChars là SỐ KÝ TỰ của thân request (v30) — nguồn của phép chia khi
	// phải tự đếm. 0 với hàng cũ, và bậc đếm rơi về RequestBytes cho nhóm đó.
	RequestChars int64
	// RequestHadCacheControl: thân request có dùng prompt caching (cache_control)
	// hay không, đọc ở intercept_before (v37). Khi true, request_bytes KHÔNG còn là
	// thước hợp lệ cho phần input host khai — thân chứa cả phần đã cache mà host
	// không tính vào input_tokens — nên mọi cửa gác plausibility phải tha hàng này.
	RequestHadCacheControl bool
	// ServedContentChars là số ký tự nội dung upstream ĐÃ TRẢ, cộng dồn theo từng
	// khung SSE (v30). Đây là chiều RA của phép tự đếm, và nó KHÔNG phụ thuộc trần
	// 64KB của cột response_body như phép đếm cũ.
	ServedContentChars int64
	// RequestPath / RequestKind: đường HTTP host nhận, và loại lượt gọi rút ra từ
	// nó. Kind rỗng đọc như "chat".
	RequestPath       string
	RequestKind       string
	StartedAt         int64
	CompletedAt       int64
	PurgeAfter        int64
	CreatedAt         int64
	UpstreamAttempted bool   `json:"upstream_attempted"`
	UpstreamServed    bool   `json:"upstream_served"`
	TokenSource       string `json:"token_source"`
	TokenQuality      string `json:"token_quality"`
	BillingStatus     string `json:"billing_status"`
	FinalErrorCode    string `json:"final_error_code"`

	// Display-only fields filled by AttachDisplayMeta (not DB columns).
	//
	// MỌI trang log — Log tổng, trang key, Tổng quan, trang người dùng — đọc
	// CHÍNH những field này, và chỉ AttachDisplayMeta ghi chúng. Trước đây mỗi
	// trang tự đi lấy: PagedLog khai lại BaseURL/CredentialTail (che field ở
	// đây), trang key gọi một resolver khác đọc thiếu nguồn dự phòng, còn Tổng
	// quan tự dựng SQL rồi lấy quota_charged làm cờ "đã thu". Ba nơi ra ba câu
	// trả lời khác nhau cho cùng một hàng log.
	BaseURL        string
	CredentialTail string
	// Billed nói lượt này có được tính vào hạn mức/ví hay không. KHÔNG phải cột
	// của request_logs và không nên là: một request có thể có nhiều usage record.
	// Sự thật nằm ở usage_records.billed — AttachDisplayMeta đi lấy nó.
	Billed bool
}

// RequestLogsRepo reads and writes the primary log rows.
type RequestLogsRepo struct{ db *DB }

// RequestLogs returns the repository handle.
func (d *DB) RequestLogs() *RequestLogsRepo { return &RequestLogsRepo{db: d} }

// OpenLogInput is what intercept_before knows when a request arrives.
// OutcomeCounted là kết quả của một lượt gọi ĐẾM TOKEN (/v1/messages/count_tokens,
// :countTokens). Nó không phải succeeded và cũng không phải failed: không lượt gọi
// upstream nào sinh token, nên mọi bậc thang phân loại đọc nó như "không có gì để
// phân loại". Xem requestKindFromPath ở internal/plugin/hooks.go.
const OutcomeCounted = "counted"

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
	// RequestBytes là ĐỘ DÀI THẬT của thân request, đo trước khi cắt và trước khi
	// lọc secret. Xem migrate_v25.go: nó là nguồn duy nhất cho phép đường tự đếm
	// đo đủ context của một prompt vượt trần 32KB.
	RequestBytes int64
	// RequestChars là SỐ KÝ TỰ của thân request, đo cùng chỗ với RequestBytes. Đây
	// là nguồn của phép chia khi phải tự đếm; RequestBytes chỉ còn là thước kiểm
	// chéo. Xem migrate_v30.go.
	RequestChars int64
	// RequestHadCacheControl: thân request có cache_control (prompt caching) hay
	// không, đo ở intercept_before. Tắt mọi cửa gác plausibility cho hàng này vì
	// request_bytes gồm cả phần đã cache mà host không tính vào input. Xem
	// migrate_v37.go.
	RequestHadCacheControl bool
	// RequestPath là đường HTTP host đã nhận (CPA gửi trong Metadata:"request_path").
	RequestPath string
	// RequestKind là loại lượt gọi rút ra từ đường đó: "chat" hoặc "count_tokens".
	// Rỗng nghĩa là chưa phân loại (hàng cũ) và mọi tầng đọc nó như "chat".
	RequestKind string
	PurgeAfter  int64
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
			request_bytes, request_chars, request_had_cache_control, request_path, request_kind,
			outcome, started_at, purge_after, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'in_flight', ?, ?, ?)
		ON CONFLICT(request_id) DO UPDATE SET
			-- Usage attaches facts only. Lifecycle fields are owned by Finalize
			-- and requeststate.Resolve; never rewrite the request outcome here.
			error_code = CASE WHEN excluded.output_tokens > 0
			                   AND request_logs.error_code IN ('no_tokens','upstream_no_reply','usage_missing')
			                  THEN NULL ELSE request_logs.error_code END,
			error_type = CASE WHEN excluded.output_tokens > 0
			                  AND request_logs.error_code IN ('no_tokens','upstream_no_reply','usage_missing')
			                 THEN NULL ELSE request_logs.error_type END,
			error_message = CASE WHEN excluded.output_tokens > 0
			                     AND request_logs.error_code IN ('no_tokens','upstream_no_reply','usage_missing')
			                    THEN NULL ELSE request_logs.error_message END,
			upstream_status = CASE WHEN excluded.output_tokens > 0
			                       AND request_logs.error_code IN ('no_tokens','upstream_no_reply','usage_missing')
			                      THEN NULL ELSE request_logs.upstream_status END,
			trace_id = COALESCE(excluded.trace_id, request_logs.trace_id),
			key_id = COALESCE(excluded.key_id, request_logs.key_id),
			user_id = COALESCE(excluded.user_id, request_logs.user_id),
			model_requested = COALESCE(excluded.model_requested, request_logs.model_requested),
			source_format = COALESCE(excluded.source_format, request_logs.source_format),
			stream = excluded.stream,
			client_ip = COALESCE(excluded.client_ip, request_logs.client_ip),
			request_context = COALESCE(excluded.request_context, request_logs.request_context),
			-- GIỮ số lớn hơn, không ghi đè: Open là UPSERT và chạy lại được (CPA
			-- dispatch mỗi model execution trên cùng request_id). Lần sau có thể
			-- mang 0 — hook không đọc được thân, hoặc một đường khác mở lại hàng —
			-- và ghi đè bằng 0 là xoá mất số đo duy nhất của prompt đó.
			request_bytes = MAX(COALESCE(request_logs.request_bytes,0),
			                    COALESCE(excluded.request_bytes,0)),
			request_chars = MAX(COALESCE(request_logs.request_chars,0),
			                    COALESCE(excluded.request_chars,0)),
			-- MAX như request_bytes: một khi đã phát hiện cache_control thì giữ, dù
			-- lần mở lại sau (hook không đọc được thân) mang 0. cache_control là sự
			-- thật của prompt, không đổi giữa các lần dispatch cùng request_id.
			request_had_cache_control = MAX(COALESCE(request_logs.request_had_cache_control,0),
			                                COALESCE(excluded.request_had_cache_control,0)),
			request_path = COALESCE(excluded.request_path, request_logs.request_path),
			request_kind = COALESCE(excluded.request_kind, request_logs.request_kind),
			started_at = COALESCE(request_logs.started_at, excluded.started_at)`,
		in.RequestID, nullIfEmpty(in.TraceID), nullIfEmpty(in.KeyID), nullIfEmpty(in.UserID),
		in.Mode, nullIfEmpty(in.ModelRequested), nullIfEmpty(in.SourceFormat), boolToInt(in.Stream),
		nullIfEmpty(in.ClientIP), nullIfEmpty(in.RequestExcerpt), in.RequestBytes,
		in.RequestChars, boolToInt(in.RequestHadCacheControl), nullIfEmpty(in.RequestPath),
		nullIfEmpty(in.RequestKind), now, nullIfZero(in.PurgeAfter), now)
	if errExec != nil {
		return fmt.Errorf("open request log: %w", errExec)
	}
	return nil
}

// MarkUpstreamAttempted records the first point at which CPA has selected a
// credential and is about to call upstream. This is intentionally separate
// from outcome: an attempted request may later fail, be canceled, or have no
// usage record at all.
func (r *RequestLogsRepo) MarkUpstreamAttempted(requestID string) error {
	if strings.TrimSpace(requestID) == "" {
		return nil
	}
	_, err := r.db.sql.Exec(`UPDATE request_logs SET upstream_attempted = 1 WHERE request_id = ?`, requestID)
	if err != nil {
		return fmt.Errorf("mark upstream attempted: %w", err)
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
	UpstreamServed  bool
	TokenSource     string
	TokenQuality    string
	// KHÔNG có billing_status ở đây, và đó là chủ đích — cùng lý do như trường lỗi
	// bên dưới.
	//
	// billing_status là KẾT LUẬN "đã thu chưa", và nguồn chuẩn của nó là
	// request_settlements. AttachUsage là đường BẰNG CHỨNG: nó chỉ mang token của
	// một lượt gọi về. Trước bản này nó vẫn ghi cột đó bằng nhãn của
	// NormalizeAndValidateUsage — mà hàm ấy gọi requeststate.Resolve KHÔNG đặt
	// UsageBilled, nên nhãn luôn là 'unverified'.
	//
	// Hai hook chạy trên hai hàng đợi không ràng buộc thứ tự, nên cái ghi sau
	// thắng: đo trên hệ thật 2026-09-12 sau deploy, 3/4 hàng non-stream ra
	// 'charged' còn 1 hàng (cd3e1de5, cost_micro=319.750, usage về ...713 /
	// Finalize ...760 / settle ...813) ra 'unverified'. Cùng một đường, chỉ khác
	// thứ tự đáp.
	//
	// Bỏ hẳn trường thay vì bỏ ghi: còn trường thì người sau lại điền.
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
			upstream_account, upstream_served, token_source, token_quality, created_at)
		VALUES (?, 'standard', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(request_id) DO UPDATE SET
			-- request.complete có thể về TRƯỚC usage record cuối (hai hook đi trên
			-- hai hàng đợi). Lúc đó AnyTokensServed chưa thấy token nào nên nó đánh
			-- no_tokens; usage về sau mới đem token thật tới. Nhãn đó ra đời trước
			-- số liệu, tức là sai — lượt gọi này vừa chứng minh điều ngược lại.
			-- Nhóm nhãn SUY RA KHI CHƯA CÓ DỮ LIỆU: cả bốn sinh ra vì
			-- request.complete chạy trước usage record nên chưa thấy token nào.
			-- Usage này chứng minh ngược lại ⇒ xoá cả nhóm, không chỉ no_tokens.
			-- ('upstream_no_reply' từng để lại hàng succeeded/200 mang 194k token
			--  mà bảng log vẫn nói "upstream không trả lời". 'usage_missing' cùng
			--  loại: đo được hàng 38487 nói "Mất số liệu usage" trong khi attempt
			--  của nó succeeded, có 166.288 in + 540 out và đã thu 929.432.)
			--
			-- 'retry_succeeded' KHÔNG được suy ra ở đây. Nó là khẳng định về CHUỖI
			-- attempt ("đã có lượt lỗi rồi lượt sau mới thành công"), mà usage record
			-- này không mang thông tin đó. Đo trên dữ liệu thật: 23/24 hàng mang nhãn
			-- này chỉ có ĐÚNG MỘT attempt succeeded không mã lỗi — tức nhãn bịa ra
			-- một lần thử lại chưa từng xảy ra, và modal mở lên không có log lỗi nào
			-- để hiện. Ngược lại 1497 request thử lại THẬT thì nhãn rỗng. Việc gán
			-- nhãn này chuyển sang ReconcileRetryLabels, nơi đọc được request_attempts.
			error_code = CASE
			               WHEN request_logs.error_code IN ('no_tokens','upstream_no_reply','usage_missing')
			                    AND (excluded.total_tokens > 0 OR excluded.cost > 0)
			               THEN NULL
			               WHEN request_logs.outcome IN ('failed','rejected')
			                    AND (excluded.total_tokens > 0 OR excluded.cost > 0)
			               THEN NULL
			-- 'canceled' KHÔNG hạ thành succeeded (client thật sự đã
			               -- ngắt), nhưng phải phân biệt ngắt-khi-chưa-có-gì với
			               -- ngắt-SAU-KHI-đã-nhận-kết-quả: 173 hàng "Client ngắt"
			               -- đang mang 54 triệu token và 296 credit đã thu, đọc như
			               -- thể mất trắng.
			               WHEN request_logs.outcome = 'canceled'
			                    AND (excluded.output_tokens > 0 OR excluded.reasoning_tokens > 0)
			               THEN 'client_canceled_after_serve'
			               ELSE request_logs.error_code END,
			error_type = CASE
			               WHEN request_logs.error_code IN ('no_tokens','upstream_no_reply','usage_missing')
			                    AND (excluded.total_tokens > 0 OR excluded.cost > 0)
			               THEN NULL
			               WHEN request_logs.outcome IN ('failed','rejected')
			                    AND (excluded.total_tokens > 0 OR excluded.cost > 0)
			               THEN NULL
			               ELSE request_logs.error_type END,
			error_message = CASE WHEN request_logs.error_code IN ('no_tokens','upstream_no_reply','usage_missing')
			                          AND (excluded.total_tokens > 0 OR excluded.cost > 0)
			                     THEN NULL ELSE request_logs.error_message END,
			-- "Thất bại mà vẫn có token, vẫn có credit": request.complete có thể
			-- chạy TRƯỚC usage record (hai hàng đợi khác nhau), nên lúc đó nó chưa
			-- có bằng chứng nào để hạ kết quả. Usage này CHÍNH LÀ bằng chứng: một
			-- lượt đã phục vụ thật. Kết quả cuối theo tiền/token, không theo câu
			-- lỗi của lượt đầu. Chỉ đụng hàng đang failed/rejected — 'canceled' giữ
			-- nguyên vì client tự ngắt là sự thật khác.
			outcome = CASE WHEN request_logs.outcome = 'failed'
			                    AND request_logs.error_code IN ('no_tokens','upstream_no_reply','usage_missing')
			                    AND (excluded.total_tokens > 0 OR excluded.cost > 0)
			               THEN 'succeeded' ELSE request_logs.outcome END,
			upstream_status = CASE WHEN request_logs.error_code IN ('no_tokens','upstream_no_reply','usage_missing')
			                            AND (excluded.total_tokens > 0 OR excluded.cost > 0)
			                       THEN NULL ELSE request_logs.upstream_status END,
			-- Lifecycle is resolved by requeststate after facts are attached. Keep
			-- the existing request outcome and service evidence here; usage alone
			-- must never turn an input-only canceled request into served.
			outcome = request_logs.outcome,
			upstream_served = request_logs.upstream_served,
			upstream_account = COALESCE(excluded.upstream_account, request_logs.upstream_account),
			provider = COALESCE(excluded.provider, request_logs.provider),
			model_served = COALESCE(excluded.model_served, request_logs.model_served),
			alias = COALESCE(excluded.alias, request_logs.alias),
			key_package_id = COALESCE(excluded.key_package_id, request_logs.key_package_id),
			input_tokens = request_logs.input_tokens + `+hostInputSQL("input_tokens")+`,
			-- output_tokens KHÔNG cộng ở đây: nó được tính lại phía dưới có kèm
			-- vế trừ recovered_output_tokens. SaveRecoveredOutput ghi phần cứu
			-- THẲNG vào output_tokens (khác token vào, vốn nằm ở cột riêng), nên
			-- cột này phải trừ phần cứu khi host khai số thật. Gán hai lần thì
			-- SQLite lấy lần cuối; để lại lần cộng trơn ở đây chỉ là mã chết dễ
			-- gây hiểu là output không bao giờ trừ.
			reasoning_tokens = request_logs.reasoning_tokens + excluded.reasoning_tokens,
			cached_tokens = request_logs.cached_tokens + `+hostInputSQL("cached_tokens")+`,
			-- CACHE ĐI ĐÚNG KHUÔN output_tokens Ở DƯỚI: cộng số host rồi TRỪ phần cứu
			-- đúng một lần. SaveRecoveredInput ghi phần cứu THẲNG vào hai cột chung
			-- cache_read_tokens/cache_creation_tokens (để hiển thị ngay khi host im
			-- lặng) KÈM marker recovered_cache_*. Không trừ marker thì host về muộn
			-- cộng dồn lên số cứu -> GẤP ĐÔI (đo 1.761 hàng: 9545ef45 cache_read
			-- 19.958 = 2×9.979). Marker zero sau lần trừ đầu nên host publish nhiều
			-- model (PublishAdditionalModel) vẫn cộng dồn hợp lệ, không mất vế nào.
			--
			-- Gác theo hostInputSQL > 0: host không khai cache (hoặc khai bị thước
			-- request_bytes loại) thì GIỮ số cứu, không trừ — đúng chiều của output.
			cache_read_tokens = request_logs.cache_read_tokens + `+hostInputSQL("cache_read_tokens")+`
			                    - CASE WHEN `+hostInputSQL("cache_read_tokens")+` > 0
			                           THEN COALESCE(request_logs.recovered_cache_read_tokens,0)
			                           ELSE 0 END,
			recovered_cache_read_tokens = CASE WHEN `+hostInputSQL("cache_read_tokens")+` > 0 THEN 0
			                                   ELSE COALESCE(request_logs.recovered_cache_read_tokens,0) END,
			cache_creation_tokens = request_logs.cache_creation_tokens + `+hostInputSQL("cache_creation_tokens")+`
			                        - CASE WHEN `+hostInputSQL("cache_creation_tokens")+` > 0
			                               THEN COALESCE(request_logs.recovered_cache_creation_tokens,0)
			                               ELSE 0 END,
			recovered_cache_creation_tokens = CASE WHEN `+hostInputSQL("cache_creation_tokens")+` > 0 THEN 0
			                                       ELSE COALESCE(request_logs.recovered_cache_creation_tokens,0) END,
			-- Usage của host về SAU lúc plugin đã cứu token vào: hai đường nói về
			-- CÙNG một lượng token, nên giữ cả hai là đếm hai lần. Số của host
			-- thắng — nó là nguồn tính tiền, phần cứu chỉ là bản đọc lại từ thân
			-- phản hồi. Trừ phần cứu ra khỏi tổng rồi xoá nó đi.
			--
			-- Đo được hàng 39624 (22:44:35) có in 159.358 VÀ cứu 117.508 cho cùng
			-- một lượt gọi. Bản trước chữa hậu quả bằng một vòng dọn ở janitor,
			-- nhưng đường sinh vẫn hở nên nó thấy hàng mới mỗi nhịp — đây là chỗ
			-- bịt, và vòng dọn đó đã bỏ.
			-- KIỂM CHÉO TRƯỚC KHI TIN. Mọi con số VÀO của record đang tới đi qua
			-- hostInputSQL/hostTotalSQL: lệch thước request_bytes quá ngưỡng thì phần
			-- vào bị loại và chỉ phần RA được nhận. Xem plausibility.go — 107 hàng
			-- hermesgate khai 20 token cho 500.312 byte, và luật "số của host thắng"
			-- ngay dưới đây là thứ biến 125.000 token đếm được thành 20.
			total_tokens = request_logs.total_tokens + `+hostTotalSQL()+`
			               - CASE WHEN `+hostInputSQL("input_tokens")+` > 0
			                      THEN COALESCE(request_logs.recovered_input_tokens,0)
			                      ELSE 0 END
			               -- Cùng luật cho token RA. AttachUsage CỘNG DỒN output_tokens
			               -- nên phần cứu token ra phải được trừ ra khi host khai số
			               -- thật — không trừ là cứ mỗi usage về muộn lại nhân đôi
			               -- token ra của hàng đó (đường đua đo được ở 367 hàng).
			               - CASE WHEN excluded.output_tokens > 0
			                      THEN COALESCE(request_logs.recovered_output_tokens,0)
			                      ELSE 0 END,
			recovered_input_tokens = CASE WHEN `+hostInputSQL("input_tokens")+` > 0 THEN 0
			                              ELSE COALESCE(request_logs.recovered_input_tokens,0) END,
			-- NGUỒN của con số, ghi cùng lúc với con số. Đường của host là nguồn
			-- tin cậy nhất nên nó GHI ĐÈ mọi nhãn thấp hơn ('body'/'estimated'),
			-- đúng như hai vế trừ ở trên xoá phần plugin tự đọc khi số thật về.
			-- Chỉ đóng dấu khi thật sự có số: một usage record 0 token không nói
			-- gì về nguồn, và dán 'host' lên nó là khẳng định host đã đo được —
			-- đúng thứ đang sai với nhóm hàng thiếu số liệu.
			--
			-- Số khai KHÔNG QUA KIỂM CHÉO cũng không được đóng dấu 'host': nhãn đi
			-- theo CON SỐ, và con số đó đã bị loại ở mọi cột trên. Dán 'host' lên nó
			-- là nói rằng nhà cung cấp đã đo được, rồi trang chi tiết mất luôn câu
			-- "plugin tự đếm" — mất chính chỗ admin phân biệt số đo với số suy ra.
			usage_source = CASE
			    WHEN `+hostInputSQL("input_tokens")+` + COALESCE(excluded.output_tokens,0)
			         + `+hostInputSQL("cache_read_tokens")+`
			         + `+hostInputSQL("cache_creation_tokens")+` > 0
			    THEN 'host'
			    ELSE request_logs.usage_source END,
			output_tokens = request_logs.output_tokens + excluded.output_tokens
			                - CASE WHEN excluded.output_tokens > 0
			                       THEN COALESCE(request_logs.recovered_output_tokens,0)
			                       ELSE 0 END,
			recovered_output_tokens = CASE WHEN excluded.output_tokens > 0 THEN 0
			                                ELSE COALESCE(request_logs.recovered_output_tokens,0) END,
			-- cost CỘNG DỒN vì một model execution publish nhiều usage record
			-- (PublishAdditionalModel) — xem migrate_v32. NHƯNG trên đường host, con
			-- số cộng dồn ở đây là TRUNG GIAN: nó có thể đọng lại số ước lượng đường
			-- tự đọc đã SET trước đó (est + host, đúng motif 1.073 hàng đôi). Ngay
			-- SAU câu này handleUsage dán request_logs.cost = SettledCost qua
			-- SetSettledCost — cửa kết toán là nguồn chuẩn, cost_micro của nó là số
			-- đã chốt của CẢ request, nên số dán đó đè lại giá trị trung gian này về
			-- đúng sổ cái. Giữ vế cộng dồn cho đường KHÔNG qua cửa (test tầng store,
			-- hàng chưa có settlement) vẫn ghi nhận được cost đưa vào.
			cost = request_logs.cost + excluded.cost,
			quota_charged = request_logs.quota_charged + excluded.quota_charged,
			quota_refunded = request_logs.quota_refunded + excluded.quota_refunded,
			ttft_ms = COALESCE(request_logs.ttft_ms, excluded.ttft_ms),
			latency_ms = COALESCE(excluded.latency_ms, request_logs.latency_ms),
			status = COALESCE(excluded.status, request_logs.status),
			fallback_from = COALESCE(excluded.fallback_from, request_logs.fallback_from),
			upstream_served = request_logs.upstream_served,
			token_source = CASE WHEN excluded.token_source = 'host' THEN 'host' ELSE COALESCE(request_logs.token_source, excluded.token_source) END,
			token_quality = COALESCE(excluded.token_quality, request_logs.token_quality)`,
		in.RequestID, nullIfEmpty(in.Provider), nullIfEmpty(in.ModelServed),
		nullIfEmpty(in.Alias), nullIfEmpty(in.KeyPackageID),
		in.InputTokens, in.OutputTokens, in.ReasoningTokens, in.CachedTokens,
		in.CacheReadTokens, in.CacheCreationTokens, in.TotalTokens, in.Cost,
		in.QuotaCharged, in.QuotaRefunded, nullIfZero(in.TTFTMs), nullIfZero(in.LatencyMs),
		nullIfEmpty(in.Status), nullIfEmpty(in.FallbackFrom),
		nullIfEmpty(in.UpstreamAccount), boolToInt(in.UpstreamServed), nullIfEmpty(in.TokenSource),
		nullIfEmpty(in.TokenQuality), Now())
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
	// HostErrorMessage là câu lỗi HOST gửi kèm request.complete, nguyên văn (đã
	// lọc secret). KHÁC ErrorMessage: cột kia là câu HIỂN THỊ, do plugin viết và
	// được phép đổi mỗi lần gán nhãn lại; cột này là BẰNG CHỨNG và không bao giờ
	// được ghi lần thứ hai. Xem migrate v23 để biết vòng tròn nó cắt.
	HostErrorMessage  string
	LatencyMs         int64
	UpstreamAttempted bool
	UpstreamServed    bool
	TokenSource       string
	TokenQuality      string
	BillingStatus     string
	FinalErrorCode    string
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
		error_code, error_message, host_error_message, latency_ms, completed_at, created_at,
		upstream_attempted, upstream_served, token_source, token_quality, billing_status, final_error_code)
		VALUES (?, 'standard', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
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
			-- host_error_message thì NGƯỢC LẠI: chỉ điền khi còn trống.
			--
			-- Nó là BẰNG CHỨNG, không phải kết luận. request.complete có thể chạy
			-- nhiều lần cho một request (host dispatch mỗi model execution), và câu
			-- của lần đầu là câu gần nhất với nguyên nhân thật. Ghi đè nó là tái tạo
			-- đúng vòng tròn mà v23 vừa cắt, chỉ ở một cột khác.
			host_error_message = COALESCE(request_logs.host_error_message,
			                              excluded.host_error_message),
			latency_ms = COALESCE(excluded.latency_ms, request_logs.latency_ms),
			-- completed_at là mốc sự kiện đầu tiên request kết thúc. Các đường usage
			-- và recompute có thể chạy sau đó; không được biến lần tính lại thành mốc
			-- kết thúc mới, nếu không latency và thứ tự bằng chứng bị bịa lại.
			completed_at = COALESCE(request_logs.completed_at, excluded.completed_at),
			upstream_attempted = MAX(request_logs.upstream_attempted, excluded.upstream_attempted),
			upstream_served = MAX(request_logs.upstream_served, excluded.upstream_served),
			token_source = COALESCE(excluded.token_source, request_logs.token_source),
			token_quality = COALESCE(excluded.token_quality, request_logs.token_quality),
			-- NHÃN 'ĐÃ THU' HỎI SỔ CÁI TRONG CHÍNH CÂU GHI NÀY, không nhận từ bên gọi.
			--
			-- Người gọi phải ĐỌC sổ cái rồi mới GHI, và giữa hai bước đó goroutine kia
			-- kịp chốt tiền: recomputeRequestState của usage.handle đọc lúc sổ cái còn
			-- trống (ra 'unverified') rồi ghi đè lên nhãn 'charged' mà request.complete
			-- vừa ghi xong. Đo trên hệ thật 2026-09-12 sau deploy 11:12: hàng 6b0d9ed5
			-- usage ...607 / Finalize ...680 / settle ...743, cost_micro 269.245, nhãn
			-- đọng 'unverified'. Không thứ tự nào của hai hook chữa được — cửa sổ nằm
			-- GIỮA lần đọc và lần ghi của cùng một lời gọi.
			--
			-- SQLite chạy câu này nguyên tử, nên hỏi ngay tại đây thì không còn cửa sổ:
			-- chốt rồi là 'charged', chưa chốt thì giữ nhãn của bậc thang lifecycle
			-- (held/released/not_applicable/unverified) do bên gọi đưa xuống.
			billing_status = CASE
				WHEN EXISTS (SELECT 1 FROM request_settlements
				              WHERE request_id = excluded.request_id AND cost_micro > 0)
				THEN 'charged'
				ELSE COALESCE(excluded.billing_status, request_logs.billing_status) END,
			final_error_code = COALESCE(excluded.final_error_code, request_logs.final_error_code)`,
		in.RequestID, nullIfEmpty(in.Outcome), in.HTTPStatus, nullIfEmpty(in.ErrorType),
		nullIfEmpty(in.ErrorCode), nullIfEmpty(in.ErrorMessage),
		nullIfEmpty(in.HostErrorMessage), nullIfZero(in.LatencyMs),
		now, now, boolToInt(in.UpstreamAttempted), boolToInt(in.UpstreamServed),
		nullIfEmpty(in.TokenSource), nullIfEmpty(in.TokenQuality), nullIfEmpty(in.BillingStatus),
		nullIfEmpty(in.FinalErrorCode))
	if errExec != nil {
		return fmt.Errorf("finalize request log: %w", errExec)
	}
	return nil
}

// SetResponseBody stores the captured response body of a finished call.
// Full mode only — the column exists for it and the purge job blanks it.
// SetResponseBody ghi thân phản hồi KHÔNG stream, kèm số ký tự nội dung nó mang.
//
// GHI ĐÈ chứ không cộng dồn cho bộ đếm: đường này nhận CẢ thân trong một lần, nên
// cộng dồn là cộng thêm vào một con số có thể đã được đường stream ghi cho cùng
// request. Một lượt gọi chỉ đi một trong hai đường, nhưng CPA gọi lại hook được
// (retry ở tầng trên), và ghi đè thì lần nào cũng ra đúng con số của thân hiện có.
func (r *RequestLogsRepo) SetResponseBody(requestID, body string, contentChars int64) error {
	if requestID == "" || body == "" {
		return nil
	}
	if contentChars < 0 {
		contentChars = 0
	}
	_, errExec := r.db.sql.Exec(`
		UPDATE request_logs
		   SET response_body = ?,
		       served_content_chars = ?
		 WHERE request_id = ?`,
		body, contentChars, requestID)
	if errExec != nil {
		return fmt.Errorf("set response body: %w", errExec)
	}
	return nil
}

// responseBodyHead/Tail bound the reassembled streaming body per row.
//
// Phần được GIỮ là đầu + ĐUÔI, không phải một cửa sổ tính từ đầu. Với SSE kiểu
// OpenAI, khối "usage" nằm ở frame CUỐI của stream, nên bản giữ-đầu-bỏ-đuôi cắt
// đúng thứ duy nhất mà usage_recovery cần. Đo trên DB thật sau Q58: 144 hàng
// chạm trần 65.536 byte; hai hàng 499 trong nhóm (52381 với 241 frame suy luận
// trong 239 giây, và 52305) không còn "completion_tokens" nên token ra không bao
// giờ đọc lại được, trong khi hàng 50957 chỉ 819 byte — không chạm trần — còn
// nguyên frame usage và cứu được đủ token. Quan hệ nghịch: stream càng dài, càng
// đắt, thì càng chắc chắn mất số.
//
// Đầu giữ để chẩn đoán (frame mở stream, câu lỗi đầu tiên), đuôi giữ để lấy số.
const responseBodyHead = 32 * 1024
const responseBodyTail = 32 * 1024

// BodyTruncSuffix là nhãn logging.capExcerpt gắn vào CUỐI một thân bị chặn ở
// trần MaxBodyCapture.
//
// Khai ở store chứ không ở logging vì cả hai tầng cần nó và chiều import là
// logging → store: migration v25 phải nhận ra "chuỗi này đã bị cắt" để không
// điền độ dài của cái trần vào cột request_bytes, còn capExcerpt là chỗ gắn nó.
// Hai bản chuỗi ở hai tầng thì sớm muộn cũng lệch, và khi lệch thì migration
// điền 8.195 làm số đo thật của một prompt 104.324 token.
const BodyTruncSuffix = "…[truncated]"

// requestTruncMarker là BodyTruncSuffix dưới dạng an toàn cho một mẫu LIKE:
// '%' và '_' trong chuỗi sẽ là ký tự đại diện. Chuỗi hiện tại không có ký tự
// nào như vậy; hằng này giữ chỗ để một lần sửa nhãn không âm thầm biến mẫu LIKE
// thành mẫu khớp mọi hàng.
const requestTruncMarker = BodyTruncSuffix

// bodyTruncMarker nằm giữa hai nửa được giữ. Nó là một DÒNG RIÊNG và không bắt
// đầu bằng '{', nên jsonPayloads bỏ qua nó như mọi dòng không phải JSON — và
// admin thấy rõ thân đã bị cắt thay vì đoán.
const bodyTruncMarker = `...[thân bị cắt giữa: giữ đầu và đuôi]...`

// AppendResponseBody reassembles a streamed response from its intercepted
// chunks, in arrival order. Streaming responses are line-oriented SSE frames,
// so newline-joining keeps them readable in the detail view.
//
// Thân sau khi nối được tính MỘT LẦN trong một truy vấn con rồi mới đem cắt.
// Viết thẳng biểu thức nối vào cả năm chỗ của khối CASE cũng ra kết quả đúng,
// nhưng khi đó một lần sửa lệch giữa các bản sao là ghi sai thân của mọi request
// — và SQLite phải dựng lại chuỗi 64KB năm lượt cho mỗi chunk.
// AppendResponseBody nối một khung SSE vào thân đã lưu VÀ cộng dồn số ký tự nội
// dung khung đó mang.
//
// Hai việc trong MỘT câu UPDATE, không phải hai câu. Mỗi khung SSE là một lần giành
// khoá ghi SQLite, và đường này đã là nguồn nghẽn khoá lớn nhất của plugin (đo
// 2026-09-05: 2,767ms mỗi lần ở mức trần thân, ~917 nghìn lần trong 15 ngày, và cả
// 13 lần khoá vỡ trong 30 ngày đều trong cửa sổ có nó chạy dày). Thêm một câu riêng
// cho bộ đếm là nhân đôi con số đó để lấy một cột.
//
// VÌ SAO PHẢI CỘNG DỒN thay vì đếm lại thân lúc kết thúc: cột response_body bị chặn
// ở 64KB (đầu 32 + đuôi 32), nên đếm lại trên nó là đếm thiếu đúng phần giữa đã cắt.
// Sai số một chiều và luôn về phía thất thu — stream càng dài càng thiếu.
func (r *RequestLogsRepo) AppendResponseBody(requestID, chunk string, contentChars int64) error {
	if requestID == "" || chunk == "" {
		return nil
	}
	if contentChars < 0 {
		contentChars = 0
	}
	// Thân đang lưu luôn đã bị chặn ở lần nối trước, nên chuỗi trung gian không
	// bao giờ lớn hơn (đầu + đuôi + marker + một chunk).
	_, errExec := r.db.sql.Exec(`
		UPDATE request_logs SET response_body = (
		    SELECT CASE WHEN length(joined) <= :head + :tail THEN joined
		                ELSE substr(joined, 1, :head)
		                     || char(10) || :marker || char(10)
		                     || substr(joined, length(joined) - :tail + 1)
		           END
		      FROM (SELECT COALESCE(request_logs.response_body,'')
		                   || CASE WHEN COALESCE(request_logs.response_body,'') = ''
		                           THEN '' ELSE char(10) END
		                   || :chunk AS joined)
		),
		    served_content_chars = COALESCE(served_content_chars,0) + :chars
		WHERE request_id = :rid`,
		sql.Named("head", responseBodyHead),
		sql.Named("tail", responseBodyTail),
		sql.Named("marker", bodyTruncMarker),
		sql.Named("chunk", chunk),
		sql.Named("chars", contentChars),
		sql.Named("rid", requestID))
	if errExec != nil {
		return fmt.Errorf("append response body: %w", errExec)
	}
	return nil
}

// RecoveredInput là kết quả một lần đọc lại token vào từ thân phản hồi, đã sẵn
// sàng để ghi. Đúng hình dạng logging.RecoveredUsage trả về, nhưng tầng store
// không import tầng logging nên nó được khai lại ở đây.
type RecoveredInput struct {
	RequestID string
	// CacheSeparate: hình dạng usage đọc được thuộc họ mà cache TÁCH RỜI input.
	// Đọc từ TÊN TRƯỜNG ở tầng logging, không suy từ độ lớn con số — xem chú thích
	// trong SaveRecoveredInput.
	CacheSeparate       bool
	InputTokens         int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	// OutputTokens là token RA đọc lại được, ghi vào CỘT RIÊNG
	// recovered_output_tokens — đúng khuôn token vào.
	//
	// Bản đầu ghi thẳng vào output_tokens với lý do "host không có đường nào khác
	// mang token ra về cho hàng này". Lý do đó ĐO LÀ SAI: 367 hàng trên DB thật có
	// usage record về SAU khi hàng log sinh (trễ ~1,2s), và AttachUsage cộng dồn
	// output_tokens. Tức là guard "chỉ ghi khi cột đang 0" không chặn được gì — nó
	// chỉ chặn cứu TRƯỚC, còn cứu TRƯỚC rồi host cộng SAU (hàng 39624 đã xảy ra
	// đúng thế với token vào: in 159.358 VÀ cứu 117.508 cho cùng một lượt) thì không
	// ai trừ lại. Phải có bookkeeping như token vào đã có.
	OutputTokens int64
}

// SaveRecoveredOutput ghi token RA đọc lại được vào chính cột output_tokens.
//
// Tách khỏi SaveRecoveredInput vì hai chiều độc lập: một thân có thể cứu được
// token ra mà không cứu được token vào (nhập nhằng) và ngược lại. Gộp chung thì
// một chiều nhập nhằng sẽ chặn luôn chiều kia.
//
// Guard output_tokens = 0 làm hàm idempotent và chặn đè lên số của host: nếu
// usage về giữa lúc đọc, câu UPDATE không khớp hàng nào.
//
// NGOẠI LỆ: phần output do CHÍNH PLUGIN đã ghi thì được thay. Số ước lượng ghi
// vào cả output_tokens lẫn recovered_output_tokens, nên guard "output_tokens = 0"
// một mình khoá luôn nó — hàng nào đã tự đếm thì không bao giờ nhận được số ĐỌC
// ĐƯỢC từ thân nữa, cùng lớp lỗi đã đo ở chiều VÀO (hàng 77538 giữ 8.195 trong
// khi thân khai 104.324).
//
// Phép thử là HÌNH DẠNG, không phải nhãn: output_tokens = recovered_output_tokens
// nghĩa là toàn bộ con số đang nằm đó do plugin ghi (0 = 0 là hàng còn trắng).
// Host khai thì AttachUsage đặt recovered_output_tokens về 0 và để output_tokens
// dương, nên vế này chặn đúng nhóm phải chặn.
//
// Vì sao KHÔNG đọc usage_source = 'estimated': hai chiều được ghi bởi hai hàm
// riêng, và chiều VÀO chạy trước đã hạ nhãn xuống 'body' — guard đọc nhãn thành
// ra phụ thuộc thứ tự gọi, và nó ĐÃ đỏ đúng ở đó khi em thử.
func (r *RequestLogsRepo) SaveRecoveredOutput(requestID string, outputTokens int64) (bool, error) {
	if requestID == "" || outputTokens <= 0 {
		return false, nil
	}
	result, errExec := r.db.sql.Exec(`
		UPDATE request_logs
		   SET recovered_output_tokens = ?,
		       output_tokens = ?,
		       -- Cùng nhãn với chiều VÀO: số đọc lại từ thân. Chỉ nâng khi nhãn
		       -- hiện tại chưa phải 'host' — hàng có thể đã nhận số vào của host
		       -- mà vẫn thiếu token ra (đo được 15 hàng), và khi đó nguồn của HÀNG
		       -- vẫn là host: hạ xuống 'body' là nói dối về con số lớn hơn.
		       usage_source = CASE WHEN COALESCE(usage_source,'') = 'host'
		                           THEN usage_source ELSE 'body' END,
		       -- Trừ phần đã ghi trước khi cộng phần mới, cùng khuôn chiều VÀO và
		       -- cùng khuôn AttachUsage: cột này đã cộng số ước lượng một lần rồi.
		       total_tokens = COALESCE(total_tokens,0) + ?
		                      - COALESCE(recovered_output_tokens,0)
		 WHERE request_id = ?
		   AND COALESCE(output_tokens,0) = COALESCE(recovered_output_tokens,0)`,
		outputTokens, outputTokens, outputTokens, requestID)
	if errExec != nil {
		return false, fmt.Errorf("save recovered output: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return false, fmt.Errorf("save recovered output rows affected: %w", errRows)
	}
	return affected > 0, nil
}

// SaveRecoveredInput ghi token vào đọc lại được, vào CỘT RIÊNG.
//
// Ba lớp bảo vệ, tất cả đều cần thiết và đều được chọn từ số đo thật:
//
//  1. Ghi vào recovered_input_tokens, KHÔNG cộng vào input_tokens: AttachUsage
//     cộng dồn cột đó nên usage về muộn sẽ cộng thêm lần nữa.
//
//  2. WHERE input_tokens = 0 AND cache_read_tokens = 0 AND cache_creation_tokens = 0:
//     chỉ điền cho hàng host CHƯA nói gì. Phép đối chiếu trên DB thật cho thấy
//     24/302 hàng ĐÃ có input đọc lại ra số khác — từng cặp ĐỔI SỐ CHO NHAU
//     (191396↔204545), tức usage bị gán sai giữa hai request chạy song song trên
//     cùng credential. Đó là lỗi khác, phải sửa ở Claim; ghi đè ở đây sẽ xoá mất
//     bằng chứng của nó.
//
//  3. total_tokens cộng thêm phần cứu được để cột "tổng" khớp với cột "In" — nhưng
//     CHỈ trong cùng câu UPDATE đã bị chặn bởi guard trên, nên không lần nào cộng
//     hai lần cho cùng một hàng.
//
// cost KHÔNG đổi: tiền đã tính khi usage record về. Cứu token vào chỉ sửa chỗ nói
// khối lượng đã phục vụ. Truy thu là quyết định riêng của người vận hành.
func (r *RequestLogsRepo) SaveRecoveredInput(in RecoveredInput) (bool, error) {
	if in.RequestID == "" {
		return false, nil
	}
	// QUY ƯỚC CACHE ĐỌC TỪ HÌNH DẠNG TRƯỜNG, không từ độ lớn con số.
	//
	// Bản trước so `input < cache`. Phép so đó SAI và đo được: trên 2.307 hàng
	// claude:apikey có cache, 2.281 hàng có input > cache chỉ vì prompt lớn hơn
	// phần cache — phép so kết luận "đã gồm" và bỏ mất 254.371.691 token; còn 14
	// hàng CÙNG nhà cung cấp có input=2 / cache=748.437 thì nó kết luận ngược lại.
	// Cùng một quy ước, hai kết quả.
	//
	// Bằng chứng cho quy ước thật nằm trong CPA source: parseClaudeUsageNode
	// (usage_helpers.go:720-755) tính Total = Input+Output+CacheRead+CacheCreation
	// và nói rõ "cache fields are independent from input_tokens in the Messages
	// API"; còn parseOpenAIStyleUsageNode (dòng 604-652) dựng
	// NewSubsetTokenBreakdown — cache là TẬP CON của input. Cùng khuôn
	// canonicalizeUsage của 9Router: phân biệt bằng SỰ CÓ MẶT của trường.
	//
	// Đường cứu đọc DANH SÁCH BA SỐ TÁCH RỜI từ thân (input / cache_read /
	// cache_creation), còn cột total_tokens của hàng log là MỘT tổng. Với provider
	// khai input đã gồm cache (đa số đo được: 32/32 hàng cứu được thỏa
	// input >= cache), tổng đúng là CHÍNH input — cộng ba số như bản trước làm
	// total gấp đúng đôi (hàng 57736: cứu 71.593, cache 71.591, total ghi 143.184).
	//
	// Ba cột thành phần vẫn ghi nguyên từng số: chúng là bằng chứng đọc từ thân, và
	// totalInTokens ở UI cũng đọc theo cùng quy ước này nên hiển thị không đổi.
	recovered := in.InputTokens
	if in.CacheSeparate {
		// Hình dạng Anthropic Messages: cache TÁCH RỜI input nên ba khoản cộng lại.
		// Hình dạng còn lại (prompt_tokens_details / input_tokens_details /
		// prompt_cache_hit_tokens / cachedContentTokenCount) có cache là TẬP CON
		// của input, cộng thêm là đếm hai lần.
		recovered += in.CacheReadTokens + in.CacheCreationTokens
	}
	// recovered_input_tokens giữ con số ĐÃ GỘP, cùng một quy ước với input_tokens của
	// host. Đó là điều kiện để mọi chỗ đọc nó (total_tokens ở đây, totalInTokens và
	// userInTokens ở UI, cửa tính tiền chargeRecoveredRow) áp ĐÚNG MỘT phép, không
	// phải mỗi chỗ một phép trên ba số rời.
	// SỐ ĐỌC ĐƯỢC THAY THẾ SỐ ƯỚC LƯỢNG, và phải TRỪ phần ước lượng ra.
	//
	// Vế recovered_input_tokens = 0 một mình khoá luôn nhóm 'estimated': bậc tự đếm
	// đã ghi một con số vào chính cột đó, nên hàng nào đã ước lượng thì không bao
	// giờ nhận được số thật nữa. Đo trên hệ thật 2026-09-01: hàng 77538 giữ 8.195
	// token vào trong khi thân của nó khai 104.324 — sai 12,7 lần, đứng vĩnh viễn.
	//
	// Ba vế WHERE còn lại (input_tokens / cache_read / cache_creation đều bằng 0)
	// ĐÃ đủ để chặn số của host: hàng nào host khai thì một trong ba cột đó dương.
	// Nên bất cứ giá trị nào đang nằm ở recovered_input_tokens là giá trị do CHÍNH
	// plugin ghi — ước lượng, hoặc một lần đọc thân trước đó trên cùng thân bằng
	// cùng parser. Cả hai đều được phép thay, và lần đọc mới thắng.
	//
	// Phép trừ trong total_tokens là vế bắt buộc, cùng khuôn AttachUsage dùng khi số
	// của host về: cột đó đã cộng phần cũ một lần rồi, cộng tiếp mà không trừ là đếm
	// hai lần.
	//
	// recovered_output_tokens KHÔNG bị chạm ở đây: chiều RA có đường riêng
	// (SaveRecoveredOutput), và một thân có thể rõ chiều này mà nhập nhằng chiều kia.
	result, errExec := r.db.sql.Exec(`
		UPDATE request_logs
		   SET recovered_input_tokens = ?,
		       -- Nhãn nguồn: số này ĐỌC LẠI từ thân phản hồi, không phải host báo.
		       --
		       -- KHÔNG hạ 'host' xuống, đúng cùng một CASE với SaveRecoveredOutput.
		       -- Lập luận "tới được đây thì nhãn cũ không thể là 'host', vì ba vế
		       -- WHERE đã đòi mọi cột token của host bằng 0" là SAI: host có thể khai
		       -- token RA mà không khai token VÀO. Đo trên hệ thật 2026-09-01, hàng
		       -- 68528 — usage_source 'host', input/cache đều 0, output_tokens 411 của
		       -- host — và nó là ứng viên của vòng cứu. Hạ nhãn ở đó là nói rằng 411
		       -- đọc từ thân, trong khi chính host đo nó.
		       usage_source = CASE WHEN COALESCE(usage_source,'') = 'host'
		                           THEN usage_source ELSE 'body' END,
		       cache_read_tokens = ?,
		       cache_creation_tokens = ?,
		       -- MARKER: ghi ĐÚNG phần cache vừa cứu vào hai cột chung ở trên.
		       -- AttachUsage cộng dồn số host rồi trừ marker đúng một lần (cùng
		       -- khuôn recovered_output_tokens). Thiếu marker thì host về muộn
		       -- cộng lên số cứu -> cache gấp đôi (1.761 hàng đo được).
		       recovered_cache_read_tokens = ?,
		       recovered_cache_creation_tokens = ?,
		       total_tokens = COALESCE(total_tokens,0) + ?
		                      - COALESCE(recovered_input_tokens,0)
		 WHERE request_id = ?
		   AND COALESCE(input_tokens,0) = 0
		   AND COALESCE(cache_read_tokens,0) = 0
		   AND COALESCE(cache_creation_tokens,0) = 0
`,
		recovered, in.CacheReadTokens, in.CacheCreationTokens,
		in.CacheReadTokens, in.CacheCreationTokens,
		recovered, in.RequestID)
	if errExec != nil {
		return false, fmt.Errorf("save recovered input: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return false, fmt.Errorf("save recovered rows affected: %w", errRows)
	}
	// affected == 0 nghĩa là host đã khai token giữa lúc đọc và lúc ghi, hoặc hàng
	// đã có số rồi. Cả hai là "không cần cứu", không phải lỗi — và không cần ghi
	// dấu gì: điều kiện ứng viên đọc CHÍNH những cột token đó, nên hàng tự rời tập.
	return affected > 0, nil
}

// ExpireStaleInFlight đóng những hàng request MỞ RA MÀ KHÔNG BAO GIỜ KẾT THÚC.
//
// intercept_before mở hàng ở trạng thái 'in_flight'; request.complete là hook
// DUY NHẤT đóng nó. Hook đó không chạy khi tiến trình CPA bị restart giữa lượt
// gọi, hoặc khi client cắt kết nối theo cách host không sinh completion — nên
// hàng nằm lại 'in_flight' mãi mãi. Đo trên DB thật: 10 hàng treo, cũ nhất từ
// 19-08, tức mười ngày.
//
// Kết luận cho chúng là 'canceled' + client_canceled, KHÔNG phải 'failed': không
// có bằng chứng nào nói upstream sai. Điều duy nhất biết chắc là request biến mất
// trước khi có kết quả — đúng nghĩa "ngắt giữa đường". Chỉ đụng hàng KHÔNG có
// token: hàng đã có token mà treo là chuyện khác (usage về mà complete không
// tới), và RelabelSweep đã kết luận đúng cho nhóm đó theo bằng chứng token.
func (r *RequestLogsRepo) ExpireStaleInFlight(olderThanMs int64) (int64, error) {
	cutoff := Now() - olderThanMs
	now := Now()
	result, errExec := r.db.sql.Exec(`
		UPDATE request_logs
		   SET outcome = 'canceled',
		       error_type = 'client',
		       error_code = 'client_canceled',
		       error_message = 'request biến mất trước khi có kết quả (không có completion nào về)',
		       -- host_error_message KHÔNG được ghi: host chưa bao giờ nói gì về hàng
		       -- này (đó chính là định nghĩa của "treo"). Cột đó là bằng chứng của
		       -- host; điền câu do plugin viết vào là tái tạo đúng vòng tròn mà v23
		       -- cắt — bậc 4 sẽ đọc câu tiếng Việt này bằng ClassifyError, không
		       -- khớp luật nào, và bịa ra upstream_other cho một request chỉ đơn
		       -- giản là biến mất (đo được ở hàng 48008).
		       completed_at = ?
		 WHERE COALESCE(outcome,'') IN ('', 'in_flight')
		   AND created_at < ?
		   AND COALESCE(total_tokens,0) = 0`, now, cutoff)
	if errExec != nil {
		return 0, fmt.Errorf("expire stale in-flight logs: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return 0, fmt.Errorf("expire stale logs rows affected: %w", errRows)
	}
	return affected, nil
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

// KindByRequest trả loại lượt gọi của một hàng ('chat' | 'count_tokens'), rỗng khi
// hàng chưa phân loại. Một câu đọc MỘT cột: hook nào cũng gọi được mà không phải
// đọc cả hàng log — nó nằm trên đường phục vụ.
func (r *RequestLogsRepo) KindByRequest(requestID string) (string, error) {
	if requestID == "" {
		return "", nil
	}
	var kind sql.NullString
	if errRow := r.db.sql.QueryRow(
		`SELECT request_kind FROM request_logs WHERE request_id = ?`, requestID).Scan(&kind); errRow != nil {
		if errRow == sql.ErrNoRows {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("read request kind: %w", errRow)
	}
	if !kind.Valid {
		return "", nil
	}
	return kind.String, nil
}

// HostErrorByRequest trả câu lỗi NGUYÊN VĂN host gửi kèm request.complete, rỗng
// khi host không nói gì.
//
// Cột host_error_message (v23) là BẰNG CHỨNG bất biến: chỉ đường của host ghi,
// và ghi đúng một lần. Nó sinh ra để mọi lần phân loại LẠI vẫn có manh mối gốc —
// nhưng cho tới bản này chưa chỗ nào đọc, nên recomputeRequestState dựng bằng
// chứng THIẾU HostError và ClassifyFinal rơi xuống bậc chung: hàng mang
// 'model_cooldown' bị đổi thành 'upstream_failing' mỗi lần usage.handle về sau.
//
// Đọc MỘT cột, cùng khuôn KindByRequest: nó nằm trên đường phục vụ.
func (r *RequestLogsRepo) HostErrorByRequest(requestID string) (string, error) {
	if requestID == "" {
		return "", nil
	}
	var hostError sql.NullString
	if errRow := r.db.sql.QueryRow(
		`SELECT host_error_message FROM request_logs WHERE request_id = ?`,
		requestID).Scan(&hostError); errRow != nil {
		if errRow == sql.ErrNoRows {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("read host error message: %w", errRow)
	}
	if !hostError.Valid {
		return "", nil
	}
	return hostError.String, nil
}

const requestLogColumns = `id, COALESCE(request_id,''), COALESCE(trace_id,''),
	COALESCE(key_id,''), COALESCE(user_id,''), mode,
	COALESCE(model_requested, model, ''), COALESCE(model_served, model, ''),
	COALESCE(provider,''), COALESCE(source_format,''), stream,
	COALESCE(outcome,''), COALESCE(upstream_status,0), COALESCE(error_type,''),
	COALESCE(error_code,''), COALESCE(error_message,''),
	COALESCE(ttft_ms,0), COALESCE(latency_ms,0),
	input_tokens, output_tokens, reasoning_tokens, cached_tokens,
	cache_read_tokens, cache_creation_tokens, total_tokens,
	COALESCE(recovered_input_tokens,0),
	COALESCE(usage_source,''), cost,
	quota_reserved, quota_charged, quota_refunded,
	COALESCE(key_package_id,''), COALESCE(alias,''), COALESCE(fallback_from,''),
	COALESCE(upstream_account,''),
	COALESCE(recovered_output_tokens,0),
	COALESCE(recovered_cache_read_tokens,0), COALESCE(recovered_cache_creation_tokens,0),
	COALESCE(client_ip,''), COALESCE(request_context,''), COALESCE(response_body,''),
	COALESCE(request_bytes,0), COALESCE(request_chars,0),
	COALESCE(request_had_cache_control,0),
	COALESCE(served_content_chars,0),
	COALESCE(request_path,''), COALESCE(request_kind,''),
	COALESCE(started_at,0), COALESCE(completed_at,0), COALESCE(purge_after,0), created_at,
	COALESCE(upstream_attempted,0), COALESCE(upstream_served,0), COALESCE(token_source,''),
	COALESCE(token_quality,''), COALESCE(billing_status,''), COALESCE(final_error_code,'')`

func scanRequestLog(row interface{ Scan(...any) error }) (RequestLog, error) {
	var l RequestLog
	var stream int
	if errScan := row.Scan(&l.ID, &l.RequestID, &l.TraceID, &l.KeyID, &l.UserID, &l.Mode,
		&l.ModelRequested, &l.ModelServed, &l.Provider, &l.SourceFormat, &stream,
		&l.Outcome, &l.HTTPStatus, &l.ErrorType, &l.ErrorCode, &l.ErrorMessage,
		&l.TTFTMs, &l.LatencyMs, &l.InputTokens, &l.OutputTokens, &l.ReasoningTokens,
		&l.CachedTokens, &l.CacheReadTokens, &l.CacheCreationTokens, &l.TotalTokens,
		&l.RecoveredInputTokens, &l.UsageSource, &l.Cost,
		&l.QuotaReserved, &l.QuotaCharged, &l.QuotaRefunded, &l.KeyPackageID,
		&l.Alias, &l.FallbackFrom, &l.UpstreamAccount,
		&l.RecoveredOutputTokens,
		&l.RecoveredCacheReadTokens, &l.RecoveredCacheCreationTokens,
		&l.ClientIP, &l.RequestExcerpt, &l.ResponseExcerpt, &l.RequestBytes,
		&l.RequestChars, &l.RequestHadCacheControl, &l.ServedContentChars, &l.RequestPath, &l.RequestKind,
		&l.StartedAt, &l.CompletedAt, &l.PurgeAfter, &l.CreatedAt,
		&l.UpstreamAttempted, &l.UpstreamServed, &l.TokenSource, &l.TokenQuality,
		&l.BillingStatus, &l.FinalErrorCode); errScan != nil {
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

// AttachDisplayMeta fills the display-only fields of any log rows — credential
// endpoint, api-key tail, and the billed flag — with ONE set of lookups.
//
// This is the single resolver every log surface uses. There used to be two,
// reading different sources: ListPaged's attachBaseURLs fell back to
// usage_records.upstream_account for rows whose own column was empty, while
// AttachCredentialMeta read only that column. Measured on the live DB: 973 rows
// have an empty upstream_account and 219 of them still resolve through
// usage_records — so the same request named its credential on the Log page and
// showed "—" on the key page.
//
// Billed is resolved here for the same reason: it was a private join inside the
// /logs handler, so the key page (no join) never showed the label and the
// dashboard invented quota_charged as a substitute — which only counts spend
// BEYOND the reserved hold, so it read 0 on 1908 of 1926 served requests.
//
// Cost: three queries for the whole slice, never per row.
func (r *RequestLogsRepo) AttachDisplayMeta(logs []RequestLog) {
	if len(logs) == 0 {
		return
	}
	requestIDs := make([]string, 0, len(logs))
	for i := range logs {
		if logs[i].RequestID != "" {
			requestIDs = append(requestIDs, logs[i].RequestID)
		}
	}
	// 1. Fallback credential + billed flag, both keyed by request id.
	accountByRequest := map[string]string{}
	billedByRequest := map[string]bool{}
	if len(requestIDs) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(requestIDs)), ",")
		args := make([]any, 0, len(requestIDs))
		for _, id := range requestIDs {
			args = append(args, id)
		}
		if rows, errQuery := r.db.sql.Query(
			`SELECT request_id, COALESCE(upstream_account,''), COALESCE(billed,0)
			   FROM usage_records WHERE request_id IN (`+marks+`)`, args...); errQuery == nil {
			for rows.Next() {
				var reqID, account string
				var billed int
				if errScan := rows.Scan(&reqID, &account, &billed); errScan != nil {
					continue
				}
				if account != "" {
					accountByRequest[reqID] = account
				}
				// Một request có thể có nhiều usage record (fallback nhiều lượt).
				// Chỉ cần MỘT lượt đã thu là request đó đã thu — nên OR, không ghi đè.
				if billed != 0 {
					billedByRequest[reqID] = true
				}
			}
			_ = rows.Close()
		}
	}
	// 1b. Tên NHÀ CUNG CẤP cho hàng chưa có.
	//
	// provider trên hàng request chỉ được ghi từ đường usage (AttachUsage), nên
	// request lỗi trước khi có usage record thì cột đó trống — đo trên DB thật:
	// 943 hàng trống provider trong khi CHÍNH attempt của chúng có
	// (request_attempts điền provider ở intercept_after, 14576/14576 hàng). Modal
	// chi tiết vì vậy chỉ hiện được mã request, đúng chỗ Cậu bắt.
	//
	// Lấy provider của lượt gọi ĐẦU (attempt_no nhỏ nhất): mọi lượt của một
	// request đi cùng một nhà cung cấp, và MIN() cho câu trả lời xác định thay vì
	// phụ thuộc thứ tự hàng trả về.
	providerByRequest := map[string]string{}
	missingProvider := make([]any, 0, len(logs))
	for i := range logs {
		if strings.TrimSpace(logs[i].Provider) == "" && logs[i].RequestID != "" {
			missingProvider = append(missingProvider, logs[i].RequestID)
		}
	}
	if len(missingProvider) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(missingProvider)), ",")
		if rows, errQuery := r.db.sql.Query(
			`SELECT request_id, COALESCE(provider,'') FROM request_attempts
			  WHERE request_id IN (`+marks+`) AND COALESCE(provider,'') <> ''
			  GROUP BY request_id HAVING attempt_no = MIN(attempt_no)`,
			missingProvider...); errQuery == nil {
			for rows.Next() {
				var reqID, provider string
				if errScan := rows.Scan(&reqID, &provider); errScan != nil {
					continue
				}
				providerByRequest[reqID] = provider
			}
			_ = rows.Close()
		}
	}

	// 2. Resolve each row's credential ref, preferring its own column.
	refs := map[string]bool{}
	for i := range logs {
		ref := strings.TrimSpace(logs[i].UpstreamAccount)
		if ref == "" {
			ref = strings.TrimSpace(accountByRequest[logs[i].RequestID])
		}
		logs[i].UpstreamAccount = ref
		logs[i].Billed = billedByRequest[logs[i].RequestID]
		if strings.TrimSpace(logs[i].Provider) == "" {
			logs[i].Provider = providerByRequest[logs[i].RequestID]
		}
		if ref != "" {
			refs[ref] = true
		}
	}
	if len(refs) == 0 {
		return
	}
	// 3. Catalog is dozens of rows, not thousands: read it whole and match in
	// memory under both the full "provider:kind:hash" id and the bare hash, since
	// old rows stored only the latter.
	baseByID := map[string]string{}
	if rows, errQuery := r.db.sql.Query(
		`SELECT id, COALESCE(base_url,'') FROM upstream_accounts`); errQuery == nil {
		for rows.Next() {
			var id, baseURL string
			if errScan := rows.Scan(&id, &baseURL); errScan != nil {
				continue
			}
			baseByID[id] = baseURL
			if bare := bareAccountRef(id); bare != id {
				baseByID[bare] = baseURL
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
		if url, ok := baseByID[ref]; ok {
			logs[i].BaseURL = url
		} else {
			logs[i].BaseURL = baseByID[bareAccountRef(ref)]
		}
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
	// had_response_content đóng dấu TRONG CÂU XOÁ, không ở vòng sau.
	//
	// Bậc 7 của chuẩn phân loại đọc thân để phân biệt "upstream im lặng" với "token
	// bị mất ở đường usage" — hai chuyện cần hai hành động khác nhau. Nhưng thân là
	// dữ liệu khách hàng và việc này xoá nó, nên bằng chứng đi theo TTL: đo trên DB
	// thật 2026-08-31, 15.971/20.240 hàng mode=full đã mất thân, và chạy thử vòng
	// gán nhãn hai chiều trên bản sao cho thấy 40 hàng usage_missing bị hạ xuống
	// no_tokens vì đúng lý do đó.
	//
	// Đóng dấu trong CÙNG một câu UPDATE thì không có khoảng thời gian nào thân đã
	// mất mà dấu chưa kịp đóng. Dấu là một số 0/1, không phải nội dung, nên nó được
	// phép sống lâu hơn TTL.
	//
	// Hàm này chạy MỖI nhịp janitor, nên hàng chưa từng có nội dung phải để dấu ở
	// NULL/0 thay vì bị ghi lại mỗi 5 phút — COALESCE giữ giá trị cũ.
	result, errExec := r.db.sql.Exec(`
		UPDATE request_logs
		SET request_context = NULL, response_body = NULL, upstream_body = NULL,
			purge_after = NULL,
			had_response_content = CASE
			    WHEN `+contentEvidenceSQL("response_body")+` = 1 THEN 1
			    ELSE COALESCE(had_response_content, 0) END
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
