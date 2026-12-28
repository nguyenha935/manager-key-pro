package combo

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"reflect"
	"strconv"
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

// kho dựng kho combo trên DB tạm.
func kho(t *testing.T, list ...Combo) *Store {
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
	for _, c := range list {
		if _, err := s.Save(c); err != nil {
			t.Fatalf("lưu %s: %v", c.Alias, err)
		}
	}
	return s
}

func đặt(alias string, models ...string) Combo {
	return Combo{Alias: alias, Enabled: true, Models: models}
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

func lỗi(mã int, chữ string) cách { return cách{err: &Error{Status: mã, Message: chữ}} }

// TestLuatDoiModel: model hỏng kiểu gì cũng sang model kế, và lượt sau lại thử từ model đầu. Chỉ
// khách bỏ mới dừng.
func TestLuatDoiModel(t *testing.T) {
	hỏng := map[string]cách{
		"không có mã":              lỗi(0, "stream error: PROTOCOL_ERROR"),
		"model không nguồn nào có": lỗi(400, `{"error":{"message":"unknown provider for model a","code":"model_not_found"}}`),
		"plugin từ chối key":       {err: &Error{Status: 403, Message: "provider_not_allowed"}, refused: true},
	}
	for _, mã := range []int{400, 401, 402, 403, 404, 408, 409, 413, 422, 429, 500, 502, 503, 504, 529} {
		hỏng[strconv.Itoa(mã)] = lỗi(mã, "x")
	}
	for tên, a := range hỏng {
		t.Run(tên, func(t *testing.T) {
			haiĐường(t, func(t *testing.T, stream bool) {
				s := kho(t, đặt("combo-a", "a", "b", "c"))
				h := newCPA(map[string]cách{"a": a, "b": a, "c": được(dữLiệu)})
				for lượt := 1; lượt <= 2; lượt++ {
					if kq := gọi(t, s, h, stream, "combo-a"); kq.err != nil {
						t.Fatalf("lỗi trả khách: %v", kq.err)
					}
				}
				if got := h.called(); !reflect.DeepEqual(got, []string{"a", "b", "c", "a", "b", "c"}) {
					t.Fatalf("đã gọi %v", got)
				}
			})
		})
	}
	haiĐường(t, func(t *testing.T, stream bool) {
		s := kho(t, đặt("combo-a", "a", "b"))
		h := newCPA(map[string]cách{"a": {err: &Error{Status: 500, Message: "x"}, bye: true}, "b": được(dữLiệu)})
		if kq := gọi(t, s, h, stream, "combo-a"); kq.err != errGone || len(h.called()) != 1 || h.left != 1 {
			t.Fatalf("khách đã bỏ: %+v, gọi %v", kq, h.called())
		}
	})
}

// TestLuatKhongConModelNao: khách nhận gì khi không model nào phục vụ được.
func TestLuatKhongConModelNao(t *testing.T) {
	từChối := cách{err: &Error{Status: 403, Message: "provider_not_allowed"}, refused: true}
	sai, hết := lỗi(422, "sai yêu cầu"), lỗi(429, "hết lượt")
	ca := map[string]struct {
		a, b    cách
		mã      int
		chữ     string
		từChối  bool
		bọc     bool
		chiTiết string
	}{
		"mọi model hỏng":                {a: lỗi(500, "x"), b: hết, mã: 503, bọc: true, chiTiết: "hết lượt"},
		"không nguồn nào có":            {a: hết, b: lỗi(400, `{"error":{"message":"unknown provider for model b","code":"model_not_found"}}`), mã: 503, bọc: true},
		"có model chê yêu cầu":          {a: sai, b: hết, mã: 422, chữ: "sai yêu cầu"},
		"model cuối chê yêu cầu":        {a: hết, b: lỗi(400, "bad"), mã: 400, chữ: "bad"},
		"store tắt":                     {a: lỗi(404, "Items are not persisted when `store` is set to false."), b: hết, mã: 404, chữ: "Items are not persisted when `store` is set to false."},
		"key bị từ chối ở mọi model":    {a: từChối, b: từChối, mã: 403, chữ: "provider_not_allowed", từChối: true},
		"một từ chối, một hỏng ở nguồn": {a: từChối, b: hết, mã: 503, bọc: true, chiTiết: "hết lượt"},
	}
	for tên, c := range ca {
		t.Run(tên, func(t *testing.T) {
			haiĐường(t, func(t *testing.T, stream bool) {
				h := newCPA(map[string]cách{"a": c.a, "b": c.b})
				kq := gọi(t, kho(t, đặt("Combo-A", "a", "b")), h, stream, "combo-a")
				if kq.err == nil || kq.err.Status != c.mã || !c.bọc && kq.err.Message != c.chữ || !reflect.DeepEqual(h.failed, []bool{c.từChối}) {
					t.Fatalf("%+v, báo %v", kq.err, h.failed)
				}
				if len(h.called()) != 2 {
					t.Fatalf("đã gọi %v", h.called())
				}
				if !c.bọc {
					return
				}
				var out struct {
					Error struct{ Alias, Code, Detail string }
				}
				if err := json.Unmarshal([]byte(kq.err.Message), &out); err != nil || out.Error.Code != "model_route_unavailable" ||
					out.Error.Alias != "Combo-A" || c.chiTiết != "" && out.Error.Detail != c.chiTiết {
					t.Fatalf("thân lỗi %s", kq.err.Message)
				}
			})
		})
	}
}

// TestLuatSauByteDau: khách đã nhận dữ liệu thì không đổi đích nữa, và lỗi đi ra bằng cách đóng luồng.
func TestLuatSauByteDau(t *testing.T) {
	s := kho(t, đặt("combo-a", "a", "b"))
	h := newCPA(map[string]cách{
		"a": {chunks: []string{"data: {\"model\":\"a\",\"n\":1}\n\n"}, broken: "status 429: hết lượt"}, "b": được(dữLiệu)})
	kq := gọi(t, s, h, true, "combo-a")
	if kq.err != nil || kq.out != "data: {\"model\":\"combo-a\",\"n\":1}\n\n" || kq.late != "status 429: hết lượt" {
		t.Fatalf("%+v", kq)
	}
	if got := h.called(); !reflect.DeepEqual(got, []string{"a"}) || !reflect.DeepEqual(h.served, []string{"a"}) || h.failed != nil {
		t.Fatalf("gọi %v, phục vụ %v, báo hỏng %v", got, h.served, h.failed)
	}
}

// TestLuongRongLaHong: luồng kết thúc mà không có byte nào thì chưa phục vụ được gì.
func TestLuongRongLaHong(t *testing.T) {
	s := kho(t, đặt("combo-a", "a", "b"))
	h := newCPA(map[string]cách{"a": {}, "b": được(dữLiệu)})
	if kq := gọi(t, s, h, true, "combo-a"); kq.err != nil || !reflect.DeepEqual(h.served, []string{"b"}) {
		t.Fatalf("%+v phục vụ bởi %v", kq, h.served)
	}
}

// TestLuatTenGoi: combo tắt không nhận tên gọi mới, nhưng lượt CPA đã nhận thì chạy cho xong.
func TestLuatTenGoi(t *testing.T) {
	haiĐường(t, func(t *testing.T, stream bool) {
		tắt := đặt("combo-a", "a")
		tắt.Enabled = false
		s, h := kho(t, tắt), newCPA(map[string]cách{"a": được(dữLiệu)})
		if s.Owns("combo-a") || s.Targets("combo-a") != nil {
			t.Fatal("combo đang tắt vẫn nhận tên gọi")
		}
		if kq := gọi(t, s, h, stream, "combo-a"); kq.err != nil {
			t.Fatalf("lượt đã nhận trước lúc tắt: %v", kq.err)
		}
		if kq := gọi(t, s, h, stream, "khong-co"); kq.err == nil || kq.err.Status != 502 {
			t.Fatalf("tên không phải combo: %+v", kq.err)
		}
	})
}

// TestLuatGiuNguyenYeuCau: đích nhận đúng thân, tiêu đề, định dạng của khách, chỉ khác tên model;
// khách nhận lại đúng cái tên họ đã gọi, kể cả hoa thường và mức suy luận.
func TestLuatGiuNguyenYeuCau(t *testing.T) {
	haiĐường(t, func(t *testing.T, stream bool) {
		s := kho(t, đặt("combo-a", "model-x", "model-y(low)"))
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
			s := kho(t, đặt("combo-a", "a", "b"))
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
	s := kho(t, đặt("combo-a", "a"))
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
