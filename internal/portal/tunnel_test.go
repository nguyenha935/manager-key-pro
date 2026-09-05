package portal

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// The user page is only useful if the link handed out actually reaches it, so what
// these tests hold is the three ways a URL is arrived at (configured, quick tunnel,
// listener) and the supervision of the cloudflared child that produces the second
// one. None of them touch the network: the quick-tunnel path is exercised with a
// shell script that prints the same banner cloudflared does.

func TestPublicURLPrecedence(t *testing.T) {
	cases := []struct {
		name                                string
		configured, tunnelURL, listen, path string
		want                                string
	}{
		{
			name:       "configured beats tunnel and listen",
			configured: "https://api.example.com",
			tunnelURL:  "https://quick-abc.trycloudflare.com",
			listen:     ":8788",
			path:       "/user",
			want:       "https://api.example.com/user",
		},
		{
			name:      "tunnel beats listen",
			tunnelURL: "https://quick-abc.trycloudflare.com",
			listen:    ":8788",
			path:      "/user",
			want:      "https://quick-abc.trycloudflare.com/user",
		},
		{
			// ":8788" is a bind address, not a destination. A link to ":8788/user"
			// is not a link at all, so the host has to be filled in.
			name:   "bare port becomes localhost",
			listen: ":8788",
			path:   "/user",
			want:   "http://localhost:8788/user",
		},
		{
			name:   "explicit host in listen is kept",
			listen: "127.0.0.1:8788",
			path:   "/user",
			want:   "http://127.0.0.1:8788/user",
		},
		{
			name:       "trailing slash on configured is trimmed",
			configured: "https://api.example.com/",
			listen:     ":8788",
			path:       "/user",
			want:       "https://api.example.com/user",
		},
		{
			name:       "surrounding space is ignored",
			configured: "  https://api.example.com  ",
			path:       "/user",
			want:       "https://api.example.com/user",
		},
		{
			name:       "empty path defaults to /user",
			configured: "https://api.example.com",
			path:       "",
			want:       "https://api.example.com/user",
		},
		{
			name:       "path without leading slash gets one",
			configured: "https://api.example.com",
			path:       "portal",
			want:       "https://api.example.com/portal",
		},
		{
			name:       "trailing slash on path is trimmed",
			configured: "https://api.example.com",
			path:       "/user/",
			want:       "https://api.example.com/user",
		},
		{
			// Nothing configured, no tunnel, no listener: there is no address to
			// invent, and an empty string is the honest answer.
			name: "nothing at all yields empty",
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := PublicURL(tc.configured, tc.tunnelURL, tc.listen, tc.path); got != tc.want {
				t.Fatalf("PublicURL(%q, %q, %q, %q) = %q, want %q",
					tc.configured, tc.tunnelURL, tc.listen, tc.path, got, tc.want)
			}
		})
	}
}

// realCloudflaredBanner is what cloudflared 2026.7.3 actually prints on stderr for a
// quick tunnel: the URL is inside a box of dashes and wrapped in pipes, so reading
// whole lines would never find it.
const realCloudflaredBanner = `2026-08-22T04:11:02Z INF Thank you for trying Cloudflare Tunnel. Doing so, without a Cloudflare account, is a quick way to experiment and try it out. However, be aware that these account-less Tunnels have no uptime guarantee. If you intend to use Tunnels in production you should use a pre-created named tunnel by following: https://developers.cloudflare.com/cloudflare-one/connections/connect-apps
2026-08-22T04:11:02Z INF Requesting new quick Tunnel on trycloudflare.com...
2026-08-22T04:11:04Z INF +--------------------------------------------------------------------------------------------+
2026-08-22T04:11:04Z INF |  Your quick Tunnel has been created! Visit it at (it may take some time to be reachable):  |
2026-08-22T04:11:04Z INF |  https://vague-mineral-plaza-hobby.trycloudflare.com                                       |
2026-08-22T04:11:04Z INF +--------------------------------------------------------------------------------------------+
2026-08-22T04:11:04Z INF Cannot determine default configuration path.`

func TestQuickTunnelURLRegex(t *testing.T) {
	if got := quickTunnelURL.FindString(realCloudflaredBanner); got != "https://vague-mineral-plaza-hobby.trycloudflare.com" {
		t.Fatalf("banner: got %q", got)
	}

	// Lines that merely mention Cloudflare, or a lookalike host, must not be
	// mistaken for the announcement — a wrong URL in the panel is worse than none.
	for _, line := range []string{
		"INF Requesting new quick Tunnel on trycloudflare.com...",
		"INF see https://developers.cloudflare.com/cloudflare-one/connections",
		"INF |  http://not-https.trycloudflare.com.evil.example  |",
		"INF trycloudflare.com",
		"",
	} {
		if got := quickTunnelURL.FindString(line); got != "" {
			t.Errorf("line %q: matched %q, want no match", line, got)
		}
	}

	// The evil-suffix line above must not match as https, but the same host under
	// https legitimately does — the regex stops at the .com, which is enough here
	// because only the scheme+host is used to build links.
	if got := quickTunnelURL.FindString("|  https://a-b-c-1.trycloudflare.com  |"); got != "https://a-b-c-1.trycloudflare.com" {
		t.Fatalf("pipes: got %q", got)
	}
}

// waitFor polls until cond holds or the deadline passes. Tests here wait on a child
// process reaching a state, and a fixed sleep long enough to be reliable on a loaded
// box is also long enough to make the suite slow, so they poll instead.
func waitFor(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out after %v waiting for %s", timeout, what)
}

// pid reads the child's pid under the lock, 0 when nothing is running. Reading
// t.cmd directly would race with the reaper goroutine.
func (t *Tunnel) pid() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.cmd == nil || t.cmd.Process == nil {
		return 0
	}
	return t.cmd.Process.Pid
}

// alive asks the kernel whether a pid still exists. Signal 0 performs the
// permission and existence checks without delivering anything.
func alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}

func TestStartMissingBinaryReportsError(t *testing.T) {
	tun := NewTunnel(filepath.Join(t.TempDir(), "cloudflared-does-not-exist"), "127.0.0.1:8788")
	if err := tun.Start(); err == nil {
		t.Fatal("Start with a missing binary returned nil error")
	}

	status := tun.Status()
	if running, _ := status["running"].(bool); running {
		t.Errorf("running = true after a failed Start")
	}
	if msg, _ := status["error"].(string); msg == "" {
		// An operator whose tunnel never came up needs the reason in the panel;
		// "no URL" alone is not something anyone can act on.
		t.Errorf("error is empty after a failed Start; status = %v", status)
	}
	if url := tun.URL(); url != "" {
		t.Errorf("URL = %q after a failed Start", url)
	}
}

// fakeCloudflared is a stand-in for the real binary: it prints the same banner on
// stderr and then blocks, which is exactly the shape Start supervises — announce a
// URL, keep running. exec at the end replaces the shell, so the pid Start holds is
// the pid that has to die in Stop.
const fakeCloudflared = `#!/bin/sh
echo "2026-08-22T04:11:02Z INF Requesting new quick Tunnel on trycloudflare.com..." >&2
echo "2026-08-22T04:11:04Z INF +------------------------------------------------------+" >&2
echo "2026-08-22T04:11:04Z INF |  Your quick Tunnel has been created! Visit it at:     |" >&2
echo "2026-08-22T04:11:04Z INF |  https://fake-quick-tunnel-test.trycloudflare.com    |" >&2
echo "2026-08-22T04:11:04Z INF +------------------------------------------------------+" >&2
exec sleep 30
`

func writeFakeCloudflared(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cloudflared")
	if err := os.WriteFile(path, []byte(fakeCloudflared), 0o755); err != nil {
		t.Fatalf("write fake cloudflared: %v", err)
	}
	return path
}

func TestStartDiscoversURLAndStopKillsChild(t *testing.T) {
	tun := NewTunnel(writeFakeCloudflared(t), "127.0.0.1:8788")
	if err := tun.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(tun.Stop)

	const want = "https://fake-quick-tunnel-test.trycloudflare.com"
	if got := tun.URL(); got != want {
		t.Fatalf("URL = %q, want %q", got, want)
	}
	status := tun.Status()
	if running, _ := status["running"].(bool); !running {
		t.Fatalf("running = false while the child is alive; status = %v", status)
	}
	if msg, _ := status["error"].(string); msg != "" {
		t.Errorf("error = %q on a healthy tunnel", msg)
	}

	pid := tun.pid()
	if pid <= 0 {
		t.Fatal("no child pid recorded")
	}
	if !alive(pid) {
		t.Fatalf("child pid %d is not alive right after Start", pid)
	}

	// A second Start must not spawn a second cloudflared: two of them would race
	// for the same tunnel and only one URL could ever be reported.
	if err := tun.Start(); err == nil {
		t.Error("second Start succeeded, want 'already running'")
	}

	tun.Stop()

	// The reaper clears cmd only after Wait returns, so waiting for running:false is
	// also waiting for the child to be reaped rather than left a zombie.
	waitFor(t, "tunnel to report stopped", 5*time.Second, func() bool {
		running, _ := tun.Status()["running"].(bool)
		return !running
	})
	waitFor(t, "child process to disappear", 5*time.Second, func() bool { return !alive(pid) })

	if got := tun.URL(); got != "" {
		t.Errorf("URL = %q after Stop", got)
	}
}

func TestStopAndStatusAreSafeWithoutStart(t *testing.T) {
	// Both are reached from App.Close and from the panel on installs where
	// tunnel_mode is off and no tunnel was ever built, so neither may panic.
	NewTunnel("cloudflared", "127.0.0.1:8788").Stop()

	var nilTunnel *Tunnel
	nilTunnel.Stop()

	status := nilTunnel.Status()
	if running, _ := status["running"].(bool); running {
		t.Errorf("nil tunnel reports running = true")
	}
	if url, _ := status["url"].(string); url != "" {
		t.Errorf("nil tunnel reports url = %q", url)
	}
	if msg, _ := status["error"].(string); msg != "" {
		t.Errorf("nil tunnel reports error = %q", msg)
	}
	if url := nilTunnel.URL(); url != "" {
		t.Errorf("nil tunnel URL = %q", url)
	}
}
