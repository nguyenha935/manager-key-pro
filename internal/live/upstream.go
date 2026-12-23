package live

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/scrub"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// candidate là một khoá (CPA hoặc nguồn riêng mkp-live) khai model khách gọi.
type candidate struct {
	cred      catalog.ConfigCredential
	unitID    string
	baseModel string
	upstream  string
	exposed   string
}

func credFromUnitMember(u extraprov.ScanUnit, m extraprov.ResolvedMember) catalog.ConfigCredential {
	base := strings.TrimSpace(m.BaseURL)
	if base == "" {
		base = strings.TrimSpace(u.BaseURL)
	}
	if base == "" && u.IsOwn {
		base = defaultBase
	}
	proxy := strings.TrimSpace(m.ProxyURL)
	if proxy == "" {
		proxy = strings.TrimSpace(u.ProxyURL)
	}
	hdrs := extraprov.CleanHeaders(u.Headers)
	for k, v := range m.Headers {
		hdrs[k] = v
	}
	prov := m.Provider
	if prov == "" {
		prov = u.Provider
	}
	return catalog.ConfigCredential{
		ID:       m.ID,
		Provider: prov,
		Kind:     u.Kind,
		APIKey:   m.APIKey,
		BaseURL:  base,
		ProxyURL: proxy,
		Prefix:   u.Prefix,
		Headers:  hdrs,
		Models:   u.Models,
		Excluded: u.Excluded,
		Priority: u.Priority,
	}
}

// matchModelWithForce tìm model khách gọi trong một danh sách model, hỗ trợ
// cả tên khách gọi (alias) lẫn tên gốc Google, và áp chuẩn force-model-prefix (CPA 8.1.2).
func matchModelWithForce(prefix string, forcePrefix bool, excluded []string, models []catalog.ConfigModel, model string) (upstream, exposed, baseExposed string, ok bool) {
	prefix = strings.Trim(strings.TrimSpace(prefix), "/")
	for _, m := range models {
		name := strings.TrimSpace(m.Name)
		if name == "" || catalog.Excluded(excluded, m) {
			continue
		}
		base := m.Exposed()
		for _, n := range []string{base, name} {
			if (!forcePrefix || prefix == "") && strings.EqualFold(n, model) {
				return name, base, base, true
			}
			if prefix != "" && strings.EqualFold(prefix+"/"+n, model) {
				return name, prefix + "/" + base, base, true
			}
		}
	}
	return "", "", "", false
}

// matchModel giữ chữ ký cũ cho unit test và tương thích ngược.
func matchModel(c catalog.ConfigCredential, model string) (upstream, exposed string, ok bool) {
	up, ex, _, ok := matchModelWithForce(c.Prefix, false, c.Excluded, c.Models, model)
	return up, ex, ok
}

func (s *Service) exposedName(model string) string {
	cands, _, err := s.candidates(model)
	if err != nil || len(cands) == 0 {
		return model
	}
	return cands[0].exposed
}

// Serves trả lời (cóPhụcVụ, cóBằngChứng) cho cổng nhận của Gemini Live.
func (s *Service) Serves(model string) (bool, bool) {
	if strings.TrimSpace(model) == "" || s == nil {
		return true, false
	}
	units, host, err := s.scanUnits()
	if err != nil || len(units) == 0 {
		return true, false
	}
	tmap := s.targetMap()
	for _, u := range units {
		if len(u.Members) == 0 {
			continue
		}
		_, _, base, ok := matchModelWithForce(u.Prefix, host.ForceModelPrefix, u.Excluded, u.Models, model)
		if !ok {
			continue
		}
		if tr, exists := tmap[[2]string{u.UnitID, strings.ToLower(base)}]; exists {
			if !tr.Enabled || len(extraprov.ActiveMembers(u, tr.DisabledMembers)) == 0 {
				continue
			}
		}
		return true, true
	}
	return false, true
}

// candidates trả mọi khoá đang bật phục vụ được tên model khách gọi.
func (s *Service) candidates(model string) ([]candidate, string, error) {
	units, host, err := s.scanUnits()
	if err != nil {
		return nil, "", err
	}
	tmap := s.targetMap()
	var out []candidate
	for _, u := range units {
		if len(u.Members) == 0 {
			continue
		}
		upstream, exposed, base, ok := matchModelWithForce(u.Prefix, host.ForceModelPrefix, u.Excluded, u.Models, model)
		if !ok {
			continue
		}
		active := u.Members
		if tr, exists := tmap[[2]string{u.UnitID, strings.ToLower(base)}]; exists {
			if !tr.Enabled {
				continue
			}
			active = extraprov.ActiveMembers(u, tr.DisabledMembers)
			if len(active) == 0 {
				continue
			}
		}
		for _, m := range active {
			out = append(out, candidate{
				cred:      credFromUnitMember(u, m),
				unitID:    u.UnitID,
				baseModel: base,
				upstream:  upstream,
				exposed:   exposed,
			})
		}
	}
	return out, host.ProxyURL, nil
}

type failure struct {
	code    websocket.StatusCode
	reason  string
	status  int
	refusal outcome.Code
	detail  string
	authID  string
}

func refused(code outcome.Code, status int, message string) *failure {
	return &failure{
		code: closeOfStatus(status), reason: string(code) + ": " + message,
		status: status, refusal: code, detail: message,
	}
}

type verdict = extraprov.Verdict

const (
	verdictTransient  = extraprov.VerdictTransient
	verdictCredential = extraprov.VerdictCredential
	// verdictOther: khoá này không mở được phiên với model ấy, hay một lý do chưa biết.
	verdictOther   = extraprov.VerdictModel
	verdictClient  = extraprov.VerdictClient
	verdictUnclear = extraprov.VerdictUnclear
)

// classifyHandshake xếp loại lúc bắt tay, trước khi nội dung nào của khách được gửi đi.
func classifyHandshake(status int) verdict { return extraprov.VerdictOf(status, false, false) }

func classifyClose(code websocket.StatusCode, reason string) verdict {
	lowered := strings.ToLower(reason)
	switch {
	case extraprov.MemberStatus(http.StatusBadRequest, reason) == http.StatusUnauthorized:
		// Google đóng phiên bằng 1007, mã của khung hỏng, cả khi khoá sai.
		return verdictCredential
	case code == websocket.StatusInvalidFramePayloadData:
		return verdictClient
	case code == websocket.StatusTryAgainLater, code == websocket.StatusInternalError, code < 0:
		return verdictTransient
	case strings.Contains(lowered, "quota"), strings.Contains(lowered, "exhausted"), strings.Contains(lowered, "rate limit"):
		return verdictTransient
	case strings.Contains(lowered, "api key"), strings.Contains(lowered, "permission"), strings.Contains(lowered, "unauthorized"):
		return verdictCredential
	}
	return verdictOther
}

// harmlessReasons là những lý do Google hay đóng phiên mà không nói gì về tài khoản gốc.
var harmlessReasons = map[string]bool{"": true, "Internal error encountered.": true, "session expired": true}

// clientReason là lý do đóng phiên mà KHÁCH đọc, cùng luật với scrub.ClientMessage: lỗi
// của chính setup giữ nguyên câu của Google vì khách cần nó để sửa, phiên kết thúc bình
// thường cũng vậy. Mọi lý do khác có thể mang số dự án, hạn mức hay tình trạng thanh toán
// của tài khoản gốc, nên khách chỉ biết lỗi ở phía nào. Mã đóng luôn tới khách nguyên vẹn,
// và log của người vận hành giữ đủ câu.
func clientReason(code websocket.StatusCode, reason string) string {
	v := classifyClose(code, reason)
	switch {
	case v == verdictClient, harmlessReasons[reason],
		v == verdictOther && (code == websocket.StatusNormalClosure || code == websocket.StatusGoingAway):
		return reason
	case v == verdictTransient:
		return "nhà cung cấp tạm thời không phục vụ"
	}
	return "nhà cung cấp từ chối phiên"
}

func restFor(v verdict) time.Duration {
	switch v {
	case verdictTransient:
		return time.Minute
	case verdictCredential:
		return 10 * time.Minute
	}
	return 0
}

func (s *Service) dial(ctx context.Context, c catalog.ConfigCredential, globalProxy, version string) (*websocket.Conn, int, error) {
	u, err := endpoint(c.BaseURL, version)
	if err != nil {
		return nil, 0, err
	}
	h := http.Header{}
	for k, v := range c.Headers {
		h.Set(k, v)
	}
	if strings.TrimSpace(c.APIKey) != "" {
		h.Set("X-Goog-Api-Key", c.APIKey)
	}
	conn, resp, err := websocket.Dial(ctx, u, &websocket.DialOptions{
		HTTPClient:      s.clients.For(c.ProxyURL, globalProxy),
		HTTPHeader:      h,
		CompressionMode: websocket.CompressionDisabled,
	})
	status := 0
	if resp != nil {
		status = resp.StatusCode
		if resp.Body != nil {
			_ = resp.Body.Close()
		}
	}
	if err != nil {
		return nil, status, err
	}
	conn.SetReadLimit(maxMessageBytes)
	return conn, 0, nil
}

type connected struct {
	conn      *websocket.Conn
	cred      catalog.ConfigCredential
	first     []byte
	firstType websocket.MessageType
}

func (sess *session) connect(ctx context.Context) (*connected, *failure) {
	s := sess.svc
	cands, globalProxy, err := s.candidates(sess.setup.model)
	if err != nil {
		logf("tìm credential cho %s: %v", sess.model, err)
		return nil, refused(outcome.CodeAccountingUnavailable, http.StatusServiceUnavailable,
			"không đọc được danh sách nguồn Gemini Live")
	}
	if len(cands) == 0 {
		return nil, refused(outcome.CodeModelNotServed, http.StatusNotFound,
			"không khối Gemini nào khai model "+sess.model)
	}
	byID := make(map[string]candidate, len(cands))
	for _, c := range cands {
		byID[c.cred.ID] = c
	}
	ghim := s.pinned(sess.setup.handle)
	pinned := ghim.credentialID
	sess.mu.Lock()
	sess.handle, sess.context = sess.setup.handle, ghim.context
	sess.mu.Unlock()

	tried := map[string]bool{}
	var last *failure
	var soonest int64
	for attempt := 0; attempt < maxAttempts; attempt++ {
		now := store.Now()
		var list []scheduler.Candidate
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
			list = append(list, scheduler.Candidate{
				ID: c.cred.ID, Provider: c.cred.Provider, Priority: c.cred.Priority, Status: "active",
			})
		}
		if pinned != "" && attempt == 0 {
			for _, c := range list {
				if c.ID == pinned {
					list = []scheduler.Candidate{c}
					break
				}
			}
		}
		if len(list) == 0 {
			break
		}
		pick, từChối, errPick := scheduler.PickOwn(s.DB, scheduler.PickRequest{
			Model: sess.model, Candidates: list, PackageScope: sess.scope.Refs,
		}, sess.keyHash)
		if errPick != nil {
			logf("chọn credential cho %s: %v", sess.model, errPick)
			return nil, refused(outcome.CodeAccountingUnavailable, http.StatusServiceUnavailable,
				"không chọn được credential, tạm thời không phục vụ")
		}
		if từChối != nil {
			if last != nil {
				break
			}
			return nil, refused(từChối.Code, từChối.HTTPStatus, từChối.Message)
		}
		c, ok := byID[pick.AuthID]
		if !ok {
			return nil, refused(outcome.CodeAllowedUnavailable, http.StatusServiceUnavailable,
				"bộ chọn trả một credential không có trong danh sách")
		}
		tried[c.cred.ID] = true

		got, fail, v := sess.attempt(ctx, c, globalProxy)
		if fail == nil {
			return got, nil
		}
		fail.authID = c.cred.ID
		last = fail
		if d := restFor(v); d > 0 {
			s.rest(c.cred.ID, d)
		}
		if v == verdictClient || ctx.Err() != nil {
			break
		}
	}
	if last != nil {
		return nil, last
	}
	wait := ""
	if soonest > 0 {
		wait = ", thử lại sau " + time.Duration((soonest-store.Now())*int64(time.Millisecond)).Round(time.Second).String()
	}
	return nil, refused(outcome.CodeAllowedUnavailable, http.StatusServiceUnavailable,
		"mọi credential của model này đang nghỉ"+wait)
}

func (sess *session) attempt(ctx context.Context, c candidate, globalProxy string) (*connected, *failure, verdict) {
	setup, err := sess.setup.forUpstream(c.upstream)
	if err != nil {
		return nil, &failure{code: websocket.StatusInternalError, reason: "không dựng được setup",
			status: http.StatusInternalServerError, detail: scrub.ScrubError(err.Error())}, verdictClient
	}
	dctx, cancel := context.WithTimeout(ctx, upstreamSetupWait)
	defer cancel()
	conn, status, err := sess.svc.dial(dctx, c.cred, globalProxy, sess.version)
	if err != nil {
		v := classifyHandshake(status)
		code := websocket.StatusInternalError
		if v == verdictClient {
			code = closeOfStatus(status)
		}
		httpStatus := status
		if httpStatus == 0 {
			httpStatus = http.StatusBadGateway
		}
		return nil, &failure{code: code, reason: "nhà cung cấp từ chối kết nối",
			status: httpStatus, detail: scrub.ScrubError(err.Error())}, v
	}
	// Kết nối đứt trong lúc gửi hay ngay sau khi gửi setup của khách thì không nói được là
	// tại khoá: một setup quá cỡ làm đứt kết nối của mọi khoá nhận nó.
	if err := conn.Write(dctx, websocket.MessageText, setup); err != nil {
		_ = conn.CloseNow()
		return nil, &failure{code: websocket.StatusInternalError, reason: "không gửi được setup",
			status: http.StatusBadGateway, detail: scrub.ScrubError(err.Error())}, verdictUnclear
	}
	typ, first, err := conn.Read(dctx)
	if err != nil {
		code, reason := closeOf(err)
		_ = conn.CloseNow()
		cleanReason := scrub.ScrubError(reason)
		detail := cleanReason
		if detail == "" {
			detail = scrub.ScrubError(err.Error())
		}
		v := classifyClose(code, reason)
		if v == verdictCredential && sess.setup.pointsAway() && extraprov.MemberStatus(http.StatusBadRequest, reason) != http.StatusUnauthorized {
			v = verdictUnclear
		}
		if code < 0 && dctx.Err() == nil {
			v = verdictUnclear
		}
		return nil, &failure{code: forwardable(code), reason: clientReason(code, cleanReason),
			status: statusOfClose(code), detail: detail}, v
	}
	sess.svc.recordLiveOK(c.unitID, c.baseModel)
	return &connected{conn: conn, cred: c.cred, first: first, firstType: typ}, nil, 0
}
