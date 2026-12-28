package combo

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// cách là cách một model trả lời trong phép kiểm.
type cách struct {
	err     *Error
	refused bool
	// chunks là các mẩu của luồng; đường không luồng ghép chúng lại thành thân.
	chunks []string
	// broken là lỗi đọc sau khi đã gửi hết chunks.
	broken string
	// bye là khách bỏ lượt gọi đúng lúc model này đang chạy.
	bye bool
}

// cpaGiả đóng vai CPA và cả phần tính tiền: nó ghi lại mọi lời gọi.
type cpaGiả struct {
	mu      sync.Mutex
	models  map[string]cách
	calls   []Call
	streams map[string][]Chunk
	open    int
	out     strings.Builder
	closed  []string
	done    chan struct{}
	gone    bool

	refusedNow bool
	served     []string
	failed     []bool
	left       int

	read func(id string) (Chunk, error)
	emit func([]byte) error
}

func newCPA(models map[string]cách) *cpaGiả {
	return &cpaGiả{models: models, streams: map[string][]Chunk{}, done: make(chan struct{})}
}

func (h *cpaGiả) begin(c Call) (cách, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.calls = append(h.calls, c)
	m, ok := h.models[c.Model]
	if !ok {
		return m, &Error{Status: 400, Message: `{"error":{"message":"unknown provider for model ` + c.Model +
			`","type":"invalid_request_error","code":"model_not_found","param":"model"}}`}
	}
	h.gone, h.refusedNow = h.gone || m.bye, m.refused
	if m.err != nil {
		return m, m.err
	}
	return m, nil
}

func (h *cpaGiả) Execute(c Call) (Reply, error) {
	m, err := h.begin(c)
	if err != nil {
		return Reply{}, err
	}
	return Reply{StatusCode: 200, Headers: http.Header{"X-From": {c.Model}}, Body: []byte(strings.Join(m.chunks, ""))}, nil
}

func (h *cpaGiả) StartStream(c Call) (Stream, error) {
	m, err := h.begin(c)
	if err != nil {
		return Stream{}, err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.open++
	id := fmt.Sprintf("s%d", len(h.calls))
	for _, p := range m.chunks {
		h.streams[id] = append(h.streams[id], Chunk{Payload: []byte(p)})
	}
	if m.broken != "" {
		h.streams[id] = append(h.streams[id], Chunk{Error: m.broken, Done: true})
	}
	return Stream{StatusCode: 200, Headers: http.Header{"X-From": {c.Model}}, StreamID: id}, nil
}

func (h *cpaGiả) ReadStream(id string) (Chunk, error) {
	if h.read != nil {
		return h.read(id)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.streams[id]) == 0 {
		return Chunk{Done: true}, nil
	}
	c := h.streams[id][0]
	h.streams[id] = h.streams[id][1:]
	return c, nil
}

func (h *cpaGiả) CloseStream(string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.open--
}

func (h *cpaGiả) Emit(p []byte) error {
	if h.emit != nil {
		return h.emit(p)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.out.Write(p)
	return nil
}

func (h *cpaGiả) CloseOut(message string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = append(h.closed, message)
	if len(h.closed) == 1 {
		close(h.done)
	}
}

func (h *cpaGiả) Gone() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.gone
}

func (h *cpaGiả) Trying(string) {}

func (h *cpaGiả) Refused() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	was := h.refusedNow
	h.refusedNow = false
	return was
}

func (h *cpaGiả) Left()               { h.left++ }
func (h *cpaGiả) Served(m string)     { h.served = append(h.served, m) }
func (h *cpaGiả) Failed(refused bool) { h.failed = append(h.failed, refused) }

func (h *cpaGiả) called() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := []string{}
	for _, c := range h.calls {
		out = append(out, c.Model)
	}
	return out
}

// kho dựng kho combo trên DB tạm với đồng hồ chỉnh được.
func kho(t *testing.T, list ...Combo) (*Store, *time.Time) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	s, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.state.now = func() time.Time { return now }
	for _, c := range list {
		if _, err := s.Save(c); err != nil {
			t.Fatalf("lưu %s: %v", c.Alias, err)
		}
	}
	return s, &now
}

func đặt(alias, strategy string, models ...string) Combo {
	c := Combo{Alias: alias, Strategy: strategy, CooldownSeconds: 60, Enabled: true}
	for _, m := range models {
		c.Targets = append(c.Targets, Target{Model: m})
	}
	return c
}

type kếtQuả struct {
	out string
	err *Error
	// late là lỗi đóng luồng sau khi khách đã nhận dữ liệu.
	late    string
	headers http.Header
}

const thânGốc = `{"model":"Combo-A","messages":[{"role":"user","content":"<xin> & chào"}],"z":1,"a":2}`

// gọi chạy một lượt qua ĐÚNG đường thật của nó và chờ xong hẳn.
func gọi(t *testing.T, s *Store, h *cpaGiả, stream bool, model string) kếtQuả {
	t.Helper()
	req := Request{Model: model, Body: []byte(thânGốc), EntryProtocol: "openai", ExitProtocol: "openai",
		Headers: http.Header{"Authorization": {"Bearer k"}, "X-Mkp-Scope": {"ve"}}, CallerScope: "khach"}
	var (
		kq  kếtQuả
		err error
	)
	if stream {
		h.closed, h.done = nil, make(chan struct{})
		h.out.Reset()
		kq.headers, err = s.Stream(&Streams{}, req, h, h)
		select {
		case <-h.done:
		case <-time.After(5 * time.Second):
			t.Fatal("luồng của khách không được đóng")
		}
		h.mu.Lock()
		if kq.out = h.out.String(); err == nil {
			kq.late = h.closed[0]
		}
		if len(h.closed) != 1 {
			t.Errorf("đóng luồng của khách %d lần", len(h.closed))
		}
		h.mu.Unlock()
		for hạn := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
			h.mu.Lock()
			open := h.open
			h.mu.Unlock()
			if open == 0 {
				break
			}
			if time.Now().After(hạn) {
				t.Fatalf("còn %d luồng của nhà cung cấp chưa đóng", open)
			}
		}
	} else {
		var reply Reply
		reply, err = s.Execute(req, h, h)
		kq.out, kq.headers = string(reply.Body), reply.Headers
	}
	if err != nil && !errors.As(err, &kq.err) {
		t.Fatalf("lỗi trả ra không phải *Error: %v", err)
	}
	return kq
}

// haiĐường chạy cùng một luật trên cả hai đường: không luồng và luồng.
func haiĐường(t *testing.T, f func(t *testing.T, stream bool)) {
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "khong-luong", true: "luong"}[stream], func(t *testing.T) { f(t, stream) })
	}
}

func được(text string) cách { return cách{chunks: []string{text}} }

const dữLiệu = `{"model":"x","choices":[]}`

// TestLuatDoiDich là bảng luật của một đích hỏng: có sang đích kế không, đích ấy có cooldown không.
func TestLuatDoiDich(t *testing.T) {
	const (
		kế, dừng = true, false
	)
	json404 := func(m string) *Error { return &Error{Status: 404, Message: `{"error":{"message":"` + m + `"}}`} }
	luật := []struct {
		tên            string
		hỏng           cách
		sangKế, nguội  bool
		khôngTínhChoAi bool
	}{
		{"400", cách{err: &Error{Status: 400, Message: "bad"}}, dừng, false, false},
		{"401", cách{err: &Error{Status: 401, Message: "x"}}, kế, true, false},
		{"402", cách{err: &Error{Status: 402, Message: "x"}}, kế, true, false},
		{"403", cách{err: &Error{Status: 403, Message: "x"}}, kế, true, false},
		{"404 thường", cách{err: json404("model not found in store\\\",\\\"retryable\\\":false")}, kế, true, false},
		{"404 store tắt", cách{err: json404("Items are not persisted when `store` is set to false.")}, dừng, false, false},
		{"404 store=false", cách{err: json404("store is false for this request")}, dừng, false, false},
		{"408", cách{err: &Error{Status: 408, Message: "x"}}, kế, true, false},
		{"409", cách{err: &Error{Status: 409, Message: "x"}}, dừng, false, false},
		{"413", cách{err: &Error{Status: 413, Message: "x"}}, dừng, false, false},
		{"422", cách{err: &Error{Status: 422, Message: "x"}}, dừng, false, false},
		{"429", cách{err: &Error{Status: 429, Message: "x"}}, kế, true, false},
		{"500", cách{err: &Error{Status: 500, Message: "x"}}, kế, true, false},
		{"503", cách{err: &Error{Status: 503, Message: "no auth available"}}, kế, true, false},
		{"504 chờ quá lâu", cách{err: &Error{Status: 504, Message: "context deadline exceeded (Client.Timeout exceeded)"}}, kế, true, false},
		{"529", cách{err: &Error{Status: 529, Message: "overloaded"}}, kế, true, false},
		{"mã nằm trong chữ", cách{err: &Error{Message: "upstream returned status 502"}}, kế, true, false},
		{"mất kết nối", cách{err: &Error{Message: "unexpected EOF"}}, kế, true, false},
		{"không có mã", cách{err: &Error{Message: "stream error: PROTOCOL_ERROR"}}, kế, false, false},
		{"model không nguồn nào có", cách{err: &Error{Status: 400, Message: `{"error":{"message":"unknown provider for model a","code":"model_not_found"}}`}}, kế, true, false},
		{"plugin từ chối key", cách{err: &Error{Status: 403, Message: "provider_not_allowed"}, refused: true}, kế, false, true},
		{"khách bỏ", cách{err: &Error{Status: 500, Message: "x"}, bye: true}, dừng, false, true},
	}
	for _, l := range luật {
		t.Run(l.tên, func(t *testing.T) {
			haiĐường(t, func(t *testing.T, stream bool) {
				s, _ := kho(t, đặt("combo-a", Priority, "a", "b"))
				h := newCPA(map[string]cách{"a": l.hỏng, "b": được(dữLiệu)})
				kq := gọi(t, s, h, stream, "combo-a")
				muốn := []string{"a"}
				if l.sangKế {
					muốn = append(muốn, "b")
				}
				if got := h.called(); !reflect.DeepEqual(got, muốn) {
					t.Fatalf("đã gọi %v, muốn %v", got, muốn)
				}
				if l.sangKế != (kq.err == nil) {
					t.Fatalf("lỗi trả khách: %v", kq.err)
				}
				if !l.sangKế && !l.hỏng.bye && (kq.err.Status != l.hỏng.err.Status || kq.err.Message != l.hỏng.err.Message) {
					t.Fatalf("khách nhận %d %q, muốn nguyên lỗi của model", kq.err.Status, kq.err.Message)
				}
				c, _ := s.Book().Find("combo-a")
				if nguội := s.state.wait(c, c.Targets[0]) > 0; nguội != l.nguội {
					t.Fatalf("cooldown = %v, muốn %v", nguội, l.nguội)
				}
				views, err := s.Views(0)
				if err != nil {
					t.Fatal(err)
				}
				hỏng := int64(1)
				if l.khôngTínhChoAi {
					hỏng = 0
				}
				if got := views[0].Targets[0]; got.Failed != hỏng || got.OK != 0 {
					t.Fatalf("số lượt của a: %+v, muốn hỏng %d", got.tally, hỏng)
				}
			})
		})
	}
}

// TestLuatKhongConDichNao: khách nhận mã nào khi cả combo không phục vụ được.
func TestLuatKhongConDichNao(t *testing.T) {
	haiĐường(t, func(t *testing.T, stream bool) {
		hỏng := cách{err: &Error{Status: 429, Message: "hết lượt"}}
		s, now := kho(t, đặt("Combo-A", Priority, "a", "b"))
		h := newCPA(map[string]cách{"a": hỏng, "b": hỏng})
		đọc := func(e *Error) (out struct {
			Error struct{ Alias, Code, Message, Detail string }
		}) {
			t.Helper()
			if err := json.Unmarshal([]byte(e.Message), &out); err != nil {
				t.Fatalf("thân lỗi %q: %v", e.Message, err)
			}
			return out
		}
		kq := gọi(t, s, h, stream, "combo-a")
		if e := đọc(kq.err).Error; kq.err.Status != 503 || e.Code != "model_route_unavailable" || e.Alias != "Combo-A" || e.Detail != "hết lượt" {
			t.Fatalf("mọi model hỏng: %d %+v", kq.err.Status, e)
		}
		*now = now.Add(20 * time.Second)
		kq = gọi(t, s, h, stream, "combo-a")
		if e := đọc(kq.err).Error; kq.err.Status != 429 || e.Code != "model_route_cooldown" || e.Detail != "retry after 40 seconds" {
			t.Fatalf("mọi model đang cooldown: %d %+v", kq.err.Status, e)
		}
		if n := len(h.called()); n != 2 {
			t.Fatalf("đang cooldown mà vẫn gọi, tổng %d lượt", n)
		}
		*now = now.Add(41 * time.Second)
		h.models["a"] = được(dữLiệu)
		if kq = gọi(t, s, h, stream, "combo-a"); kq.err != nil || h.called()[2] != "a" {
			t.Fatalf("hết cooldown phải về model đầu: %v %v", kq.err, h.called())
		}

		từChối := cách{err: &Error{Status: 403, Message: "provider_not_allowed"}, refused: true}
		h = newCPA(map[string]cách{"a": từChối, "b": từChối})
		kq = gọi(t, s, h, stream, "combo-a")
		if kq.err.Status != 403 || kq.err.Message != "provider_not_allowed" || !reflect.DeepEqual(h.failed, []bool{true}) {
			t.Fatalf("key bị từ chối ở mọi model: %+v, báo %v", kq.err, h.failed)
		}
		h = newCPA(map[string]cách{"a": từChối, "b": hỏng})
		if kq = gọi(t, s, h, stream, "combo-a"); kq.err.Status != 503 || !reflect.DeepEqual(h.failed, []bool{false}) {
			t.Fatalf("một từ chối, một hỏng thật: %+v, báo %v", kq.err, h.failed)
		}
	})
}

// TestLuatSauByteDau: khách đã nhận dữ liệu thì không đổi đích nữa, và lỗi đi ra bằng cách đóng luồng.
func TestLuatSauByteDau(t *testing.T) {
	s, _ := kho(t, đặt("combo-a", Priority, "a", "b"))
	h := newCPA(map[string]cách{
		"a": {chunks: []string{"data: {\"model\":\"a\",\"n\":1}\n\n"}, broken: "status 429: hết lượt"}, "b": được(dữLiệu)})
	kq := gọi(t, s, h, true, "combo-a")
	if kq.err != nil || kq.out != "data: {\"model\":\"combo-a\",\"n\":1}\n\n" || kq.late != "status 429: hết lượt" {
		t.Fatalf("%+v", kq)
	}
	if got := h.called(); !reflect.DeepEqual(got, []string{"a"}) || !reflect.DeepEqual(h.served, []string{"a"}) || h.failed != nil {
		t.Fatalf("gọi %v, phục vụ %v, báo hỏng %v", got, h.served, h.failed)
	}
	c, _ := s.Book().Find("combo-a")
	if s.state.wait(c, c.Targets[0]) == 0 {
		t.Fatal("model đứt giữa luồng vì 429 phải cooldown")
	}
}

// TestLuongRongLaHong: luồng kết thúc mà không có byte nào thì chưa phục vụ được gì.
func TestLuongRongLaHong(t *testing.T) {
	s, _ := kho(t, đặt("combo-a", Priority, "a", "b"))
	h := newCPA(map[string]cách{"a": {}, "b": được(dữLiệu)})
	if kq := gọi(t, s, h, true, "combo-a"); kq.err != nil || !reflect.DeepEqual(h.served, []string{"b"}) {
		t.Fatalf("%+v phục vụ bởi %v", kq, h.served)
	}
}

// TestLuatLongNhau: combo con chạy theo luật của chính nó, mỗi combo và mỗi model chỉ được thử một
// lần trong một lượt, và combo con đang tắt vẫn chạy trong combo cha.
func TestLuatLongNhau(t *testing.T) {
	haiĐường(t, func(t *testing.T, stream bool) {
		con := đặt("con", Priority, "a", "b")
		con.Enabled, con.CooldownSeconds = false, 5
		s, now := kho(t, con, đặt("giua", Priority, "con", "c"), đặt("cha", Priority, "con", "giua", "b", "d"))
		hỏng := cách{err: &Error{Status: 500, Message: "x"}}
		h := newCPA(map[string]cách{"a": hỏng, "b": hỏng, "c": hỏng, "d": được(dữLiệu)})
		if kq := gọi(t, s, h, stream, "cha"); kq.err != nil {
			t.Fatal(kq.err)
		}
		if got := h.called(); !reflect.DeepEqual(got, []string{"a", "b", "c", "d"}) {
			t.Fatalf("đã gọi %v", got)
		}
		if got := s.Targets("cha"); !reflect.DeepEqual(got, []string{"a", "b", "c", "d"}) {
			t.Fatalf("trải ra %v", got)
		}
		*now = now.Add(6 * time.Second)
		h.models["a"] = được(dữLiệu)
		h.calls = nil
		if kq := gọi(t, s, h, stream, "cha"); kq.err != nil || h.called()[0] != "a" {
			t.Fatalf("cooldown 5 giây của combo con đã hết mà gọi %v (%v)", h.called(), kq.err)
		}
		if s.Owns("con") || s.Targets("con") != nil {
			t.Fatal("combo đang tắt vẫn nhận tên gọi từ ngoài")
		}
		if kq := gọi(t, s, h, stream, "con"); kq.err != nil {
			t.Fatalf("lượt đã nhận trước lúc tắt phải chạy cho xong: %v", kq.err)
		}
		if kq := gọi(t, s, h, stream, "khong-co"); kq.err == nil || kq.err.Status != 502 {
			t.Fatalf("tên không phải combo: %+v", kq.err)
		}
	})
}

// TestLuatChiaLuot: chia lượt đúng tỷ trọng qua nhiều lượt, và khi một model cooldown thì phần của
// nó sang model còn lại chứ không làm mất lượt nào.
func TestLuatChiaLuot(t *testing.T) {
	c := đặt("xoay", RoundRobin, "a", "b")
	c.Targets[0].Weight = 3
	s, now := kho(t, c)
	h := newCPA(map[string]cách{"a": được(dữLiệu), "b": được(dữLiệu)})
	đếm := func(n int) map[string]int {
		h.calls = nil
		for range n {
			if kq := gọi(t, s, h, false, "xoay"); kq.err != nil {
				t.Fatal(kq.err)
			}
		}
		out := map[string]int{}
		for _, m := range h.called() {
			out[m]++
		}
		return out
	}
	if got := đếm(400); got["a"] != 300 || got["b"] != 100 {
		t.Fatalf("400 lượt chia %v", got)
	}
	h.models["a"] = cách{err: &Error{Status: 500, Message: "x"}}
	if got := đếm(40); got["a"] != 1 || got["b"] != 40 {
		t.Fatalf("a hỏng: %v", got)
	}
	h.models["a"] = được(dữLiệu)
	*now = now.Add(time.Hour)
	if got := đếm(400); got["a"] != 300 || got["b"] != 100 {
		t.Fatalf("a chạy lại: %v", got)
	}
}

// TestLuatGiuNguyenYeuCau: đích nhận đúng thân, tiêu đề, định dạng của khách, chỉ khác tên model;
// khách nhận lại đúng cái tên họ đã gọi, kể cả hoa thường và mức suy luận.
func TestLuatGiuNguyenYeuCau(t *testing.T) {
	haiĐường(t, func(t *testing.T, stream bool) {
		s, _ := kho(t, đặt("combo-a", Priority, "model-x", "model-y(low)"))
		h := newCPA(map[string]cách{"model-x(high)": {err: &Error{Status: 500, Message: "x"}}, "model-y(low)": được(dữLiệu)})
		kq := gọi(t, s, h, stream, "Combo-A(high)")
		if kq.err != nil || !strings.Contains(kq.out, `"model":"Combo-A(high)"`) || kq.headers.Get("X-From") != "model-y(low)" {
			t.Fatalf("%+v", kq)
		}
		if got := h.called(); !reflect.DeepEqual(got, []string{"model-x(high)", "model-y(low)"}) {
			t.Fatalf("mức suy luận đi sai: %v", got)
		}
		for _, c := range h.calls {
			if want := strings.Replace(thânGốc, "Combo-A", c.Model, 1); string(c.Body) != want {
				t.Errorf("thân gửi đi %s, muốn %s", c.Body, want)
			}
			if c.Headers.Get("Authorization") != "Bearer k" || c.Headers.Get("X-Mkp-Scope") != "ve" ||
				c.CallerScope != "khach" || c.EntryProtocol != "openai" || c.Stream != stream {
				t.Errorf("lượt gọi đích mất phần của khách: %+v", c)
			}
		}
	})
}

// TestLuatTatHan: tắt hẳn plugin thì luồng nào cũng được đóng dù đang kẹt ở đâu, và không nhận
// luồng mới cho tới khi mở lại.
func TestLuatTatHan(t *testing.T) {
	chờ := func(kẹt chan struct{}) {
		select {
		case <-kẹt:
		case <-time.After(5 * time.Second):
			t.Fatal("luồng chưa tới chỗ kẹt")
		}
	}
	for _, chỗ := range []string{"đọc", "gửi"} {
		t.Run(chỗ, func(t *testing.T) {
			s, _ := kho(t, đặt("combo-a", Priority, "a", "b"))
			h := newCPA(map[string]cách{"a": được("data: {}\n\n"), "b": được(dữLiệu)})
			kẹt, thả := make(chan struct{}, 1), make(chan struct{})
			đợi := func() { kẹt <- struct{}{}; <-thả }
			if chỗ == "gửi" {
				h.emit = func([]byte) error { đợi(); return errors.New("stream is not open") }
			} else {
				đầu := true
				h.read = func(string) (Chunk, error) {
					if đầu {
						đầu = false
						return Chunk{Payload: []byte("data: {}\n\n")}, nil
					}
					đợi()
					return Chunk{Done: true}, nil
				}
			}
			var luồng Streams
			if _, err := s.Stream(&luồng, Request{Model: "combo-a", Body: []byte(thânGốc)}, h, h); err != nil {
				t.Fatal(err)
			}
			chờ(kẹt)
			go func() { <-h.done; close(thả) }()
			if !luồng.Shutdown(5 * time.Second) {
				t.Fatal("còn luồng chưa dừng")
			}
			if h.closed[0] != errClosing.Message || len(h.called()) != 1 {
				t.Fatalf("đóng với %q sau %v", h.closed, h.called())
			}
			if _, err := s.Stream(&luồng, Request{Model: "combo-a"}, h, h); err != errClosing {
				t.Fatalf("đang tắt mà vẫn nhận luồng: %v", err)
			}
			luồng.Open()
			h.read, h.emit = nil, nil
			if kq := gọi(t, s, h, true, "combo-a"); kq.err != nil {
				t.Fatal(kq.err)
			}
		})
	}
}

// TestHoangLoanKhongRaNgoai: một lần hoảng loạn trong luồng là lỗi của lượt ấy, không phải của CPA.
func TestHoangLoanKhongRaNgoai(t *testing.T) {
	s, _ := kho(t, đặt("combo-a", Priority, "a"))
	for _, đãGửi := range []bool{false, true} {
		h := newCPA(map[string]cách{"a": được("data: {}\n\n")})
		n := 0
		h.read = func(string) (Chunk, error) {
			if n++; đãGửi && n == 1 {
				return Chunk{Payload: []byte("data: {}\n\n")}, nil
			}
			panic("thử")
		}
		kq := gọi(t, s, h, true, "combo-a")
		if đãGửi && kq.late == "" || !đãGửi && (kq.err == nil || kq.err.Status != 500) {
			t.Fatalf("đã gửi %v: %+v", đãGửi, kq)
		}
	}
}
