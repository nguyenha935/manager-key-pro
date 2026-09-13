package portal

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func TestMocSongTraHaiTramVaTrangNguoiDungTraNamLinhBa(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("đóng cơ sở dữ liệu: %v", err)
		}
	}()

	// Cổng 0 để hệ tự chọn số cổng còn trống.
	s, err := Start(db, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("dựng cổng người dùng: %v", err)
	}
	defer func() {
		if err := s.Close(); err != nil {
			t.Errorf("đóng cổng: %v", err)
		}
	}()

	base := "http://" + s.Addr()

	resp, err := http.Get(base + "/health")
	if err != nil {
		t.Fatalf("gọi mốc sống: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("mốc sống trả %d, muốn 200; quy trình triển khai chờ đúng con số này",
			resp.StatusCode)
	}
	body := readBody(t, resp)
	if body["status"] != "ok" {
		t.Fatalf("mốc sống báo trạng thái %v, muốn ok", body["status"])
	}

	resp, err = http.Get(base + "/")
	if err != nil {
		t.Fatalf("gọi trang người dùng: %v", err)
	}
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("trang người dùng trả %d, muốn 503", resp.StatusCode)
	}
	body = readBody(t, resp)
	if body["message"] == "" {
		t.Fatal("trả 503 mà không nói lý do")
	}
}

func TestTatCongLaLuaChonHopLe(t *testing.T) {
	s, err := Start(nil, "")
	if err != nil {
		t.Fatalf("địa chỉ rỗng phải là tắt cổng, không phải lỗi: %v", err)
	}
	if s != nil {
		t.Fatal("địa chỉ rỗng mà vẫn dựng cổng")
	}
	if err := s.Close(); err != nil {
		t.Fatalf("đóng cổng đã tắt: %v", err)
	}
	if s.Addr() != "" {
		t.Fatalf("cổng đã tắt trả địa chỉ %q", s.Addr())
	}
}

func readBody(t *testing.T, resp *http.Response) map[string]any {
	t.Helper()
	defer func() {
		if err := resp.Body.Close(); err != nil {
			t.Errorf("đóng thân trả lời: %v", err)
		}
	}()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("đọc thân trả lời: %v", err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("đọc JSON trả lời: %v", err)
	}
	return out
}
