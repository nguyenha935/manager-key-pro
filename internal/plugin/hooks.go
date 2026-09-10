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
	//
	// Chủ KHÔNG TỒN TẠI cũng phải chặn, không phải bỏ qua. Nhánh này từng là
	// `if errUser == nil { … }`, nên mọi lỗi đọc user — kể cả "không có hàng nào"
	// — đều rơi xuống nhánh cho qua: một key mà chủ đã biến mất vẫn phục vụ, và
	// phục vụ bằng ví của một hàng không còn ở đó. keys.user_id là CASCADE nên
	// đường xoá user bình thường không sinh ra được trạng thái này, nhưng
	// PRAGMA foreign_keys có thể tắt trong một lần khôi phục DB, và đúng loại hàng
	// mồ côi ấy đã từng lọt vào bảng key_packages (xem orphan_package_guard_test).
	user, errUser := app.db.Users().ByID(key.UserID)
	if errUser != nil {
		if store.IsNotFound(errUser) {
			log.Printf("[mkp] auth denied key %s: owner %s không còn tồn tại", key.ID, key.UserID)
			resp := frontendAuthResponse{Authenticated: false}
			raw, _ := json.Marshal(resp)
			return okEnvelopeJSON(string(raw))
		}
		// Lỗi đọc tạm thời thì KHÔNG chặn: chặn ở đây biến một lần DB nghẽn thành
		// mất toàn bộ lưu lượng, mà key và trạng thái key thì đã kiểm ở trên rồi.
		log.Printf("[mkp] auth: không đọc được chủ key %s: %v", key.ID, errUser)
	} else if d := policy.CheckUserStatus(user); !d.Allowed {
		log.Printf("[mkp] auth denied key %s: user %s status %s", key.ID, user.ID, user.Status)
		resp := frontendAuthResponse{Authenticated: false}
		raw, _ := json.Marshal(resp)
		return okEnvelopeJSON(string(raw))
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
	// MODEL HOST KHÔNG PHỤC VỤ: chặn ở đây thay vì để đi ra ngoài rồi nhận lỗi.
	//
	// Đọc từ bộ đệm trong bộ nhớ (servedModels), không gọi HTTP — hook này nằm trên
	// đường request. Cổng FAIL-OPEN: bộ đệm chưa đọc được gì thì cho qua, vì host
	// vẫn tự từ chối nếu model không khả dụng.
	//
	// Đo trên hệ thật 2026-09-07: host phục vụ 27 model nhưng bảng chọn của trang key
	// hiện 32 — 5 model chỉ có trong config mà host không route tới. Không có cổng này
	// thì một key mang model như thế đi tới host rồi mới bị chặn, và hàng log ghi lỗi
	// upstream cho một chuyện hệ đã biết trước.
	if d := policy.CheckModelServed(req.RequestedModel, req.Model, servedModels.Allows); !d.Allowed {
		return okEnvelopeJSON(terminateJSON(d.Status, d.Code, d.Message, 0))
	}
	// No provider gate here: at intercept_before CPA has not selected a credential
	// yet, so the provider is genuinely unknown — policy.CheckProvider was deleted
	// for exactly that reason. Nơi thi hành là scheduler.HandlePick, chạy sau khi
	// host đã có danh sách credential, và nó từ chối bằng ENVELOPE LỖI vì một
	// PickResponse rỗng bị host đọc thành "plugin không xử lý".

	if d := policy.CheckIP(key, clientIP(req.Headers)); !d.Allowed {
		return okEnvelopeJSON(terminateJSON(d.Status, d.Code, d.Message, 0))
	}
	requestPath := requestPathFromMetadata(req.Metadata)
	kind := requestKindFromPath(requestPath)
	// RPM ĐẾM LƯỢT GỌI THẬT, không đếm lượt hỏi số token.
	//
	// policy.CheckRPM vừa kiểm vừa GHI một nhịp vào cửa sổ 60 giây. Claude Code gọi
	// count_tokens rất dày trước mỗi lượt chat, nên tính chúng vào RPM là để một key
	// RPM 60 bị chặn 429 vì những lượt không hề chạm upstream model nào.
	if kind != requestKindCount {
		if d := policy.CheckRPM(key); !d.Allowed {
			return okEnvelopeJSON(terminateJSON(d.Status, d.Code, d.Message, d.RetryAfterSec))
		}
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
		RequestBytes:   captured.Bytes,
		RequestChars:   captured.Chars,
		RequestPath:    requestPath,
		RequestKind:    kind,
		PurgeAfter:     captured.PurgeAfter,
	}); errOpen != nil {
		log.Printf("[mkp] open request log: %v", errOpen)
	}

	// LƯỢT ĐẾM DỪNG Ở ĐÂY. Không hold, không tiền, và hàng được đóng ngay bằng một
	// kết quả riêng — không đi qua ClassifyFinal, vì bậc thang đó đọc "không token"
	// là bằng chứng upstream không phục vụ, mà một lượt đếm thì đúng là không có
	// token nào để mà phục vụ.
	if kind == requestKindCount {
		if errFinal := app.db.RequestLogs().Finalize(store.FinalizeInput{
			RequestID: req.RequestID, Outcome: store.OutcomeCounted, HTTPStatus: 200,
			UpstreamAttempted: false, UpstreamServed: false,
			TokenSource: "none", TokenQuality: "not_applicable",
			BillingStatus: "not_applicable",
		}); errFinal != nil {
			log.Printf("[mkp] finalize count request: %v", errFinal)
		}
		return okEnvelopeJSON(`{}`)
	}

	// Quota gate. This is the admission point: intercept_before is synchronous and
	// can terminate the request, so an exhausted key is refused here instead of
	// being served for free and reconciled later. 402 passes through the host
	// unchanged (only codes outside 200-599 are clamped).
	hold, errHold := billing.PlaceHold(app.db, req.RequestID, key.ID, req.Model)
	if errHold != nil {
		log.Printf("[mkp] place hold: %v", errHold)
		_ = app.db.RequestLogs().Finalize(store.FinalizeInput{RequestID: req.RequestID, Outcome: "rejected", HTTPStatus: 503, ErrorType: "accounting", ErrorCode: "accounting_unavailable", ErrorMessage: "unable to reserve quota", UpstreamAttempted: false, UpstreamServed: false, TokenSource: "none", TokenQuality: "missing", BillingStatus: "not_applicable", FinalErrorCode: "accounting_unavailable"})
		return okEnvelopeJSON(terminateJSON(503, "accounting_unavailable", "unable to reserve quota", 0))
	}
	if hold.Denied {
		status := 402
		if hold.Code == "model_unpriced" {
			status = 503
		}
		if errFinal := app.db.RequestLogs().Finalize(store.FinalizeInput{
			RequestID: req.RequestID, Outcome: "rejected", HTTPStatus: status,
			ErrorType: "quota", ErrorCode: hold.Code, ErrorMessage: hold.Message,
			UpstreamAttempted: false, UpstreamServed: false,
			BillingStatus: "not_applicable", FinalErrorCode: hold.Code,
		}); errFinal != nil {
			log.Printf("[mkp] finalize denied request: %v", errFinal)
		}
		return okEnvelopeJSON(terminateJSON(status, hold.Code, hold.Message, 0))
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
	// LƯỢT ĐẾM DỪNG Ở ĐÂY, và vế này bắt buộc chứ không phải cho gọn.
	//
	// applyResponseInterceptors của CPA chạy cho CẢ đường count (xem
	// executeCountWithAuthManager), nên nếu không gác thì hook này làm đúng hai việc
	// sai: (1) recomputeRequestState chạy ClassifyFinal và ghi đè nhãn 'counted'
	// bằng 'failed' — bậc 2 đọc "không token" là upstream không phục vụ; (2)
	// recoverInputTokens đọc thân phản hồi của lượt đếm, mà thân đó CHÍNH LÀ một
	// khung {"input_tokens":N} — rồi tính tiền số token của một prompt chưa hề được
	// gửi đi. Đó đúng là "count tokens tự trừ tiền của user", chỉ đi qua cửa khác.
	if kind, errKind := app.db.RequestLogs().KindByRequest(req.RequestID); errKind == nil &&
		kind == requestKindCount {
		return okEnvelopeJSON(`{}`)
	}
	full := string(req.Body)
	excerpt := logging.CappedBody(full)
	if excerpt != "" {
		// Cùng lý do như đường stream: đếm trên thân GỐC, ghi bản đã cắt.
		if errSet := app.db.RequestLogs().SetResponseBody(req.RequestID, excerpt,
			logging.ServedContentChars(full)); errSet != nil {
			log.Printf("[mkp] set response body: %v", errSet)
		}
		// Non-streaming responses have no later stream chunk to trigger recovery.
		// Run the same bounded recovery path immediately so missing usage is not
		// left for the janitor.
		recoverInputTokens(req.RequestID)
		recomputeRequestState(req.RequestID)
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
		// SourceFormat là ĐỊNH DẠNG KHUNG này, và bản trước bỏ trắng nó.
		//
		// Host luôn gửi (handlers_stream.go:441 đặt SourceFormat: responseProtocol trên
		// MỌI khung), và nó là thứ duy nhất nói được quy ước cache của khung — vì khung
		// tới đây đã được translator dịch sang định dạng CLIENT, không còn là hình dạng
		// upstream. Xem ConventionForSourceFormat.
		SourceFormat string `json:"SourceFormat"`
	}
	if errUnmarshal := json.Unmarshal(payload, &req); errUnmarshal != nil {
		return okEnvelopeJSON(`{}`)
	}
	if req.RequestID == "" || req.ChunkIndex < 0 || len(req.Body) == 0 {
		return okEnvelopeJSON(`{}`)
	}
	// ĐẾM TRÊN KHUNG GỐC, KHÔNG TRÊN BẢN ĐÃ CẮT. CappedBody chặn chuỗi ĐEM LƯU;
	// khung gốc là thứ upstream thật sự gửi, và bộ đếm phải đo cái đó — nếu không
	// thì mọi khung vượt trần bị đếm thiếu đúng phần bị cắt.
	frame := string(req.Body)
	// KHÔNG GÁC request_kind Ở ĐÂY, và đó là một quyết định có đo.
	//
	// Bản đầu của làn count có gác, và nó là một lỗi con tự tạo: lượt đếm KHÔNG BAO
	// GIỜ stream (executeCountWithAuthManager đặt Stream: false, và hook này chỉ được
	// gọi từ handlers_stream.go), nên vế gác không chặn được gì — nhưng nó thêm MỘT
	// CÂU TRUY VẤN vào MỖI KHUNG SSE. Đường nối thân đã là đường giành khoá nặng
	// nhất của plugin (~917 nghìn lần trong 15 ngày), và pool chỉ có 4 kết nối, nên
	// đây đúng là chỗ không được thêm việc.
	excerpt := logging.CappedBody(frame)
	if errAppend := app.db.RequestLogs().AppendResponseBody(req.RequestID, excerpt,
		logging.ServedContentChars(frame)); errAppend != nil {
		log.Printf("[mkp] append response body: %v", errAppend)
	}
	// ĐỌC USAGE NGAY TRÊN KHUNG ĐANG CHẢY, KHÔNG ĐỢI ĐỌC LẠI TỪ DB.
	//
	// Đây là vế trả lời câu "tắt full log thì tính token đường nào".
	//
	// Bản trước chỉ LƯU thân rồi để một lượt sau đọc lại cột response_body mà tính.
	// Đường đó phụ thuộc vào việc thân có được lưu hay không, và thân bị chặn ở ba
	// chỗ: logging.go:171 bỏ hẳn body khi mode != full, CappedBody cắt ở 32KiB, và
	// Purge bôi trống nội dung sau 24h. Nên với log_mode != full thì KHÔNG có gì để
	// đọc lại — đo được 239 hàng mode 'standard' có 0 hàng lưu được body và 0 hàng
	// cứu được token.
	//
	// Khung ở đây là khung NGUYÊN, trong RAM, trước mọi vế cắt và lưu. Đếm tại đây là
	// việc độc lập hoàn toàn với chính sách log — đúng như Cậu chốt: phần log ghi hay
	// không ghi không liên quan đến việc tính tiền.
	observeStreamUsage(req.RequestID, req.SourceFormat, frame)
	return okEnvelopeJSON(`{}`)
}

// observeStreamUsage đọc usage từ MỘT khung SSE và gộp vào cột của hàng.
//
// TÁI DÙNG BỘ PARSER CÓ SẴN (logging.RecoverInputTokens), không viết parser thứ hai:
// nó đã đọc sáu hình dạng (Anthropic, OpenAI-Chat, Responses, DeepSeek, Gemini/
// Antigravity, Ollama) và đã gộp MAX theo từng trường như mergeUsage của 9Router —
// cần thiết vì Anthropic tách usage qua nhiều khung (message_start mang input+cache
// thật với output là số giả 1; message_delta mang output tích luỹ thật mà không nhắc
// lại input).
//
// KHÔNG tính tiền ở đây. Hook này chạy giữa dòng, hàng chưa chốt kết quả, và cửa
// kết toán cần câu trả lời xác định cho "đã phục vụ chưa". Chỗ này chỉ GHI SỐ; tiền
// do settleRecoveredRow nộp qua billing.Settle sau Finalize.
func observeStreamUsage(requestID, sourceFormat, frame string) {
	found := logging.RecoverInputTokens(frame)
	if !found.Found {
		return
	}
	// Token RA: ghi khi khung khai rõ một giá trị.
	if !found.AmbiguousOutput && found.OutputTokens > 0 {
		if _, errOut := app.db.RequestLogs().SaveRecoveredOutput(requestID,
			found.OutputTokens); errOut != nil {
			log.Printf("[mkp] cuu token ra tu khung: %v", errOut)
		}
	}
	total := found.Total()
	if total <= 0 {
		return
	}
	// KIỂM CHÉO TRƯỚC KHI GHI, cùng một phép với mọi đường cứu khác: con số thân khai
	// phải tương xứng độ dài request. Nhóm khai giả đặt đúng khung usage của nó vào
	// thân (đo 107 hàng hermesgate khai "prompt_tokens":20 cho 500.312 byte), nên
	// không kiểm ở đây là ghi lại y nguyên con số giả.
	row, errRow := app.db.RequestLogs().ByRequestID(requestID)
	if errRow != nil {
		return
	}
	if !store.InputTokensPlausible(row.RequestBytes, total) {
		return
	}
	// CacheSeparate đọc từ TÊN TRƯỜNG của khung (usageNode.cacheSeparate), không từ
	// phép so số — xem chú thích ở đó. SaveRecoveredInput dùng cờ này để gộp cache
	// theo đúng quy ước của khung.
	if _, errSave := app.db.RequestLogs().SaveRecoveredInput(store.RecoveredInput{
		RequestID:           requestID,
		InputTokens:         found.InputTokens,
		CacheReadTokens:     found.CacheReadTokens,
		CacheCreationTokens: found.CacheCreationTokens,
		CacheSeparate:       found.CacheSeparate,
	}); errSave != nil {
		log.Printf("[mkp] ghi token vao tu khung: %v", errSave)
	}
	_ = sourceFormat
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
	// LƯỢT ĐẾM KHÔNG ĐƯỢC GHI ATTEMPT.
	//
	// Đây là vế quan trọng nhất của việc phân loại, không phải cái nhãn. Claim của
	// billing tìm chủ cho một usage record bằng cách quét hàng đợi attempt theo
	// (key, credential, thời điểm) — usage record của host KHÔNG mang request_id.
	// Một attempt của lượt đếm nằm trong hàng đợi đó là một cái bẫy: nó luôn "đang
	// chạy", luôn ở gần đúng thời điểm (Claude Code đếm ngay trước khi chat), nên nó
	// bắt usage của lượt chat thật ngay bên cạnh. Đo 2026-09-05: 6 hàng count mang
	// 66.703 token và 2,019 credit không phải của chúng.
	//
	// Không ghi attempt thì không có gì để bắt, và lượt chat thật lấy lại được usage
	// của chính nó. Bằng chứng "đã thử upstream" cũng không ghi: lượt đếm có chạm
	// upstream, nhưng nó không phải một lượt PHỤC VỤ, và cột đó là bằng chứng cho
	// bậc thang kết luận "upstream có trả lời hay không".
	if kind, errKind := app.db.RequestLogs().KindByRequest(req.RequestID); errKind == nil &&
		kind == requestKindCount {
		return okEnvelopeJSON(`{}`)
	}
	// intercept_after is the definitive admission boundary for upstream: once
	// this hook runs CPA has selected a credential and will invoke it. Keep this
	// evidence even when usage is missing or the client cancels.
	if errMark := app.db.RequestLogs().MarkUpstreamAttempted(req.RequestID); errMark != nil {
		log.Printf("[mkp] mark upstream attempt: %v", errMark)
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

// Loại lượt gọi, rút ra từ đường HTTP host đã nhận.
//
// CPA gửi sẵn đường đó trong Metadata["request_path"]
// (executor.RequestPathMetadataKey, đặt ở requestExecutionMetadata) và mkp chưa bao
// giờ đọc. Hậu quả đo trên hệ thật 2026-09-05:
//
//   - /v1/messages/count_tokens là một lượt gọi ĐẾM. Nó không sinh token, không có
//     usage record, và host báo succeeded. mkp không phân biệt được nên kết luận
//     'failed/upstream_no_reply' cho 80/86 hàng — 80 dòng đỏ giả trong log.
//   - Tệ hơn: attempt của hàng count vẫn nằm trong hàng đợi Claim, nên usage của
//     một request KHÁC bám vào nó. 6 hàng count mang 66.703 token vào và 2,019
//     credit cho một thân 22.559 byte — 0,34 byte/token, bất khả. Đó chính là
//     "count tokens tự trừ tiền của user" mà anh Hà bắt: tiền không phải của lượt
//     đếm, nhưng nó bị GHI LÊN lượt đếm và mất khỏi request thật.
//
// Cách chặn là ở CỬA, không phải sửa hậu quả: hàng count được đánh dấu ngay lúc
// mở, rồi mọi đường sau đọc dấu đó — không hold, không tính RPM, không ghi attempt
// (nên không có gì để Claim bám vào), không tự đếm, không tính tiền.
const (
	requestKindChat  = "chat"
	requestKindCount = "count_tokens"
)

// requestKindFromPath phân loại một đường HTTP.
//
// Nhận cả hai cách viết vì hai giao thức viết khác nhau: Anthropic dùng
// /v1/messages/count_tokens, Gemini dùng /v1beta/models/{model}:countTokens.
func requestKindFromPath(path string) string {
	lowered := strings.ToLower(path)
	if strings.Contains(lowered, "count_tokens") || strings.Contains(lowered, "counttokens") {
		return requestKindCount
	}
	return requestKindChat
}

// requestPathFromMetadata đọc đường HTTP host gửi kèm.
func requestPathFromMetadata(meta map[string]any) string {
	return metadataString(meta, metaRequestPath)
}

// metaRequestPath là khoá host dùng — executor.RequestPathMetadataKey.
const metaRequestPath = "request_path"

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
	normalized, errNormalize := billing.NormalizeAndValidateUsage(rec)
	if errNormalize != nil {
		log.Printf("[mkp] usage rejected by validation: %v", errNormalize)
		return okEnvelopeJSON(`{}`)
	}
	rec = normalized.Record

	result, errCharge := billing.Charge(app.db, rec)
	if errCharge != nil {
		log.Printf("[mkp] charge error: %v", errCharge)
		return okEnvelopeJSON(`{}`)
	}

	// KẾT TOÁN QUA CỬA DUY NHẤT, hạng 'host' — hạng cao nhất.
	//
	// Đây là chỗ thay cho ReverseEstimatedCharge. Cửa tự biết phải làm gì với con số
	// mà đường tự đọc/tự đếm đã chốt trước đó: nó THAY con số ấy và chỉ dịch chuyển
	// phần CHÊNH, trong khi bản cũ phải thu đủ rồi gọi một vế hoàn riêng.
	//
	// Vì sao vế hoàn cũ không thể đúng: trên đường stream host gọi request.complete
	// TRƯỚC rồi mới publish usage (handlers_stream.go:152 — cùng một defer, complete
	// đứng trước Publish, và Publish chỉ xếp hàng). Nên đường ước lượng gần như luôn
	// thu trước, và mỗi request phải đi qua một lần thu + một lần hoàn. Đo được
	// 1.073 request mang cả hai hàng usage, tổng 835.998.984 micro.
	if result.RequestID != "" {
		// QUY ƯỚC CACHE của số host là ConventionFor(Provider, ExecutorType), do
		// rec.Shape() tự suy — KHÔNG tra request_logs.source_format ở đây.
		//
		// Số host được CPA đọc từ khung THÔ của upstream trước khi dịch
		// (claude_executor_stream.go:428 parse, :486 mới translate), nên hình dạng
		// của nó là hình dạng executor. source_format là định dạng CLIENT, chỉ đúng
		// cho khung đã dịch tới response.intercept_stream_chunk (đường tự đọc thân).
		// Bản 18afaa0 ghi đè Semantics theo source_format tại đây, SAU Charge: Charge
		// trừ tiền theo quy ước executor, Settle chốt theo quy ước client — cùng bộ
		// token, hai số tiền; đo trên hệ thật 187 settlement host bị 'unclassified'.
		if _, errSettle := billing.Settle(app.db, billing.SettleRequest{
			RequestID: result.RequestID,
			Source:    billing.SourceHost,
			Shape:     rec.Shape(),
			Record:    rec,
			AttemptNo: result.AttemptNo,
			// billing.Charge NGAY TRÊN đã trừ tiền cho con số này (settle hold, tràn
			// gói, tràn ví, ghi usage_records). Cờ này nói cửa CHỈ phân xử, đừng trừ
			// lần nữa — thiếu nó thì mỗi request qua đường host bị trừ đúng hai lần.
			MoneyMoved: true,
			// Số VÍ đã trừ THẬT, để cửa ghi money_moved_micro và hoàn đúng khoản này
			// khi bị nguồn hạng cao thay thế — không hoàn theo cost (phần chưa thu).
			MoneyMovedMicro: result.WalletMicro,
		}); errSettle != nil {
			log.Printf("[mkp] ket toan so host: %v", errSettle)
		}
	}

	// HOÀN PHẦN ƯỚC LƯỢNG KHI SỐ THẬT VỀ SAU — SAU Charge, TRƯỚC AttachUsage.
	//
	// Vị trí này là bắt buộc, không phải chỗ tiện tay:
	//
	//   - TRƯỚC Charge thì không được: hàng usage của host chưa tồn tại, nên không có
	//     bằng chứng nào để kết luận "số đo đã về".
	//   - SAU AttachUsage thì không được: câu đó CỘNG DỒN (cost = cost + excluded.cost),
	//     nên hoàn sau nó là để cột cost của hàng log giữ vĩnh viễn tổng hai lần thu.
	//
	// VÌ SAO CẦN, đo trên hệ thật 2026-09-06: trên đường stream, CPA gọi
	// request.complete TRƯỚC rồi mới publish usage (hàng đợi bất đồng bộ, trễ tới 32
	// GIÂY), nên cửa ước lượng gần như luôn thu trước. Khoá charge_claims chỉ chặn
	// đường ước lượng tự thu hai lần; nó KHÔNG chặn được hai đường KHÁC NHAU cùng thu,
	// vì đường host cố tình không đi qua khoá (một request retry có nhiều lượt gọi,
	// mỗi lượt phải thu thật). Sau bản khoá vẫn còn 9/241 request mang cả hai hàng.
	//
	// Vế này cũng là chỗ THAY SỐ SUY RA BẰNG SỐ ĐO: hàng a7bcacb2 plugin đếm
	// 232.957 vào / 111 ra trong khi host đo 255.652 / 967 — lệch 8,7 lần chiều ra.
	//
	// KHÔNG CÒN VẾ HOÀN Ở ĐÂY, và đó là điều cửa kết toán ra đời để làm.
	//
	// Bản trước gọi ReverseEstimatedCharge tại đúng chỗ này, kẹp giữa Charge và
	// AttachUsage, vì thứ tự đó là thứ tự DUY NHẤT chạy đúng: trước Charge thì hàng
	// của host chưa tồn tại nên không có gì để đối chiếu, sau AttachUsage thì câu
	// UPDATE cộng dồn đã khoá vĩnh viễn tổng hai lần thu vào cột cost.
	//
	// Một vế phải nằm đúng một chỗ giữa hai lời gọi khác mới chạy đúng là dấu hiệu
	// của kiến trúc sai, không phải của một vế khó. Giờ billing.Settle phân xử bằng
	// HẠNG NGUỒN nên không còn thứ tự nào cần bảo vệ: hạng thấp về sau bị bỏ qua,
	// hạng cao về sau thay số và chỉ dịch chuyển phần chênh. Không có lúc nào ví bị
	// trừ hai lần rồi chờ một vế hoàn chạy đúng để về lại.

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
		// 'failed' CHỈ khi host báo lỗi. 0 token KHÔNG phải lỗi của lượt gọi:
		// đó có thể là đường usage của host không đọc được số (xem chú thích dài
		// ở billing.Charge). Cùng một lớp lỗi, cùng một cách chữa — nếu chỉ sửa ở
		// charge.go thì cột status của usage_records vẫn nói lượt gọi đã lỗi, và
		// lastOkUsage lọc theo status='ok' nên bằng chứng "đã phục vụ" biến mất.
		status := "ok"
		if rec.Failed {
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
			UpstreamServed:  normalized.Served,
			TokenSource:     normalized.TokenSource,
			TokenQuality:    string(normalized.Quality),
			BillingStatus: func() string {
				if result.Billed {
					return "charged"
				}
				return normalized.BillingStatus
			}(),
		}); errAttach != nil {
			log.Printf("[mkp] attach usage to log: %v", errAttach)
		}
		// DÁN TIỀN HIỂN THỊ TỪ SỔ CÁI. AttachUsage vừa CỘNG DỒN excluded.cost lên
		// số đường tự đọc đã SET, nên cột cost đang là est + host — đúng motif 1.073
		// hàng đôi. Cửa kết toán (request_settlements) vừa chốt hạng 'host' ở trên
		// là nguồn chuẩn (SettledCost đã gồm cả cộng dồn retry qua addWithinRank),
		// nên SET thẳng số đó đè lại con số cộng dồn trung gian, đưa cột hiển thị về
		// đúng sổ cái. Thiếu vế này thì badge tiền lệch sổ cái trên mọi request stream.
		if settled, _, has, errSettled := billing.SettledCost(app.db, result.RequestID); errSettled != nil {
			log.Printf("[mkp] doc tien da chot de dan len log: %v", errSettled)
		} else if has {
			if errCost := app.db.RequestLogs().SetSettledCost(result.RequestID, settled); errCost != nil {
				log.Printf("[mkp] dan tien da chot len log: %v", errCost)
			}
		}
		if errFinal := app.db.RequestAttempts().MarkFinal(result.RequestID, result.AttemptNo); errFinal != nil {
			log.Printf("[mkp] mark final attempt: %v", errFinal)
		}
		// Usage can arrive after request.complete. Re-run the same resolver with
		// the newly persisted facts; AttachUsage itself never mutates lifecycle.
		recomputeRequestState(result.RequestID)
	}
	return okEnvelopeJSON(`{}`)
}

// recomputeRequestState is the late-evidence path for usage.handle. It is
// synchronous and idempotent; the janitor is only a crash backstop.
func recomputeRequestState(requestID string) {
	if app == nil || requestID == "" {
		return
	}
	row, errRow := app.db.RequestLogs().ByRequestID(requestID)
	if errRow != nil {
		return
	}
	ev := logging.FinalEvidence{HostOutcome: row.Outcome, HostStatus: row.HTTPStatus,
		HasLastAttempt: false, AnyOutputServed: false, TokenSource: row.UsageSource}
	if last, ok := app.db.RequestAttempts().LastAttempt(requestID); ok {
		ev.HasLastAttempt, ev.LastOutcome, ev.LastStatus = true, last.Outcome, last.HTTPStatus
		ev.LastCode, ev.LastMessage = last.ErrorCode, last.ErrorMessage
	}
	if had, err := app.db.RequestAttempts().HadFailedAttemptBeforeServe(requestID); err == nil {
		ev.HadFailedAttemptBeforeServe = had
	}
	if served, err := app.db.RequestAttempts().AnyOutputServed(requestID); err == nil {
		ev.AnyOutputServed = served
	}
	if providerOut, recoveredOut, err := outputTokenEvidence(requestID); err == nil {
		ev.ProviderOutputTokens = providerOut
		ev.RecoveredOutputTokens = recoveredOut
	}
	if !ev.AnyOutputServed {
		if total, err := lastOkUsage(requestID); err == nil && total > 0 {
			ev.AnyOutputServed = true
			ev.TokenSource = "provider"
		}
	}
	ev.ResponseHasContent = logging.ResponseHasRealContent(row.ResponseExcerpt)
	verdict := logging.ClassifyFinal(ev)
	_ = app.db.RequestLogs().Finalize(store.FinalizeInput{
		RequestID: requestID, Outcome: verdict.Outcome, HTTPStatus: verdict.HTTPStatus,
		ErrorType: verdict.Type, ErrorCode: verdict.Code, ErrorMessage: verdict.Message,
		UpstreamAttempted: verdict.UpstreamAttempted, UpstreamServed: verdict.UpstreamServed,
		TokenSource: verdict.TokenSource, TokenQuality: verdict.TokenQuality,
		BillingStatus: verdict.BillingStatus, FinalErrorCode: verdict.Code,
	})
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
		SELECT COALESCE(SUM(output_tokens + reasoning_tokens), 0)
		  FROM usage_records WHERE request_id = ? AND status = 'ok'`,
		requestID).Scan(&total)
	return total, errRow
}

// outputTokenEvidence returns real output/reasoning counts without collapsing
// response-content evidence into a fake billable token. Attempts and usage
// records are provider facts; recovered_output_tokens is body evidence.
func outputTokenEvidence(requestID string) (provider, recovered int64, err error) {
	if requestID == "" || app == nil {
		return 0, 0, fmt.Errorf("no request")
	}
	err = app.db.SQL().QueryRow(`
		SELECT COALESCE((SELECT SUM(output_tokens + reasoning_tokens)
		                  FROM request_attempts WHERE request_id = ?), 0),
		       COALESCE((SELECT recovered_output_tokens FROM request_logs WHERE request_id = ?), 0)`,
		requestID, requestID).Scan(&provider, &recovered)
	return provider, recovered, err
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
	// LƯỢT ĐẾM ĐÃ ĐÓNG TỪ intercept_before và không đi qua bậc thang nào ở đây.
	//
	// Bậc 2 của ClassifyFinal coi "không token" là bằng chứng upstream không phục
	// vụ, nên chạy nó trên một lượt đếm là bảo đảm ra nhãn đỏ: đo 2026-09-05,
	// 80/86 hàng count đang mang 'failed/upstream_no_reply'. Không có hold nào để
	// hoàn, không có thân nào cần tự đếm, không có tiền nào để thu.
	if kind, errKind := app.db.RequestLogs().KindByRequest(req.RequestID); errKind == nil &&
		kind == requestKindCount {
		return okEnvelopeJSON(`{}`)
	}
	// KẾT LUẬN THEO MỘT CHUẨN DUY NHẤT: logging.ClassifyFinal.
	//
	// Trước bản này khối phân loại nằm ngay ở đây, dài ba nhánh if lồng nhau, và
	// nó chỉ xét lượt cuối trong MỘT nhánh (outcome == "succeeded"). Hệ quả đo
	// được trên DB thật: 1.327 hàng ghi 'failed' khi lượt cuối là 'abandoned',
	// 22 hàng ghi 'succeeded' khi lượt cuối bị bỏ giữa đường, và 390/754 hàng
	// 'no_tokens' có nguyên nhân thật nằm ngay trong error_message của chính
	// hàng đó — vì không bậc nào đọc tới thân lỗi host gửi kèm.
	//
	// Giờ mọi bằng chứng được gom lại rồi đưa cho MỘT hàm quyết định
	// (logging.ClassifyFinal), và đây là chỗ DUY NHẤT gọi nó trên đường sống. Bản
	// trước còn một đường thứ hai — vòng gán nhãn của janitor gọi cùng hàm này trên
	// hàng cũ — đường đó đã xoá.
	ev := logging.FinalEvidence{
		HostOutcome: req.Outcome,
		HostStatus:  req.StatusCode,
		HostError:   req.Error,
	}
	if last, ok := app.db.RequestAttempts().LastAttempt(req.RequestID); ok {
		ev.HasLastAttempt = true
		ev.LastOutcome = last.Outcome
		ev.LastStatus = last.HTTPStatus
		ev.LastCode = last.ErrorCode
		ev.LastMessage = last.ErrorMessage
	}
	// Bằng chứng CHUỖI cho nhãn "thử lại thành công": phải có lượt lỗi TRƯỚC lượt
	// thành công đầu tiên. Không suy từ req.Outcome — host báo 'failed' vì hook
	// này chạy trước khi usage record về, tức trước khi có số liệu, và suy kiểu đó
	// đã cho ra 23/24 nhãn sai.
	if had, errHad := app.db.RequestAttempts().HadFailedAttemptBeforeServe(req.RequestID); errHad == nil {
		ev.HadFailedAttemptBeforeServe = had
	}
	// Bằng chứng tiền/token, hai nguồn độc lập vì chúng đến từ hai hàng đợi khác
	// nhau: attempt (do Claim ghi) và usage_records (do billing ghi). Complete có
	// thể chạy TRƯỚC usage.handle, nên thiếu một nguồn không có nghĩa là không có
	// token — phải hỏi cả hai.
	if served, errServed := app.db.RequestAttempts().AnyOutputServed(req.RequestID); errServed == nil && served {
		ev.AnyOutputServed = true
		ev.TokenSource = "provider"
	}
	if providerOut, recoveredOut, err := outputTokenEvidence(req.RequestID); err == nil {
		ev.ProviderOutputTokens = providerOut
		ev.RecoveredOutputTokens = recoveredOut
	}
	if !ev.AnyOutputServed {
		if usage, errUsage := lastOkUsage(req.RequestID); errUsage == nil && usage > 0 {
			ev.AnyOutputServed = true
			ev.TokenSource = "provider"
		}
	}
	// Thân phản hồi đã lưu: chỉ hỏi khi KHÔNG có token nào, vì đây là bậc dùng để
	// phân biệt "upstream không phục vụ" với "token bị mất ở đường usage".
	//
	// Cùng lượt đọc này lấy luôn NGUỒN THỨ BA của bằng chứng đã phục vụ: token
	// plugin tự cứu và token đã ghi trên hàng log. Chúng đọc từ thân phản hồi
	// chính upstream gửi, nên thật hơn cả usage record — đường usage chính là chỗ
	// số liệu bị mất. Thiếu vế này thì cứu được token ra chỉ đổi nhãn 15 hàng từ
	// upstream_no_reply sang usage_missing: bậc 2 không thấy token nên bậc 7 bắt.
	//
	// ĐẾM TOKEN TRƯỚC KHI PHÂN LOẠI. Thứ tự này là bắt buộc, không phải sở thích:
	// bậc 2 của ClassifyFinal coi TOKEN là bằng chứng "đã phục vụ", nên phân loại
	// trước khi đếm là kết luận trên một hàng còn trống rồi để nguyên đó — hàng nhận
	// nhãn 'no_tokens' trong khi vài dòng sau chính hook này đếm ra 278.726 token.
	// Đo trên hệ thật 2026-09-01 ngay sau khi bật đường đếm-ngay: hàng 83317, 83314,
	// 83309, 83303 đều mang succeeded/no_tokens VỚI token và tiền đã ghi đầy đủ.
	// Vòng gán nhãn của janitor sẽ sửa lại sau 5 phút, nhưng đó lại đúng cái độ trễ
	// mà bản này ra đời để bỏ.
	recoverInputTokens(req.RequestID)
	// Recovery may have produced usable token evidence synchronously. Re-read
	// the request after recovery so final classification never reports a false
	// zero-token result merely because usage.handle is asynchronous.
	if !ev.AnyOutputServed {
		if logRow, errLog := app.db.RequestLogs().ByRequestID(req.RequestID); errLog == nil {
			ev.TokenSource = logRow.UsageSource
			if logRow.RecoveredOutputTokens > 0 || logRow.OutputTokens > 0 {
				ev.AnyOutputServed = true
				ev.ResponseHasContent = false
			} else {
				ev.ResponseHasContent = logging.ResponseHasRealContent(logRow.ResponseExcerpt)
			}
		}
	}
	// Recovery above may have written output evidence synchronously. Refresh the
	// numeric fields before ClassifyFinal so requeststate can distinguish a real
	// recovered token from content-only evidence (which is not billable yet).
	if providerOut, recoveredOut, err := outputTokenEvidence(req.RequestID); err == nil {
		ev.ProviderOutputTokens = providerOut
		ev.RecoveredOutputTokens = recoveredOut
	}
	verdict := logging.ClassifyFinal(ev)
	final := store.FinalizeInput{
		RequestID:    req.RequestID,
		Outcome:      verdict.Outcome,
		HTTPStatus:   verdict.HTTPStatus,
		ErrorCode:    verdict.Code,
		ErrorMessage: verdict.Message,
		ErrorType:    verdict.Type,
		// CÂU CỦA HOST, vào cột riêng và bất biến.
		//
		// verdict.Message là câu HIỂN THỊ: với phần lớn hàng nó là câu host đã tóm
		// tắt, nhưng ở các bậc cuối nó là câu do CHÍNH plugin viết ("không lượt gọi
		// nào sinh token"…). Vòng gán nhãn ghi đè cột đó mỗi lần chạy, rồi lần sau
		// đọc lại chính nó làm bằng chứng — đúng vòng tròn mà v23 cắt. Cột này giữ
		// nguyên văn req.Error nên bằng chứng không bao giờ bị kết luận xoá.
		HostErrorMessage:  logging.RedactSecrets(logging.ErrorSummary(req.Error)),
		UpstreamAttempted: ev.HasLastAttempt,
		UpstreamServed:    verdict.UpstreamServed,
		TokenSource:       verdict.TokenSource,
		TokenQuality:      verdict.TokenQuality,
		BillingStatus:     verdict.BillingStatus,
		FinalErrorCode:    verdict.Code,
	}
	if errFinal := app.db.RequestLogs().Finalize(final); errFinal != nil {
		log.Printf("[mkp] finalize request log: %v", errFinal)
	}
	// TÍNH TIỀN Ở ĐÂY, SAU KHI KẾT QUẢ ĐÃ CHỐT. Một chỗ, một lần, và câu hỏi "đã
	// phục vụ chưa" có câu trả lời xác định. Cửa tự bỏ qua hàng mang số của host
	// (chúng có đường tiền riêng qua usage.handle) và hàng đã thu.
	settleRecoveredRow(req.RequestID)
	// ĐÁNH DẤU LƯỢT CUỐI Ở ĐÂY, không chỉ khi usage về.
	//
	// Trước bản này MarkFinal chỉ được gọi từ handleUsage, nên mọi request mà đường
	// usage của host im lặng KHÔNG có lượt nào mang is_final — đo 2026-09-05: 1.424
	// request. Modal chi tiết không tô đậm lượt nào, và câu "trạng thái của lượt cuối"
	// không có neo nào trên dữ liệu. request.complete thì luôn chạy, nên đây là chỗ
	// duy nhất đảm bảo mọi chuỗi đã đóng đều có đúng một lượt cuối.
	if errMark := app.db.RequestAttempts().MarkFinal(req.RequestID, 0); errMark != nil {
		log.Printf("[mkp] mark final attempt: %v", errMark)
	}

	// Cứu token VÀO nếu đường usage của host không mang nó về.
	//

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
	switch verdict.Settlement {
	case "release":
		billing.Release(app.db, req.RequestID)
	}
	return okEnvelopeJSON(`{}`)
}

// recoverInputTokens đọc lại token VÀO từ thân phản hồi đã lưu và ghi vào cột
// riêng khi đường usage của host không mang nó về.
//
// MỘT ĐƯỜNG DUY NHẤT: hook trên đường phục vụ. Vòng dọn của janitor đã bị xoá, nên
// không còn định nghĩa thứ hai nào về "thế nào là cứu được" — trước đây có hai bản
// và chúng lệch nhau.
//
// Rẻ: chỉ đọc MỘT hàng và chỉ khi hàng đó thật sự thiếu token vào. Hàng nào đã
// có số của host, hoặc đã xét rồi, thì thoát trước khi chạm tới thân phản hồi —
// việc quan trọng vì thân có thể tới 64KB và hook này nằm trên đường phục vụ.
func recoverInputTokens(requestID string) {
	if app == nil || requestID == "" {
		return
	}
	logRow, errLog := app.db.RequestLogs().ByRequestID(requestID)
	if errLog != nil {
		return
	}
	if !needsInputRecovery(logRow) {
		return
	}
	found := logging.RecoverInputTokens(logRow.ResponseExcerpt)
	// KIỂM CHÉO NGAY Ở ĐÂY, cùng một phép với vòng janitor: con số thân khai phải
	// tương xứng độ dài request. Nhóm khai giả đặt đúng khung usage của nó vào thân
	// (đo 2026-09-02: 107 hàng hermesgate, "prompt_tokens":20 cho 500.312 byte), nên
	// không kiểm ở đây thì hook ghi lại y nguyên con số giả rồi hàng rời tập ứng viên.
	if !store.InputTokensPlausible(logRow.RequestBytes, found.Total()) {
		found.Found = false
		found.InputTokens, found.CacheReadTokens, found.CacheCreationTokens = 0, 0, 0
	}
	// Token RA, độc lập với token vào. Cùng lý do như vòng dọn: host không mang
	// token ra về cho những hàng này (đo được 15 hàng mất 6.328 token, tất cả đang
	// mang nhãn upstream_no_reply sai dù thân có content_block_delta+message_stop).
	if !found.AmbiguousOutput && found.OutputTokens > 0 {
		if _, errOut := app.db.RequestLogs().SaveRecoveredOutput(requestID, found.OutputTokens); errOut != nil {
			log.Printf("[mkp] cuu token ra: %v", errOut)
		}
	}
	// HOOK CHỈ GHI CON SỐ, KHÔNG GHI KẾT LUẬN.
	//
	// Hook chạy trên đường phục vụ, và handleStreamChunk VẪN ĐANG nối thêm thân —
	// nhà cung cấp đặt khung usage ở khung CUỐI ('usage' nằm cùng dòng với
	// "finish_reason":"tool_calls"). Nên ở đây chỉ có một câu trả lời đáng tin: đọc
	// được một con số, hay chưa. Đọc được thì ghi (guard ở lúc GHI vẫn chặn đè lên số
	// của host); chưa thì để nguyên cột và vòng janitor xét lại khi thân đã hết.
	//
	// Không còn nhãn 'ambiguous'/'none' nào ghi từ đây: bản trước ghi chúng vào một
	// cột vừa là kết luận vừa là cửa gác, nên một kết luận sinh trước bằng chứng
	// khoá luôn hàng đó — đo được 9 hàng mang 'none' mà thân của chúng khai
	// 14.835 → 82.688 token vào, sạch.
	if found.Total() <= 0 {
		// NHÁNH 2 NGAY TẠI ĐÂY: upstream không gửi token thì TỰ ĐẾM, không đợi janitor.
		//
		// Bản trước để nhánh này CHỈ chạy ở janitor, với lý do đã tự viết ra: "hook
		// chạy khi thân vẫn đang nối thêm nên đếm ở đó là đếm nửa câu trả lời". Lý do
		// đó chỉ đúng cho chiều RA. Chiều VÀO đọc request_bytes, mà cột đó đo ở
		// intercept_before — nó ĐÃ XONG HOÀN TOÀN từ trước khi upstream trả byte đầu
		// tiên. Không có gì phải đợi.
		//
		// Hậu quả của việc đợi, đo trên hệ thật 2026-09-01: janitor chạy mỗi 5 phút,
		// nên MỌI request vừa xong đều hiện 0 token trong tối đa 5 phút — 8/15 hàng
		// của 5 phút gần nhất đang 0 trong khi request_bytes của chúng có sẵn
		// 1.023.264 byte (255.816 token). Đó đúng là khoảng thời gian admin mở màn
		// hình ra xem, nên "đã sửa" mà nhìn vào vẫn thấy 0.
		estimateUsageNow(requestID, logRow, found.OutputTokens)
		return
	}
	in := store.RecoveredInput{
		RequestID:           requestID,
		CacheSeparate:       found.CacheSeparate,
		InputTokens:         found.InputTokens,
		CacheReadTokens:     found.CacheReadTokens,
		CacheCreationTokens: found.CacheCreationTokens,
	}
	// CHỈ GHI SỐ, KHÔNG TÍNH TIỀN Ở ĐÂY.
	//
	// Hàm này chạy SỚM — trước Finalize ở handleComplete, và giữa dòng ở
	// handleResponseAfter — để màn hình có số ngay. Nhưng cửa tiền phải hỏi "lượt gọi
	// này đã phục vụ chưa", mà câu đó chỉ có câu trả lời sau Finalize. Tính tiền ở đây
	// là để kết quả phụ thuộc hook nào về trước: đo được 32 hàng chỉ thu token RA
	// trong khi 633 hàng cùng loại thu cả hai chiều. Xem settleRecoveredRow.
	if _, errSave := app.db.RequestLogs().SaveRecoveredInput(in); errSave != nil {
		log.Printf("[mkp] cuu token vao: %v", errSave)
	}
}

// estimateUsageNow là NHÁNH 2 của bậc thang, chạy ngay trên đường phục vụ.
//
// Đây là chỗ DUY NHẤT tự đếm token. Vòng janitor từng có một bản thứ hai của cùng
// luật này (logging.RecoverBatch) — nó đã bị xoá cùng năm vòng vá ngọn khác.
//
// Điều kiện y hệt: phải có NỘI DUNG ĐÃ PHỤC VỤ trên thân. Lượt chưa trả gì thì chưa
// phục vụ, và đếm cho nó là tính tiền một việc chưa xảy ra.
func estimateUsageNow(requestID string, logRow store.RequestLog, knownOutputTokens int64) {
	if (logRow.RequestChars <= 0 && logRow.RequestBytes <= 0) ||
		!store.HasContentEvidence(logRow.ResponseExcerpt) {
		return
	}
	est := logging.EstimateUsage(logging.EstimateInput{
		RequestChars:       logRow.RequestChars,
		RequestBytes:       logRow.RequestBytes,
		ServedContentChars: logRow.ServedContentChars,
		ResponseBody:       logRow.ResponseExcerpt,
	})
	if !est.Any() {
		return
	}
	// Input-only estimate is not proof that upstream served anything. A
	// canceled/failed stream can leave a large request body and a single empty
	// delta frame; charging the whole input in that case turns an unsuccessful
	// request into a huge debit. Only estimate when the captured response
	// contains actual generated output.
	if est.OutputTokens <= 0 && knownOutputTokens <= 0 {
		return
	}
	saved, errEst := app.db.RequestLogs().SaveEstimatedUsage(store.EstimatedUsageInput{
		RequestID:    requestID,
		InputTokens:  est.InputTokens,
		OutputTokens: est.OutputTokens,
	})
	if errEst != nil {
		log.Printf("[mkp] tu dem token: %v", errEst)
		return
	}
	// Không tính tiền ở đây, cùng lý do như nhánh đọc-từ-thân: cửa tiền chạy sau
	// Finalize. `saved` vẫn đọc để giữ hợp đồng của hàm ghi.
	_ = saved
}

// needsInputRecovery: hàng này có đáng đọc lại thân phản hồi hay không.
//
// Điều kiện là "host chưa nói gì về token VÀO và có thân phản hồi để đọc".
//
// KHÔNG đòi thêm "đã có token ra". Bản đầu đòi, với lập luận "có token ra thì
// mới là lượt gọi thật sự phục vụ" — lập luận đó sai với đúng nhóm cần cứu
// nhất: upstream nhận prompt, tính tiền token vào, rồi KHÔNG trả lời (mã
// upstream_no_reply). Đo được 68 hàng như vậy, thân phản hồi là usage-node trần
// {"input_tokens":22902} mà cột In vẫn hiện 0.
func needsInputRecovery(l store.RequestLog) bool {
	if l.ResponseExcerpt == "" {
		return false
	}
	// "ĐÃ CÓ SỐ" PHẢI LÀ "ĐÃ CÓ SỐ ĐÁNG TIN", và vế này đứng TRƯỚC mọi vế "cột đã
	// có giá trị" — kể cả vế token RA. Cùng một phép kiểm chéo với vòng cứu và với
	// AttachUsage: store.InputTokensPlausible.
	//
	// Vì sao phải đứng đầu: nhóm khai giả đo được trên hệ thật 2026-09-02 khai
	// CẢ HAI chiều trong cùng một khung ("prompt_tokens":20,"completion_tokens":5),
	// nên hàng có output_tokens = 5 và vế token RA ở dưới sẽ trả false trước khi ai
	// kịp xét chiều VÀO — 107 hàng đứng ở 20 token cho request 500.312 byte, và
	// janitor 5 phút sau mới sửa. Anh Hà đã bắt đúng chuyện đợi 5 phút đó.
	if !store.InputTokensPlausible(l.RequestBytes, l.TotalTokens-l.OutputTokens) {
		return true
	}
	// Chiều RA độc lập với recovery_state: cả 15 hàng mất token ra đều mang
	// state 'ambiguous' (kết luận đúng về chiều VÀO) trong khi vẫn còn thiếu token
	// ra. Gác sớm bằng state là bỏ sót đúng 100% số hàng cần cứu chiều này.
	if l.OutputTokens > 0 || l.RecoveredOutputTokens > 0 {
		return false
	}
	// Không đọc CỘT TRẠNG THÁI nữa: điều kiện dưới (mọi cột token của host và của
	// phần đọc lại đều bằng 0) LÀ cửa gác. Bản trước gác thêm bằng recovery_state và
	// cột đó mang ba việc một lúc, nên một trong ba lệch là hàng bị khoá vĩnh viễn.
	if l.InputTokens > 0 || l.CacheReadTokens > 0 || l.CacheCreationTokens > 0 {
		return false
	}
	if l.RecoveredInputTokens > 0 {
		return false
	}
	return true
}
