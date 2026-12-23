package core

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/api"
)

// TestHanGiuNoiDungTrangLogNoiDungSoDangDung: con số trang Log hiện phải là con số
// request sắp tới bị xoá nội dung theo. Hai nơi giữ hai số mặc định thì bản cài mới
// hiện 24 giờ trong khi giữ 72, và lần lưu chế độ log đầu tiên cắt nó xuống thật.
func TestHanGiuNoiDungTrangLogNoiDungSoDangDung(t *testing.T) {
	h := newHarness(t)
	quảnTrị := &api.App{DB: h.db}
	chạy := func(id, muốn string) {
		t.Helper()
		h.admit(id, true, `{"messages":[]}`)
		var giờ string
		if err := h.db.SQL().QueryRow(`
			SELECT (b.purge_after - r.started_at) / 3600000
			  FROM request_bodies b JOIN requests r ON r.request_id = b.request_id
			 WHERE r.request_id = ?`, id).Scan(&giờ); err != nil {
			t.Fatal(err)
		}
		raw, err := quảnTrị.Dispatch("GET", "/logs", nil)
		if err != nil {
			t.Fatal(err)
		}
		var vỏ struct {
			Result struct {
				Body []byte `json:"Body"`
			} `json:"result"`
		}
		var trang struct {
			Giờ string `json:"full_retention_hours"`
		}
		if err := json.Unmarshal(raw, &vỏ); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(vỏ.Result.Body, &trang); err != nil {
			t.Fatalf("%v: %s", err, strings.TrimSpace(string(vỏ.Result.Body)))
		}
		if giờ != muốn || trang.Giờ != muốn {
			t.Errorf("%s: giữ %s giờ, trang nói %q, muốn %s", id, giờ, trang.Giờ, muốn)
		}
	}
	if err := SetSetting(h.db, "log_mode_global", "full"); err != nil {
		t.Fatal(err)
	}
	chạy("chua-dat", "72")
	if err := SetSetting(h.db, "full_log_retention_hours", "24"); err != nil {
		t.Fatal(err)
	}
	chạy("dat-24", "24")
}
