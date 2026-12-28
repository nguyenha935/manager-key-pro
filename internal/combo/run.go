// Chép có sửa từ cpa-plugin-model-router v0.8.3 (1517c7e), MIT © 2026 Mark.Huang; xem LICENSE-model-router.txt.

package combo

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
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
	// Failed chạy khi không model nào phục vụ được; refused là mọi model đều bị plugin từ chối.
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
	combo *Combo
	ctx   context.Context
	req   Request
	host  Host
	trace Trace

	// dispatch gọi một model. started nói khách đã nhận byte nào từ model ấy chưa.
	dispatch func(*Call) (started bool, err error)
}

// newRun nhận cả combo vừa bị tắt: CPA chỉ gọi tới đây sau khi model.route đã nhận tên, và lượt đã
// nhận thì chạy cho xong.
func (s *Store) newRun(ctx context.Context, req Request, host Host, trace Trace) (*run, error) {
	c, ok := s.Book().Find(BaseName(req.Model))
	if !ok {
		return nil, &Error{Status: http.StatusBadGateway, Message: "no model route matched executor request"}
	}
	return &run{combo: c, ctx: ctx, req: req, host: host, trace: trace}, nil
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
	return out, r.serve(false)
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

// serve thử từng model theo thứ tự cho tới khi một model trả lời khách. Khách đã nhận byte đầu, hoặc
// đã bỏ, thì dừng ở đó.
func (r *run) serve(stream bool) error {
	var (
		last, wrong error
		refused     int
		tried       = map[string]bool{}
	)
	for _, m := range r.combo.Models {
		model := withLevel(m, r.req.Model)
		if tried[model] {
			continue
		}
		tried[model] = true
		if r.ctx.Err() != nil {
			return r.fail(errClosing)
		}
		if r.host.Gone() {
			return r.fail(errGone)
		}
		r.trace.Trying(model)
		started, err := r.dispatch(&Call{
			EntryProtocol: r.req.EntryProtocol, ExitProtocol: r.req.ExitProtocol,
			Model: model, Stream: stream, Body: bodyFor(r.req.Body, model),
			Headers: r.req.Headers, Query: r.req.Query, Alt: r.req.Alt, CallerScope: r.req.CallerScope,
		})
		switch {
		case r.ctx.Err() != nil:
			err = errClosing
		case err == nil:
			return nil
		case r.host.Gone():
			err = errGone
		}
		if started {
			return err
		}
		if err == errGone {
			r.trace.Left()
		}
		if err == errClosing || err == errGone {
			return r.fail(err)
		}
		if r.trace.Refused() {
			refused++
		} else if wrong == nil && badRequest(err) {
			wrong = err
		}
		last = err
	}
	if refused == len(tried) {
		r.trace.Failed(true)
		return last
	}
	if wrong != nil {
		return r.fail(wrong)
	}
	return r.fail(unavailable(r.combo.Alias, last))
}

func (r *run) fail(err error) error {
	r.trace.Failed(false)
	return err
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
