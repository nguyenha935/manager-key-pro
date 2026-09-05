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

// A plugin that is only reachable at http://<private-ip>:8788 is not reachable at
// all for most installs, and telling every operator to go build a domain and a
// tunnel before the user page works is what made the previous version unusable by
// anyone but its author. So there are three ways to have a URL, and the operator
// picks one in the CPA panel:
//
//	tunnel_mode: off    the listener's own address. Ugly, needs a port open, works.
//	tunnel_mode: quick  the plugin runs `cloudflared tunnel --url` itself and
//	                    reports the https://*.trycloudflare.com address it prints.
//	                    No account, no DNS, no config — one button.
//	tunnel_mode: named  the operator has their own tunnel and points it at the
//	                    listener; the plugin only records the URL they give.
//
// The CPA plugin ABI has no hook for running a process, but a plugin is a c-shared
// library dlopen'd INTO the host, so os/exec works exactly as it would anywhere
// else. Verified: cloudflared 2026.7.3 on this box, quick tunnel produced a live
// URL.

// Tunnel modes.
const (
	TunnelOff   = "off"
	TunnelQuick = "quick"
	TunnelNamed = "named"
)

// quickTunnelURL matches the address cloudflared prints for a quick tunnel. It
// appears on stderr inside a box of dashes, so the URL is extracted rather than
// read off a whole line.
var quickTunnelURL = regexp.MustCompile(`https://[a-z0-9-]+\.trycloudflare\.com`)

// Tunnel supervises the child cloudflared process of a quick tunnel.
type Tunnel struct {
	mu      sync.RWMutex
	cmd     *exec.Cmd
	url     string
	lastErr string
	binary  string
	target  string
}

// NewTunnel prepares a quick tunnel pointing at target (e.g. "127.0.0.1:8788").
// Nothing runs until Start.
func NewTunnel(binary, target string) *Tunnel {
	if binary == "" {
		binary = "cloudflared"
	}
	return &Tunnel{binary: binary, target: target}
}

// Start launches cloudflared and waits, briefly, for it to announce a URL.
//
// The wait is bounded: a quick tunnel normally prints its address in a second or
// two, and if it does not, boot must continue anyway — the plugin still works, it
// just has no public URL yet, and Status says so. Blocking CPA's startup on a
// network handshake with Cloudflare would be a much worse failure.
func (t *Tunnel) Start() error {
	t.mu.Lock()
	if t.cmd != nil {
		t.mu.Unlock()
		return fmt.Errorf("tunnel already running")
	}
	cmd := exec.Command(t.binary, "tunnel", "--no-autoupdate", "--url", "http://"+t.target)
	// Every failure below is also recorded in lastErr, not only returned: the
	// caller logs the error and carries on booting, and the panel is then the only
	// place an operator can find out why there is no URL.
	stderr, errPipe := cmd.StderrPipe()
	if errPipe != nil {
		err := fmt.Errorf("tunnel stderr: %w", errPipe)
		t.lastErr = err.Error()
		t.mu.Unlock()
		return err
	}
	stdout, errOut := cmd.StdoutPipe()
	if errOut != nil {
		err := fmt.Errorf("tunnel stdout: %w", errOut)
		t.lastErr = err.Error()
		t.mu.Unlock()
		return err
	}
	if errStart := cmd.Start(); errStart != nil {
		err := fmt.Errorf("start %s: %w", t.binary, errStart)
		t.lastErr = err.Error()
		t.mu.Unlock()
		return err
	}
	t.cmd = cmd
	t.mu.Unlock()

	found := make(chan string, 1)
	go t.scan(stderr, found)
	go t.scan(stdout, found)

	// Reap the child so a cloudflared that dies does not become a zombie, and
	// record why it died — "no URL" with no reason is not something an operator
	// can act on.
	go func() {
		errWait := cmd.Wait()
		t.mu.Lock()
		t.cmd = nil
		t.url = ""
		if errWait != nil {
			t.lastErr = errWait.Error()
		}
		t.mu.Unlock()
		log.Printf("[mkp-portal] tunnel exited: %v", errWait)
	}()

	select {
	case url := <-found:
		t.mu.Lock()
		t.url = url
		t.lastErr = ""
		t.mu.Unlock()
		log.Printf("[mkp-portal] quick tunnel up: %s", url)
		return nil
	case <-time.After(25 * time.Second):
		log.Printf("[mkp-portal] tunnel started but printed no URL within 25s; check the panel for its status")
		return nil
	}
}

// scan reads a pipe looking for the announced URL and keeps draining afterwards.
// Draining matters: cloudflared writes steadily, and a full pipe would block it.
func (t *Tunnel) scan(pipe io.ReadCloser, found chan<- string) {
	defer func() { _ = pipe.Close() }()
	scanner := bufio.NewScanner(pipe)
	scanner.Buffer(make([]byte, 0, 8192), 65536)
	announced := false
	for scanner.Scan() {
		line := scanner.Text()
		if !announced {
			if match := quickTunnelURL.FindString(line); match != "" {
				announced = true
				select {
				case found <- match:
				default:
				}
			}
		}
		if strings.Contains(strings.ToLower(line), "error") {
			t.mu.Lock()
			t.lastErr = strings.TrimSpace(line)
			t.mu.Unlock()
		}
	}
}

// Stop terminates the child process. Called from App.Close, so a CPA restart does
// not leave an orphaned cloudflared holding the tunnel open.
func (t *Tunnel) Stop() {
	// App.Close runs on every shutdown path, including ones where no tunnel was
	// ever constructed (tunnel_mode off), so a nil receiver is normal here.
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
		log.Printf("[mkp-portal] kill tunnel: %v", errKill)
	}
}

// URL is the announced address, empty when there is none yet.
func (t *Tunnel) URL() string {
	if t == nil {
		return ""
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.url
}

// Status is what the panel shows about the tunnel.
func (t *Tunnel) Status() map[string]any {
	if t == nil {
		return map[string]any{"running": false, "url": "", "error": ""}
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	return map[string]any{
		"running": t.cmd != nil,
		"url":     t.url,
		"error":   t.lastErr,
	}
}

// PublicURL is the address to hand a user, and the one referral links are built
// from. In order of trust: what the operator configured, then a live quick tunnel,
// then the listener's own address as a last resort.
//
// The last resort is deliberately still produced rather than left empty: a link to
// http://0.0.0.0:8788 is wrong for a remote user but tells the operator exactly
// what to fix, whereas a blank field looks like the feature is broken.
func PublicURL(configured, tunnelURL, listen, path string) string {
	base := strings.TrimRight(strings.TrimSpace(configured), "/")
	if base == "" {
		base = strings.TrimRight(strings.TrimSpace(tunnelURL), "/")
	}
	if base == "" {
		host := strings.TrimSpace(listen)
		if strings.HasPrefix(host, ":") {
			host = "localhost" + host
		}
		if host == "" {
			return ""
		}
		base = "http://" + host
	}
	if path == "" {
		path = "/user"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return base + strings.TrimRight(path, "/")
}

// resolveMode phân biệt "chưa chọn" với "chọn native".
//
// Chuỗi rỗng nghĩa là chưa ai chọn: cài đặt cũ chỉ khai portal_public_url trong
// config.yaml và trông đợi domain đó được dùng — suy ra là named. Còn "off" là
// admin CHỦ ĐỘNG chọn native, khi đó domain còn sót trong file không được thắng.
func resolveMode(mode, configured string) string {
	if strings.TrimSpace(mode) != "" {
		return mode
	}
	if strings.TrimSpace(configured) != "" {
		return TunnelNamed
	}
	return TunnelOff
}

// PublicURLForMode is PublicURL với CHẾ ĐỘ là quyết định, không phải thứ tự tin
// cậy. Đây mới là điều admin trông đợi: chọn "native" thì link phải là địa chỉ
// cổng plugin, dù portal_public_url còn sót trong config.yaml; chọn "quick" thì
// là link tunnel; chỉ "named" mới dùng domain admin khai.
//
// Trước đây mọi chế độ đều gọi PublicURL, nên một domain cũ trong file cấu hình
// luôn thắng và bảng điều khiển hiện "domain admin đặt" ngay khi đang chọn
// native — đúng lỗi Cậu gặp.
func PublicURLForMode(mode, configured, tunnelURL, listen, path string) string {
	switch resolveMode(mode, configured) {
	case TunnelNamed:
		return PublicURL(configured, "", listen, path)
	case TunnelQuick:
		// Tunnel chưa in URL thì rơi về listener để admin thấy cần làm gì, chứ
		// không mượn domain của chế độ khác.
		return PublicURL("", tunnelURL, listen, path)
	default: // TunnelOff — native
		return PublicURL("", "", listen, path)
	}
}

// SourceForMode nói cho panel biết địa chỉ đang lấy từ đâu, cùng logic với
// PublicURLForMode để hai chỗ không thể lệch nhau.
func SourceForMode(mode, configured, tunnelURL string) string {
	switch resolveMode(mode, configured) {
	case TunnelNamed:
		if strings.TrimSpace(configured) != "" {
			return "configured"
		}
		return "listen"
	case TunnelQuick:
		if strings.TrimSpace(tunnelURL) != "" {
			return "tunnel"
		}
		return "listen"
	default:
		return "listen"
	}
}
