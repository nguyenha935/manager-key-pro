package core

import (
	"os"
	"path/filepath"
	"testing"
)

// TestCongMayChuDocDungKhuon: cổng loopback đọc ở "port" của khuôn cũ và
// "server.port" của khuôn CPA 8. Ca khuôn mới đặt một khối plugin có "port:"
// TRƯỚC mục server: phép tìm dòng "port:" đầu tiên của bản trước trả 9999 ở đó.
func TestCongMayChuDocDungKhuon(t *testing.T) {
	for ten, ca := range map[string]struct{ noi, muon string }{
		"khuôn cũ":   {"port: 8317\n", "127.0.0.1:8317"},
		"khuôn mới":  {"plugins:\n  configs:\n    x:\n      port: 9999\nserver:\n  port: 8317\n", "127.0.0.1:8317"},
		"thiếu cổng": {"host: ''\n", ""},
	} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(ca.noi), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := hostLoopbackAddr(path); got != ca.muon {
			t.Errorf("%s: địa chỉ = %q, muốn %q", ten, got, ca.muon)
		}
	}
}
