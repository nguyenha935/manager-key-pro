package request

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Ghép theo mã request gốc máy chủ v7.3.17 gửi kèm bản ghi.

func đặtMãGốc(t *testing.T, db *store.DB, requestID, trace string) {
	t.Helper()
	if _, err := db.SQL().Exec(
		`UPDATE requests SET trace_id = ? WHERE request_id = ?`, trace, requestID); err != nil {
		t.Fatalf("đặt mã gốc cho %s: %v", requestID, err)
	}
}

func gửiBảnGhiMãGốc(t *testing.T, e *Engine, trace string, batDau int64) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"Provider": "claude", "Model": "claude-opus-5", "APIKey": "khoa-1",
		"AuthID": "cre-1", "ExecutorType": "ClaudeExecutor",
		"RequestedAt":   time.UnixMilli(batDau).UTC().Format(time.RFC3339Nano),
		"Latency":       int64(4_000) * 1_000_000,
		"TraceID":       trace,
		"ResponseModel": "claude-opus-5-20260901",
		"Detail":        map[string]any{"InputTokens": 1000, "OutputTokens": 200, "TotalTokens": 1200},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Usage(raw); err != nil {
		t.Fatalf("bản ghi mức dùng: %v", err)
	}
}

// TestMaGocTachHaiRequestSongSong: hai request cùng key, cùng credential, cùng
// mở trong cửa sổ. Các manh mối cũ để mồ côi vì mơ hồ; mã gốc chỉ đúng một.
func TestMaGocTachHaiRequestSongSong(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequest(t, db, "req-mot", "khoa-1", "cre-1", 1_000_000)
	dựngRequest(t, db, "req-hai", "khoa-1", "cre-1", 1_000_300)
	đặtMãGốc(t, db, "req-mot", "aaaa1111")
	đặtMãGốc(t, db, "req-hai", "bbbb2222")

	gửiBảnGhiMãGốc(t, e, "bbbb2222", 1_000_700)

	b := bằngChứngCủaLượt(t, db, lượtGầnNhất(t, db))
	if b.request != "req-hai" || b.cách != matchTraceID || b.ứngViên != 1 {
		t.Fatalf("bằng chứng %+v: muốn req-hai bằng %s với một ứng viên", b, matchTraceID)
	}
	var trace, model string
	if err := db.SQL().QueryRow(`SELECT trace_id, response_model FROM attempt_traces WHERE attempt_id = ?`,
		lượtGầnNhất(t, db)).Scan(&trace, &model); err != nil {
		t.Fatalf("không lưu mã gốc của lượt: %v", err)
	}
	if trace != "bbbb2222" || model != "claude-opus-5-20260901" {
		t.Fatalf("lưu mã %q, model nhà cung cấp khai %q", trace, model)
	}
}

// TestMaGocLaThiMoCoiKhongDoan: bản ghi mang mã gốc không hàng nào có. Một
// request cùng credential đang mở trong cửa sổ, và đường đoán cũ sẽ nhận nó.
func TestMaGocLaThiMoCoiKhongDoan(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db}
	dựngRequest(t, db, "req-mot", "khoa-1", "cre-1", 1_000_000)
	đặtMãGốc(t, db, "req-mot", "aaaa1111")

	gửiBảnGhiMãGốc(t, e, "cccc3333", 1_000_700)
	id := lượtGầnNhất(t, db)

	b := bằngChứngCủaLượt(t, db, id)
	if b.request != "" || b.lýDo != orphanUnknownTrace {
		t.Fatalf("bằng chứng %+v: muốn mồ côi vì mã gốc lạ", b)
	}
	// Lúc chốt cũng không được nhận nó bằng mốc kết thúc.
	e.claimOrphanAttempt("req-mot", "khoa-1", "cre-1", 1_004_700)
	if chủ, _ := chủCủaLượt(t, db, id); chủ != "" {
		t.Fatalf("lượt mang mã gốc lạ bị nhận về %q bằng mốc kết thúc", chủ)
	}
}

// TestMaGocTrungGiuaHaiDoiTienTrinh: máy chủ v7.3.17 đếm mã lại từ đầu mỗi lần
// khởi động, nên một hàng của đời trước mang đúng mã và đúng key của request
// đang chạy. Chỉ hàng của đời hiện tại được nhận.
func TestMaGocTrungGiuaHaiDoiTienTrinh(t *testing.T) {
	db := newRatioDB(t)
	e := &Engine{DB: db, Epoch: 1_000_000}
	dựngRequest(t, db, "req-doi-truoc", "khoa-1", "cre-1", 900_000)
	dựngRequest(t, db, "req-doi-nay", "khoa-1", "cre-1", 1_000_300)
	đặtMãGốc(t, db, "req-doi-truoc", "0000005f")
	đặtMãGốc(t, db, "req-doi-nay", "0000005f")

	gửiBảnGhiMãGốc(t, e, "0000005f", 1_000_700)

	b := bằngChứngCủaLượt(t, db, lượtGầnNhất(t, db))
	if b.request != "req-doi-nay" || b.cách != matchTraceID {
		t.Fatalf("bằng chứng %+v: muốn req-doi-nay bằng %s", b, matchTraceID)
	}
}
