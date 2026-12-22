package portal_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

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
	giả := filepath.Join(t.TempDir(), "cloudflared")
	if err := os.WriteFile(giả, []byte("#!/bin/sh\necho 'https://thu-nghiem.trycloudflare.com' >&2\nexec sleep 60\n"), 0o700); err != nil {
		t.Fatal(err)
	}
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
