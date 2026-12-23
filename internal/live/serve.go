package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/scrub"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// transcriptCap là số ký tự lời đọc của model giữ cho bản chụp phản hồi.
const transcriptCap = 2000

// session là một kết nối Live của khách.
type session struct {
	svc     *Service
	id      string
	client  *websocket.Conn
	version string
	path    string
	setup   setupMsg
	model   string
	keyHash string
	keyID   string
	keyName string
	// admitHeaders là tiêu đề đưa cổng nhận: tiêu đề của khách, khoá đặt vào
	// đúng một chỗ cổng nhận đọc. Khoá có thể tới bằng ?key=, chỗ cổng nhận
	// không đọc.
	admitHeaders map[string][]string
	started      int64
	lastActive   atomic.Int64
	stop         chan struct{}
	stopOnce     sync.Once

	// openMu cho đúng MỘT luồng mở lượt mỗi lúc. Khách gửi nội dung và model
	// tự nói có thể tới cùng lúc; không có khoá này thì cả hai cùng thấy "chưa
	// có lượt", cùng qua cổng nhận, và hàng thứ hai ghi đè hàng thứ nhất, để
	// hàng thứ nhất treo tới lần khởi động sau.
	openMu   sync.Mutex
	mu       sync.Mutex
	scope    request.Scope
	upstream *websocket.Conn
	cred     catalog.ConfigCredential
	turn     *turn
	turns    int
	// context là số token ngữ cảnh của phiên theo lời khai gần nhất: Google tính
	// lại toàn bộ ngữ cảnh ở mỗi lượt. handle là handle nối lại mới nhất; ngữ
	// cảnh được ghim theo nó, để phiên nối lại không bắt đầu từ 0.
	context int64
	handle  string
	// carry là số ký tự chữ khách đã gửi mà chưa lượt nào nhận, chờ lượt kế.
	carry int64
}

// turn là một lượt đang mở, tức một hàng request chưa chốt.
type turn struct {
	requestID  string
	n          int
	delivered  bool
	firstChunk int64
	usage      *usageMetadata
	// completed: nhà cung cấp đã báo turnComplete. Lượt chốt khi có cả báo xong
	// lẫn usage, theo bất kỳ thứ tự nào; thiếu usage thì chốt khi lượt sau bắt
	// đầu hoặc khi phiên đóng.
	completed  bool
	transcript strings.Builder
	// audioMs, chars: phần model đã gửi cho khách trong lượt. Chỉ dùng khi lượt
	// kết thúc mà nhà cung cấp chưa khai số, xem session.finish.
	audioMs, chars int64
	// inputChars: số ký tự chữ khách gửi trong lượt, cũng chỉ dùng lúc ấy.
	// lateChars là phần gửi SAU khi model đã trả lời: chữ của lượt kế.
	inputChars, lateChars int64
}

// ending là lý do một phiên kết thúc, và cách chốt lượt đang dở của nó.
type ending struct {
	// code và reason gửi cho bên CHƯA đóng.
	code   websocket.StatusCode
	reason string
	// byClient: khách là bên đóng; byUpstream: nhà cung cấp là bên đóng.
	byClient, byUpstream bool
	// host, status, detail chốt lượt đang dở.
	host   outcome.HostOutcome
	status int
	detail string
}

// ServeHTTP nhận một kết nối Live.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	version, ok := versionOf(r.URL.Path)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "không có đường này")
		return
	}
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		writeError(w, http.StatusUpgradeRequired, "websocket_required",
			"Gemini Live chỉ nhận WebSocket (wss://)")
		return
	}
	plaintext := request.ExtractKey(r.Header)
	if plaintext == "" {
		plaintext = strings.TrimSpace(r.URL.Query().Get("key"))
	}
	if plaintext == "" {
		msg := "thiếu key: gửi bằng tiêu đề x-goog-api-key hoặc tham số key"
		if r.URL.Query().Get("access_token") != "" {
			msg = "token tạm thời chưa được hỗ trợ, dùng key"
		}
		writeError(w, http.StatusUnauthorized, "invalid_api_key", msg)
		return
	}
	// Chặn key lạ TRƯỚC khi nâng cấp kết nối: một phép tra khoá chính, rẻ hơn
	// giữ một kết nối mở chờ setup. Mọi phép canh khác chạy ở cổng nhận, như
	// mọi request.
	keyHash := crypto.HashKey(plaintext)
	key, err := keys.ByHash(s.DB, keyHash)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusUnauthorized, "invalid_api_key", "key không hợp lệ")
		return
	case err != nil:
		logf("tra key: %v", err)
		writeError(w, http.StatusServiceUnavailable, string(outcome.CodeAccountingUnavailable),
			"không đọc được key, tạm thời không phục vụ")
		return
	}
	if !s.enter() {
		writeError(w, http.StatusServiceUnavailable, "restarting", "plugin đang khởi động lại")
		return
	}
	defer s.wg.Done()

	// Cổng người dùng đặt hạn đọc và ghi 30 giây, nhưng không cần gỡ ở đây:
	// net/http tự gỡ mọi hạn của kết nối khi nó bị chiếm (hijackLocked trong
	// server.go), và Accept chiếm kết nối. Phép kiểm TestLiveMoiLuotLaMotRequest
	// chạy phiên quá hạn 300 ms của cổng thử để canh điều đó.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// Khoá đi kèm mỗi kết nối, không có cookie nào: trang nào gọi được
		// cũng chỉ dùng được key của chính nó, như với đường của Google.
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(maxMessageBytes)

	headers := make(map[string][]string, len(r.Header)+1)
	for k, v := range r.Header {
		switch strings.ToLower(k) {
		case "authorization", "x-api-key", "x-goog-api-key":
			continue
		}
		headers[k] = v
	}
	headers["X-Goog-Api-Key"] = []string{plaintext}

	sess := &session{
		svc: s, id: request.NewID()[:8], client: conn, version: version, path: r.URL.Path,
		keyHash: keyHash, keyID: key.ID, keyName: key.Name, admitHeaders: headers,
		started: store.Now(), stop: make(chan struct{}),
	}
	sess.touch()
	if !s.register(sess) {
		_ = conn.Close(websocket.StatusServiceRestart, "plugin đang khởi động lại")
		return
	}
	defer s.unregister(sess)
	sess.run(r.Context())
}

func (sess *session) touch() { sess.lastActive.Store(store.Now()) }

// shutdown báo phiên đóng vì plugin đang tắt.
func (sess *session) shutdown() { sess.stopOnce.Do(func() { close(sess.stop) }) }

// run đi hết vòng đời của một phiên.
func (sess *session) run(parent context.Context) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	defer cancel()

	// 1. Setup của khách.
	sctx, scancel := context.WithTimeout(ctx, setupWait)
	_, data, err := sess.client.Read(sctx)
	scancel()
	if err != nil {
		_ = sess.client.Close(websocket.StatusPolicyViolation, "không nhận được setup")
		return
	}
	setup, errSetup := parseSetup(data)
	if errSetup != nil {
		_ = sess.client.Close(websocket.StatusInvalidFramePayloadData, trimReason(errSetup.Error()))
		return
	}
	sess.setup, sess.model = setup, sess.svc.exposedName(setup.model)

	// 2. Lượt đầu qua cổng nhận, TRƯỚC khi nối nhà cung cấp.
	if end := sess.openTurn(data); end != nil {
		_ = sess.client.Close(end.code, trimReason(end.reason))
		return
	}

	// 3. Nối nhà cung cấp.
	got, fail := sess.connect(ctx)
	if fail != nil {
		sess.mu.Lock()
		t := sess.turn
		sess.turn = nil
		sess.mu.Unlock()
		if t != nil {
			sess.svc.Engine.FinishLive(request.LiveResult{
				RequestID: t.requestID, AuthID: fail.authID, Host: outcome.HostFailed,
				HTTPStatus: fail.status, Refusal: fail.refusal, Error: fail.detail,
			})
		}
		logf("phiên %s (%s) không nối được: %s", sess.id, sess.model, fail.detail)
		_ = sess.client.Close(fail.code, trimReason(fail.reason))
		return
	}
	sess.mu.Lock()
	sess.upstream, sess.cred = got.conn, got.cred
	sess.mu.Unlock()
	logf("phiên %s mở: key %s, model %s, credential %s", sess.id, sess.keyID, sess.model, got.cred.ID)
	if err := sess.client.Write(ctx, got.firstType, got.first); err != nil {
		e := ending{byClient: true, host: outcome.HostCanceled, status: 499,
			detail: "khách đóng phiên trước khi nhận setupComplete"}
		sess.end(e)
		sess.settleLeft(e)
		return
	}

	// 4. Chuyển khung hai chiều tới khi một bên đóng.
	ends := make(chan ending, 3)
	var pumps sync.WaitGroup
	pumps.Add(3)
	go func() { defer pumps.Done(); sess.pumpUp(ctx, ends) }()
	go func() { defer pumps.Done(); sess.pumpDown(ctx, ends) }()
	go func() { defer pumps.Done(); sess.watchIdle(ctx, ends) }()
	var end ending
	select {
	case end = <-ends:
	case <-sess.stop:
		end = ending{code: websocket.StatusServiceRestart, reason: "MKP đang khởi động lại, hãy nối lại",
			host: outcome.HostCanceled, status: 499, detail: "plugin tắt khi phiên đang mở"}
	}
	// Gửi khung đóng TRƯỚC khi huỷ ngữ cảnh: coder/websocket đóng thẳng kết
	// nối khi ngữ cảnh của một lần Read đang chờ bị huỷ, và khi ấy khách chỉ
	// thấy kết nối đứt chứ không thấy mã và lý do.
	sess.end(end)
	cancel()
	pumps.Wait()
	// Chốt SAU khi hai luồng chuyển khung đã dừng: một luồng có thể đang mở
	// lượt mới đúng lúc phiên đóng, và lượt ấy cũng phải được chốt.
	sess.settleLeft(end)
	logf("phiên %s đóng sau %d lượt: %s", sess.id, sess.turnCount(), end.detail)
}

// settleLeft chốt lượt còn mở khi phiên đã đóng.
func (sess *session) settleLeft(e ending) {
	sess.mu.Lock()
	t := sess.turn
	sess.turn = nil
	sess.mu.Unlock()
	if t != nil {
		if t.completed {
			sess.finishDone(t)
			return
		}
		sess.finish(t, e)
	}
}

// end đóng cả hai phía.
func (sess *session) end(e ending) {
	sess.mu.Lock()
	up := sess.upstream
	sess.mu.Unlock()

	var closing sync.WaitGroup
	closeSide := func(c *websocket.Conn, code websocket.StatusCode, reason string) {
		if c == nil {
			return
		}
		closing.Add(1)
		go func() {
			defer closing.Done()
			if err := c.Close(code, trimReason(reason)); err != nil {
				_ = c.CloseNow()
			}
		}()
	}
	switch {
	case e.byClient:
		closeSide(up, websocket.StatusNormalClosure, "")
		_ = sess.client.CloseNow()
	case e.byUpstream:
		closeSide(sess.client, e.code, e.reason)
		if up != nil {
			_ = up.CloseNow()
		}
	default:
		closeSide(sess.client, e.code, e.reason)
		closeSide(up, websocket.StatusNormalClosure, "")
	}
	closing.Wait()
}

func (sess *session) turnCount() int {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	return sess.turns
}

// ensureTurn bảo đảm có một lượt đang mở, mở qua cổng nhận khi chưa có.
// startNew: nội dung này bắt đầu một lượt mới, nên lượt đã báo xong mà còn chờ
// usage được chốt luôn (không còn gì để chờ). Trả lý do đóng phiên khi cổng
// nhận từ chối.
func (sess *session) ensureTurn(body []byte, startNew bool) *ending {
	sess.openMu.Lock()
	defer sess.openMu.Unlock()
	sess.mu.Lock()
	var stale *turn
	if startNew && sess.turn != nil && sess.turn.completed {
		stale, sess.turn = sess.turn, nil
	}
	open := sess.turn != nil
	sess.mu.Unlock()
	if stale != nil {
		sess.finishDone(stale)
	}
	if open {
		return nil
	}
	return sess.openTurn(body)
}

// openTurn mở một lượt qua cổng nhận. Trả lý do đóng phiên khi bị từ chối.
func (sess *session) openTurn(body []byte) *ending {
	id := request.NewID()
	adm := sess.svc.Engine.AdmitDirect(request.InterceptPayload{
		RequestID: id, SourceFormat: "gemini",
		Model: sess.model, RequestedModel: sess.model,
		Headers: sess.admitHeaders, Body: body,
		Metadata: map[string]any{"request_path": sess.path},
	})
	switch {
	case adm.KeyErr != nil:
		return &ending{code: websocket.StatusTryAgainLater,
			reason: string(outcome.CodeAccountingUnavailable) + ": không đọc được key"}
	case adm.Refusal != nil:
		return &ending{code: closeOfStatus(adm.Refusal.HTTPStatus),
			reason: string(adm.Refusal.Code) + ": " + adm.Refusal.Message}
	case !adm.Admitted:
		return &ending{code: websocket.StatusPolicyViolation, reason: "invalid_api_key: key không hợp lệ"}
	}
	sess.mu.Lock()
	already := sess.turns >= 1 && sess.cred.ID != ""
	cred := sess.cred
	sess.mu.Unlock()
	if already {
		prov := cred.Provider
		if prov == "" {
			prov = "gemini"
		}
		_, ref, errPick := scheduler.PickOwn(sess.svc.DB, scheduler.PickRequest{
			Model: sess.model,
			Candidates: []scheduler.Candidate{{
				ID: cred.ID, Provider: prov, Priority: cred.Priority, Status: "active",
			}},
			PackageScope: adm.Scope.Refs,
		}, sess.keyHash)
		if errPick != nil || ref != nil {
			status, code, msg := http.StatusServiceUnavailable, outcome.CodeAccountingUnavailable,
				"không kiểm tra được phạm vi nguồn cho lượt mới"
			if ref != nil {
				status, code, msg = ref.HTTPStatus, ref.Code, ref.Message
			} else {
				logf("kiểm tra lại credential %s cho lượt mới của %s: %v", cred.ID, sess.model, errPick)
			}
			sess.svc.Engine.FinishLive(request.LiveResult{
				RequestID: id, AuthID: cred.ID, Host: outcome.HostFailed,
				HTTPStatus: status, Delivered: false, Refusal: code, Error: msg,
			})
			return &ending{
				code:   websocket.StatusPolicyViolation,
				reason: string(code) + ": " + msg,
			}
		}
	}
	sess.mu.Lock()
	sess.turns++
	sess.scope = adm.Scope
	sess.turn = &turn{requestID: id, n: sess.turns, inputChars: sess.carry}
	sess.carry = 0
	sess.mu.Unlock()
	return nil
}

// pumpUp chuyển khung của khách lên nhà cung cấp.
func (sess *session) pumpUp(ctx context.Context, ends chan<- ending) {
	for {
		typ, data, err := sess.client.Read(ctx)
		if err != nil {
			code, reason := closeOf(err)
			ends <- ending{byClient: true, host: outcome.HostCanceled, status: 499,
				detail: fmt.Sprintf("khách đóng phiên (%d %s)", code, reason)}
			return
		}
		sess.touch()
		switch classifyClient(data) {
		case clientSetup:
			ends <- ending{code: websocket.StatusPolicyViolation,
				reason: "setup chỉ được gửi một lần mỗi phiên", host: outcome.HostCanceled,
				status: http.StatusBadRequest, detail: "khách gửi setup thứ hai"}
			return
		case clientInput:
			if end := sess.ensureTurn(inputBody(data), true); end != nil {
				end.host, end.detail = outcome.HostCanceled, "cổng nhận từ chối lượt mới: "+end.reason
				ends <- *end
				return
			}
			sess.noteInput(data)
		}
		if err := sess.upstream.Write(ctx, typ, data); err != nil {
			ends <- sess.upstreamEnding(err)
			return
		}
	}
}

// noteInput ghi phần chữ của một khung khách vào lượt đang mở.
//
// Chữ gửi khi model đã trả lời là lời hỏi của lượt KẾ, dù lượt cũ còn mở chờ lời
// khai. Lượt cũ được khai số thì phần ấy chuyển sang lượt kế, xem observe. Kết
// quả công cụ thì luôn thuộc lượt đã gọi công cụ.
func (sess *session) noteInput(data []byte) {
	text, tool := inputChars(data)
	sess.mu.Lock()
	defer sess.mu.Unlock()
	t := sess.turn
	if t == nil {
		sess.carry += text + tool
		return
	}
	t.inputChars += text + tool
	if t.delivered {
		t.lateChars += text
	}
}

// pumpDown chuyển khung của nhà cung cấp xuống khách và đọc số liệu của nó.
func (sess *session) pumpDown(ctx context.Context, ends chan<- ending) {
	for {
		typ, data, err := sess.upstream.Read(ctx)
		if err != nil {
			ends <- sess.upstreamEnding(err)
			return
		}
		sess.touch()
		msg, ok := parseServer(data)
		var done []*turn
		if ok {
			var end *ending
			done, end = sess.observe(msg)
			if end != nil {
				ends <- *end
				return
			}
			sess.pinHandle(msg)
		}
		errWrite := sess.client.Write(ctx, typ, data)
		for _, t := range done {
			sess.finishDone(t)
		}
		if errWrite != nil {
			ends <- ending{byClient: true, host: outcome.HostCanceled, status: 499,
				detail: "khách đóng phiên: " + errWrite.Error()}
			return
		}
	}
}

// pinHandle ghim credential và ngữ cảnh của phiên theo handle nối lại, khi có
// handle mới hoặc khi ngữ cảnh vừa được khai lại.
func (sess *session) pinHandle(msg serverMsg) {
	h := msg.resumeHandle()
	if h == "" && msg.UsageMetadata == nil {
		return
	}
	sess.mu.Lock()
	if h != "" {
		sess.handle = h
	}
	p := pin{credentialID: sess.cred.ID, context: sess.context}
	h = sess.handle
	sess.mu.Unlock()
	sess.svc.pin(h, p)
}

// observe ghi một khung của nhà cung cấp vào lượt đang mở. Trả lượt vừa đủ
// điều kiện chốt.
//
// Model nói mà khách chưa gửi gì (âm thanh chủ động, lời chào) vẫn là một lượt
// nhà cung cấp tính tiền, nên nó cũng qua cổng nhận. Lời khai tới khi không có
// lượt nào mở cũng vậy: tiền ấy nhà cung cấp đã tính.
func (sess *session) observe(msg serverMsg) ([]*turn, *ending) {
	var done []*turn
	content := msg.startsTurn()
	body := []byte(`{"serverContent":"model tự mở lượt"}`)
	var end *ending
	switch {
	case msg.startsTurn():
		end = sess.ensureTurn(body, true)
	case msg.UsageMetadata != nil:
		end = sess.ensureTurn(body, false)
	}
	if end != nil {
		end.host, end.detail = outcome.HostCanceled, "cổng nhận từ chối lượt mới: "+end.reason
		return nil, end
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	t := sess.turn
	if t == nil {
		return nil, nil
	}
	if content && !t.delivered {
		t.delivered, t.firstChunk = true, store.Now()
	}
	if tx := msg.transcript(); tx != "" && utf8.RuneCountInString(t.transcript.String()) < transcriptCap {
		t.transcript.WriteString(tx)
	}
	ms, chars := msg.output()
	t.audioMs, t.chars = t.audioMs+ms, t.chars+chars
	if msg.UsageMetadata != nil {
		u := *msg.UsageMetadata
		t.usage = &u
		sess.context = u.PromptTokenCount + u.response()
	}
	if msg.turnComplete() {
		t.completed = true
	}
	if t.completed && t.usage != nil {
		done = append(done, t)
		sess.turn, sess.carry = nil, sess.carry+t.lateChars
	}
	return done, nil
}

// watchIdle đóng phiên không khung nào đi qua trong idleLimit.
func (sess *session) watchIdle(ctx context.Context, ends chan<- ending) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if store.Now()-sess.lastActive.Load() > idleLimit.Milliseconds() {
				ends <- ending{code: websocket.StatusNormalClosure,
					reason: "phiên im lặng quá " + idleLimit.String(), host: outcome.HostFailed,
					status: http.StatusGatewayTimeout, detail: "không khung nào đi qua trong " + idleLimit.String()}
				return
			}
		}
	}
}

// upstreamEnding dịch một lần nhà cung cấp đóng hay đứt thành lý do kết thúc.
func (sess *session) upstreamEnding(err error) ending {
	code, reason := closeOf(err)
	cleanReason := scrub.ScrubError(reason)
	detail := fmt.Sprintf("nhà cung cấp đóng phiên (%d %s)", code, cleanReason)
	if code < 0 {
		detail = "mất kết nối tới nhà cung cấp: " + scrub.ScrubError(err.Error())
		cleanReason = "mất kết nối tới nhà cung cấp"
	}
	if code >= 0 {
		cleanReason = clientReason(code, cleanReason)
	}
	return ending{byUpstream: true, code: forwardable(code), reason: cleanReason,
		host: outcome.HostFailed, status: statusOfClose(code), detail: detail}
}

// finishDone chốt một lượt nhà cung cấp đã báo xong.
func (sess *session) finishDone(t *turn) {
	sess.finish(t, ending{host: outcome.HostSucceeded, status: http.StatusOK})
}

// finish chốt một lượt theo lý do kết thúc của nó.
//
// Lượt đã có nội dung cho khách thì mã HTTP là 200 dù phiên đứt: khách đã
// nhận phần ấy, và Decide xếp nó vào "đứt sau khi đã có đầu ra" như mọi luồng
// đứt giữa chừng. Lượt chưa có nội dung giữ mã lỗi, nên không thu gì.
func (sess *session) finish(t *turn, e ending) {
	status := e.status
	if t.delivered && e.host != outcome.HostSucceeded {
		status = http.StatusOK
	}
	res := request.LiveResult{
		RequestID: t.requestID, AuthID: sess.credentialID(), Host: e.host, HTTPStatus: status,
		Delivered: t.delivered, FirstChunkAt: t.firstChunk, ResponseNote: sess.note(t),
	}
	if e.host != outcome.HostSucceeded {
		res.Error = e.detail
	}
	if u := t.usage; u != nil {
		res.Usage = &request.LiveUsage{
			Prompt: u.PromptTokenCount, Cached: u.CachedContentTokenCount,
			ToolUsePrompt: u.ToolUsePromptTokenCount, Response: u.response(),
			Thoughts: u.ThoughtsTokenCount,
		}
		res.UsageNote = usageNote(*u)
	} else if t.delivered {
		// Khách đã nhận câu trả lời mà lời khai chưa tới: nó chỉ đi cùng khung
		// turnComplete, sau tiếng cuối cùng. Bản trước coi lượt ấy là 0 token,
		// nên cúp máy ngay khi nghe xong là dùng miễn phí. Chiều ra tính từ
		// chính âm thanh và chữ đã gửi; chiều vào là ngữ cảnh phiên theo lời
		// khai gần nhất cộng phần chữ khách gửi trong lượt. Phiên mới chưa có
		// lời khai nào thì ngữ cảnh là 0, không đoán từ khung setup.
		sess.mu.Lock()
		res.ContextTokens = sess.context
		sess.mu.Unlock()
		res.TextChars, res.InputChars = t.chars, t.inputChars
		res.AudioTokens = max(1, t.audioMs*audioTokensPerSecond/1000)
		why := "lượt kết thúc trước khi nhà cung cấp khai số"
		if t.completed {
			why = "nhà cung cấp đã báo hoàn tất lượt nhưng không gửi usageMetadata"
		}
		res.UsageNote = fmt.Sprintf("%s; ngữ cảnh phiên %d token, khách gửi %d ký tự, model gửi %.1f giây âm thanh và %d ký tự",
			why, res.ContextTokens, t.inputChars, float64(t.audioMs)/1000, t.chars)
	}
	sess.svc.Engine.FinishLive(res)
}

func (sess *session) credentialID() string {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	return sess.cred.ID
}

// note là bản chụp phản hồi của một lượt ở chế độ log đầy đủ.
func (sess *session) note(t *turn) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Gemini Live, lượt %d của phiên %s", t.n, sess.id)
	if u := t.usage; u != nil {
		fmt.Fprintf(&b, "\nvào %d token", u.PromptTokenCount)
		if m := modalities(u.PromptTokensDetails); m != "" {
			b.WriteString(" (" + m + ")")
		}
		if u.CachedContentTokenCount > 0 {
			fmt.Fprintf(&b, ", đệm %d", u.CachedContentTokenCount)
		}
		fmt.Fprintf(&b, "\nra %d token", u.response())
		if m := modalities(u.ResponseTokensDetails); m != "" {
			b.WriteString(" (" + m + ")")
		}
		if u.ThoughtsTokenCount > 0 {
			fmt.Fprintf(&b, ", suy nghĩ %d", u.ThoughtsTokenCount)
		}
	}
	if tx := strings.TrimSpace(t.transcript.String()); tx != "" {
		b.WriteString("\nlời đọc: " + tx)
	}
	return b.String()
}

// writeError trả lỗi theo đúng khuôn mà cổng nhận dùng cho mọi lần từ chối.
func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]any{"type": code, "message": ngonngu.Khách(message)},
	})
}
