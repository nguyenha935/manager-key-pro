package systemone

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	errscrub "github.com/nguyenha935/manager-key-pro/internal/scrub"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// decideRequest là thân khách gửi, đã kiểm khung.
type decideRequest struct {
	model string
	raw   map[string]json.RawMessage
	// multipart: khách gửi thân multipart; parts là các phần ảnh sau phần
	// request, theo đúng thứ tự (wire.go).
	multipart bool
	parts     []part
	// headers là các tiêu đề bật tính năng khách gửi, chuyển tiếp nguyên.
	headers map[string]string
}

// parseRequest kiểm đúng phần khung mà mọi nhà cung cấp System One cùng đòi:
// model, state, và questions là một object có ít nhất một câu. Kiểu từng câu
// hỏi để nhà cung cấp kiểm: nó trả 400 kèm lý do, và lý do ấy đi thẳng về
// khách.
func parseRequest(body []byte) (decideRequest, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil || raw == nil {
		return decideRequest{}, errors.New("thân request phải là một object JSON")
	}
	var model string
	if err := json.Unmarshal(raw["model"], &model); err != nil || strings.TrimSpace(model) == "" {
		return decideRequest{}, errors.New("thiếu model")
	}
	if st := bytes.TrimSpace(raw["state"]); len(st) == 0 || bytes.Equal(st, []byte("null")) {
		return decideRequest{}, errors.New("thiếu state")
	}
	var questions map[string]json.RawMessage
	if err := json.Unmarshal(raw["questions"], &questions); err != nil || len(questions) == 0 {
		return decideRequest{}, errors.New("questions phải là một object có ít nhất một câu hỏi, khoá là mã câu hỏi")
	}
	return decideRequest{model: strings.TrimSpace(model), raw: raw}, nil
}

// candidate là một nguồn phục vụ được tên model khách gọi, kèm tên gửi đi.
type candidate struct {
	up       upstream
	upstream string
}

// candidates trả mọi nguồn khai tên model khách gọi, so không phân biệt chữ
// hoa như cổng nhận.
func (s *Service) candidates(model string) ([]candidate, error) {
	list, host, err := s.upstreams()
	if err != nil {
		return nil, err
	}
	var out []candidate
	for _, u := range list {
		for _, m := range u.Models {
			if catalog.Excluded(u.Excluded, m) {
				continue
			}
			if extraprov.MatchModel(u.Prefix, host.ForceModelPrefix, m.Exposed(), model) {
				out = append(out, candidate{up: u, upstream: m.Name})
				break
			}
		}
	}
	return out, nil
}

// ServeHTTP phục vụ POST /v1/systemone.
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
	body, xong, werr := readBody(w, r)
	defer xong()
	if werr != nil {
		writeError(w, werr.status, werr.code, werr.message, 0)
		return
	}
	js, parts, multi, werr := splitMultipart(r.Header.Get("Content-Type"), body)
	if werr != nil {
		writeError(w, werr.status, werr.code, werr.message, 0)
		return
	}
	req, errParse := parseRequest(js)
	if errParse != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", errParse.Error(), 0)
		return
	}
	req.multipart, req.parts, req.headers = multi, parts, optionalHeaders(r.Header)

	requestID := request.NewID()
	admitBody := body
	var preMeasured *tokens.BodySize
	if multi {
		admitBody = js
		sz := tokens.MeasureBody(js)
		for _, p := range parts {
			sz.AttachmentChars += int64(len(p.data))
			if tok, ok := tokens.MeasureImageRaw(p.data); ok {
				sz.Images++
				sz.ImageTokens += tok
			}
		}
		preMeasured = &sz
	}
	adm := s.Engine.AdmitDirect(request.InterceptPayload{
		RequestID: requestID, SourceFormat: "openai",
		Model: req.model, RequestedModel: req.model,
		Headers: r.Header, Body: admitBody, PreMeasured: preMeasured,
		Metadata: map[string]any{"request_path": r.URL.Path},
	})
	xong()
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

	// SDK chính chủ đọc tiêu đề này vào requestId của câu trả và của lỗi; đây
	// là mã khách đưa người vận hành để tra hàng request.
	w.Header().Set("X-TypeSafe-Request-Id", requestID)
	ctx, cancel := context.WithTimeout(r.Context(), requestBudget)
	defer cancel()
	out := s.serve(ctx, req, adm.Scope.Refs, crypto.HashKey(plaintext))
	out.result.RequestID = requestID
	s.Engine.FinishDecide(out.result)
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
	result     request.DecideResult
	body       []byte
	code       string
	message    string
	retryAfter int
}

func refusal(code outcome.Code, status int, message string, retryAfter int) served {
	return served{
		result:  request.DecideResult{HTTPStatus: status, Refusal: code, Error: message},
		code:    string(code),
		message: message, retryAfter: retryAfter,
	}
}

// serve chọn nguồn, gọi, và thử nguồn khác khi lỗi là của RIÊNG nguồn ấy (hết
// credit, khoá hỏng, quá tải, model không có ở đó). Lỗi của chính request
// (400, 422) trả thẳng cho khách: nguồn khác cũng sẽ trả đúng như vậy.
func (s *Service) serve(ctx context.Context, req decideRequest, refs []string, keyHash string) served {
	cands, err := s.candidates(req.model)
	if err != nil {
		logf("tìm nguồn cho %s: %v", req.model, err)
		return refusal(outcome.CodeAccountingUnavailable, http.StatusServiceUnavailable,
			"không đọc được danh sách nguồn System One", 0)
	}
	if len(cands) == 0 {
		return refusal(outcome.CodeModelNotServed, http.StatusNotFound,
			"không nguồn nào phục vụ model "+req.model, 0)
	}

	tried := map[string]bool{}
	var last *served
	var soonest int64
	for attempt := 0; attempt < maxAttempts; attempt++ {
		now := store.Now()
		var list []scheduler.Candidate
		byID := map[string]candidate{}
		for _, c := range cands {
			if tried[c.up.ID] {
				continue
			}
			if busy, until := s.cooling(c.up.ID, now); busy {
				if soonest == 0 || until < soonest {
					soonest = until
				}
				continue
			}
			byID[c.up.ID] = c
			list = append(list, scheduler.Candidate{
				ID: c.up.ID, Provider: c.up.providerName(), Priority: c.up.Priority, Status: "active",
			})
		}
		if len(list) == 0 {
			break
		}
		pick, từChối, errPick := scheduler.PickOwn(s.DB, scheduler.PickRequest{
			Model: req.model, Candidates: list, PackageScope: refs,
		}, keyHash)
		if errPick != nil {
			logf("chọn nguồn cho %s: %v", req.model, errPick)
			return refusal(outcome.CodeAccountingUnavailable, http.StatusServiceUnavailable,
				"không chọn được nguồn, tạm thời không phục vụ", 0)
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
				"bộ chọn trả một nguồn không có trong danh sách", 0)
		}
		tried[c.up.ID] = true

		res := s.call(ctx, c.up, c.upstream, req)
		verdict := classify(res)
		if verdict == verdictOK {
			return served{
				result: request.DecideResult{
					AuthID: c.up.ID, HTTPStatus: http.StatusOK, Delivered: true,
					InputTokens: res.input, OutputTokens: res.output, UsageReported: res.usage,
					ResponseNote: string(res.body),
				},
				body: res.body,
			}
		}
		if request.ClientGone(ctx) {
			return served{
				result: request.DecideResult{AuthID: c.up.ID, HTTPStatus: request.StatusClientGone,
					Canceled: true, Error: request.ClientGoneMessage},
				code: string(outcome.CodeClientCanceled), message: request.ClientGoneMessage,
			}
		}
		status := res.status
		if status == 0 {
			status = http.StatusBadGateway
		}
		failed := served{
			result: request.DecideResult{
				AuthID: c.up.ID, HTTPStatus: status, Error: res.message,
			},
			code: errorCode(status), message: clientMessage(verdict, res),
			retryAfter: int(res.retryAfter.Seconds()),
		}
		last = &failed
		switch verdict {
		case verdictTransient:
			s.rest(c.up.ID, restFor(res))
		case verdictSource:
			s.rest(c.up.ID, 10*time.Minute)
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
		"mọi nguồn của model này đang nghỉ sau lỗi, thử lại sau", wait)
}

// callResult là kết quả MỘT lần gọi nhà cung cấp.
type callResult struct {
	// status là mã HTTP của nhà cung cấp; 0 khi không tới được nhà cung cấp.
	status int
	// body là thân trả khách khi thành công, đã bỏ phần chỉ của nhà cung cấp.
	body          []byte
	answered      bool
	input, output int64
	usage         bool
	// message là câu lỗi của nhà cung cấp hoặc của bước gọi, đã gỡ đường link.
	message    string
	retryAfter time.Duration
	// works: nhà cung cấp hiểu đúng đường và khuôn (trả answers, hoặc trả
	// refusal của OpenAI). local: plugin từ chối trước khi gửi vì khuôn của
	// đường không chở được request.
	works, local bool
}

// call gửi thân khách tới một nguồn, chỉ thay tên model bằng tên gửi đi.
func (s *Service) call(ctx context.Context, u upstream, upstreamModel string, req decideRequest) callResult {
	res, _ := s.dial(ctx, u, upstreamModel, req, false)
	return res
}

// dial gửi request tới một nguồn và trả kết quả cùng từng lần thử.
//
// Nguồn có đường đã chốt (RouteOK) thì đi thẳng đường ấy, trừ khi redetect
// (nút Gọi thử). Không thì dò theo luật ở routes.go: ứng viên lần lượt, mỗi
// ứng viên thử các kiểu gửi khoá; đường tạm đã lưu và kiểu khoá vừa được nhận
// được thử trước. Lỗi của chính request ở đường thật (400/422) vẫn làm thử
// tiếp, vì cùng mã ấy cũng là "không phải khuôn này" (OpenAI và AI/ML API cùng
// đường /v1/decisions); dò xong mà không đường nào trả answers thì trả câu lỗi
// đầu tiên không phải 404/405, ưu tiên lời từ chối của chính plugin.
func (s *Service) dial(ctx context.Context, u upstream, upstreamModel string, req decideRequest,
	redetect bool) (callResult, []Attempt) {
	if rt := u.Route; rt != nil && rt.CallState == RouteOK && !redetect {
		auth := rt.CallAuth
		if u.Auth != "" {
			auth = u.Auth
		}
		return s.attempt(ctx, u, callCandidate{rt.CallURL, rt.CallKind}, auth, upstreamModel, req), nil
	}
	cands, preferred := u.Candidates, ""
	if rt := u.Route; rt != nil && rt.CallURL != "" {
		saved := callCandidate{rt.CallURL, rt.CallKind}
		cands = append([]callCandidate{saved}, without(cands, saved)...)
		preferred = rt.CallAuth
	}
	var attempts []Attempt
	var first, local *callResult
	for _, c := range cands {
		var refused *callResult
		for _, auth := range u.authOrder(preferred) {
			res := s.attempt(ctx, u, c, auth, upstreamModel, req)
			attempts = append(attempts, Attempt{URL: showURL(c.URL), Kind: c.Kind, Auth: auth,
				Status: res.status, Note: attemptNote(res)})
			switch {
			case res.local:
				if local == nil {
					local = &res
				}
			case res.works:
				s.saveCall(u.sourceID(), u.Base, c, auth, RouteOK)
				return res, attempts
			case res.status == http.StatusUnauthorized || res.status == http.StatusForbidden:
				if refused == nil {
					refused = &res
				}
				continue
			case pathMissing(res.status) || res.status == http.StatusBadRequest ||
				res.status == http.StatusUnprocessableEntity:
				preferred = auth
				if first == nil && !pathMissing(res.status) {
					first = &res
				}
			default:
				// 402, 429, 5xx, không kết nối được: lỗi của nguồn.
				s.saveCall(u.sourceID(), u.Base, c, auth, RouteTentative)
				return res, attempts
			}
			refused = nil
			break
		}
		if refused != nil {
			// Mọi kiểu gửi khoá đều bị từ chối: khoá sai, thử đường khác vô ích.
			s.saveCall(u.sourceID(), u.Base, c, AuthBearer, RouteTentative)
			return *refused, attempts
		}
	}
	switch {
	case local != nil:
		return *local, attempts
	case first != nil:
		return *first, attempts
	}
	return callResult{status: http.StatusNotFound,
		message: "không đường gọi nào của nhà cung cấp khớp"}, attempts
}

func without(list []callCandidate, c callCandidate) []callCandidate {
	out := make([]callCandidate, 0, len(list))
	for _, x := range list {
		if x != c {
			out = append(out, x)
		}
	}
	return out
}

// authOrder của một nguồn: kiểu bắt buộc nếu có, không thì mọi kiểu, kiểu đã
// được nhận đứng đầu.
func (u upstream) authOrder(preferred string) []string {
	if u.Auth != "" {
		return []string{u.Auth}
	}
	return authOrder(preferred)
}

// authOrder đặt kiểu gửi khoá đã được nhận lên đầu.
func authOrder(preferred string) []string {
	if preferred == "" {
		return authStyles
	}
	out := []string{preferred}
	for _, a := range authStyles {
		if a != preferred {
			out = append(out, a)
		}
	}
	return out
}

func attemptNote(res callResult) string {
	switch {
	case res.answered:
		return "trả answers"
	case res.works:
		return "đúng đường, " + res.message
	}
	return res.message
}

// pathMissing nói một mã HTTP có nghĩa "đường này không có" không.
func pathMissing(status int) bool {
	return status == http.StatusNotFound || status == http.StatusMethodNotAllowed
}

// attempt dựng thân theo khuôn của ứng viên rồi gửi.
func (s *Service) attempt(ctx context.Context, u upstream, c callCandidate, auth, upstreamModel string,
	req decideRequest) callResult {
	p, err := encode(c.Kind, req, upstreamModel, c.URL)
	if err != nil {
		var le *localError
		if errors.As(err, &le) {
			return callResult{status: http.StatusBadRequest, message: le.message, local: true}
		}
		return callResult{message: scrub(err.Error())}
	}
	endpoint := strings.ReplaceAll(c.URL, modelSlot, upstreamModel)
	return s.send(ctx, u, endpoint, p, c.Kind, auth, req)
}

// send gửi một thân đã dựng tới đúng một đường. Tiêu đề bật tính năng của
// khách đặt sau tiêu đề của nguồn: khách xin ảnh thì nguồn không tắt được.
func (s *Service) send(ctx context.Context, u upstream, endpoint string, p payload, kind, auth string,
	req decideRequest) callResult {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(p.body))
	if err != nil {
		return callResult{message: scrub(err.Error())}
	}
	for k, v := range u.Headers {
		httpReq.Header.Set(k, v)
	}
	for k, v := range p.headers {
		httpReq.Header.Set(k, v)
	}
	httpReq.Header.Set("Content-Type", p.contentType)
	setAuth(httpReq.Header, auth, u.APIKey)
	resp, err := s.client(u.ProxyURL).Do(httpReq)
	if err != nil {
		return callResult{message: scrub(err.Error())}
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	res := callResult{status: resp.StatusCode, retryAfter: retryAfter(resp.Header)}
	switch {
	case err != nil:
		res.message = scrub(err.Error())
		return res
	case len(data) > maxResponseBytes:
		res.message = fmt.Sprintf("phản hồi vượt %d MB", maxResponseBytes>>20)
		return res
	}
	if resp.StatusCode != http.StatusOK {
		res.message = errorMessage(data, resp.StatusCode)
		return res
	}
	data, err = decode(kind, data, req)
	var refused *refusalError
	switch {
	case errors.As(err, &refused):
		res.status, res.works, res.message = http.StatusUnprocessableEntity, true, scrub(refused.Error())
		return res
	case err != nil:
		res.message = "không đọc được câu trả lời của nhà cung cấp: " + scrub(err.Error())
		return res
	}
	clean, in, outTok, usage, answered := sanitize(data, req.model)
	if !answered {
		res.message = "nhà cung cấp trả 200 mà không có answers"
		return res
	}
	res.body, res.input, res.output, res.usage, res.answered, res.works = clean, in, outTok, usage, true, true
	return res
}

// sanitize đọc câu trả lời thành công: lấy usage, đặt lại tên model khách gọi,
// và bỏ những trường chỉ của nhà cung cấp. Khách của plugin trả theo bảng giá
// của plugin, nên giá gốc vừa sai với họ vừa lộ nhà cung cấp:
//
//	usage.cost, usage.cost_details, usage.is_byok   OpenRouter (cost cả OpenCode)
//	usage.opencode                                  sổ thanh toán của OpenCode
//	provider, id                                    OpenRouter ("TypeSafe", gen-dec-…)
//	provider_metadata                               Vercel (giá và định tuyến)
//	meta                                            AI/ML API, eu/jev (giá, nhà cung cấp)
func sanitize(data []byte, exposed string) ([]byte, int64, int64, bool, bool) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil || top == nil {
		return nil, 0, 0, false, false
	}
	var answers map[string]json.RawMessage
	if err := json.Unmarshal(top["answers"], &answers); err != nil || answers == nil {
		return nil, 0, 0, false, false
	}
	if _, ok := top["model"]; ok {
		top["model"], _ = json.Marshal(exposed)
	}
	var in, outTok int64
	usage := false
	if raw, ok := top["usage"]; ok {
		var u map[string]json.RawMessage
		if json.Unmarshal(raw, &u) == nil && u != nil {
			var okIn, okOut bool
			in, okIn = intField(u, "input_tokens", "prompt_tokens")
			outTok, okOut = intField(u, "output_tokens", "completion_tokens")
			usage = okIn
			if !okOut {
				outTok = 0
			}
			for _, k := range []string{"cost", "cost_details", "is_byok", "opencode"} {
				delete(u, k)
			}
			top["usage"], _ = json.Marshal(u)
		}
	}
	for _, k := range []string{"provider", "id", "provider_metadata", "meta"} {
		delete(top, k)
	}
	clean, err := json.Marshal(top)
	if err != nil {
		return nil, 0, 0, false, false
	}
	return clean, in, outTok, usage, true
}

// intField đọc trường số nguyên đầu tiên có mặt trong các tên cho trước.
func intField(m map[string]json.RawMessage, names ...string) (int64, bool) {
	for _, n := range names {
		raw, ok := m[n]
		if !ok {
			continue
		}
		var v json.Number
		if json.Unmarshal(raw, &v) != nil {
			continue
		}
		if i, err := v.Int64(); err == nil && i >= 0 {
			return i, true
		}
	}
	return 0, false
}

// scrub khử mọi đường link, IP nội bộ và khoá trong câu lỗi của nhà cung cấp.
// Câu 402 của OpenCode mang trang nạp tiền có mã tổ chức của tài khoản (đo ngày
// 2026-11-23), và câu ấy đi vào log của khách.
func scrub(s string) string {
	return errscrub.ScrubError(s)
}

// errorMessage đọc câu lỗi trong thân phản hồi lỗi, theo mọi khuôn đã tra:
//
//	{"error":{"message":...}}            OpenCode, OpenRouter, Vercel
//	{"error":"..."}                      eu/jev
//	{"detail":"..."}                     TypeSafe 400, Databricks
//	{"detail":{"message":...}}           TypeSafe 401/403
//	{"detail":[{"loc":..,"msg":..}]}     TypeSafe/Databricks 422 (FastAPI)
//	{"title":..,"message":..}            AI/ML API
//	{"errors":[{"code":..,"message":..}]}  Cloudflare
func errorMessage(data []byte, status int) string {
	var top map[string]json.RawMessage
	msg := ""
	if json.Unmarshal(data, &top) == nil {
		msg = textOf(top["error"])
		if msg == "" {
			msg = textOf(top["errors"])
		}
		if msg == "" {
			msg = textOf(top["detail"])
		}
		if msg == "" {
			msg = textOf(top["message"])
		}
		if msg == "" {
			msg = textOf(top["title"])
		}
	}
	if msg == "" {
		msg = strings.TrimSpace(string(data))
		if len(msg) > 300 {
			msg = msg[:300]
		}
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	return truncate(scrub(msg), 300)
}

// textOf rút câu chữ từ một trường lỗi: chuỗi, object có message/msg, hoặc
// mảng lỗi kiểu FastAPI (nối các msg kèm vị trí).
func textOf(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return strings.TrimSpace(str)
	}
	var obj struct {
		Message string `json:"message"`
		Msg     string `json:"msg"`
	}
	if json.Unmarshal(raw, &obj) == nil && (obj.Message != "" || obj.Msg != "") {
		return strings.TrimSpace(obj.Message + obj.Msg)
	}
	var list []struct {
		Loc     []any  `json:"loc"`
		Msg     string `json:"msg"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &list) == nil && len(list) > 0 {
		var parts []string
		for _, e := range list {
			if e.Message != "" {
				parts = append(parts, strings.TrimSpace(e.Message))
				continue
			}
			loc := make([]string, 0, len(e.Loc))
			for _, l := range e.Loc {
				loc = append(loc, fmt.Sprint(l))
			}
			parts = append(parts, strings.TrimSpace(strings.Join(loc, ".")+": "+e.Msg))
		}
		return strings.Join(parts, "; ")
	}
	return ""
}

func retryAfter(h http.Header) time.Duration {
	if v := strings.TrimSpace(h.Get("Retry-After")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return time.Duration(n) * time.Second
		}
	}
	return 0
}

// Bốn loại kết quả của một lần gọi, theo việc thử nguồn khác có ích không.
type verdict int

const (
	verdictOK verdict = iota
	// verdictTransient: quá tải, hết hạn mức tạm thời, lỗi mạng. Nguồn nghỉ
	// một lúc, thử nguồn khác.
	verdictTransient
	// verdictSource: khoá hỏng, không có quyền, hết credit (402). Nguồn nghỉ
	// lâu, thử nguồn khác.
	verdictSource
	// verdictModel: model không có ở nguồn này. Thử nguồn khác.
	verdictModel
	// verdictClient: lỗi của chính request. Trả thẳng, không thử nữa.
	verdictClient
)

func classify(r callResult) verdict {
	switch {
	case r.status == http.StatusOK && r.answered:
		return verdictOK
	case r.status == 0, r.status == http.StatusTooManyRequests, r.status == http.StatusRequestTimeout,
		r.status >= 500, r.status == http.StatusOK:
		// 200 mà không có answers là phản hồi hỏng của nhà cung cấp.
		return verdictTransient
	case r.status == http.StatusUnauthorized, r.status == http.StatusForbidden,
		r.status == http.StatusPaymentRequired:
		return verdictSource
	case r.status == http.StatusNotFound, r.status == http.StatusMethodNotAllowed:
		return verdictModel
	}
	return verdictClient
}

// clientMessage là câu trả khách khi lượt gọi hỏng. Lỗi của chính request thì
// trả lý do của nhà cung cấp, vì khách cần nó để sửa thân request. Lỗi của
// nguồn (khoá, credit, quá tải) là chuyện của người vận hành: khách chỉ cần
// biết lỗi ở phía nào.
func clientMessage(v verdict, r callResult) string {
	if v == verdictClient {
		return r.message
	}
	if r.status == 0 {
		return "không gọi được nhà cung cấp"
	}
	return fmt.Sprintf("nhà cung cấp trả HTTP %d", r.status)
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
// với đường embeddings.
func errorCode(status int) string {
	switch {
	case status == http.StatusTooManyRequests:
		return string(outcome.CodeUpstreamRateLimited)
	case status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusPaymentRequired:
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
