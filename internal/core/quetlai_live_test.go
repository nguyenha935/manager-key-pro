package core

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/live"
)

// TestQuetLaiDanhMucLamTuoiCaLive canh lỗi đo ngày 2026-12-07: nút quét lại
// danh mục của trang quản trị (POST /cpa/sync, cũng là lượt chạy sau khi đổi
// đường dẫn config.yaml) làm tươi Embeddings và Rerank nhưng quên Gemini Live.
// Thêm một khoá Gemini có model Live vào config.yaml rồi bấm quét lại thì tab
// Live vẫn đứng nguyên tới lượt khởi động sau.
func TestQuetLaiDanhMucLamTuoiCaLive(t *testing.T) {
	h := newHarness(t)
	cfg := viếtConfigLive(t, liveKhối{key: "khoa-thu", base: "http://127.0.0.1:9", priority: 1})
	h.app.Live = live.New(h.db, h.engine, func() string { return cfg })
	t.Cleanup(h.app.Live.Close)
	AttachManagement(h.app)

	đếm := func() int {
		var n int
		if err := h.db.SQL().QueryRow(`SELECT COUNT(*) FROM extra_targets
			WHERE kind = ? AND upstream = ?`, "live", "gemini-3.8-live").Scan(&n); err != nil {
			t.Fatalf("đếm hàng Live: %v", err)
		}
		return n
	}
	if n := đếm(); n != 0 {
		t.Fatalf("trước khi quét đã có %d hàng Live", n)
	}

	raw, err := h.app.Mgmt.Handle(mustJSON(t, map[string]any{"Method": "POST", "Path": "/cpa/sync"}))
	if err != nil {
		t.Fatalf("điều phối /cpa/sync: %v", err)
	}
	var env struct {
		OK bool `json:"ok"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("/cpa/sync trả %s (%v)", raw, err)
	}
	// Lượt quét chạy nền như Embeddings và Rerank.
	for hạn := time.Now().Add(5 * time.Second); time.Now().Before(hạn); time.Sleep(20 * time.Millisecond) {
		if đếm() > 0 {
			return
		}
	}
	t.Fatal("bấm quét lại danh mục mà model Live của config.yaml không vào bảng hàng Live")
}
