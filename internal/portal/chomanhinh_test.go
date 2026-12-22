package portal

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/keys"
)

// trangTreo thay hai trang thống kê bằng một trang giữ chỗ tới khi được thả, để
// phép kiểm biết chắc có bao nhiêu lượt đang chạy cùng lúc.
func trangTreo(t *testing.T, h *harness) (đangChạy *atomic.Int64, thả func()) {
	t.Helper()
	đangChạy, xả := &atomic.Int64{}, make(chan struct{})
	thật := h.server.mux
	mux := http.NewServeMux()
	treo := func(w http.ResponseWriter, _ *http.Request) {
		đangChạy.Add(1)
		<-xả
		writeJSON(w, http.StatusOK, map[string]any{})
	}
	mux.HandleFunc("GET /me/stats", treo)
	mux.HandleFunc("GET /v1/key/usage", treo)
	mux.Handle("/", thật)
	h.server.mux = mux
	đãThả := false
	thả = func() {
		if !đãThả {
			đãThả = true
			close(xả)
		}
	}
	t.Cleanup(thả)
	return đangChạy, thả
}

// TestMotNguoiKhongChiemHetChoManHinh: một tài khoản gửi cùng lúc nhiều lượt đọc
// nặng, bằng cả phiên đăng nhập lẫn key của mình. Người khác vẫn phải mở được
// trang, và chỗ còn lại vẫn trống cho trang quản trị. Bản trước cho các lượt ấy
// chiếm trọn hai chỗ của hệ.
func TestMotNguoiKhongChiemHetChoManHinh(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	tham, thường := h.register("nguoitham", "matkhaurat-dai"), h.register("nguoithuong", "matkhaurat-dai")
	_, chuỗi, err := keys.Create(h.db, testSecret, keys.CreateInput{ID: newKeyID(), UserID: h.userID(tham), Name: "key"})
	if err != nil {
		t.Fatal(err)
	}
	đangChạy, thả := trangTreo(t, h)

	cũ := screenWait
	screenWait = 400 * time.Millisecond
	t.Cleanup(func() { screenWait = cũ })

	const sốLượt = 6
	kếtQuả := make(chan int, sốLượt)
	for i := range sốLượt {
		go func() {
			đường, đầu := "/me/stats", map[string]string(nil)
			if i%2 == 1 {
				đường, đầu = "/v1/key/usage", map[string]string{"Authorization": "Bearer " + chuỗi}
			}
			status, _ := h.callRaw(tham, "GET", đường, nil, đầu)
			kếtQuả <- status
		}()
	}
	for hạn := time.Now().Add(5 * time.Second); đangChạy.Load() == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(hạn) {
			t.Fatal("không lượt nào chạy")
		}
	}
	if status, _ := h.call(thường, "GET", "/me", nil, nil); status != http.StatusOK {
		t.Errorf("một người mở nhiều trang nặng làm người khác nhận %d", status)
	}
	nhả, errHold := h.db.HoldScreen(time.Second)
	if errHold != nil {
		t.Errorf("một người chiếm hết chỗ của trang quản trị: %v", errHold)
	} else {
		nhả()
	}
	if n := đangChạy.Load(); n != 1 {
		t.Fatalf("một tài khoản có %d lượt chạy cùng lúc, muốn 1", n)
	}
	// Các lượt thừa của chính người ấy hết giờ chờ thì nhận 429, không phải "hệ
	// đang bận".
	for range sốLượt - 1 {
		if status := <-kếtQuả; status != http.StatusTooManyRequests {
			t.Errorf("lượt thừa trả %d, muốn 429", status)
		}
	}
	thả()
	if status := <-kếtQuả; status != http.StatusOK {
		t.Errorf("lượt đang chạy trả %d, muốn 200", status)
	}
	// Xong việc thì sổ chỗ phải trống, kẻo nó phình theo số tài khoản và địa chỉ.
	if status, _ := h.call(tham, "GET", "/me", nil, nil); status != http.StatusOK {
		t.Errorf("trang của người ấy trả %d sau khi các lượt đã xong", status)
	}
	h.server.chỗ.mu.Lock()
	defer h.server.chỗ.mu.Unlock()
	if n := len(h.server.chỗ.chỗ); n != 0 {
		t.Errorf("còn %d chỗ trong sổ khi không lượt nào chạy", n)
	}
}
