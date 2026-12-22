package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestThieuKhoaMaHoaNoiPhaiLamGi: người vừa cài xong chưa đặt encryption_key.
// Bản trước trả 500 "secret must be 32 bytes, got 0", không nói phải đặt gì và ở
// đâu.
func TestThieuKhoaMaHoaNoiPhaiLamGi(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	tao := []byte(`{"user_id":"u1","name":"moi","expires_at":-1,
		"attach":{"lines":[{"dimension":"token","total_amount":1000,"window_hours":24}]}}`)

	kiem := func(ca, path string, body []byte) {
		t.Helper()
		status, out := call(t, app, "POST", path, body)
		var loi struct{ Error, Code string }
		if err := json.Unmarshal(out, &loi); err != nil {
			t.Fatalf("%s: đọc lỗi: %v: %s", ca, err, out)
		}
		if status != http.StatusServiceUnavailable || loi.Code != "secret_fault" {
			t.Errorf("%s: trả %d %q, muốn 503 secret_fault: %s", ca, status, loi.Code, out)
		}
		if !strings.Contains(loi.Error, "encryption_key") {
			t.Errorf("%s: thông điệp không nhắc encryption_key: %s", ca, loi.Error)
		}
	}

	app.Secret = nil
	kiem("tạo key khi thiếu khoá", "/keys", tao)
	kiem("đổi chuỗi key khi thiếu khoá", "/keys/regenerate", []byte(`{"id":"k1"}`))

	app.Secret = bytes.Repeat([]byte{7}, 32)
	status, out := call(t, app, "POST", "/keys", tao)
	if status != http.StatusOK {
		t.Fatalf("có khoá mà tạo key trả %d: %s", status, out)
	}
	var moi struct {
		Key struct {
			ID string `json:"id"`
		} `json:"key"`
	}
	if err := json.Unmarshal(out, &moi); err != nil || moi.Key.ID == "" {
		t.Fatalf("đọc key vừa tạo: %v: %s", err, out)
	}
	app.Secret = bytes.Repeat([]byte{8}, 32)
	kiem("lộ lại key khi sai khoá", "/keys/reveal", []byte(`{"id":"`+moi.Key.ID+`"}`))
}
