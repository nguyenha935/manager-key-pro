// Chép có sửa từ cpa-plugin-model-router v0.8.3 (1517c7e), MIT © 2026 Mark.Huang; xem LICENSE-model-router.txt.

package combo

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

// Streams giữ các luồng combo đang chạy, để lúc tắt hẳn huỷ được chúng.
type Streams struct {
	mu      sync.Mutex
	closing bool
	next    int
	live    map[int]context.CancelFunc
	wait    sync.WaitGroup
}

func (s *Streams) begin() (context.Context, func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return nil, nil, false
	}
	if s.live == nil {
		s.live = map[int]context.CancelFunc{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	id := s.next
	s.next++
	s.live[id] = cancel
	s.wait.Add(1)
	return ctx, func() {
		cancel()
		s.mu.Lock()
		delete(s.live, id)
		s.mu.Unlock()
		s.wait.Done()
	}, true
}

// Open cho nhận luồng trở lại sau một lần Shutdown.
func (s *Streams) Open() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closing = false
}

// Shutdown huỷ mọi luồng rồi chờ chúng dừng, tối đa limit. Trả false khi còn luồng chưa dừng.
func (s *Streams) Shutdown(limit time.Duration) bool {
	s.mu.Lock()
	s.closing = true
	for _, cancel := range s.live {
		cancel()
	}
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { s.wait.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(limit):
		return false
	}
}

type startup struct {
	headers http.Header
	err     error
}

// Stream chạy combo cho lượt gọi dạng luồng. Nó trả về khi đích đầu tiên có dữ liệu, hoặc khi
// không đích nào phục vụ được; phần còn lại của luồng chạy tiếp ở goroutine riêng.
func (s *Store) Stream(streams *Streams, req Request, host Host, trace Trace) (http.Header, error) {
	ctx, release, ok := streams.begin()
	if !ok {
		return nil, errClosing
	}
	ready := make(chan startup, 1)
	go s.pump(ctx, release, req, host, trace, ready)
	first := <-ready
	return first.headers, first.err
}

func (s *Store) pump(ctx context.Context, release func(), req Request, host Host, trace Trace, ready chan<- startup) {
	defer release()
	var (
		err     error
		closed  sync.Once
		told    bool
		message string
	)
	tell := func(st startup) {
		if !told {
			told = true
			ready <- st
		}
	}
	closeOut := func(message string) { closed.Do(func() { host.CloseOut(message) }) }
	stopWatch := context.AfterFunc(ctx, func() { closeOut(errClosing.Message) })
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("[mkp] luồng combo hỏng: %v\n%s", rec, debug.Stack())
			err = &Error{Status: http.StatusInternalServerError, Message: "stream orchestration panic"}
		}
		tell(startup{err: err})
		if err != nil {
			message = err.Error()
		}
		stopWatch()
		closeOut(message)
	}()
	r, errRun := s.newRun(ctx, req, host, trace)
	if errRun != nil {
		err = errRun
		return
	}
	r.dispatch = func(c *Call) (bool, error) {
		return forward(ctx, c, r.req.Model, host, func(h http.Header) {
			trace.Served(c.Model)
			// Hết đường đổi đích thì thả thân request: luồng có thể dài hàng chục phút.
			r.req.Body, c.Body = nil, nil
			tell(startup{headers: h})
		})
	}
	err = r.serve(true)
}

// forward chép một luồng của CPA sang khách. first chạy một lần, trước khi gửi byte đầu.
func forward(ctx context.Context, c *Call, requested string, host Host, first func(http.Header)) (bool, error) {
	st, err := host.StartStream(*c)
	if st.StreamID != "" {
		closeUpstream := sync.OnceFunc(func() { host.CloseStream(st.StreamID) })
		stopWatch := context.AfterFunc(ctx, closeUpstream)
		defer func() { stopWatch(); closeUpstream() }()
	}
	switch {
	case err != nil:
		return false, err
	case st.StatusCode >= 400:
		return false, &Error{Status: st.StatusCode,
			Message: fmt.Sprintf("host model %s stream returned status %d", c.Model, st.StatusCode)}
	case strings.TrimSpace(st.StreamID) == "":
		return false, &Error{Status: http.StatusBadGateway, Message: "host model stream returned an empty stream id"}
	}
	rename := newStreamRenamer(requested)
	started := false
	for {
		chunk, err := host.ReadStream(st.StreamID)
		if ctx.Err() != nil {
			return started, errClosing
		}
		if err != nil {
			return started, err
		}
		if msg := strings.TrimSpace(chunk.Error); msg != "" {
			return started, &Error{Message: chunk.Error}
		}
		if len(chunk.Payload) > 0 {
			if !started {
				started = true
				first(streamHeaders(st.Headers))
			}
			if out := rename.Write(chunk.Payload); len(out) > 0 {
				if err := host.Emit(out); err != nil {
					return true, err
				}
			}
		}
		if !chunk.Done {
			continue
		}
		if !started {
			return false, &Error{Status: http.StatusBadGateway, Code: "empty_stream",
				Message: fmt.Sprintf("host model %s stream ended without data", c.Model)}
		}
		if tail := rename.Finish(); len(tail) > 0 {
			if err := host.Emit(tail); err != nil {
				return true, err
			}
		}
		return true, nil
	}
}

func streamHeaders(upstream http.Header) http.Header {
	out := upstream.Clone()
	if out == nil {
		out = http.Header{}
	}
	out.Del("Content-Length")
	out.Set("Content-Type", "text/event-stream")
	return out
}
