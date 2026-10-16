package request

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Lời từ chối không mang mã HTTP vẫn phải chặn bằng 403, ở cả hai lối ra của
// cổng nhận: câu trả lời cho máy chủ và câu trả lời cho đường plugin tự phục
// vụ. Mã 0 hay 200 ở đây là một lần từ chối mà người gọi đọc thành thành công.
func TestLoiTuChoiKhongMaHTTPThanh403(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	defer func() { _ = db.Close() }()
	e := &Engine{DB: db}
	kq := e.refuseOpened(&flow{RequestID: "r403"}, Decision{Code: "key_disabled", Message: "tắt"})
	if kq.refused == nil || kq.refused.HTTPStatus != 403 {
		t.Fatalf("lời từ chối: %+v", kq.refused)
	}
	raw, err := terminate(kq.refused.HTTPStatus, string(kq.refused.Code), kq.refused.Message, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Terminate  bool
		StatusCode int
	}
	if err := json.Unmarshal(raw, &out); err != nil || !out.Terminate || out.StatusCode != 403 {
		t.Errorf("câu trả lời cho máy chủ: %s", raw)
	}
}
