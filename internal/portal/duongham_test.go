package portal_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// cloudflaredGiả là một cloudflared chạy các lệnh sh cho trước.
func cloudflaredGiả(t *testing.T, lệnh string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("cloudflared giả là kịch bản sh")
	}
	tệp := filepath.Join(t.TempDir(), "cloudflared")
	if err := os.WriteFile(tệp, []byte("#!/bin/sh\n"+lệnh+"\nexec sleep 60\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return tệp
}

func cổngĐườngHầm(t *testing.T, càiĐặt map[string]string) (*portal.Server, *store.DB) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	đặt(t, db, càiĐặt)
	s, err := portal.StartWith(db, portal.Config{Listen: "127.0.0.1:0", Secret: paritySecret})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, db
}

func đặt(t *testing.T, db *store.DB, càiĐặt map[string]string) {
	t.Helper()
	for k, v := range càiĐặt {
		if _, err := db.SQL().Exec(`INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
			t.Fatal(err)
		}
	}
}

// Bật đường hầm nhanh trên máy không chạy được cloudflared thì báo lỗi và GIỮ
// cách công bố đang dùng. Bản trước ghi chế độ mới rồi mới chạy, nên trang báo
// hỏng mà link giới thiệu và webhook Telegram đã trỏ về 127.0.0.1.
func TestBatDuongHamHongThiGiuTenMien(t *testing.T) {
	s, _ := cổngĐườngHầm(t, map[string]string{
		"tunnel_mode": "named", "portal_public_url": "https://api.example.com",
		"tunnel_binary": filepath.Join(t.TempDir(), "khong-co-cloudflared"),
	})
	trước := s.Status()
	if trước.PublicURL != "https://api.example.com/user" {
		t.Fatalf("dựng sai cảnh: %+v", trước)
	}
	if err := s.SetTunnelMode(portal.TunnelQuick); err == nil || !strings.Contains(err.Error(), "giữ nguyên") {
		t.Fatalf("SetTunnelMode = %v, muốn lỗi nói cách cũ được giữ nguyên", err)
	}
	if sau := s.Status(); sau.PublicURL != trước.PublicURL || sau.TunnelMode != trước.TunnelMode || sau.TunnelError != "" {
		t.Errorf("sau lần bật hỏng: %s, chế độ %s, lỗi %q; muốn y như trước", sau.PublicURL, sau.TunnelMode, sau.TunnelError)
	}
}

// Bật lại một đường hầm đang chạy mà hỏng thì đường hầm cũ vẫn sống.
func TestBatLaiDuongHamHongThiDuongCuConSong(t *testing.T) {
	giả := cloudflaredGiả(t, "echo 'https://thu-nghiem.trycloudflare.com' >&2")
	s, db := cổngĐườngHầm(t, map[string]string{"tunnel_binary": giả})
	if err := s.SetTunnelMode(portal.TunnelQuick); err != nil {
		t.Fatal(err)
	}
	const địaChỉ = "https://thu-nghiem.trycloudflare.com/user"
	if st := s.Status(); st.PublicURL != địaChỉ || !st.TunnelUp || st.TunnelMode != portal.TunnelQuick {
		t.Fatalf("đường hầm nhanh chưa lên: %+v", st)
	}
	đặt(t, db, map[string]string{"tunnel_binary": giả + "-da-go"})
	if err := s.SetTunnelMode(portal.TunnelQuick); err == nil {
		t.Fatal("chạy một tệp không có mà không báo lỗi")
	}
	if st := s.Status(); st.PublicURL != địaChỉ || !st.TunnelUp {
		t.Errorf("bật lại hỏng làm mất đường hầm đang chạy: %+v", st)
	}
	if err := s.SetTunnelMode(portal.TunnelOff); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.TunnelUp || st.TunnelMode != portal.TunnelOff {
		t.Errorf("tắt rồi mà đường hầm còn: %+v", st)
	}
}

// CPA khởi động lại trong chế độ đường hầm nhanh không được chờ cloudflared: cổng API
// chưa mở cho tới khi plugin khởi động xong. Địa chỉ in ra sau thì vẫn phải nhận, và đóng
// cổng thì không để lại cloudflared nào.
func TestKhoiDongKhongChoDuongHam(t *testing.T) {
	tệpPID := filepath.Join(t.TempDir(), "pid")
	giả := cloudflaredGiả(t, "echo $$ > '"+tệpPID+"'\nsleep 1.5\necho 'https://toi-muon.trycloudflare.com' >&2")
	bắtĐầu := time.Now()
	s, _ := cổngĐườngHầm(t, map[string]string{"tunnel_mode": "quick", "tunnel_binary": giả})
	if lâu := time.Since(bắtĐầu); lâu > time.Second {
		t.Errorf("khởi động mất %v vì chờ đường hầm in địa chỉ", lâu)
	}
	if st := s.Status(); !st.TunnelUp || st.TunnelURL != "" {
		t.Fatalf("dựng sai cảnh: %+v", st)
	}
	for hạn := time.Now().Add(5 * time.Second); s.Status().TunnelURL == "" && time.Now().Before(hạn); {
		time.Sleep(50 * time.Millisecond)
	}
	if st := s.Status(); st.PublicURL != "https://toi-muon.trycloudflare.com/user" {
		t.Errorf("địa chỉ in ra muộn bị bỏ: %+v", st)
	}
	raw, err := os.ReadFile(tệpPID)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	con, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	for hạn := time.Now().Add(3 * time.Second); con.Signal(syscall.Signal(0)) == nil && time.Now().Before(hạn); {
		time.Sleep(20 * time.Millisecond)
	}
	if con.Signal(syscall.Signal(0)) == nil {
		t.Errorf("đóng cổng mà cloudflared %d còn sống", pid)
	}
}

// cloudflared chết ngay thì người vừa bấm bật phải biết ngay, không đợi hết giờ chờ địa chỉ.
func TestDuongHamChetNgayThiBaoNgay(t *testing.T) {
	giả := cloudflaredGiả(t, "echo 'khong noi duoc' >&2\nexit 1")
	s, _ := cổngĐườngHầm(t, map[string]string{"tunnel_binary": giả})
	bắtĐầu := time.Now()
	if err := s.SetTunnelMode(portal.TunnelQuick); err != nil {
		t.Fatal(err)
	}
	if lâu := time.Since(bắtĐầu); lâu > 5*time.Second {
		t.Errorf("chờ %v dù cloudflared đã chết", lâu)
	}
	if st := s.Status(); st.TunnelUp || st.TunnelError == "" {
		t.Errorf("trang không nói đường hầm đã chết: %+v", st)
	}
}

// Đóng cổng trong lúc đổi chế độ thì đường hầm vừa dựng không có ai giữ: nó phải chết theo cổng.
func TestDongCongGiuaLucBatDuongHam(t *testing.T) {
	tệpPID := filepath.Join(t.TempDir(), "pid")
	giả := cloudflaredGiả(t, "echo $$ >> '"+tệpPID+"'\necho 'https://thu-nghiem.trycloudflare.com' >&2")
	s, _ := cổngĐườngHầm(t, map[string]string{"tunnel_binary": giả})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTunnelMode(portal.TunnelQuick); err == nil {
		t.Error("cổng đã đóng mà vẫn bật được đường hầm")
	}
	time.Sleep(200 * time.Millisecond)
	raw, _ := os.ReadFile(tệpPID)
	for _, x := range strings.Fields(string(raw)) {
		pid, _ := strconv.Atoi(x)
		if con, err := os.FindProcess(pid); err == nil && con.Signal(syscall.Signal(0)) == nil {
			_ = con.Kill()
			t.Errorf("cloudflared %d còn sống sau khi cổng đóng", pid)
		}
	}
}
