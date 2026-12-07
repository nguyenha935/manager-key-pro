package embed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/scrub"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// candidate là một cặp credential và model đang phục vụ được.
type candidate struct {
	t    target
	cred source
	// protocols là các giao thức gọi được, theo thứ tự ưu tiên: những giao
	// thức đã trả vector, hoặc mọi giao thức của loại credential khi cặp chưa
	// có kết quả gọi thử nào.
	protocols []string
	// probedOK đúng khi cặp đã có ít nhất một giao thức được xác nhận trả vector.
	probedOK bool
}

// candidates trả mọi cặp phục vụ được tên model khách gọi.
//
// Khớp ĐÚNG TÊN, như máy chủ khớp tên model: tên khách gọi là alias nếu khối
// khai alias. Credential có prefix thì nhận thêm "<prefix>/<tên>", như máy
// chủ. Cặp đã gọi thử mà nhà cung cấp từ chối hẳn ("failed") hoặc không có
// giao thức ("unsupported") không được đưa ra; cặp chưa gọi thử lần nào thì
// được, vì lượt gọi thật cũng là một lần gọi thử.
func (s *Service) candidates(model string) ([]candidate, error) {
	list, _, err := s.sources()
	if err != nil {
		return nil, err
	}
	working, err := s.okProtocols()
	if err != nil {
		return nil, err
	}
	byID := make(map[string]source, len(list))
	for _, c := range list {
		if !c.Disabled {
			byID[c.ID] = c
		}
	}
	rows, err := s.DB.SQL().Query(`
		SELECT credential_id, model, upstream, provider, dialect, detected_by, enabled, state
		  FROM embed_targets
		 WHERE dialect <> ''`)
	if err != nil {
		return nil, fmt.Errorf("đọc model embedding: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []candidate
	inTargets := map[[2]string]bool{}
	for rows.Next() {
		var t target
		var enabled int
		var state string
		if err := rows.Scan(&t.CredentialID, &t.Model, &t.Upstream, &t.Provider, &t.Dialect, &t.DetectedBy, &enabled, &state); err != nil {
			return nil, err
		}
		inTargets[[2]string{t.CredentialID, strings.ToLower(t.Model)}] = true
		if enabled != 1 || (state != StateOK && state != StatePending) {
			continue
		}
		c, ok := byID[t.CredentialID]
		if !ok {
			continue
		}
		if strings.EqualFold(t.Model, model) || (c.Prefix != "" && strings.EqualFold(strings.TrimSpace(c.Prefix)+"/"+t.Model, model)) {
			protocols := working[[2]string{t.CredentialID, t.Model}]
			probedOK := len(protocols) > 0
			if !probedOK {
				protocols = protocolsOf(t.Dialect)
			}
			out = append(out, candidate{t: t, cred: c, protocols: protocols, probedOK: probedOK})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Nguồn riêng vừa thêm chưa chạy kịp Scan vẫn phục vụ được ngay; cặp đã có
	// trong embed_targets thì bắt buộc tôn trọng enabled và state.
	for _, c := range list {
		if !c.Own || c.Disabled {
			continue
		}
		for _, m := range c.Models {
			exposed := m.Exposed()
			if !strings.EqualFold(exposed, model) {
				continue
			}
			if inTargets[[2]string{c.ID, strings.ToLower(exposed)}] {
				break
			}
			up := strings.TrimPrefix(strings.TrimSpace(m.Name), "models/")
			if up == "" {
				up = exposed
			}
			t := target{
				CredentialID: c.ID, Model: exposed, Upstream: up,
				Provider: c.Provider, Dialect: c.Dialect, DetectedBy: DetectedByOwn,
			}
			out = append(out, candidate{t: t, cred: c, protocols: protocolsOf(c.Dialect)})
			break
		}
	}
	return out, nil
}

// ServeHTTP phục vụ POST /v1/embeddings.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "chỉ nhận POST", 0)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequestBytes))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "request_too_large",
				fmt.Sprintf("thân request vượt %d MB", maxRequestBytes>>20), 0)
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request", "không đọc được thân request", 0)
		return
	}
	req, errParse := parseEmbedRequest(body)
	if errParse != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", errParse.Error(), 0)
		return
	}
	plaintext := request.ExtractKey(r.Header)
	if plaintext == "" {
		writeError(w, http.StatusUnauthorized, "invalid_api_key", "thiếu key", 0)
		return
	}

	requestID := request.NewID()
	adm := s.Engine.AdmitDirect(request.InterceptPayload{
		RequestID: requestID, SourceFormat: "openai",
		Model: req.model, RequestedModel: req.model,
		Headers: r.Header, Body: body,
		Metadata: map[string]any{"request_path": r.URL.Path},
	})
	switch {
	case adm.KeyErr != nil:
		writeError(w, http.StatusServiceUnavailable, string(outcome.CodeAccountingUnavailable),
			"không đọc được key, tạm thời không phục vụ", 0)
		return
	case adm.Refusal != nil:
		writeError(w, adm.Refusal.HTTPStatus, string(adm.Refusal.Code), adm.Refusal.Message, adm.Refusal.RetryAfter)
		return
	case !adm.Admitted:
		writeError(w, http.StatusUnauthorized, "invalid_api_key", "key không hợp lệ", 0)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	out := s.serve(ctx, req, adm.Scope.Refs, crypto.HashKey(plaintext))
	out.result.RequestID = requestID
	s.Engine.FinishEmbed(out.result)
	if out.result.Delivered {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(out.body)
		return
	}
	writeError(w, out.result.HTTPStatus, out.code, out.message, out.retryAfter)
}

// served là kết quả của một request: lời chốt cho hàm chốt, và câu trả khách.
type served struct {
	result     request.EmbedResult
	body       []byte
	code       string
	message    string
	retryAfter int
}

// serve chọn credential, gọi, và thử credential khác khi lỗi là của RIÊNG
// credential ấy (hết hạn mức, khoá hỏng, model không có ở đó). Lỗi của chính
// request (400) trả thẳng cho khách: credential khác cũng sẽ trả đúng như vậy.
func (s *Service) serve(ctx context.Context, req embedRequest, refs []string, keyHash string) served {
	cands, err := s.candidates(req.model)
	if err != nil {
		logf("tìm credential cho %s: %v", req.model, err)
		return refusal(outcome.CodeAccountingUnavailable, http.StatusServiceUnavailable,
			"không đọc được danh sách model embedding", 0)
	}
	if len(cands) == 0 {
		return refusal(outcome.CodeModelNotServed, http.StatusNotFound,
			"không credential nào phục vụ model embedding "+req.model, 0)
	}
	_, globalProxy, _ := s.sources()

	tried := map[string]bool{}
	var last *served
	var soonest int64
	for attempt := 0; attempt < maxAttempts; attempt++ {
		now := store.Now()
		var list []scheduler.Candidate
		byID := map[string]candidate{}
		for _, c := range cands {
			if tried[c.cred.ID] {
				continue
			}
			if busy, until := s.cooling(c.cred.ID, now); busy {
				if soonest == 0 || until < soonest {
					soonest = until
				}
				continue
			}
			byID[c.cred.ID] = c
			list = append(list, scheduler.Candidate{
				ID: c.cred.ID, Provider: c.cred.Provider, Priority: c.cred.Priority, Status: "active",
			})
		}
		if len(list) == 0 {
			break
		}
		pick, từChối, errPick := scheduler.PickOwn(s.DB, scheduler.PickRequest{
			Model: req.model, Candidates: list, PackageScope: refs,
		}, keyHash)
		if errPick != nil {
			logf("chọn credential cho %s: %v", req.model, errPick)
			return refusal(outcome.CodeAccountingUnavailable, http.StatusServiceUnavailable,
				"không chọn được credential, tạm thời không phục vụ", 0)
		}
		if từChối != nil {
			if last != nil {
				break
			}
			return refusal(từChối.Code, từChối.HTTPStatus, từChối.Message, 0)
		}
		c, ok := byID[pick.AuthID]
		if !ok {
			return refusal(outcome.CodeAllowedUnavailable, http.StatusServiceUnavailable,
				"bộ chọn trả một credential không có trong danh sách", 0)
		}
		tried[c.cred.ID] = true

		protos := orderedProtocols(c.protocols, req, c.probedOK)
		if len(protos) == 0 {
			continue
		}
		var res callResult
		var verdict verdict
		var protocol string
		var triedAll []protocolResult
		for idx, p := range protos {
			protocol = p
			res = s.invoke(ctx, c.cred.ConfigCredential, globalProxy, c.t, p, req)
			verdict = classify(res)
			if verdict == verdictOK {
				s.record(c.t, p, req, res, verdict)
				return served{
					result: request.EmbedResult{
						AuthID: c.cred.ID, HTTPStatus: http.StatusOK, Delivered: true,
						InputTokens: res.tokens, UsageReported: res.usage,
						ResponseNote: fmt.Sprintf("%d vector × %d chiều qua %s%s", res.vectors, res.dims, p, res.note),
					},
					body: res.body,
				}
			}
			triedAll = append(triedAll, protocolResult{protocol: p, res: res, verdict: verdict})
			// Cặp đang StatePending chưa từng được probe thành công: lỗi 400 (vd Voyage
			// /v1/embeddings trả 400 "Model ... is not supported") hoặc 404/405 ở một
			// giao thức không được cắt ngang hay đánh chết cả cặp; chỉ đánh dấu riêng
			// giao thức ấy rồi thử tiếp giao thức kế.
			if !c.probedOK && idx < len(protos)-1 && (verdict == verdictModel || verdict == verdictClient) && ctx.Err() == nil {
				s.recordProtocolAttemptFailed(c.t, p, res)
				continue
			}
			break
		}
		if c.probedOK || len(protos) <= 1 || verdict == verdictCredential || verdict == verdictTransient {
			s.record(c.t, protocol, req, res, verdict)
		} else {
			allModel := len(triedAll) == len(protocolsOf(c.t.Dialect))
			for _, tr := range triedAll {
				if tr.verdict != verdictModel {
					allModel = false
					break
				}
			}
			if allModel {
				s.recordProbe(c.t, triedAll)
			} else if verdict == verdictModel {
				s.recordProtocolAttemptFailed(c.t, protocol, res)
			}
		}
		status := res.status
		if status == 0 {
			status = http.StatusBadGateway
		}
		msg := scrub.ScrubError(res.message)
		failed := served{
			result: request.EmbedResult{
				AuthID: c.cred.ID, HTTPStatus: status, Error: msg,
			},
			code: errorCode(status), message: msg,
			retryAfter: int(res.retryAfter.Seconds()),
		}
		last = &failed
		switch verdict {
		case verdictTransient:
			s.rest(c.cred.ID, restFor(res))
		case verdictCredential:
			s.rest(c.cred.ID, 10*time.Minute)
		case verdictClient:
			return failed
		}
		if ctx.Err() != nil {
			break
		}
	}
	if last != nil {
		return *last
	}
	wait := 0
	if soonest > 0 {
		wait = int((soonest - store.Now() + 999) / 1000)
	}
	return refusal(outcome.CodeAllowedUnavailable, http.StatusServiceUnavailable,
		"mọi credential của model này đang cooldown, thử lại sau", wait)
}

func refusal(code outcome.Code, status int, message string, retryAfter int) served {
	return served{
		result:  request.EmbedResult{HTTPStatus: status, Refusal: code, Error: message},
		code:    string(code),
		message: message, retryAfter: retryAfter,
	}
}

// Bốn loại kết quả của một lần gọi, theo việc thử credential khác có ích không.
type verdict int

const (
	verdictOK verdict = iota
	// verdictTransient: hết hạn mức, quá tải, lỗi mạng. Credential nghỉ một
	// lúc, thử credential khác.
	verdictTransient
	// verdictCredential: khoá hỏng hoặc không có quyền. Credential nghỉ lâu,
	// thử credential khác, và cặp này bị đánh dấu failed.
	verdictCredential
	// verdictModel: model không có ở credential này. Đánh dấu failed, thử
	// credential khác.
	verdictModel
	// verdictClient: lỗi của chính request. Trả thẳng, không thử nữa.
	verdictClient
)

func classify(r callResult) verdict {
	switch {
	case r.ok():
		return verdictOK
	case r.status == 0, r.status == http.StatusTooManyRequests, r.status == http.StatusRequestTimeout,
		r.status >= 500, r.status == http.StatusOK:
		// 200 mà không có vector là phản hồi hỏng của nhà cung cấp, không phải
		// lỗi của khách.
		return verdictTransient
	case r.status == http.StatusUnauthorized, r.status == http.StatusForbidden,
		r.status == http.StatusPaymentRequired:
		return verdictCredential
	case r.status == http.StatusNotFound, r.status == http.StatusMethodNotAllowed:
		return verdictModel
	}
	return verdictClient
}

func restFor(r callResult) time.Duration {
	if r.retryAfter > 0 {
		return min(r.retryAfter, 10*time.Minute)
	}
	if r.status == http.StatusTooManyRequests {
		return time.Minute
	}
	return 30 * time.Second
}

// errorCode đặt mã lỗi trả khách cho một mã HTTP của nhà cung cấp, cùng bảng
// với cột error_code của hàng request.
func errorCode(status int) string {
	switch {
	case status == http.StatusTooManyRequests:
		return string(outcome.CodeUpstreamRateLimited)
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return string(outcome.CodeUpstreamAuth)
	case status == http.StatusRequestTimeout || status == http.StatusGatewayTimeout:
		return string(outcome.CodeUpstreamTimeout)
	case status == http.StatusServiceUnavailable:
		return string(outcome.CodeUpstreamOverloaded)
	case status >= 500:
		return string(outcome.CodeUpstreamError)
	}
	return string(outcome.CodeUpstreamRejected)
}

// writeError trả lỗi theo đúng khuôn mà cổng nhận dùng cho mọi lần từ chối.
func writeError(w http.ResponseWriter, status int, code, message string, retryAfter int) {
	if status == 0 {
		status = http.StatusBadGateway
	}
	w.Header().Set("Content-Type", "application/json")
	if retryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"type": code, "message": message},
	})
}
