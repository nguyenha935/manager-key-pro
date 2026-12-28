// Chép có sửa từ cpa-plugin-model-router v0.8.3 (1517c7e), MIT © 2026 Mark.Huang; xem LICENSE-model-router.txt.

package combo

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Call là một lượt gọi model gửi sang CPA. Model luôn là tên phẳng.
type Call struct {
	EntryProtocol string      `json:"entry_protocol"`
	ExitProtocol  string      `json:"exit_protocol"`
	Model         string      `json:"model"`
	Stream        bool        `json:"stream"`
	Body          []byte      `json:"body"`
	Headers       http.Header `json:"headers"`
	Query         url.Values  `json:"query"`
	Alt           string      `json:"alt"`
	CallerScope   string      `json:"caller_scope,omitempty"`
}

// Reply là câu trả lời đủ một lần của CPA.
type Reply struct {
	StatusCode int         `json:"status_code"`
	Headers    http.Header `json:"headers"`
	Body       []byte      `json:"body"`
}

// Stream là một luồng CPA vừa mở.
type Stream struct {
	StatusCode int         `json:"status_code"`
	Headers    http.Header `json:"headers"`
	StreamID   string      `json:"stream_id"`
}

// Chunk là một mẩu của luồng.
type Chunk struct {
	Payload []byte `json:"payload"`
	Error   string `json:"error"`
	Done    bool   `json:"done"`
}

// Host là những gì bộ chạy cần ở CPA, gắn sẵn với ĐÚNG lượt gọi của khách.
type Host interface {
	Execute(Call) (Reply, error)
	StartStream(Call) (Stream, error)
	ReadStream(id string) (Chunk, error)
	CloseStream(id string)
	Emit(payload []byte) error
	CloseOut(message string)
	// Gone nói khách đã bỏ lượt gọi.
	Gone() bool
}

// Trace nối từng đích về request đang tính tiền.
type Trace interface {
	// Trying chạy ngay trước khi gọi một đích.
	Trying(model string)
	// Refused nói lượt vừa hỏng vì chính plugin từ chối key này, rồi xoá dấu ấy.
	Refused() bool
	// Served chạy khi một đích bắt đầu trả lời, trước khi khách nhận byte đầu.
	Served(model string)
	// Left chạy khi khách bỏ lúc đích vừa gọi còn đang chạy.
	Left()
	// Failed chạy khi không đích nào phục vụ được; refused là mọi đích đều bị plugin từ chối.
	Failed(refused bool)
}

// Request là lượt gọi của khách tới một combo.
type Request struct {
	// Model là tên khách gửi, giữ nguyên hoa thường và hậu tố mức suy luận.
	Model         string
	Body          []byte
	EntryProtocol string
	ExitProtocol  string
	Headers       http.Header
	Query         url.Values
	Alt           string
	CallerScope   string
}

type run struct {
	store *Store
	book  *Book
	root  *Combo
	ctx   context.Context
	req   Request
	host  Host
	trace Trace

	visited    map[string]bool
	dispatched map[string]bool
	tried      int
	refused    int
	started    bool
	coolest    time.Duration
	last       error

	// dispatch gọi một đích. started nói khách đã nhận byte nào từ đích ấy chưa.
	dispatch func(*Call) (started bool, err error)
}

// newRun nhận cả combo vừa bị tắt: CPA chỉ gọi tới đây sau khi model.route đã nhận tên, và lượt đã
// nhận thì chạy cho xong.
func (s *Store) newRun(ctx context.Context, req Request, host Host, trace Trace) (*run, error) {
	b := s.Book()
	root, ok := b.Find(BaseName(req.Model))
	if !ok {
		return nil, &Error{Status: http.StatusBadGateway, Message: "no model route matched executor request"}
	}
	return &run{store: s, book: b, root: root, ctx: ctx, req: req, host: host, trace: trace,
		visited: map[string]bool{}, dispatched: map[string]bool{}}, nil
}

// Execute chạy combo cho lượt gọi không phải luồng.
func (s *Store) Execute(req Request, host Host, trace Trace) (Reply, error) {
	r, err := s.newRun(context.Background(), req, host, trace)
	if err != nil {
		return Reply{}, err
	}
	var out Reply
	r.dispatch = func(c *Call) (bool, error) {
		reply, err := host.Execute(*c)
		if err != nil {
			return false, err
		}
		if st := reply.StatusCode; st != 0 && (st < 200 || st >= 300) {
			return false, &Error{Status: st, Message: hostStatus(c.Model, st, reply.Body)}
		}
		trace.Served(c.Model)
		out = Reply{StatusCode: reply.StatusCode, Headers: reply.Headers, Body: renameModel(reply.Body, req.Model)}
		return false, nil
	}
	return out, r.all(false)
}

func hostStatus(model string, status int, body []byte) string {
	text := fmt.Sprintf("host model %s returned status %d", model, status)
	detail := strings.TrimSpace(string(body))
	if len(detail) > 512 {
		detail = detail[:512]
	}
	if detail != "" {
		text += ": " + detail
	}
	return text
}

// all đi hết combo rồi kết luận.
func (r *run) all(stream bool) error {
	served, err := r.visit(r.root, stream)
	if served {
		return nil
	}
	if r.started {
		return err
	}
	allRefused := r.tried > 0 && r.refused == r.tried && r.coolest == 0
	r.trace.Failed(allRefused)
	switch {
	case err != nil:
		return err
	case r.last == nil && r.coolest > 0:
		return allCooling(r.root.Alias, r.coolest)
	case allRefused:
		return r.last
	}
	return unavailable(r.root.Alias, r.last)
}

func (r *run) visit(c *Combo, stream bool) (bool, error) {
	if c == nil || r.visited[c.ID] {
		return false, nil
	}
	r.visited[c.ID] = true
	tried := map[string]bool{}
	for {
		if r.ctx.Err() != nil {
			return false, errClosing
		}
		t, ok, skipped := r.store.state.pick(c, tried)
		for _, s := range skipped {
			tried[s.target.key()] = true
			if r.coolest == 0 || s.wait < r.coolest {
				r.coolest = s.wait
			}
			r.store.stats.skip(c, s.target)
		}
		if !ok {
			return false, nil
		}
		tried[t.key()] = true
		var (
			served bool
			err    error
		)
		if t.Kind == KindCombo {
			served, err = r.visit(r.book.byID[t.child], stream)
		} else {
			served, err = r.try(c, t, stream)
		}
		if served || err != nil {
			return served, err
		}
	}
}

func (r *run) try(c *Combo, t Target, stream bool) (bool, error) {
	model := withLevel(t.Model, r.req.Model)
	if r.dispatched[model] {
		return false, nil
	}
	if r.host.Gone() {
		return false, errGone
	}
	r.dispatched[model] = true
	r.tried++
	r.trace.Trying(model)
	started, err := r.dispatch(&Call{
		EntryProtocol: r.req.EntryProtocol, ExitProtocol: r.req.ExitProtocol,
		Model: model, Stream: stream, Body: bodyFor(r.req.Body, model),
		Headers: r.req.Headers, Query: r.req.Query, Alt: r.req.Alt, CallerScope: r.req.CallerScope,
	})
	r.started = r.started || started
	if r.ctx.Err() != nil {
		return false, errClosing
	}
	if err == nil {
		r.store.stats.ok(c, t)
		return true, nil
	}
	if r.host.Gone() {
		r.trace.Left()
		return false, errGone
	}
	refused := r.trace.Refused()
	v := judge(err, refused)
	if refused {
		r.refused++
	} else {
		r.store.stats.fail(c, t, statusOf(err), err.Error())
	}
	if v == nextAndCool {
		r.store.state.cool(c, t)
	}
	if started || v == stop {
		return false, err
	}
	r.last = err
	return false, nil
}

// withLevel chuyển hậu tố mức suy luận khách gửi sang đích; đích tự khai hậu tố thì đích thắng.
func withLevel(target, requested string) string {
	if _, own := splitLevel(target); own != "" {
		return target
	}
	if _, level := splitLevel(requested); level != "" {
		return target + "(" + level + ")"
	}
	return target
}
