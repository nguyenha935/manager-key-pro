package portal

import (
	"net/http"
	"strconv"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// portalLogView is the user-facing projection of a request log. Everything the
// portal must never show is absent at the type level, not filtered at the
// template: request_context, response_body, upstream_body_excerpt,
// client_ip and raw error_message stay admin-only.
type portalLogView struct {
	ID         int64  `json:"id"`
	RequestID  string `json:"request_id"`
	TraceID    string `json:"trace_id"`
	Model      string `json:"model"`
	Alias      string `json:"alias"`
	Provider   string `json:"provider"`
	Outcome    string `json:"outcome"`
	HTTPStatus int    `json:"http_status"`
	ErrorType  string `json:"error_type"`
	// ErrorCode là enum của plugin (logging.Code*), KHÔNG mang dữ liệu request
	// nào — nên user được thấy để biết vì sao lượt gọi của mình không thành.
	// error_message thô vẫn admin-only vì nó có thể chứa nội dung upstream.
	ErrorCode    string `json:"error_code"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	Cost         int64  `json:"cost"`
	LatencyMs    int64  `json:"latency_ms"`
	TTFTMs       int64  `json:"ttft_ms"`
	CreatedAt    int64  `json:"created_at"`
}

func toPortalLogView(l store.RequestLog) portalLogView {
	return portalLogView{
		ID: l.ID, RequestID: l.RequestID, TraceID: l.TraceID,
		Model: l.ModelServed, Alias: l.Alias, Provider: l.Provider,
		Outcome: l.Outcome, HTTPStatus: l.HTTPStatus, ErrorType: l.ErrorType,
		ErrorCode:   l.ErrorCode,
		InputTokens: l.InputTokens, OutputTokens: l.OutputTokens,
		Cost: l.Cost, LatencyMs: l.LatencyMs, TTFTMs: l.TTFTMs,
		CreatedAt: l.CreatedAt,
	}
}

// portalAttemptView is one upstream call inside a request, as the owner may see
// it. It deliberately carries NO credential id: which of the system's accounts
// served the call is operator information, and the owner's question is only "how
// many tries did my request take, and why did the earlier ones fail".
type portalAttemptView struct {
	AttemptNo int `json:"attempt_no"`
	// Slot là số thứ tự tài khoản trong chuỗi (1, 2, 3…), thay cho auth id thật.
	Slot         int    `json:"slot"`
	Outcome      string `json:"outcome"`
	ErrorCode    string `json:"error_code"`
	HTTPStatus   int    `json:"http_status"`
	DurationMs   int64  `json:"duration_ms"`
	TotalTokens  int64  `json:"total_tokens"`
	Cost         int64  `json:"cost"`
	SwitchedAway bool   `json:"switched_away"`
}

// attemptChainsFor builds the per-request chains for a page of logs, hiding
// credential ids behind a slot number. Requests with a single attempt are left
// out entirely: a "chain" of one is noise, not information.
func (s *Server) attemptChainsFor(requestIDs []string) map[string][]portalAttemptView {
	out := map[string][]portalAttemptView{}
	chains, errChains := s.db.RequestAttempts().ListByRequests(requestIDs)
	if errChains != nil {
		return out
	}
	for requestID, attempts := range chains {
		if len(attempts) < 2 {
			continue
		}
		slots := map[string]int{}
		views := make([]portalAttemptView, 0, len(attempts))
		for i, a := range attempts {
			slot, seen := slots[a.UpstreamAccount]
			if !seen {
				slot = len(slots) + 1
				slots[a.UpstreamAccount] = slot
			}
			views = append(views, portalAttemptView{
				AttemptNo: a.AttemptNo, Slot: slot, Outcome: a.Outcome,
				ErrorCode: a.ErrorCode, HTTPStatus: a.HTTPStatus,
				DurationMs: a.DurationMs, TotalTokens: a.TotalTokens, Cost: a.Cost,
				// Lượt không phải cuối cùng = hệ thống đã chuyển sang tài khoản khác
				// sau lượt này. Lỗi của nó là của RIÊNG nó.
				SwitchedAway: i < len(attempts)-1,
			})
		}
		out[requestID] = views
	}
	return out
}

// ownedKey loads a key and enforces ownership. A miss returns 404 — never 403,
// so the portal does not confirm which key ids exist.
func (s *Server) ownedKey(userID, keyID string) (*store.Key, bool) {
	k, err := s.db.Keys().ByID(keyID)
	if err != nil || k.UserID != userID {
		return nil, false
	}
	return &k, true
}

// handleMyKeyLogs lists one owned key's request logs, paginated. The filters
// mirror the admin log page minus the admin-only ones.
func (s *Server) handleMyKeyLogs(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.getSession(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not authenticated"})
		return
	}
	keyID := r.URL.Query().Get("key_id")
	k, owned := s.ownedKey(sess.UserID, keyID)
	if !owned {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "key not found"})
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page <= 0 {
		page = 1
	}
	logs, total, errList := s.db.RequestLogs().ListPaged(store.ListPagedInput{
		Page: page, PageSize: 25,
		KeyID:     keyID,
		Outcome:   r.URL.Query().Get("outcome"),
		Model:     r.URL.Query().Get("model"),
		Provider:  r.URL.Query().Get("provider"),
		RequestID: r.URL.Query().Get("request_id"),
	})
	if errList != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errList.Error()})
		return
	}
	out := make([]portalLogView, 0, len(logs))
	requestIDs := make([]string, 0, len(logs))
	for _, lg := range logs {
		out = append(out, toPortalLogView(lg.RequestLog))
		if lg.RequestID != "" {
			requestIDs = append(requestIDs, lg.RequestID)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"key_id": k.ID, "key_name": k.Name,
		"logs": out, "total": total, "page": page,
		"chains": s.attemptChainsFor(requestIDs),
	})
}

// handleMyKeyLogDetail returns one logical call plus its attempt chain, for
// an owned key. Attempts carry tokens/cost/latency — the fields the user paid
// for — and never request bodies.
func (s *Server) handleMyKeyLogDetail(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.getSession(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "not authenticated"})
		return
	}
	requestID := r.URL.Query().Get("request_id")
	if requestID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request_id required"})
		return
	}
	logRow, errLog := s.db.RequestLogs().ByRequestID(requestID)
	if errLog != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	if _, owned := s.ownedKey(sess.UserID, logRow.KeyID); !owned {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	attempts, errAttempts := s.db.RequestAttempts().ListByRequest(requestID)
	if errAttempts != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": errAttempts.Error()})
		return
	}
	type attemptView struct {
		AttemptNo       int    `json:"attempt_no"`
		UpstreamAccount string `json:"upstream_account"`
		Model           string `json:"model"`
		Outcome         string `json:"outcome"`
		HTTPStatus      int    `json:"http_status"`
		InputTokens     int64  `json:"input_tokens"`
		OutputTokens    int64  `json:"output_tokens"`
		Cost            int64  `json:"cost"`
		LatencyMs       int64  `json:"latency_ms"`
		EndedAt         int64  `json:"ended_at"`
	}
	attemptOut := make([]attemptView, 0, len(attempts))
	for _, a := range attempts {
		attemptOut = append(attemptOut, attemptView{
			AttemptNo: a.AttemptNo, UpstreamAccount: a.UpstreamAccount,
			Model: a.Model, Outcome: a.Outcome, HTTPStatus: a.HTTPStatus,
			InputTokens: a.InputTokens, OutputTokens: a.OutputTokens,
			Cost: a.Cost, LatencyMs: a.DurationMs, EndedAt: a.EndedAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"log": toPortalLogView(logRow), "attempts": attemptOut,
		"attempts_are_partial": true,
	})
}
