package plugin

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func seedFullModeLog(t *testing.T, db *store.DB, keyID, userID, reqID string) {
	t.Helper()
	seedUserAndKey(t, db, keyID, userID)
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, outcome, created_at)
		VALUES (?, ?, 'full', 'in_flight', ?)`, reqID, keyID, store.Now()); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}
}

// Chế độ full phải ghi được cả OUT, không chỉ IN. Phản hồi không-stream đi qua
// response.intercept_after với Body là toàn bộ JSON upstream.
func TestResponseAfterCapturesBody(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	const reqID = "req-resp-full"
	seedFullModeLog(t, db, "k_rf", "u_rf", reqID)

	inner, _ := json.Marshal(map[string]string{"id": "msg_1", "output_text": "xin chào"})
	payload, _ := json.Marshal(map[string]any{"RequestID": reqID, "Body": []byte(inner)})
	if _, errHandle := handleResponseAfter(payload); errHandle != nil {
		t.Fatalf("handleResponseAfter: %v", errHandle)
	}
	var body string
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(response_body,'') FROM request_logs WHERE request_id = ?`, reqID).Scan(&body); errRow != nil {
		t.Fatalf("read body: %v", errRow)
	}
	if !strings.Contains(body, "msg_1") {
		t.Fatalf("nội dung trả về không được ghi: %q", body)
	}
}

// Luồng SSE: mỗi payload chunk một lần gọi; ghép theo thứ tự tới, có trần byte.
func TestStreamChunksReassemble(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	const reqID = "req-sse"
	seedFullModeLog(t, db, "k_sse", "u_sse", reqID)

	// Header-init: ChunkIndex âm, không payload — phải bị bỏ qua chứ không tạo hàng rỗng.
	initPayload := []byte(`{"RequestID":"` + reqID + `","ChunkIndex":-1}`)
	if _, errHandle := handleStreamChunk(initPayload); errHandle != nil {
		t.Fatalf("header-init: %v", errHandle)
	}
	for i, text := range []string{"xin", " chào"} {
		frame := "event: content_block_delta\ndata: " +
			string(jsonMarshalForTest(t, map[string]any{"delta": map[string]string{"text": text}}))
		payload, _ := json.Marshal(map[string]any{
			"RequestID": reqID, "ChunkIndex": i, "Body": []byte(frame),
		})
		if _, errHandle := handleStreamChunk(payload); errHandle != nil {
			t.Fatalf("chunk %d: %v", i, errHandle)
		}
	}
	var body string
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(response_body,'') FROM request_logs WHERE request_id = ?`, reqID).Scan(&body); errRow != nil {
		t.Fatalf("read body: %v", errRow)
	}
	if !strings.Contains(body, "xin") || !strings.Contains(body, "chào") {
		t.Fatalf("mất chunk khi ghép: %q", body)
	}
	// Mỗi frame có 1 dòng mới nội bộ, cộng 1 dòng mới giữa hai chunk.
	if strings.Count(body, "\n") != 3 {
		t.Fatalf("ghép sai: %q", body)
	}
}

// Chuỗi dài hơn trần phải bị cắt từ đầu chuỗi, không lỗi và không phình vô hạn.
func TestStreamChunkCapHolds(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	const reqID = "req-cap"
	seedFullModeLog(t, db, "k_cap", "u_cap", reqID)
	big := strings.Repeat("x", 90*1024)
	payload, _ := json.Marshal(map[string]any{
		"RequestID": reqID, "ChunkIndex": 0, "Body": []byte(big),
	})
	if _, errHandle := handleStreamChunk(payload); errHandle != nil {
		t.Fatalf("chunk lớn: %v", errHandle)
	}
	var n int
	if errRow := db.SQL().QueryRow(
		`SELECT LENGTH(COALESCE(response_body,'')) FROM request_logs WHERE request_id = ?`, reqID).Scan(&n); errRow != nil {
		t.Fatalf("read length: %v", errRow)
	}
	if n > 80*1024 {
		t.Fatalf("body vượt trần: %d bytes", n)
	}
}

func jsonMarshalForTest(t *testing.T, v any) []byte {
	t.Helper()
	raw, errMarshal := json.Marshal(v)
	if errMarshal != nil {
		t.Fatalf("marshal: %v", errMarshal)
	}
	return raw
}
