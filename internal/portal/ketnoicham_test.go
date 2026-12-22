package portal

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// chậm là một kết nối không ai đọc: lời ghi đứng yên tới khi được thả.
type chậm struct {
	http.ResponseWriter
	ghi, thả chan struct{}
}

func (c *chậm) Write(p []byte) (int, error) {
	select {
	case c.ghi <- struct{}{}:
	default:
	}
	<-c.thả
	return c.ResponseWriter.Write(p)
}

// TestKetNoiChamKhongGiuChoManHinh: hai kết nối không chịu đọc từng chiếm cả hai chỗ
// của màn hình, và mọi trang khác trả "hệ đang bận".
func TestKetNoiChamKhongGiuChoManHinh(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	c := h.register("nguoidoc", "matkhaurat-dai")
	cũ := screenWait
	screenWait = 200 * time.Millisecond
	t.Cleanup(func() { screenWait = cũ })
	địaChỉ, err := url.Parse(h.url)
	if err != nil {
		t.Fatal(err)
	}
	thả := make(chan struct{})
	xong := make(chan int, 4)
	for range 4 {
		w := &chậm{ResponseWriter: httptest.NewRecorder(), ghi: make(chan struct{}, 1), thả: thả}
		r := httptest.NewRequest(http.MethodGet, "/me", nil)
		for _, ck := range c.Jar.Cookies(địaChỉ) {
			r.AddCookie(ck)
		}
		go func() {
			h.server.ServeHTTP(w, r)
			xong <- w.ResponseWriter.(*httptest.ResponseRecorder).Code
		}()
		select {
		case <-w.ghi:
		case <-time.After(5 * time.Second):
			t.Fatal("kết nối chậm không ghi gì")
		}
	}
	if status, body := h.call(c, "GET", "/me", nil, nil); status != http.StatusOK {
		t.Errorf("bốn kết nối chậm đang treo, người khác mở trang nhận %d: %v", status, body)
	}
	close(thả)
	for range 4 {
		if mã := <-xong; mã != http.StatusOK {
			t.Errorf("kết nối chậm được thả nhận %d, muốn 200", mã)
		}
	}
}

// TestHeldReplyGiuNguyenCauTraLoi: mã và tiêu đề của bộ xử lý tới khách như cũ.
func TestHeldReplyGiuNguyenCauTraLoi(t *testing.T) {
	rec := httptest.NewRecorder()
	h := &heldReply{ResponseWriter: rec}
	h.Header().Set("X-Thu", "1")
	h.WriteHeader(http.StatusTeapot)
	h.WriteHeader(http.StatusOK)
	_, _ = h.Write([]byte("một "))
	_, _ = h.Write([]byte("hai"))
	if rec.Body.Len() != 0 {
		t.Error("ghi ra kết nối trước khi nhả chỗ")
	}
	h.send()
	if rec.Code != http.StatusTeapot || rec.Body.String() != "một hai" || rec.Header().Get("X-Thu") != "1" {
		t.Errorf("ra %d %q %v", rec.Code, rec.Body, rec.Header())
	}
}
