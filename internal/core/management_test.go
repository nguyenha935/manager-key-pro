package core

import (
	"encoding/json"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/api"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestChuoiTruyVanPhaiDenDuocBangTuyen canh một lỗi đã lọt vào bản triển khai
// đầu tiên và được bắt trước khi có ai dùng tới.
//
// Máy chủ gửi chuỗi truy vấn ở một TRƯỜNG RIÊNG, không nhét vào đường dẫn. Lớp
// nối dây ban đầu chỉ đọc phương thức, đường dẫn và thân, nên mọi tuyến mang mã
// định danh trên chuỗi truy vấn đều mất tham số: lộ key, sổ cái của một người
// dùng, chuỗi lượt gọi của một request đều trả về "thiếu id".
func TestChuoiTruyVanPhaiDenDuocBangTuyen(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/mkp.db")
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("đóng cơ sở dữ liệu: %v", err)
		}
	})

	m := management{app: &api.App{DB: db, StartedAt: store.Now(), InFlight: func() int { return 0 }}}
	payload, err := json.Marshal(map[string]any{
		"Method": "GET",
		"Path":   "/logs",
		"Query":  map[string][]string{"limit": {"5"}, "key_id": {"k_thu"}},
	})
	if err != nil {
		t.Fatalf("mã hoá thân gọi: %v", err)
	}

	raw, err := m.Handle(payload)
	if err != nil {
		t.Fatalf("điều phối: %v", err)
	}
	var env struct {
		OK    bool `json:"ok"`
		Error *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("đọc envelope: %v", err)
	}
	if !env.OK {
		t.Fatalf("tuyến trả lỗi %+v; chuỗi truy vấn có lẽ đã mất trên đường", env.Error)
	}
}

// TestDuongDanKhongCoChuoiTruyVanVanChay canh nhánh còn lại.
func TestDuongDanKhongCoChuoiTruyVanVanChay(t *testing.T) {
	db, err := store.Open(t.TempDir() + "/mkp.db")
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("đóng cơ sở dữ liệu: %v", err)
		}
	})

	m := management{app: &api.App{DB: db, StartedAt: store.Now(), InFlight: func() int { return 0 }}}
	payload, err := json.Marshal(map[string]any{"Method": "GET", "Path": "/health"})
	if err != nil {
		t.Fatalf("mã hoá thân gọi: %v", err)
	}
	raw, err := m.Handle(payload)
	if err != nil {
		t.Fatalf("điều phối: %v", err)
	}
	var env struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("đọc envelope: %v", err)
	}
	if !env.OK {
		t.Fatal("tuyến tình trạng trả lỗi")
	}
}
