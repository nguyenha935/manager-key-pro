package rerank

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
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

type candidate struct {
	t         target
	cred      source
	protocols []string
	probedOK  bool
}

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
		  FROM rerank_targets
		 WHERE dialect <> ''`)
	if err != nil {
		return nil, fmt.Errorf("đọc model rerank: %w", err)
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
	// Nguồn riêng vừa thêm chưa chạy kịp Scan (chưa có hàng trong rerank_targets)
	// vẫn phục vụ được ngay; cặp đã có hàng trong bảng thì tôn trọng enabled/state.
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
			up := strings.TrimSpace(m.Name)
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

// ServeHTTP phục vụ POST /v1/rerank và POST /v2/rerank.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "chỉ nhận POST", 0)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxClientBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeError(w, http.StatusRequestEntityTooLarge, "request_too_large",
				fmt.Sprintf("thân request vượt %d MB", maxClientBody>>20), 0)
			return
		}
		writeError(w, http.StatusBadRequest, "invalid_request", "không đọc được thân request", 0)
		return
	}
	req, errParse := parseRerankRequest(body, r.URL.Path, r.UserAgent())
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
	var pre *tokens.BodySize
	if sz, ok := tokens.MeasureRerankInput(body); ok {
		pre = &sz
	}
	adm := s.Engine.AdmitDirect(request.InterceptPayload{
		RequestID: requestID, SourceFormat: "openai",
		Model: req.model, RequestedModel: req.model,
		Headers: r.Header, Body: body, PreMeasured: pre,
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

	w.Header().Set("X-Request-Id", requestID)
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	out := s.serve(ctx, requestID, req, adm.Scope.Refs, crypto.HashKey(plaintext))
	out.result.RequestID = requestID
	s.Engine.FinishRerank(out.result)
	if out.result.Delivered {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(out.body)
		return
	}
	writeError(w, out.result.HTTPStatus, out.code, out.message, out.retryAfter)
}

type served struct {
	result     request.RerankResult
	body       []byte
	code       string
	message    string
	retryAfter int
}

func (s *Service) serve(ctx context.Context, reqID string, req rerankRequest, refs []string, keyHash string) served {
	cands, err := s.candidates(req.model)
	if err != nil {
		logf("tìm credential cho %s: %v", req.model, err)
		return refusal(outcome.CodeAccountingUnavailable, http.StatusServiceUnavailable,
			"không đọc được danh sách model rerank", 0)
	}
	if len(cands) == 0 {
		return refusal(outcome.CodeModelNotServed, http.StatusNotFound,
			"không credential nào phục vụ model rerank "+req.model, 0)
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

		protos := c.protocols
		if len(protos) == 0 {
			protos = []string{ProtocolCohere}
		}
		if c.probedOK {
			protos = protos[:1]
		}
		var protocol string
		var res callResult
		var v verdict
		for idx, p := range protos {
			protocol = p
			res = s.invoke(ctx, c.cred.ConfigCredential, globalProxy, c.t, p, req)
			v = classify(res)
			if v == verdictOK || idx == len(protos)-1 {
				break
			}
			// Lỗi khoá/hết hạn mức/mạng/5xx là lỗi của credential chứ không phải sai giao thức.
			if v == verdictCredential || res.status == 0 || res.status == http.StatusTooManyRequests || res.status >= 500 {
				break
			}
		}
		s.recordLive(c.t, protocol, res, v)
		if v == verdictOK {
			body, errFmt := formatClientResponse(req, reqID, res)
			if errFmt == nil {
				note := fmt.Sprintf("%d/%d tài liệu qua %s", len(res.items), len(req.docs), protocol)
				if res.searchUnits > 0 {
					note += fmt.Sprintf(" (%d search_units)", res.searchUnits)
				}
				return served{
					result: request.RerankResult{
						AuthID: c.cred.ID, HTTPStatus: http.StatusOK, Delivered: true,
						InputTokens: res.tokens, SearchUnits: res.searchUnits, UsageReported: res.usage,
						ResponseNote: note,
					},
					body: body,
				}
			}
			res.message = errFmt.Error()
			v = verdictTransient
		}
		status := res.status
		if status == 0 {
			status = http.StatusBadGateway
		}
		msg := scrub(res.message)
		if msg == "" {
			msg = fmt.Sprintf("nhà cung cấp trả mã %d", status)
		}
		failed := served{
			result: request.RerankResult{
				AuthID: c.cred.ID, HTTPStatus: status, Error: msg,
			},
			code: errorCode(status), message: msg,
			retryAfter: int(res.retryAfter.Seconds()),
		}
		last = &failed
		switch v {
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
		"mọi credential của model rerank này đang cooldown, thử lại sau", wait)
}

func refusal(code outcome.Code, status int, message string, retryAfter int) served {
	return served{
		result:     request.RerankResult{HTTPStatus: status, Refusal: code, Error: message},
		code:       string(code),
		message:    message,
		retryAfter: retryAfter,
	}
}

type verdict int

const (
	verdictOK verdict = iota
	verdictTransient
	verdictCredential
	verdictModel
	verdictClient
)

func classify(r callResult) verdict {
	switch {
	case r.ok():
		return verdictOK
	case r.status == 0, r.status == http.StatusTooManyRequests, r.status == http.StatusRequestTimeout,
		r.status >= 500, r.status == http.StatusOK:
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
