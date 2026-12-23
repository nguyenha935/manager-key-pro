package portal

import (
	"bufio"
	"fmt"
	"io"
	"log"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Một plugin chỉ vào được ở http://<ip nội bộ>:8788 là một plugin gần như
// không ai vào được, và bắt mọi người vận hành tự dựng tên miền trước khi trang
// người dùng chạy là điều làm bản trước không dùng được bởi ai ngoài tác giả.
// Vì vậy có ba cách để trang có địa chỉ công khai, và người vận hành chọn một:
//
//	off    dùng thẳng địa chỉ listener. Xấu, cần mở cổng, nhưng chạy.
//	quick  plugin tự chạy `cloudflared tunnel --url` và đọc lại địa chỉ
//	       https://*.trycloudflare.com mà nó in ra. Không tài khoản, không DNS.
//	named  người vận hành có tunnel hoặc tên miền riêng và khai địa chỉ đó.
//
// Giao diện plugin của máy chủ không có móc nào để chạy một tiến trình, nhưng
// plugin là thư viện c-shared được nạp VÀO tiến trình máy chủ, nên os/exec chạy
// bình thường như ở mọi nơi khác.
const (
	TunnelOff   = "off"
	TunnelQuick = "quick"
	TunnelNamed = "named"
)

// quickTunnelURL khớp địa chỉ cloudflared in ra cho một tunnel nhanh. Nó nằm
// giữa một khung gạch ngang trên luồng lỗi, nên phải rút địa chỉ ra khỏi dòng
// chứ không đọc trọn dòng.
var quickTunnelURL = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)

// Tunnel trông coi tiến trình con cloudflared của một tunnel nhanh.
type Tunnel struct {
	mu      sync.RWMutex
	cmd     *exec.Cmd
	url     string
	lastErr string
	binary  string
	target  string
	// khiLên chạy một lần, khi địa chỉ vừa có.
	khiLên func()
}

// NewTunnel chuẩn bị một tunnel nhanh trỏ về target. Chưa có gì chạy cho tới
// khi gọi chạy.
func NewTunnel(binary, target string, khiLên func()) *Tunnel {
	if binary == "" {
		binary = "cloudflared"
	}
	return &Tunnel{binary: binary, target: target, khiLên: khiLên}
}

// chạy dựng tiến trình con rồi trả về ngay, không chờ nó in địa chỉ: địa chỉ tới lúc nào
// thì URL có lúc ấy. Kênh found đóng lại đúng lúc đó, kênh ended đóng khi tiến trình chết.
func (t *Tunnel) chạy() (found, ended <-chan struct{}, err error) {
	t.mu.Lock()
	if t.cmd != nil {
		t.mu.Unlock()
		return nil, nil, fmt.Errorf("đường hầm đang chạy rồi")
	}
	cmd := exec.Command(t.binary, "tunnel", "--no-autoupdate", "--url", "http://"+t.target)
	// Mọi lỗi bên dưới đều được ghi vào lastErr chứ không chỉ trả về: người
	// gọi ghi log rồi đi tiếp, và bảng điều khiển khi đó là chỗ DUY NHẤT người
	// vận hành biết được vì sao không có địa chỉ nào.
	stderr, errPipe := cmd.StderrPipe()
	if errPipe != nil {
		err := fmt.Errorf("mở luồng lỗi cloudflared: %w", errPipe)
		t.lastErr = err.Error()
		t.mu.Unlock()
		return nil, nil, err
	}
	stdout, errOut := cmd.StdoutPipe()
	if errOut != nil {
		err := fmt.Errorf("mở luồng ra cloudflared: %w", errOut)
		t.lastErr = err.Error()
		t.mu.Unlock()
		return nil, nil, err
	}
	if errStart := cmd.Start(); errStart != nil {
		err := fmt.Errorf("chạy %s: %w", t.binary, errStart)
		t.lastErr = err.Error()
		t.mu.Unlock()
		return nil, nil, err
	}
	t.cmd = cmd
	t.mu.Unlock()

	lên, hết := make(chan struct{}), make(chan struct{})
	go t.scan(cmd, stderr, lên)
	go t.scan(cmd, stdout, lên)

	// Thu tiến trình con để một cloudflared chết không thành tiến trình ma, và
	// ghi lại lý do nó chết: "không có địa chỉ" mà không kèm lý do là thứ người
	// vận hành không làm gì được.
	go func() {
		errWait := cmd.Wait()
		t.mu.Lock()
		t.cmd = nil
		t.url = ""
		if errWait != nil {
			t.lastErr = errWait.Error()
		}
		t.mu.Unlock()
		close(hết)
		log.Printf("[mkp] đường hầm đã dừng: %v", errWait)
	}()
	return lên, hết, nil
}

// scan đọc một luồng để tìm địa chỉ được công bố, rồi tiếp tục rút cạn luồng.
// Rút cạn là bắt buộc: cloudflared ghi đều đặn, và một ống đầy sẽ treo nó.
func (t *Tunnel) scan(cmd *exec.Cmd, pipe io.ReadCloser, found chan struct{}) {
	defer func() { _ = pipe.Close() }()
	scanner := bufio.NewScanner(pipe)
	scanner.Buffer(make([]byte, 0, 8192), 65536)
	for scanner.Scan() {
		line := scanner.Text()
		if match := quickTunnelURL.FindString(line); match != "" && t.nhậnĐịaChỉ(cmd, match) {
			close(found)
			log.Printf("[mkp] đường hầm nhanh đã lên: %s", match)
			if t.khiLên != nil {
				go t.khiLên() // chạy riêng: luồng này còn phải rút cạn ống
			}
		}
		if strings.Contains(strings.ToLower(line), "error") {
			t.mu.Lock()
			t.lastErr = strings.TrimSpace(line)
			t.mu.Unlock()
		}
	}
}

// nhậnĐịaChỉ ghi địa chỉ đầu tiên của tiến trình đang chạy. Trả false khi đã có địa chỉ,
// hay khi tiến trình ấy đã bị dừng.
func (t *Tunnel) nhậnĐịaChỉ(cmd *exec.Cmd, url string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cmd != cmd || t.url != "" {
		return false
	}
	t.url, t.lastErr = url, ""
	return true
}

// Stop giết tiến trình con, để một lần khởi động lại máy chủ không bỏ lại một
// cloudflared mồ côi vẫn đang giữ đường hầm.
func (t *Tunnel) Stop() {
	// Đường đóng cổng chạy ở mọi lối thoát, kể cả lối chưa từng dựng đường hầm
	// nào, nên nhận con trỏ rỗng là chuyện bình thường ở đây.
	if t == nil {
		return
	}
	t.mu.Lock()
	cmd := t.cmd
	t.cmd = nil
	t.url = ""
	t.mu.Unlock()
	if cmd == nil || cmd.Process == nil {
		return
	}
	if errKill := cmd.Process.Kill(); errKill != nil {
		log.Printf("[mkp] dừng đường hầm: %v", errKill)
	}
}

// URL là địa chỉ đã công bố, rỗng khi chưa có.
func (t *Tunnel) URL() string {
	if t == nil {
		return ""
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.url
}

// Running cho biết tiến trình con còn sống hay không.
func (t *Tunnel) Running() bool {
	if t == nil {
		return false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.cmd != nil
}

// LastError là lý do gần nhất đường hầm không lên được, rỗng khi không có.
func (t *Tunnel) LastError() string {
	if t == nil {
		return ""
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.lastErr
}

// ------------------------------------------------------- điều khiển từ cổng

// startTunnelIfEnabled chạy đường hầm khi cài đặt đang chọn chế độ nhanh.
//
// Không chờ địa chỉ: máy chủ mở cổng API sau khi plugin khởi động xong, nên chờ một lần
// bắt tay qua mạng ở đây là để khách không gọi được API trong lúc ấy. Lỗi chỉ ghi log: mất
// đường hầm là mất một địa chỉ đẹp, không phải mất trang người dùng.
func (s *Server) startTunnelIfEnabled() {
	if s.setting(settingTunnelMode, TunnelOff) != TunnelQuick {
		return
	}
	tunnel := NewTunnel(s.setting(settingTunnelBinary, "cloudflared"), s.addr, s.SoátBot)
	s.setTunnel(tunnel)
	if _, _, err := tunnel.chạy(); err != nil {
		log.Printf("[mkp] không dựng được đường hầm: %v", err)
	}
}

// currentTunnel và setTunnel là hai cửa duy nhất chạm vào con trỏ đường hầm.
func (s *Server) currentTunnel() *Tunnel {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tunnel
}

// setTunnel trả false khi cổng đã đóng: không còn ai dừng đường hầm này nữa.
func (s *Server) setTunnel(t *Tunnel) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.đóng {
		return false
	}
	s.tunnel = t
	return true
}

// SetTunnelMode đổi chế độ đường hầm và áp dụng nó ngay. Hỏng ở bước nào thì cách
// công bố đang dùng còn nguyên.
//
// Tiến trình mới dựng TRƯỚC, vì máy thiếu cloudflared là chỗ hỏng thường gặp nhất:
// ghi chế độ rồi mới biết nó không chạy thì địa chỉ công khai, link giới thiệu và
// webhook Telegram đã trỏ về cổng nội bộ. Cài đặt ghi xong mới bỏ đường hầm cũ, để
// tiến trình không bao giờ chạy theo một chế độ mà bảng cài đặt không biết.
func (s *Server) SetTunnelMode(mode string) error {
	if s == nil {
		return fmt.Errorf("cổng người dùng đang tắt")
	}
	var (
		mới          *Tunnel
		found, ended <-chan struct{}
	)
	switch mode {
	case TunnelOff, TunnelNamed:
	case TunnelQuick:
		mới = NewTunnel(s.setting(settingTunnelBinary, "cloudflared"), s.addr, s.SoátBot)
		var errRun error
		if found, ended, errRun = mới.chạy(); errRun != nil {
			return fmt.Errorf("không bật được đường hầm nhanh, cách công bố đang dùng được giữ nguyên: %w", errRun)
		}
	default:
		return fmt.Errorf("chế độ đường hầm %q không thuộc off, quick, named", mode)
	}
	if _, err := s.db.SQL().Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		settingTunnelMode, mode); err != nil {
		mới.Stop()
		return fmt.Errorf("ghi chế độ đường hầm: %w", err)
	}
	s.currentTunnel().Stop()
	if !s.setTunnel(mới) {
		mới.Stop()
		return fmt.Errorf("cổng người dùng vừa đóng")
	}
	if mới != nil {
		// Người vận hành vừa bấm và đang đợi địa chỉ hiện ra, thường sau một hai giây.
		select {
		case <-found:
		case <-ended:
		case <-time.After(25 * time.Second):
			log.Printf("[mkp] đường hầm đã chạy nhưng chưa in địa chỉ sau 25 giây")
		}
	}
	// Địa chỉ công khai vừa đổi, nên webhook của bot phải trỏ lại. Chạy nền vì nó gọi ra
	// Telegram.
	go s.SoátBot()
	return nil
}

// Status là những gì trang quản trị hiện về cổng người dùng.
type Status struct {
	Running     bool   `json:"running"`
	Addr        string `json:"addr"`
	Path        string `json:"path"`
	PublicURL   string `json:"public_url"`
	TunnelMode  string `json:"tunnel_mode"`
	TunnelUp    bool   `json:"tunnel_up"`
	TunnelURL   string `json:"tunnel_url"`
	TunnelError string `json:"tunnel_error,omitempty"`
	StartedAt   int64  `json:"started_at"`
	// TunnelBinary là tệp cloudflared đã khai, CloudflaredPath là chỗ tìm thấy
	// nó, rỗng khi máy không có. Đường hầm nhanh CHỈ chạy được khi có tệp ấy:
	// plugin không tự tải về, nên trang quản trị phải nói trước khi người vận
	// hành bấm chọn.
	TunnelBinary    string `json:"tunnel_binary"`
	CloudflaredPath string `json:"cloudflared_path,omitempty"`
	// Bot Telegram: nút đăng nhập dùng được không, và vì sao nếu không. Trang
	// quản trị là nơi DUY NHẤT nói lý do: trang công khai chỉ thấy nút ẩn đi.
	TelegramReady bool   `json:"telegram_ready"`
	TelegramError string `json:"telegram_error,omitempty"`
}

// Status mô tả cổng đang chạy. Nhận con trỏ rỗng vì cổng tắt là một cấu hình
// hợp lệ, và trang quản trị phải nói được điều đó thay vì đổ lỗi.
func (s *Server) Status() Status {
	if s == nil {
		return Status{TunnelMode: TunnelOff}
	}
	mode := s.setting(settingTunnelMode, TunnelOff)
	path := MountPath(s.setting(settingPortalPath, DefaultPortalPath))
	tunnel := s.currentTunnel()
	sẵn, lỗi := s.botSẵnSàng()
	binary := s.setting(settingTunnelBinary, "cloudflared")
	found, _ := exec.LookPath(binary)
	return Status{
		TunnelBinary:    binary,
		CloudflaredPath: found,
		TelegramReady:   sẵn,
		TelegramError:   lỗi,
		Running:         true,
		Addr:            s.addr,
		Path:            path,
		PublicURL:       s.publicURL(mode, path, tunnel),
		TunnelMode:      mode,
		TunnelUp:        tunnel.Running(),
		TunnelURL:       tunnel.URL(),
		TunnelError:     tunnel.LastError(),
		StartedAt:       s.startedAt,
	}
}

// publicURL dựng địa chỉ đưa cho người dùng, và CHẾ ĐỘ là thứ quyết định chứ
// không phải một thứ tự tin cậy.
//
// Trước đây mọi chế độ đều ưu tiên địa chỉ khai trong tệp cấu hình, nên một tên
// miền cũ còn sót lại luôn thắng, và bảng điều khiển hiện tên miền đó ngay cả
// khi người vận hành đang chọn chế độ dùng thẳng địa chỉ listener.
func (s *Server) publicURL(mode, path string, tunnel *Tunnel) string {
	base := ""
	switch mode {
	case TunnelNamed:
		base = strings.TrimRight(strings.TrimSpace(s.setting(settingPortalPublicURL, "")), "/")
	case TunnelQuick:
		base = strings.TrimRight(tunnel.URL(), "/")
	}
	if base == "" {
		// Đường lùi vẫn dựng địa chỉ chứ không để trống: một liên kết trỏ về
		// địa chỉ listener là sai với người dùng ở xa nhưng nói đúng cho người
		// vận hành biết phải sửa gì, còn một ô trống trông như tính năng hỏng.
		host := s.addr
		if strings.HasPrefix(host, ":") {
			host = "localhost" + host
		}
		base = "http://" + host
	}
	return base + path
}
