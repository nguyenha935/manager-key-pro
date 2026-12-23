package embed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/scrub"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

type candidate struct {
	t         target
	cred      catalog.ConfigCredential
	protocols []string
	probedOK  bool
	// active là mã mọi khoá đang bật của cùng đơn vị cho model này.
	active []string
}

// candidates trả mọi khoá thành viên đang bật (bỏ qua disabled_members của 5B)
// phục vụ được model khách gọi theo đúng ForceModelPrefix.
func (s *Service) candidates(model string) ([]candidate, string, error) {
	units, host, err := s.scanUnits()
	if err != nil {
		return nil, "", err
	}
	working, err := s.okProtocols()
	if err != nil {
		return nil, "", err
	}
	byID := make(map[string]extraprov.ScanUnit, len(units))
	for _, u := range units {
		byID[u.UnitID] = u
	}
	targets, err := extraprov.ListTargets(s.DB, extraprov.KindEmbed)
	if err != nil {
		return nil, "", fmt.Errorf("đọc model embedding: %w", err)
	}
	var out []candidate
	inTargets := map[[2]string]bool{}
	for _, tr := range targets {
		if tr.Dialect == "" {
			continue
		}
		inTargets[[2]string{tr.UnitID, strings.ToLower(tr.Model)}] = true
		if !tr.Enabled || (tr.State != StateOK && tr.State != StatePending) {
			continue
		}
		u, ok := byID[tr.UnitID]
		if !ok || tr.OnlySwitch(u) {
			continue
		}
		if !extraprov.MatchModel(u.Prefix, host.ForceModelPrefix, tr.Model, model) {
			continue
		}
		active := extraprov.ActiveMembers(u, tr.DisabledMembers)
		if len(active) == 0 {
			continue
		}
		found := working[[2]string{tr.UnitID, tr.Model}]
		probedOK := len(found) > 0
		t := target{
			CredentialID: tr.UnitID, Model: tr.Model, Upstream: tr.Upstream,
			Provider: tr.Provider, Dialect: tr.Dialect, DetectedBy: tr.DetectedBy,
		}
		for _, m := range active {
			cred := credFromUnitMember(u, m)
			protocols := found
			if !probedOK {
				protocols = protocolsAt(tr.Dialect, cred)
			}
			out = append(out, candidate{
				t:         t,
				cred:      cred,
				protocols: protocols,
				probedOK:  probedOK,
				active:    extraprov.MemberIDs(active),
			})
		}
	}

	// Dự phòng tiền-quét cho nguồn riêng vừa lưu chưa kịp Scan.
	for _, u := range units {
		if !u.IsOwn || len(u.Members) == 0 {
			continue
		}
		for _, m := range u.Models {
			if catalog.Excluded(u.Excluded, m) {
				continue
			}
			exposed := m.Exposed()
			if !extraprov.MatchModel(u.Prefix, host.ForceModelPrefix, exposed, model) {
				continue
			}
			if inTargets[[2]string{u.UnitID, strings.ToLower(exposed)}] {
				break
			}
			up := strings.TrimPrefix(strings.TrimSpace(m.Name), "models/")
			if up == "" {
				up = exposed
			}
			t := target{
				CredentialID: u.UnitID, Model: exposed, Upstream: up,
				Provider: u.Provider, Dialect: u.Dialect, DetectedBy: DetectedByOwn,
			}
			for _, mem := range u.Members {
				cred := credFromUnitMember(u, mem)
				out = append(out, candidate{
					t:         t,
					cred:      cred,
					protocols: protocolsAt(u.Dialect, cred),
					active:    extraprov.MemberIDs(u.Members),
				})
			}
			break
		}
	}
	return out, host.ProxyURL, nil
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "chỉ nhận POST", 0)
		return
	}
	plaintext, refused := request.KnownKey(s.DB, r, maxRequestBytes)
	if refused != nil {
		writeError(w, refused.HTTPStatus, string(refused.Code), refused.Message, 0)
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

type served struct {
	result     request.EmbedResult
	body       []byte
	code       string
	message    string
	retryAfter int
}

func (s *Service) serve(ctx context.Context, req embedRequest, refs []string, keyHash string) served {
	cands, globalProxy, err := s.candidates(req.model)
	if err != nil {
		logf("tìm credential cho %s: %v", req.model, err)
		return refusal(outcome.CodeAccountingUnavailable, http.StatusServiceUnavailable,
			"không đọc được danh sách model embedding", 0)
	}
	if len(cands) == 0 {
		return refusal(outcome.CodeModelNotServed, http.StatusNotFound,
			"không credential nào phục vụ model embedding "+req.model, 0)
	}

	tried := map[string]bool{}
	var last *served
	var soonest int64
	for attempt := 0; attempt < maxAttempts; {
		now := store.Now()
		var list, missed []scheduler.Candidate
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
			pick := scheduler.Candidate{
				ID: c.cred.ID, Provider: c.cred.Provider, Priority: c.cred.Priority, Status: "active",
			}
			if s.misses.Has(c.t.CredentialID, c.t.Model, c.cred.ID) {
				missed = append(missed, pick)
			} else {
				list = append(list, pick)
			}
		}
		if len(list)+len(missed) == 0 {
			break
		}
		// Khoá bị xếp sau chỉ là xếp SAU: nó có khi là khoá duy nhất khách này được dùng.
		var (
			pick    scheduler.PickResponse
			từChối  *scheduler.Refusal
			errPick error
		)
		for _, nhóm := range [][]scheduler.Candidate{list, missed} {
			if len(nhóm) == 0 {
				continue
			}
			list = nhóm
			pick, từChối, errPick = scheduler.PickOwn(s.DB, scheduler.PickRequest{
				Model: req.model, Candidates: list, PackageScope: refs,
			}, keyHash)
			if errPick != nil || từChối == nil {
				break
			}
		}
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
		var calls []protocolResult
		for _, p := range protos {
			res := s.invoke(ctx, c.cred, globalProxy, c.t, p, req)
			calls = append(calls, protocolResult{protocol: p, res: res, verdict: classify(res)})
			if v := calls[len(calls)-1].verdict; (v != verdictModel && v != verdictClient) || ctx.Err() != nil {
				break
			}
		}
		if slices.ContainsFunc(calls, func(c protocolResult) bool { return !c.res.local }) {
			attempt++
		}
		best, verdict := overall(calls, false)
		res := best.res
		if verdict == verdictOK {
			s.misses.Drop(c.t.CredentialID, c.t.Model, c.cred.ID)
			for _, wrong := range calls[:len(calls)-1] {
				s.recordProtocolAttemptFailed(c.t, wrong.protocol, wrong.res)
			}
			s.record(c.t, best.protocol, req, res, verdict)
			return served{
				result: request.EmbedResult{
					AuthID: c.cred.ID, HTTPStatus: http.StatusOK, Delivered: true,
					InputTokens: res.tokens, UsageReported: res.usage,
					ResponseNote: fmt.Sprintf("%d vector × %d chiều qua %s%s", res.vectors, res.dims, best.protocol, res.note),
				},
				body: res.body,
			}
		}
		if request.ClientGone(ctx) {
			return served{
				result: request.EmbedResult{AuthID: c.cred.ID, HTTPStatus: request.StatusClientGone,
					Canceled: true, Error: request.ClientGoneMessage},
				code: string(outcome.CodeClientCanceled), message: request.ClientGoneMessage,
			}
		}
		switch {
		case verdict == verdictTransient:
			s.record(c.t, best.protocol, req, res, verdict)
		case verdict == verdictModel && (c.probedOK || len(calls) == len(protocolsAt(c.t.Dialect, c.cred))):
			// Mọi giao thức của khoá đã thử, xem extraprov.Misses.
			if all, dead := s.misses.Note(c.t.CredentialID, c.t.Model, c.cred.ID, c.active); all {
				s.recordProbe(c.t, calls, verdict, dead)
			}
		}
		status := res.status
		if status < http.StatusBadRequest {
			// Không gọi được, hoặc trả 200 mà câu trả lời hỏng khuôn.
			status = http.StatusBadGateway
		}
		msg := scrub.ScrubError(res.message)
		failed := served{
			result: request.EmbedResult{
				AuthID: c.cred.ID, HTTPStatus: status, Error: msg,
			},
			code: errorCode(status), message: scrub.ClientMessage(best.verdict == verdictClient, res.status, msg),
			retryAfter: int(res.retryAfter.Seconds()),
		}
		if verdict == verdictUnclear && res.pointsAway {
			failed.message += "; kiểm lại địa chỉ tệp trong request có mở được không"
		}
		// Câu từ chối của plugin không che lỗi thật của một nguồn đã gọi.
		if last == nil || !res.local {
			last = &failed
		}
		if d := extraprov.RestFor(verdict, res.status, res.retryAfter, len(list) == 1); d > 0 {
			s.rest(c.cred.ID, d)
			s.misses.Dead(c.t.CredentialID, c.cred.ID, res.status, d)
		}
		// Plugin từ chối vì giao thức của nguồn này không chở được request thì thử nguồn khác.
		if verdict == verdictClient && !res.local {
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

type verdict = extraprov.Verdict

const (
	verdictOK         = extraprov.VerdictOK
	verdictTransient  = extraprov.VerdictTransient
	verdictCredential = extraprov.VerdictCredential
	verdictModel      = extraprov.VerdictModel
	verdictClient     = extraprov.VerdictClient
	verdictUnclear    = extraprov.VerdictUnclear
)

func classify(r callResult) verdict { return extraprov.VerdictOf(r.status, r.ok(), r.pointsAway) }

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
		"error": map[string]any{"type": code, "message": ngonngu.Khách(message)},
	})
}
