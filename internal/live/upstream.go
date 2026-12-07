package live

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/scrub"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// candidate là một khối Gemini khai model khách gọi.
type candidate struct {
	cred catalog.ConfigCredential
	// upstream là tên gửi nhà cung cấp.
	upstream string
	// exposed là tên máy chủ phục vụ model ấy, tức tên trong danh sách model
	// của máy chủ: alias nếu khối khai alias, kèm prefix nếu khách gọi kèm.
	exposed string
}

// matchModel tìm model khách gọi trong một khối.
//
// Nhận cả tên khách gọi (alias) lẫn tên gửi nhà cung cấp: thư viện Gemini nào
// cũng viết tên của Google, còn khách quen bảng model của máy chủ thì viết
// alias. Credential có prefix thì nhận thêm "<prefix>/<tên>", như máy chủ. Chỉ
// model KHAI trong khối mới được nhận: khối không khai model nào không phục vụ
// gì ở đây, vì không có danh mục nào nói khối ấy gọi được Live.
func matchModel(c catalog.ConfigCredential, model string) (upstream, exposed string, ok bool) {
	prefix := strings.TrimSpace(c.Prefix)
	for _, m := range c.Models {
		name := strings.TrimSpace(m.Name)
		if name == "" || catalog.Excluded(c.Excluded, m) {
			continue
		}
		for _, n := range []string{m.Exposed(), name} {
			if strings.EqualFold(n, model) {
				return name, m.Exposed(), true
			}
			if prefix != "" && strings.EqualFold(prefix+"/"+n, model) {
				return name, prefix + "/" + m.Exposed(), true
			}
		}
	}
	return "", "", false
}

// exposedName trả tên máy chủ phục vụ cho tên khách gửi, hoặc chính tên ấy khi
// không khối nào khai nó.
//
// CỔNG NHẬN PHẢI THẤY TÊN NÀY, không phải tên khách gửi. Máy chủ chỉ liệt kê
// alias (host_models ngày 2026-11-06 có "Gemini 3.8 Live", không có
// "gemini-3.8-live"), nên khách viết tên của Google sẽ bị cổng nhận từ chối là
// model máy chủ không phục vụ, dù khối có khai đúng model ấy.
func (s *Service) exposedName(model string) string {
	cands, _, err := s.candidates(model)
	if err != nil || len(cands) == 0 {
		return model
	}
	return cands[0].exposed
}

// Serves trả lời (cóPhụcVụ, cóBằngChứng) cho cổng nhận của Gemini Live.
// Giữ đúng triết lý mở của Live: mọi model khai trên khối gemini-api-key đang
// bật đều được cho qua để Google quyết định; chưa đọc được config.yaml thì trả
// (true, false) theo chiều an toàn.
func (s *Service) Serves(model string) (bool, bool) {
	if strings.TrimSpace(model) == "" || s == nil {
		return true, false
	}
	creds, _, err := s.credentials()
	if err != nil || len(creds) == 0 {
		return true, false
	}
	for _, c := range creds {
		if c.Disabled {
			continue
		}
		if _, _, ok := matchModel(c, model); ok {
			return true, true
		}
	}
	return false, true
}

// candidates trả mọi khối đang bật phục vụ được tên model khách gọi.
func (s *Service) candidates(model string) ([]candidate, string, error) {
	creds, proxy, err := s.credentials()
	if err != nil {
		return nil, "", err
	}
	var out []candidate
	for _, c := range creds {
		if c.Disabled {
			continue
		}
		if upstream, exposed, ok := matchModel(c, model); ok {
			out = append(out, candidate{cred: c, upstream: upstream, exposed: exposed})
		}
	}
	return out, proxy, nil
}

// failure là lý do một phiên không nối được tới nhà cung cấp.
type failure struct {
	// code và reason gửi cho khách.
	code   websocket.StatusCode
	reason string
	// status, refusal và detail đi vào hàng request của lượt đầu.
	status  int
	refusal outcome.Code
	detail  string
	// authID là credential của lần thử cuối, rỗng khi chưa thử credential nào.
	authID string
}

func refused(code outcome.Code, status int, message string) *failure {
	return &failure{
		code: closeOfStatus(status), reason: string(code) + ": " + message,
		status: status, refusal: code, detail: message,
	}
}

// Bốn loại kết quả của một lần nối, theo việc thử credential khác có ích không.
type verdict int

const (
	// verdictTransient: hết hạn mức, quá tải, lỗi mạng. Credential nghỉ một
	// lúc, thử credential khác.
	verdictTransient verdict = iota
	// verdictCredential: khoá hỏng hoặc không có quyền. Credential nghỉ lâu,
	// thử credential khác.
	verdictCredential
	// verdictOther: lý do không rõ thuộc credential hay model (ví dụ model
	// không có ở credential này). Không cho nghỉ, thử credential khác.
	verdictOther
	// verdictClient: lỗi của chính setup. Credential khác cũng trả như vậy,
	// nên trả thẳng cho khách.
	verdictClient
)

// classifyHandshake phân loại một lần bắt tay hỏng theo mã HTTP.
func classifyHandshake(status int) verdict {
	switch {
	case status == 0, status == http.StatusTooManyRequests, status == http.StatusRequestTimeout, status >= 500:
		return verdictTransient
	case status == http.StatusUnauthorized, status == http.StatusForbidden, status == http.StatusPaymentRequired:
		return verdictCredential
	case status == http.StatusNotFound:
		return verdictOther
	}
	return verdictClient
}

// classifyClose phân loại một lần nhà cung cấp đóng phiên trước setupComplete.
//
// 1007 là lỗi của setup: đo ngày 2026-11-06, xin TEXT cho một model chỉ trả
// âm thanh thì Google đóng 1007 kèm "The requested combination of response
// modalities (TEXT) is not supported by the model". 1008 gom cả khoá hỏng lẫn
// model không có, nên lý do quyết định: chỉ khi nó nói về khoá hay hạn mức thì
// credential mới phải nghỉ.
func classifyClose(code websocket.StatusCode, reason string) verdict {
	lowered := strings.ToLower(reason)
	switch {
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

func restFor(v verdict) time.Duration {
	switch v {
	case verdictTransient:
		return time.Minute
	case verdictCredential:
		return 10 * time.Minute
	}
	return 0
}

// dial nối tới nhà cung cấp bằng khoá của credential. Khoá đi bằng tiêu đề,
// không nằm trong địa chỉ, nên không lọt vào câu lỗi hay nhật ký nào.
func (s *Service) dial(ctx context.Context, c catalog.ConfigCredential, globalProxy, version string) (*websocket.Conn, int, error) {
	u, err := endpoint(c.BaseURL, version)
	if err != nil {
		return nil, 0, err
	}
	h := http.Header{}
	for k, v := range c.Headers {
		h.Set(k, v)
	}
	h.Set("X-Goog-Api-Key", c.APIKey)
	conn, resp, err := websocket.Dial(ctx, u, &websocket.DialOptions{
		HTTPClient:      s.client(c.ProxyURL, globalProxy),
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

// connected là một phiên đã nối xong tới nhà cung cấp.
type connected struct {
	conn *websocket.Conn
	cred catalog.ConfigCredential
	// first là khung đầu nhà cung cấp trả (setupComplete), chưa gửi khách.
	first     []byte
	firstType websocket.MessageType
}

// connect chọn credential, nối, gửi setup, và chờ setupComplete. Thử credential
// khác khi lỗi là của RIÊNG credential ấy; lỗi của setup trả thẳng cho khách.
func (sess *session) connect(ctx context.Context) (*connected, *failure) {
	s := sess.svc
	cands, globalProxy, err := s.candidates(sess.setup.model)
	if err != nil {
		logf("tìm credential cho %s: %v", sess.model, err)
		return nil, refused(outcome.CodeAccountingUnavailable, http.StatusServiceUnavailable,
			"không đọc được config.yaml của CPA")
	}
	if len(cands) == 0 {
		return nil, refused(outcome.CodeModelNotServed, http.StatusNotFound,
			"không khối Gemini nào khai model "+sess.model)
	}
	byID := make(map[string]candidate, len(cands))
	for _, c := range cands {
		byID[c.cred.ID] = c
	}
	pinned := s.pinned(sess.setup.handle)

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
		// Handle nối lại chỉ dùng được trên khoá đã cấp nó: thử khoá ấy trước.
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

// attempt nối một credential và chờ setupComplete.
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
	if err := conn.Write(dctx, websocket.MessageText, setup); err != nil {
		_ = conn.CloseNow()
		return nil, &failure{code: websocket.StatusInternalError, reason: "không gửi được setup",
			status: http.StatusBadGateway, detail: scrub.ScrubError(err.Error())}, verdictTransient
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
		return nil, &failure{code: forwardable(code), reason: cleanReason,
			status: statusOfClose(code), detail: detail}, classifyClose(code, reason)
	}
	return &connected{conn: conn, cred: c.cred, first: first, firstType: typ}, nil, 0
}
