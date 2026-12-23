package hostcfg

import (
	"os"
	"path/filepath"
	"testing"
)

// TestDiaChiGoiMayChu: CPA nghe ở đâu thì gọi ở đó, và cổng đọc ở "port" của khuôn cũ và
// "server.port" của khuôn CPA 8. Ca khuôn mới đặt một khối plugin có "port:"
// TRƯỚC mục server: phép tìm dòng "port:" đầu tiên của bản trước trả 9999 ở đó.
func TestDiaChiGoiMayChu(t *testing.T) {
	for ten, ca := range map[string]struct{ noi, muon string }{
		"khuôn cũ":                 {"port: 8317\n", "127.0.0.1:8317"},
		"khuôn mới":                {"plugins:\n  configs:\n    x:\n      port: 9999\nserver:\n  port: 8317\n", "127.0.0.1:8317"},
		"thiếu cổng":               {"host: ''\n", ""},
		"nghe mọi interface":       {"host: 0.0.0.0\nport: 8317\n", "127.0.0.1:8317"},
		"một địa chỉ, khuôn cũ":    {"host: 192.0.2.7\nport: 8317\n", "192.0.2.7:8317"},
		"một địa chỉ, khuôn mới":   {"server:\n  host: 192.0.2.7\n  port: 8317\n", "192.0.2.7:8317"},
		"một địa chỉ IPv6":         {"host: '2001:db8::7'\nport: 8317\n", "[2001:db8::7]:8317"},
		"địa chỉ IPv6 trong ngoặc": {"host: '[::1]'\nport: 8317\n", "[::1]:8317"},
		"nghe mọi interface, IPv6": {"host: '::'\nport: 8317\n", "127.0.0.1:8317"},
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(ca.noi), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := ServerAddr(path); got != ca.muon {
			t.Errorf("%s: địa chỉ = %q, muốn %q", ten, got, ca.muon)
		}
	}
}
