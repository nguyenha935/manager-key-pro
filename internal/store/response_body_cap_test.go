package store

import (
	"strings"
	"testing"
)

// TestAppendResponseBodyKeepsTail khoá lỗi HIGH đo được trên DB thật 2026-08-30:
// trần thân phản hồi giữ ĐẦU và bỏ ĐUÔI, mà với SSE kiểu OpenAI khối "usage"
// nằm ở frame CUỐI — nên đúng thứ duy nhất vòng cứu token cần thì bị cắt.
//
// Số đo: 144 hàng chạm trần 65.536 byte sau Q58; hàng 52381 (241 frame suy luận,
// 239 giây) và 52305 không còn "completion_tokens" nên token ra ghi 0 vĩnh viễn,
// trong khi hàng 50957 chỉ 819 byte — không chạm trần — cứu được đủ token.
//
// Test này CỐ Ý dựng lại đúng hình dạng đó: rất nhiều frame nội dung rồi frame
// usage ở cuối. Bản giữ-đầu-bỏ-đuôi làm nó đỏ.
func TestAppendResponseBodyKeepsTail(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-tail", "key-tail")

	// Đẩy quá trần bằng nhiều frame nội dung, giống stream dài thật.
	filler := `{"choices":[{"delta":{"content":"` + strings.Repeat("x", 900) + `"}}]}`
	for written := 0; written < responseBodyHead+responseBodyTail+8*1024; written += len(filler) + 1 {
		if errAppend := db.RequestLogs().AppendResponseBody("req-tail", filler, 0); errAppend != nil {
			t.Fatalf("append filler: %v", errAppend)
		}
	}
	// Frame CUỐI mang usage — đây là thứ phải sống sót.
	const usageFrame = `{"choices":[{"delta":{}}],"usage":{"prompt_tokens":180568,"completion_tokens":4213,"total_tokens":184781}}`
	if errAppend := db.RequestLogs().AppendResponseBody("req-tail", usageFrame, 0); errAppend != nil {
		t.Fatalf("append usage frame: %v", errAppend)
	}

	var body string
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(response_body,'') FROM request_logs WHERE request_id = 'req-tail'`).
		Scan(&body); errRow != nil {
		t.Fatalf("read body: %v", errRow)
	}

	if !strings.Contains(body, usageFrame) {
		t.Fatalf("frame usage cuoi bi cat: than %d byte, khong con completion_tokens", len(body))
	}
	if !strings.Contains(body, "thân bị cắt giữa") {
		t.Errorf("thieu dau cat giua: admin khong biet than da bi cat")
	}
	// Trần vẫn phải giữ: cắt giữa chứ không phải bỏ trần.
	if maxLen := responseBodyHead + responseBodyTail + 200; len(body) > maxLen {
		t.Errorf("than vuot tran: %d byte > %d", len(body), maxLen)
	}
	// Đầu vẫn còn để chẩn đoán.
	if !strings.HasPrefix(body, `{"choices":[{"delta":{"content":"xxx`) {
		t.Errorf("mat phan dau, khong con gi de chan doan: %.60q", body)
	}
}

// TestAppendResponseBodyShortStaysWhole: thân chưa chạm trần thì không được chèn
// dấu cắt nào — hàng ngắn phải nguyên vẹn từng byte, vì đó là dạng cứu token
// thành công (hàng 50957 trên DB thật).
func TestAppendResponseBodyShortStaysWhole(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-short", "key-tail")

	frames := []string{
		`{"choices":[{"delta":{"content":"chao"}}]}`,
		`{"choices":[{"delta":{}}],"usage":{"prompt_tokens":288413,"completion_tokens":5}}`,
	}
	for _, frame := range frames {
		if errAppend := db.RequestLogs().AppendResponseBody("req-short", frame, 0); errAppend != nil {
			t.Fatalf("append: %v", errAppend)
		}
	}

	var body string
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(response_body,'') FROM request_logs WHERE request_id = 'req-short'`).
		Scan(&body); errRow != nil {
		t.Fatalf("read body: %v", errRow)
	}
	if want := strings.Join(frames, "\n"); body != want {
		t.Errorf("than ngan bi doi:\n got %q\nwant %q", body, want)
	}
}
