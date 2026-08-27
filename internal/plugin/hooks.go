package plugin

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/billing"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/logging"
	"github.com/nguyenha935/manager-key-pro/internal/policy"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

type frontendAuthRequest struct {
	Method  string              `json:"Method"`
	Path    string              `json:"Path"`
	Headers map[string][]string `json:"Headers"`
	Query   map[string][]string `json:"Query"`
}

type frontendAuthResponse struct {
	Authenticated bool              `json:"Authenticated"`
	Principal     string            `json:"Principal,omitempty"`
	Metadata      map[string]string `json:"Metadata,omitempty"`
}

func handleAuthenticate(payload []byte) ([]byte, error) {
	if app == nil {
		return okEnvelopeJSON(`{"Authenticated":false}`)
	}
	var req frontendAuthRequest
	if errUnmarshal := json.Unmarshal(payload, &req); errUnmarshal != nil {
		return okEnvelopeJSON(`{"Authenticated":false}`)
	}

	// CPA reads keys from 5 sources (config_access/provider.go:62-86).
	plaintext := extractKey(req.Headers, req.Query)
	if plaintext == "" {
		return okEnvelopeJSON(`{"Authenticated":false}`)
	}

	keyHash := crypto.HashKey(plaintext)
	key, errKey := app.db.Keys().ByHash(keyHash)
	if errKey != nil {
		if store.IsNotFound(errKey) {
			// Not our key; host tries the next provider.
			return okEnvelopeJSON(`{"Authenticated":false}`)
		}
		return nil, fmt.Errorf("lookup key: %w", errKey)
	}

	if !key.IsActive() {
		resp := frontendAuthResponse{Authenticated: false}
		raw, _ := json.Marshal(resp)
		return okEnvelopeJSON(string(raw))
	}
	if key.ExpiresAt > 0 && store.Now() > key.ExpiresAt {
		if errStatus := app.db.Keys().SetStatus(key.ID, "expired"); errStatus != nil {
			log.Printf("[mkp] set expired: %v", errStatus)
		}
		resp := frontendAuthResponse{Authenticated: false}
		raw, _ := json.Marshal(resp)
		return okEnvelopeJSON(string(raw))
	}
	// The owning user gates the key too: pending/disabled/banned owners are
	// rejected even while the key row itself is still "active" (design §9).
	if user, errUser := app.db.Users().ByID(key.UserID); errUser == nil {
		if d := policy.CheckUserStatus(user); !d.Allowed {
			log.Printf("[mkp] auth denied key %s: user %s status %s", key.ID, user.ID, user.Status)
			resp := frontendAuthResponse{Authenticated: false}
			raw, _ := json.Marshal(resp)
			return okEnvelopeJSON(string(raw))
		}
	}

	// Principal flows into UsageRecord.APIKey — PoC confirmed this works.
	resp := frontendAuthResponse{
		Authenticated: true,
		Principal:     key.ID,
		Metadata: map[string]string{
			"mkp.key_id":  key.ID,
			"mkp.user_id": key.UserID,
		},
	}
	raw, errMarshal := json.Marshal(resp)
	if errMarshal != nil {
		return nil, fmt.Errorf("marshal auth response: %w", errMarshal)
	}
	return okEnvelopeJSON(string(raw))
}

// extractKey reads the key from the five CPA sources.
func extractKey(headers, query map[string][]string) string {
	if auth := getHeader(headers, "Authorization"); auth != "" {
		if val := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer ")); val != "" && val != auth {
			return val
		}
	}
	if val := getHeader(headers, "X-Goog-Api-Key"); val != "" {
		return val
	}
	if val := getHeader(headers, "X-Api-Key"); val != "" {
		return val
	}
	if val := getQuery(query, "key"); val != "" {
		return val
	}
	if val := getQuery(query, "auth_token"); val != "" {
		return val
	}
	return ""
}

func getHeader(headers map[string][]string, name string) string {
	for k, v := range headers {
		if strings.EqualFold(k, name) && len(v) > 0 {
			return strings.TrimSpace(v[0])
		}
	}
	return ""
}

func getQuery(query map[string][]string, name string) string {
	for k, v := range query {
		if strings.EqualFold(k, name) && len(v) > 0 {
			return strings.TrimSpace(v[0])
		}
	}
	return ""
}

// interceptRequest is the payload CPA sends to intercept_before / intercept_after.
type interceptRequest struct {
	RequestID      string              `json:"RequestID"`
	TraceID        string              `json:"TraceID"`
	SourceFormat   string              `json:"SourceFormat"`
	Model          string              `json:"Model"`
	RequestedModel string              `json:"RequestedModel"`
	Stream         bool                `json:"Stream"`
	Headers        map[string][]string `json:"Headers"`
	Body           []byte              `json:"Body"`
	Metadata       map[string]any      `json:"Metadata"`
}

// terminateJSON builds a RequestInterceptResponse that stops the request with
// the documented error shape (design §9).
func terminateJSON(status int, code, msg string, retryAfter int) string {
	headers := map[string][]string{"Content-Type": {"application/json"}}
	if retryAfter > 0 {
		headers["Retry-After"] = []string{fmt.Sprintf("%d", retryAfter)}
	}
	body, _ := json.Marshal(map[string]any{
		"error": map[string]any{"type": code, "message": msg},
	})
	// ResponseBody marshals as []byte, which Go encodes as base64 — that is
	// what the host decodes. A plain string produced "illegal base64 data"
	// and the gate silently failed open.
	resp := map[string]any{
		"Terminate":       true,
		"StatusCode":      status,
		"ResponseHeaders": headers,
		"ResponseBody":    body,
	}
	raw, _ := json.Marshal(resp)
	return string(raw)
}

func handleInterceptBefore(payload []byte) ([]byte, error) {
	if app == nil {
		return okEnvelopeJSON(`{}`)
	}
	var req interceptRequest
	if errUnmarshal := json.Unmarshal(payload, &req); errUnmarshal != nil {
		return okEnvelopeJSON(`{}`)
	}
	// Look up the key via the Principal that frontend_auth returned.
	// CPA stores Principal as Metadata.caller_scope = sha256 of principal, so we
	// re-hash the key from headers to find the key_id again.
	plaintext := extractKey(req.Headers, nil)
	if plaintext == "" {
		return okEnvelopeJSON(`{}`)
	}
	key, errKey := app.db.Keys().ByHash(crypto.HashKey(plaintext))
	if errKey != nil {
		return okEnvelopeJSON(`{}`)
	}

	// Policy gates (design §9): models, providers, IP, RPM.
	if d := policy.CheckModel(key, req.RequestedModel, req.Model); !d.Allowed {
		return okEnvelopeJSON(terminateJSON(d.Status, d.Code, d.Message, 0))
	}
	// No provider gate here: at intercept_before CPA has not selected a credential
	// yet, so the provider is genuinely unknown. providerFromCandidate used to be a
	// stub returning "", which made policy.CheckProvider short-circuit to allow —
	// a gate that looked enforced but never was. The real enforcement point is the
	// scheduler hook, which runs after selection.

	if d := policy.CheckIP(key, clientIP(req.Headers)); !d.Allowed {
		return okEnvelopeJSON(terminateJSON(d.Status, d.Code, d.Message, 0))
	}
	if d := policy.CheckRPM(key); !d.Allowed {
		return okEnvelopeJSON(terminateJSON(d.Status, d.Code, d.Message, d.RetryAfterSec))
	}

	// Open the primary log row for this model execution. request_id keys the row;
	// trace_id groups the executions of one inbound HTTP call (CPA already sends
	// it, and the plugin used to declare the field without ever reading it).
	captured := logging.CaptureRequest(app.db, key.ID, req.RequestID, string(req.Body))
	if errOpen := app.db.RequestLogs().Open(store.OpenLogInput{
		RequestID:      req.RequestID,
		TraceID:        req.TraceID,
		KeyID:          key.ID,
		UserID:         key.UserID,
		Mode:           captured.Mode,
		ModelRequested: req.RequestedModel,
		SourceFormat:   req.SourceFormat,
		Stream:         req.Stream,
		ClientIP:       clientIP(req.Headers),
		RequestExcerpt: captured.Excerpt,
		PurgeAfter:     captured.PurgeAfter,
	}); errOpen != nil {
		log.Printf("[mkp] open request log: %v", errOpen)
	}

	// Quota gate. This is the admission point: intercept_before is synchronous and
	// can terminate the request, so an exhausted key is refused here instead of
	// being served for free and reconciled later. 402 passes through the host
	// unchanged (only codes outside 200-599 are clamped).
	hold, errHold := billing.PlaceHold(app.db, req.RequestID, key.ID, req.Model)
	if errHold != nil {
		// Never fail a request because accounting broke; log and let it through.
		log.Printf("[mkp] place hold: %v", errHold)
		return okEnvelopeJSON(`{}`)
	}
	if hold.Denied {
		if errFinal := app.db.RequestLogs().Finalize(store.FinalizeInput{
			RequestID: req.RequestID, Outcome: "rejected", HTTPStatus: 402,
			ErrorType: "quota", ErrorCode: hold.Code, ErrorMessage: hold.Message,
		}); errFinal != nil {
			log.Printf("[mkp] finalize denied request: %v", errFinal)
		}
		return okEnvelopeJSON(terminateJSON(402, hold.Code, hold.Message, 0))
	}
	if hold.Placed {
		if errReserved := app.db.RequestLogs().SetReserved(req.RequestID, hold.Amount, hold.PackageID); errReserved != nil {
			log.Printf("[mkp] record reservation on log: %v", errReserved)
		}
	}
	return okEnvelopeJSON(`{}`)
}

// clientIP reads the best-effort client address from common proxy headers.
func clientIP(headers map[string][]string) string {
	for _, name := range []string{"X-Forwarded-For", "X-Real-Ip", "Cf-Connecting-Ip"} {
		if v := getHeader(headers, name); v != "" {
			parts := strings.Split(v, ",")
			return strings.TrimSpace(parts[0])
		}
	}
	return ""
}

// Metadata keys CPA publishes once it has picked a credential. Values are set by
// publishSelectedAuthMetadata on the same map that reaches this hook, which is
// what makes per-attempt correlation possible at all.
const (
	metaSelectedAuthID    = "selected_auth_id"
	metaSelectedAuthIndex = "selected_auth_index"
)

// handleResponseAfter captures the COMPLETE non-streaming response body for the
// log's "out" side. CPA only fires it when a ResponseInterceptor capability is
// registered — before Q32 no plugin ever declared one, so request_logs.response_body
// sat empty on every row while request_context filled up ("chế độ full mà chỉ thấy in").
//
// The hook must stay read-only: an empty StreamChunkInterceptResponse/ResponseInterceptResponse
// means "no modification", which is exactly what a logger wants to return.
func handleResponseAfter(payload []byte) ([]byte, error) {
	if app == nil {
		return okEnvelopeJSON(`{}`)
	}
	var req interceptRequest // RequestID + Body; field names match pluginapi types
	if errUnmarshal := json.Unmarshal(payload, &req); errUnmarshal != nil {
		return okEnvelopeJSON(`{}`)
	}
	if req.RequestID == "" {
		return okEnvelopeJSON(`{}`)
	}
	excerpt := logging.CappedBody(string(req.Body))
	if excerpt != "" {
		if errSet := app.db.RequestLogs().SetResponseBody(req.RequestID, excerpt); errSet != nil {
			log.Printf("[mkp] set response body: %v", errSet)
		}
	}
	return okEnvelopeJSON(`{}`)
}

// handleStreamChunk reassembles a streaming response from its chunks. The first
// call has ChunkIndex < 0 (header-init, empty body); every payload chunk after
// that carries one SSE frame. Appending capped keeps the row bounded no matter
// how long the stream runs.
func handleStreamChunk(payload []byte) ([]byte, error) {
	if app == nil {
		return okEnvelopeJSON(`{}`)
	}
	var req struct {
		RequestID  string `json:"RequestID"`
		ChunkIndex int    `json:"ChunkIndex"`
		Body       []byte `json:"Body"`
	}
	if errUnmarshal := json.Unmarshal(payload, &req); errUnmarshal != nil {
		return okEnvelopeJSON(`{}`)
	}
	if req.RequestID == "" || req.ChunkIndex < 0 || len(req.Body) == 0 {
		return okEnvelopeJSON(`{}`)
	}
	excerpt := logging.CappedBody(string(req.Body))
	if errAppend := app.db.RequestLogs().AppendResponseBody(req.RequestID, excerpt); errAppend != nil {
		log.Printf("[mkp] append response body: %v", errAppend)
	}
	return okEnvelopeJSON(`{}`)
}

// handleInterceptAfter records one upstream attempt.
//
// This hook fires once per (credential x upstream-model) attempt and carries a
// stable RequestID, so it is the only place that knows which credential is about
// to be used. usage.handle later claims the row we write here: its UsageRecord has
// no request id, so without this pre-registration there is nothing to correlate
// against except wall-clock guesses.
//
// Not every attempt reaches this hook — CPA has upstream paths (unauthorized
// refresh retries, in-executor retries, the Antigravity credits fallback) that
// call the executor directly. The chain is therefore "attempts we observed", and
// usage records that match none of them become orphan rows rather than being
// forced onto the wrong attempt.
func handleInterceptAfter(payload []byte) ([]byte, error) {
	if app == nil {
		return okEnvelopeJSON(`{}`)
	}
	var req interceptRequest
	if errUnmarshal := json.Unmarshal(payload, &req); errUnmarshal != nil {
		return okEnvelopeJSON(`{}`)
	}
	if req.RequestID == "" {
		return okEnvelopeJSON(`{}`)
	}

	keyID := keyIDForRequest(app.db, req)
	if keyID == "" {
		// Not one of our keys, or the header is gone: nothing to attribute.
		return okEnvelopeJSON(`{}`)
	}

	if _, errRegister := app.db.RequestAttempts().Register(store.RegisterAttemptInput{
		RequestID: req.RequestID,
		KeyID:     keyID,
		Provider:  providerFromMetadata(req.Metadata),
		// The credential id is the join key usage.handle matches on.
		UpstreamAccount: metadataString(req.Metadata, metaSelectedAuthID),
		// Model is stored verbatim, suffix included: usage records arrive
		// suffix-stripped, and the log must show what was actually sent.
		Model:         req.Model,
		UpstreamModel: req.Model,
		StartedAt:     store.Now(),
	}); errRegister != nil {
		log.Printf("[mkp] register attempt: %v", errRegister)
	}
	return okEnvelopeJSON(`{}`)
}

// keyIDForRequest resolves our key id for an in-flight request. It prefers the
// row intercept_before already created, and falls back to re-hashing the header
// when that row is missing.
func keyIDForRequest(db *store.DB, req interceptRequest) string {
	if keyID, errLookup := db.RequestLogs().KeyIDByRequest(req.RequestID); errLookup == nil && keyID != "" {
		return keyID
	}
	plaintext := extractKey(req.Headers, nil)
	if plaintext == "" {
		return ""
	}
	key, errKey := db.Keys().ByHash(crypto.HashKey(plaintext))
	if errKey != nil {
		return ""
	}
	return key.ID
}

// metadataString reads a string value out of the hook metadata map.
func metadataString(meta map[string]any, key string) string {
	if meta == nil {
		return ""
	}
	if value, ok := meta[key].(string); ok {
		return strings.TrimSpace(value)
	}
	return ""
}

// providerFromMetadata derives the provider from the selected credential id,
// which CPA formats as "provider:kind:id".
func providerFromMetadata(meta map[string]any) string {
	authID := metadataString(meta, metaSelectedAuthID)
	if authID == "" {
		return ""
	}
	if idx := strings.Index(authID, ":"); idx > 0 {
		return authID[:idx]
	}
	return ""
}

// handleUsage charges one usage record and folds its numbers into the log.
//
// The host publishes one record per upstream attempt on a single FIFO worker, and
// the queue is unbounded, so this hook stays deliberately thin: claim, charge,
// update. Anything expensive here becomes memory pressure inside CPA.
func handleUsage(payload []byte) ([]byte, error) {
	if app == nil {
		return okEnvelopeJSON(`{}`)
	}
	var rec billing.UsageRecord
	if errUnmarshal := json.Unmarshal(payload, &rec); errUnmarshal != nil {
		return okEnvelopeJSON(`{}`)
	}

	result, errCharge := billing.Charge(app.db, rec)
	if errCharge != nil {
		log.Printf("[mkp] charge error: %v", errCharge)
		return okEnvelopeJSON(`{}`)
	}

	// Fold the numbers onto the primary row. A record that claimed no attempt has
	// no request id: its data lives on as an orphan attempt row, and there is no
	// primary row to attribute it to.
	if result.RequestID != "" {
		charged := int64(0)
		for _, entry := range result.Charged {
			charged += entry.Amount
		}
		packageID := ""
		if len(result.Charged) > 0 {
			packageID = result.Charged[0].PackageID
		}
		// Trạng thái của LƯỢT GỌI này, không phải của cả request.
		//
		// CPA retry sang credential khác khi một lượt lỗi — đó là việc đúng của
		// router. Nên lỗi ở đây thuộc ATTEMPT, và nó được ghi vào
		// request_attempts (qua Claim ở billing.Charge), KHÔNG ghi lên hàng
		// request_logs. Hàng request chỉ mang kết quả cuối, do request.complete ghi.
		status := "ok"
		if rec.Failed || rec.Detail.TotalTokens == 0 {
			status = "failed"
		}
		if errAttach := app.db.RequestLogs().AttachUsage(store.UsageUpdate{
			RequestID:           result.RequestID,
			Provider:            rec.Provider,
			ModelServed:         rec.Model,
			Alias:               rec.Alias,
			KeyPackageID:        packageID,
			InputTokens:         rec.Detail.InputTokens,
			OutputTokens:        rec.Detail.OutputTokens,
			ReasoningTokens:     rec.Detail.ReasoningTokens,
			CachedTokens:        rec.Detail.CachedTokens,
			CacheReadTokens:     rec.Detail.CacheReadTokens,
			CacheCreationTokens: rec.Detail.CacheCreationTokens,
			TotalTokens:         rec.Detail.TotalTokens,
			Cost:                result.CostMicro,
			QuotaCharged:        charged,
			TTFTMs:              rec.TTFT / 1_000_000,
			LatencyMs:           rec.Latency / 1_000_000,
			Status:              status,
			// Credential đã phục vụ. Trước đây cột upstream_account chỉ có giá trị ở
			// 5/595 hàng, nên bảng log phải suy ra key và base_url qua usage_records
			// — hàng nào chưa có usage là trống cả hai cột.
			UpstreamAccount: rec.AuthID,
		}); errAttach != nil {
			log.Printf("[mkp] attach usage to log: %v", errAttach)
		}
		if errFinal := app.db.RequestAttempts().MarkFinal(result.RequestID, result.AttemptNo); errFinal != nil {
			log.Printf("[mkp] mark final attempt: %v", errFinal)
		}
	}
	return okEnvelopeJSON(`{}`)
}

// lastOkUsage trả tổng token của các usage record OK đã ghi cho request —
// BẰNG CHỨNG độc lập rằng request ĐÃ được phục vụ dù CPA có báo failed (lượt
// đầu lỗi, lượt retry sau thành công). 0 = không có bằng chứng phục vụ.
func lastOkUsage(requestID string) (int64, error) {
	if requestID == "" || app == nil {
		return 0, fmt.Errorf("no request")
	}
	var total int64
	errRow := app.db.SQL().QueryRow(`
		SELECT COALESCE(SUM(input_tokens + output_tokens), 0)
		  FROM usage_records WHERE request_id = ? AND status = 'ok'`,
		requestID).Scan(&total)
	return total, errRow
}

func handleComplete(payload []byte) ([]byte, error) {
	if app == nil {
		return okEnvelopeJSON(`{}`)
	}
	// request.complete arrives once per model execution, dispatched by the host in
	// its own goroutine (adapters_interceptors.go). usage.handle arrives on a
	// separate FIFO queue, so complete CAN land BEFORE the final usage record.
	//
	// That ordering is why a succeeded request must not touch money here:
	// releasing the hold before usage.handle settles it would refund the hold and
	// then charge the full spend again. Only a terminal failure — which never
	// produces a usage record with tokens — releases its own hold. Holds left
	// open by a race are reclaimed by ReleaseStale.
	var req struct {
		RequestID string `json:"RequestID"`
		Outcome   string `json:"Outcome"`
		Error     string `json:"Error"`
		// StatusCode host gửi kèm (pluginapi.RequestCompletion) — trước đây bỏ
		// không đọc, nên mọi phân loại lỗi mất một manh mối rất rẻ.
		StatusCode int `json:"StatusCode"`
	}
	if errUnmarshal := json.Unmarshal(payload, &req); errUnmarshal != nil {
		return okEnvelopeJSON(`{}`)
	}
	// Record the terminal outcome for every request, success included, so no row is
	// left sitting at in_flight.
	// Mã lỗi ổn định + câu tóm tắt đọc được. Trước đây chỉ ghi error_type thô
	// ("upstream") và error_message là NGUYÊN VĂN thân JSON của nhà cung cấp, nên
	// cột error_code NULL ở 495/501 hàng và UI in cả khối JSON ra bảng.
	final := store.FinalizeInput{
		RequestID:    req.RequestID,
		Outcome:      req.Outcome,
		HTTPStatus:   req.StatusCode,
		ErrorCode:    logging.ClassifyError(req.Outcome, req.StatusCode, req.Error),
		ErrorMessage: logging.RedactSecrets(logging.ErrorSummary(req.Error)),
		ErrorType:    errorTypeFor(req.Outcome, req.Error),
	}
	// CPA báo 'succeeded' cho cả request mà MỌI lượt gọi đều không sinh token
	// (retry hết credential rồi trả rỗng) — đúng ở tầng của nó, nhưng hàng log
	// phải nói rõ là không có kết quả nào chứ không im lặng gọi là thành công.
	// request_attempts giữ token của từng lượt nên nó trả lời được ngay, không
	// cần đợi usage record.
	if req.Outcome == "succeeded" && final.ErrorCode == "" {
		if served, errServed := app.db.RequestAttempts().AnyTokensServed(req.RequestID); errServed == nil && !served {
			// Không lượt nào sinh token. Nguyên nhân nằm ở LƯỢT CUỐI, không phải ở
			// chữ "không token": đo được 323 hàng mà lượt cuối là HTTP 502 (thân
			// lỗi là trang HTML của Cloudflare) — client vẫn nhận 200 rỗng nên CPA
			// báo succeeded, và nhãn no_tokens che mất con số 502.
			final.ErrorCode = logging.CodeNoTokens
			final.ErrorType = "empty"
			final.ErrorMessage = "không lượt gọi nào sinh token"
			if last, ok := app.db.RequestAttempts().LastAttempt(req.RequestID); ok {
				if code := logging.ClassifyError(last.Outcome, last.HTTPStatus, last.ErrorMessage); code != "" && code != logging.CodeNoTokens {
					final.ErrorCode = code
					final.ErrorType = "upstream"
					final.ErrorMessage = logging.RedactSecrets(logging.ErrorSummary(last.ErrorMessage))
					final.HTTPStatus = last.HTTPStatus
				} else if last.Outcome == "in_flight" {
					// Lượt cuối chưa bao giờ được claim: upstream không trả gì.
					final.ErrorCode = logging.CodeUpstreamNoReply
					final.ErrorType = "empty"
					final.ErrorMessage = "upstream không trả phản hồi nào"
				}
			}
		}
	}
	// "Retry xong lại thành công mà log báo lỗi" (Cậu bắt): CPA có thể báo
	// failed với câu lỗi của LƯỢT ĐẦU ngay cả khi một lượt sau đã phục vụ thật
	// (usage record ok mang token, tiền đã thu). Kết quả cuối phải theo BẰNG
	// CHỨNG tiền/token chứ không theo câu chữ của lượt đầu: hạ thành succeeded,
	// kèm nhãn retry_succeeded để hàng vẫn nói lên là nó từng lỗi.
	// Lưu ý: usage record CÓ THỂ về sau complete, nên nhánh này chỉ bắt được
	// trường hợp usage đã tới trước. Trường hợp ngược lại do AttachUsage tự sửa
	// (store: RetrySucceededFromUsage) — chỗ duy nhất biết token/tiền thật.
	if req.Outcome != "succeeded" && req.Outcome != "canceled" {
		if usage, errUsage := lastOkUsage(req.RequestID); errUsage == nil && usage > 0 {
			final.Outcome = "succeeded"
			final.HTTPStatus = 0
			final.ErrorCode = logging.CodeRetrySucceeded
			final.ErrorMessage = ""
			final.ErrorType = "retry"
		}
	}
	if errFinal := app.db.RequestLogs().Finalize(final); errFinal != nil {
		log.Printf("[mkp] finalize request log: %v", errFinal)
	}

	// Chỉ THẤT BẠI và BỊ TỪ CHỐI mới tự hoàn hold của mình.
	//
	// 'canceled' KHÔNG được hoàn: đó là client tự ngắt kết nối, mà upstream
	// thường đã sinh xong token trước lúc đó — usage record vẫn về sau, mang
	// token thật. Hoàn hold ở đây rồi usage tới sau là cho không đúng một lượt
	// gọi. Trên DB thật, 73 lượt trong một chu kỳ 5 giờ đã lọt qua đường này.
	// Nếu 'canceled' mà thật sự không có usage nào về, janitor ReleaseStale dọn
	// hold sau 15 phút — chậm hơn nhưng không mất tiền.
	//
	// 'succeeded' cũng không hoàn, vì complete có thể tới TRƯỚC usage.handle.
	switch req.Outcome {
	case "failed", "rejected":
		billing.Release(app.db, req.RequestID)
	}
	return okEnvelopeJSON(`{}`)
}

// errorTypeFor classifies a terminal outcome for the log.
func errorTypeFor(outcome, errMsg string) string {
	switch {
	case outcome == "succeeded":
		return ""
	case outcome == "rejected":
		// Plugin tự chặn — không phải lỗi của upstream.
		return "policy"
	case outcome == "canceled":
		// Client ngắt kết nối. Gộp vào "upstream" như trước làm nó trông như nhà
		// cung cấp có lỗi, trong khi upstream thường đã phục vụ xong.
		return "client"
	case errMsg != "":
		return "upstream"
	default:
		return outcome
	}
}
