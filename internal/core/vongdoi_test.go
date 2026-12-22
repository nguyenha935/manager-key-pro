package core

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/hostpath"
)

// cổngTrống xin hệ một cổng rồi trả lại nó.
func cổngTrống(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().String()
}

// thânĐăngKý dựng thân plugin.register của một bản cài: config.yaml của CPA khai
// cổng cpa, cổng người dùng ở portal, tệp dữ liệu trong dir.
func thânĐăngKý(t *testing.T, dir, cpa, portal string) []byte {
	t.Helper()
	t.Cleanup(func() { hostpath.SetPluginPath("") })
	_, cổng, _ := net.SplitHostPort(cpa)
	cfg := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(cfg, []byte("port: "+cổng+"\napi-keys:\n  - khoa-thu\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	yaml := fmt.Sprintf("db_path: %q\ncpa_config_path: %q\nportal_listen: %s\nencryption_key: %s\n",
		filepath.Join(dir, "mkp.db"), cfg, portal, strings.Repeat("ab", 32))
	return mustJSON(t, map[string]any{"schema_version": 1, "config_yaml": yaml})
}

func cổngNgườiDùngSống(addr string) bool {
	c := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	res, err := c.Get("http://" + addr + "/health")
	if err != nil {
		return false
	}
	_ = res.Body.Close()
	return res.StatusCode == http.StatusOK
}

// TestTatPluginGiuaLucLamTuoi: người vận hành tắt plugin vài giây sau khi sửa
// config, đúng lúc lượt làm tươi danh mục đang chờ CPA trả danh sách model. Bản
// trước để lượt ấy chạy tiếp trên một cơ sở dữ liệu đã thành nil, và nó làm sập
// cả tiến trình.
func TestTatPluginGiuaLucLamTuoi(t *testing.T) {
	đãHỏi := make(chan struct{}, 8)
	thả := make(chan struct{})
	cpa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		đãHỏi <- struct{}{}
		select {
		case <-thả:
		case <-r.Context().Done():
		}
		_, _ = w.Write([]byte(`{"object":"list","data":[]}`))
	}))
	defer cpa.Close()
	defer close(thả)

	h := New()
	if _, err := h.Register(thânĐăngKý(t, t.TempDir(), strings.TrimPrefix(cpa.URL, "http://"), cổngTrống(t))); err != nil {
		t.Fatal(err)
	}
	d := h.App.đờiNay()
	select {
	case <-đãHỏi:
	case <-time.After(10 * time.Second):
		t.Fatal("lượt làm tươi không hỏi danh sách model của CPA")
	}
	bắtĐầu := time.Now()
	if err := h.Close(); err != nil {
		t.Fatalf("đóng plugin: %v", err)
	}
	if lâu := time.Since(bắtĐầu); lâu > closeWait {
		t.Errorf("đóng mất %s, việc nền không nghe lệnh huỷ", lâu)
	}
	if !d.đóng(time.Second) {
		t.Error("plugin đã đóng mà còn việc nền chạy")
	}
	if err := h.Close(); err != nil {
		t.Errorf("đóng lần hai: %v", err)
	}
}

// TestCapNhatNongNhuongCho: CPA cập nhật plugin mà không khởi động lại. Bản cũ
// phải nhả cổng và tệp dữ liệu để bản mới nhận, và khi bản mới nạp không xong thì
// bản cũ chạy lại được.
func TestCapNhatNongNhuongCho(t *testing.T) {
	dir, portal := t.TempDir(), cổngTrống(t)
	// Cổng CPA đóng: lượt làm tươi đứng chờ, không gọi ra ngoài lần nào.
	thân := thânĐăngKý(t, dir, cổngTrống(t), portal)
	cũ, mới := New(), New()
	if _, err := cũ.Register(thân); err != nil {
		t.Fatal(err)
	}
	if !cổngNgườiDùngSống(portal) {
		t.Fatal("bản cũ không mở được cổng người dùng")
	}
	// Một bản khác nạp lúc cổng còn bị giữ vẫn chạy, và trang quản trị nói đúng
	// lý do thay vì "portal_listen trống".
	bịChặn := New()
	if _, err := bịChặn.Register(thânĐăngKý(t, t.TempDir(), cổngTrống(t), portal)); err != nil {
		t.Fatal(err)
	}
	raw, err := bịChặn.ManagementHandle(mustJSON(t, map[string]any{"Method": "GET", "Path": "/portal/status"}))
	if err != nil || bịChặn.App.PortalFault == "" || !strings.Contains(bịChặn.App.PortalFault, "in use") && !strings.Contains(bịChặn.App.PortalFault, "Only one usage") {
		t.Errorf("lý do không mở được cổng: %q (%s, %v)", bịChặn.App.PortalFault, raw, err)
	}
	if err = bịChặn.Close(); err != nil {
		t.Fatal(err)
	}
	if raw, err := cũ.Quiesce(); err != nil || !strings.Contains(string(raw), `"ok":true`) {
		t.Fatalf("nhường chỗ: %s %v", raw, err)
	}
	if cổngNgườiDùngSống(portal) || cũ.ready() {
		t.Fatal("đã nhường chỗ mà bản cũ vẫn phục vụ")
	}
	if err := cũ.App.DB.SQL().PingContext(context.Background()); err == nil {
		t.Error("đã nhường chỗ mà bản cũ còn giữ tệp dữ liệu")
	}

	if _, err := mới.Register(thân); err != nil {
		t.Fatal(err)
	}
	if mới.App.Portal == nil || !cổngNgườiDùngSống(portal) {
		t.Fatal("bản mới không nhận được cổng người dùng")
	}

	// CPA bỏ bản mới rồi gọi lại bản cũ.
	if err := mới.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := cũ.Reconfigure(thân); err != nil {
		t.Fatalf("gọi lại bản cũ: %v", err)
	}
	defer func() { _ = cũ.Close() }()
	if !cũ.ready() || !cổngNgườiDùngSống(portal) {
		t.Error("bản cũ được gọi lại mà không phục vụ")
	}
	if cũ.App.đờiNay().ctx.Err() != nil {
		t.Error("bản cũ chạy lại trên một đời đã đóng, tức không vòng định kỳ nào chạy")
	}
}

// TestMoLaiTrongLucDangDongKhongDongNhamDuLieuMoi: CPA hết kiên nhẫn chờ
// plugin.quiesce thì gọi plugin.reconfigure ngay trên bản ấy, trong lúc Close còn
// chờ việc nền. Lần mở phải đợi, nếu không Close đóng nhầm cơ sở dữ liệu vừa mở và
// plugin báo sẵn sàng trên một tệp đã đóng.
func TestMoLaiTrongLucDangDongKhongDongNhamDuLieuMoi(t *testing.T) {
	portal := cổngTrống(t)
	thân := thânĐăngKý(t, t.TempDir(), cổngTrống(t), portal)
	h := New()
	if _, err := h.Register(thân); err != nil {
		t.Fatal(err)
	}
	h.App.đờiNay().chạy("chậm", func(context.Context) { time.Sleep(1500 * time.Millisecond) })
	xong := make(chan error, 1)
	go func() { _, err := h.Quiesce(); xong <- err }()
	for h.ready() {
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := h.Reconfigure(thân); err != nil {
		t.Fatalf("mở lại: %v", err)
	}
	if err := <-xong; err != nil {
		t.Fatalf("nhường chỗ: %v", err)
	}
	defer func() { _ = h.Close() }()
	if err := h.App.DB.SQL().PingContext(context.Background()); err != nil || !h.ready() || !cổngNgườiDùngSống(portal) {
		t.Errorf("mở lại rồi mà dữ liệu %v, sẵn sàng %v", err, h.ready())
	}
}

// TestViecNenHoangLoanKhongLamSapTienTrinh: plugin nằm trong tiến trình của CPA,
// nên một việc nền hỏng không được kéo theo mọi request đang chạy.
func TestViecNenHoangLoanKhongLamSapTienTrinh(t *testing.T) {
	d := đờiMới()
	d.chạy("hỏng", func(context.Context) { panic("thử") })
	chạyTiếp := make(chan struct{})
	d.chạy("lành", func(context.Context) { close(chạyTiếp) })
	select {
	case <-chạyTiếp:
	case <-time.After(5 * time.Second):
		t.Fatal("việc nền sau không chạy")
	}
	if !d.đóng(5 * time.Second) {
		t.Error("việc nền hỏng làm đời không đóng được")
	}
	d.chạy("muộn", func(context.Context) { t.Error("đời đã đóng mà vẫn bật việc nền") })
	time.Sleep(20 * time.Millisecond)
}
