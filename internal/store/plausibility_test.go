package store

import (
	"path/filepath"
	"testing"
)

// KIỂM CHÉO: MỘT CON SỐ TOKEN VÀO PHẢI TƯƠNG XỨNG ĐỘ DÀI REQUEST.
//
// Hình dạng đo trên hệ thật 2026-09-02, và là hình dạng mọi test dưới đây dựng
// lại: 107 hàng qua openai-compatible-hermesgate khai đúng một khung usage cố
// định {"prompt_tokens":20,"completion_tokens":5} cho request 457.000–506.312
// byte. Không nguồn nào trong hệ tự phát hiện được, vì cả ba đường (host, thân
// phản hồi, và cột đã ghi) đều mang CÙNG con số đó.

// Ngưỡng phải loại đúng nhóm giả và tha đúng nhóm thật. Cả sáu mốc dưới đây là số
// ĐO ĐƯỢC trên bảng, không phải số minh hoạ.
func TestPlausibilityThresholdMatchesMeasuredRange(t *testing.T) {
	cases := []struct {
		name       string
		bytes, tok int64
		want       bool
	}{
		{"codex 0,33 byte/token", 101, 303, true},
		{"tabitoken 2,49", 249000, 100000, true},
		{"kiro 3,84", 384000, 100000, true},
		{"claude 4,40 — cao nhất của họ Anthropic", 440080, 100000, true},
		{"pix4k 5,31 — cao nhất toàn bảng ở nhóm thật", 616972, 116242, true},
		{"hermesgate 87,2 — thấp nhất của nhóm giả", 872000, 10000, false},
		{"hermesgate 25.315 — hàng 83558", 506312, 20, false},
	}
	for _, c := range cases {
		if got := InputTokensPlausible(c.bytes, c.tok); got != c.want {
			t.Errorf("%s: %d byte / %d token → %v, muốn %v",
				c.name, c.bytes, c.tok, got, c.want)
		}
	}
}

// KHÔNG CÓ THƯỚC thì không kết luận. Hàng cũ sinh trước cột request_bytes phải
// được TIN, không bị loại: phép kiểm này loại con số bị bằng chứng phủ nhận, chứ
// không loại con số chưa kiểm được.
func TestPlausibilityWithoutRulerTrustsTheNumber(t *testing.T) {
	if !InputTokensPlausible(0, 20) {
		t.Error("không có request_bytes mà đã loại con số khai — 402 hàng cũ trên hệ" +
			" thật không có cột này, loại chúng là xoá số liệu đang đúng")
	}
	if !InputTokensPlausible(500000, 0) {
		t.Error("token = 0 không phải một lời khai để thẩm tra")
	}
}

// Bản SQL và bản Go phải nói CÙNG một chuyện. Chúng được sinh từ cùng một hằng số,
// nhưng test này là chỗ chứng minh — luật ở hai chỗ mà lệch nhau thì cửa gác của
// vòng cứu nói "xong" trong khi bản Go nói "số này giả".
func TestPlausibilitySQLAgreesWithGo(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "plaus.db"))
	seedKeyForLog(t, db, "k_pl", "u_pl")

	cases := []struct{ bytes, in, out int64 }{
		{101, 303, 13},        // codex 0,33
		{616972, 116242, 500}, // pix4k 5,31
		{506312, 20, 5},       // hermesgate — giả
		{0, 20, 5},            // không thước
		{500000, 0, 0},        // không lời khai
	}
	for i, c := range cases {
		reqID := "req-plaus-" + string(rune('a'+i))
		if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
			(request_id, key_id, mode, outcome, request_bytes, output_tokens, total_tokens, created_at)
			VALUES (?, 'k_pl', 'standard', 'succeeded', ?, ?, ?, 1)`,
			reqID, c.bytes, c.out, c.in+c.out); errExec != nil {
			t.Fatalf("seed %s: %v", reqID, errExec)
		}
		var flagged int
		if errRow := db.SQL().QueryRow(`SELECT CASE WHEN `+implausibleInputSQL()+`
			THEN 1 ELSE 0 END FROM request_logs WHERE request_id = ?`, reqID).
			Scan(&flagged); errRow != nil {
			t.Fatalf("read %s: %v", reqID, errRow)
		}
		wantFlagged := 0
		if !InputTokensPlausible(c.bytes, c.in) {
			wantFlagged = 1
		}
		if flagged != wantFlagged {
			t.Errorf("%d byte / %d token: SQL nói %d, Go nói %d — một luật, hai câu trả lời",
				c.bytes, c.in, flagged, wantFlagged)
		}
	}
}
