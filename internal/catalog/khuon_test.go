package catalog

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

// CPA 8 chỉ viết lại config.yaml sang khuôn mới ở lần lưu đầu qua
// /v8/management, không báo trước. Từ lần đó, danh mục phải ra ĐÚNG cùng tập
// credential dưới cùng định danh: một định danh lệch là gói bán trên credential
// ấy bị cổng gói chặn, và hàng nhật ký cũ mất chủ.

// TestHaiKhuonConfigCungCredential viết cùng các credential theo hai khuôn, khuôn
// mới theo đúng cách máy chủ gộp nhóm khi chuyển tệp (groupLegacyKeys) cộng
// một nhóm nhiều khoá dùng chung base-url và headers.
func TestHaiKhuonConfigCungCredential(t *testing.T) {
	dir := t.TempDir()
	cu := writeFile(t, dir, "cu.yaml", strings.Join([]string{
		"claude-api-key:",
		"  - api-key: sk-claude-mot-14",
		"    base-url: https://kiro.example",
		"    headers: {X-A: '1'}",
		"  - api-key: sk-claude-hai-27",
		"    base-url: https://kiro.example",
		"    headers: {X-A: '1'}",
		"  - api-key: sk-claude-ba-39",
		"    base-url: https://khac.example",
		"    prefix: p",
		"openai-compatibility:",
		"  - name: RelayGate",
		"    base-url: https://h.example/v1",
		"    api-key-entries:",
		"      - api-key: sk-h-1",
		"      - api-key: sk-h-2",
		"  - name: tat",
		"    disabled: true",
		"    base-url: https://t.example/v1",
		"    api-key: sk-t-1",
		"vertex-api-key:",
		"  - api-key: ''",
		"    base-url: https://v.example",
	}, "\n"))
	moi := writeFile(t, dir, "moi.yaml", strings.Join([]string{
		"config-version: 8",
		"api-keys:",
		"  claude:",
		"    - name: claude-1",
		"      base-url: https://kiro.example",
		"      headers: {X-A: '1'}",
		"      keys:",
		"        - api-key: sk-claude-mot-14",
		"        - api-key: sk-claude-hai-27",
		"    - name: claude-2",
		"      base-url: https://khac.example",
		"      prefix: p",
		"      keys:",
		"        - api-key: sk-claude-ba-39",
		"  openai-compatibility:",
		"    - name: RelayGate",
		"      base-url: https://h.example/v1",
		"      keys:",
		"        - api-key: sk-h-1",
		"        - api-key: sk-h-2",
		"    - name: tat",
		"      disabled: true",
		"      base-url: https://t.example/v1",
		"      api-key: sk-t-1",
		"      keys: []",
		"  vertex:",
		"    - name: vertex-1",
		"      base-url: https://v.example",
		"      keys:",
		"        - api-key: ''",
	}, "\n"))

	theoCu, err := importFromHostConfig(cu)
	if err != nil {
		t.Fatalf("khuôn cũ: %v", err)
	}
	theoMoi, err := importFromHostConfig(moi)
	if err != nil {
		t.Fatalf("khuôn mới: %v", err)
	}
	if len(theoCu) != 7 {
		t.Fatalf("khuôn cũ ra %d credential, muốn 7", len(theoCu))
	}
	if !reflect.DeepEqual(theoCu, theoMoi) {
		t.Fatalf("hai khuôn ra khác nhau:\n cũ  %+v\n mới %+v", theoCu, theoMoi)
	}
}

// TestHoiModelTheoKhuonMoi: lượt hỏi /v1/models đọc cổng ở server.port và khoá
// client ở access.api-keys. Đọc hụt thì bảng model đứng yên và cổng kiểm model
// chặn mọi model mới.
func TestHoiModelTheoKhuonMoi(t *testing.T) {
	auth := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth <- r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `{"data":[{"id":"m1","owned_by":"x"}]}`)
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	path := writeFile(t, t.TempDir(), "config.yaml", fmt.Sprintf(strings.Join([]string{
		"config-version: 8",
		"server:",
		"  port: %d",
		"access:",
		"  api-keys:",
		"    - khoa-client",
		"api-keys:",
		"  claude: []",
	}, "\n"), port))

	models, err := fetchServedModels(context.Background(), path)
	if err != nil {
		t.Fatalf("hỏi model: %v", err)
	}
	if len(models) != 1 || models[0].ID != "m1" {
		t.Fatalf("model = %+v, muốn đúng m1", models)
	}
	if got := <-auth; got != "Bearer khoa-client" {
		t.Fatalf("Authorization = %q, muốn khoá client của access.api-keys", got)
	}
}

// TestHoiModelKhiCPANgheMotDiaChi: CPA gắn vào một địa chỉ riêng thì 127.0.0.1 không có ai
// nghe. Hỏi sai chỗ là bảng model trống mà không báo gì cho người vận hành.
func TestHoiModelKhiCPANgheMotDiaChi(t *testing.T) {
	ln, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skipf("máy không có IPv6: %v", err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"m1","owned_by":"x"}]}`)
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	port := ln.Addr().(*net.TCPAddr).Port
	for tên, tệp := range map[string]string{
		"khuôn cũ":  "host: '::1'\nport: %d\napi-keys: [k]\n",
		"khuôn mới": "server:\n  host: '::1'\n  port: %d\naccess:\n  api-keys: [k]\n",
	} {
		path := writeFile(t, t.TempDir(), "config.yaml", fmt.Sprintf(tệp, port))
		if models, err := fetchServedModels(context.Background(), path); err != nil || len(models) != 1 {
			t.Errorf("%s: %+v, %v", tên, models, err)
		}
	}
}

// TestHoiModelKhongQuaProxy: lượt hỏi mang khoá client đầu tiên của CPA. Go chỉ tự miễn proxy cho
// loopback, nên khi CPA nghe ở địa chỉ khác thì HTTP_PROXY của máy sẽ nhận nguyên khoá ấy. Go đọc biến
// proxy một lần mỗi tiến trình, nên phép kiểm chạy lại chính nó trong một tiến trình con.
func TestHoiModelKhongQuaProxy(t *testing.T) {
	if tệp := os.Getenv("MKP_THU_PROXY"); tệp != "" {
		if models, err := fetchServedModels(context.Background(), tệp); err != nil || len(models) != 1 {
			t.Fatalf("%+v, %v", models, err)
		}
		return
	}
	var máy net.IP
	địaChỉ, _ := net.InterfaceAddrs()
	for _, a := range địaChỉ {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() {
			máy = n.IP
			break
		}
	}
	if máy == nil {
		t.Skip("máy chỉ có loopback")
	}
	ln, err := net.Listen("tcp", net.JoinHostPort(máy.String(), "0"))
	if err != nil {
		t.Skip(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"m1","owned_by":"x"}]}`)
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	var quaProxy atomic.Int64
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		quaProxy.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	con := exec.Command(os.Args[0], "-test.run=^TestHoiModelKhongQuaProxy$")
	con.Env = append(os.Environ(), "HTTP_PROXY="+proxy.URL, "http_proxy="+proxy.URL, "NO_PROXY=", "no_proxy=",
		"MKP_THU_PROXY="+writeFile(t, t.TempDir(), "config.yaml",
			fmt.Sprintf("host: '%s'\nport: %d\napi-keys: [k]\n", máy, ln.Addr().(*net.TCPAddr).Port)))
	ra, err := con.CombinedOutput()
	if err != nil || quaProxy.Load() != 0 {
		t.Errorf("%d lượt đi qua proxy, lỗi %v\n%s", quaProxy.Load(), err, ra)
	}
}

// TestHoiModelKhiCPABatHTTPS: CPA tự bật HTTPS thì cổng của nó không nói HTTP nữa, và
// chứng chỉ cấp cho tên miền công khai. Đọc được ở cả hai khuôn cấu hình.
func TestHoiModelKhiCPABatHTTPS(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"id":"m1","owned_by":"x"}]}`)
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	for tên, tệp := range map[string]string{
		"khuôn cũ":  "port: %d\napi-keys: [k]\ntls:\n  enable: true\n  cert: a\n  key: b\n",
		"khuôn mới": "server:\n  port: %d\n  tls:\n    enable: true\naccess:\n  api-keys: [k]\n",
	} {
		path := writeFile(t, t.TempDir(), "config.yaml", fmt.Sprintf(tệp, port))
		if models, err := fetchServedModels(context.Background(), path); err != nil || len(models) != 1 {
			t.Errorf("%s: %+v, %v", tên, models, err)
		}
	}
}
