package store

import (
	"fmt"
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

// HÀNG MANG SỐ KHAI GIẢ VẪN LÀ ỨNG VIÊN CỦA VÒNG CỨU.
//
// Đây là vế khiến 107 hàng thoát khỏi chỗ chúng đang chết: cột input_tokens của
// chúng KHÔNG bằng 0 (nó bằng 20), nên điều kiện ứng viên cũ đọc "hàng này đã có
// số, xong việc" và không đường nào quay lại.
func TestImplausibleRowIsStillARecoveryCandidate(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "cand.db"))
	seedKeyForLog(t, db, "k_cd", "u_cd")

	body := `{"choices":[{"finish_reason":"stop","message":{"content":"x"}}],` +
		`"usage":{"completion_tokens":5,"prompt_tokens":20,"total_tokens":25}}`
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, outcome, completed_at, response_body,
		 request_bytes, input_tokens, output_tokens, total_tokens, usage_source, created_at)
		VALUES ('req-fake', 'k_cd', 'standard', 'succeeded', 2, ?, 506312, 20, 5, 25, 'host', 1)`,
		body); errExec != nil {
		t.Fatalf("seed fake-usage row: %v", errExec)
	}
	// Hàng đối chứng: cùng hình dạng nhưng con số khai HỢP LÝ. Nó phải rời tập.
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, outcome, completed_at, response_body,
		 request_bytes, input_tokens, output_tokens, total_tokens, usage_source, created_at)
		VALUES ('req-real', 'k_cd', 'standard', 'succeeded', 2, ?, 506312, 126578, 5, 126583, 'host', 1)`,
		body); errExec != nil {
		t.Fatalf("seed real-usage row: %v", errExec)
	}

	candidates, errList := db.RequestLogs().RecoveryCandidates(0)
	if errList != nil {
		t.Fatalf("list candidates: %v", errList)
	}
	seen := map[string]bool{}
	for _, c := range candidates {
		seen[c.RequestID] = true
	}
	if !seen["req-fake"] {
		t.Error("hàng khai 20 token cho 506.312 byte KHÔNG còn là ứng viên — đúng 107" +
			" hàng đứng vĩnh viễn ở 2.140 token trên hệ thật")
	}
	if seen["req-real"] {
		t.Error("hàng khai con số HỢP LÝ vẫn bị xét lại — phép kiểm đang loại cả số đo thật")
	}
	if pending := db.RequestLogs().RecoveryPending(); pending != int64(len(candidates)) {
		t.Errorf("Pending %d ≠ số ứng viên %d — hai câu dùng chung một điều kiện mà"+
			" trả lời khác nhau", pending, len(candidates))
	}
}

// TỈ LỆ BYTE/TOKEN PHẢI ĐO ĐƯỢC CHO CẢ NHÀ CUNG CẤP KHÔNG BAO GIỜ KHAI TOKEN.
//
// Đây là chỗ "bộ đếm hụt" trên hệ thật 2026-09-02: openai-compatible-hermesgate có
// 503 hàng tự đếm và 0 mẫu hiệu chuẩn của chính nó — vì hiệu chuẩn chỉ đọc hàng
// usage_source='host', mà nhà cung cấp này không bao giờ khai token. Cả 503 hàng
// chia cho hằng số 4, trong khi trung vị đo được của claude-opus-5 là 2,642: đếm
// thiếu 34% lượng token, một chiều, mỗi request.
//
// Tokenizer thuộc MODEL, không thuộc cổng trung chuyển — nên bậc dự phòng theo model
// là số ĐO ĐƯỢC, không phải phỏng đoán.
func TestCalibrationFallsBackToModelForProvidersWithNoSamples(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "ratio.db"))
	seedKeyForLog(t, db, "k_rt", "u_rt")

	// 25 hàng host của MỘT provider khác, cùng model, tỉ lệ 2,5 byte/token.
	for i := 0; i < 25; i++ {
		if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
			(request_id, key_id, mode, outcome, provider, model_served,
			 request_bytes, input_tokens, output_tokens, total_tokens, usage_source, created_at)
			VALUES (?, 'k_rt', 'standard', 'succeeded', 'kiro', 'claude-opus-5',
			        12500, 5000, 100, 5100, 'host', 1)`,
			fmt.Sprintf("req-cal-%d", i)); errExec != nil {
			t.Fatalf("seed sample %d: %v", i, errExec)
		}
	}
	if _, errCal := db.CalibrateBytesPerToken(); errCal != nil {
		t.Fatalf("calibrate: %v", errCal)
	}

	// Nhà cung cấp CÓ mẫu: dùng tỉ lệ của chính nó.
	if got := db.BytesPerTokenFor("kiro", "claude-opus-5"); got < 2.4 || got > 2.6 {
		t.Errorf("kiro = %.3f, muốn ~2,5 (tỉ lệ đo từ chính nó)", got)
	}
	// Nhà cung cấp KHÔNG có mẫu, cùng model: phải lấy tỉ lệ của model, KHÔNG rơi về 4.
	got := db.BytesPerTokenFor("openai-compatible-hermesgate", "claude-opus-5")
	if got == bytesPerTokenDefault {
		t.Errorf("hermesgate rơi về hằng số %.1f dù model claude-opus-5 có 25 mẫu đo"+
			" được — đúng 503 hàng đếm thiếu 34%% trên hệ thật", bytesPerTokenDefault)
	}
	if got < 2.4 || got > 2.6 {
		t.Errorf("hermesgate = %.3f, muốn ~2,5 (trung vị của model)", got)
	}
	// Không nguồn nào đo được: hằng số 4, không bịa.
	if got := db.BytesPerTokenFor("provider-la", "model-la"); got != bytesPerTokenDefault {
		t.Errorf("không mẫu nào mà trả %.3f, muốn %.1f", got, bytesPerTokenDefault)
	}
}

// Nhóm KHAI GIẢ không được vào tập hiệu chuẩn: 107 hàng hermesgate có tỉ lệ
// 87–25.315, và một trung vị nhiễm bởi chúng sẽ đếm thiếu hàng nghìn lần.
func TestCalibrationIgnoresImplausibleSamples(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "ratio2.db"))
	seedKeyForLog(t, db, "k_rt2", "u_rt2")

	for i := 0; i < 30; i++ {
		if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
			(request_id, key_id, mode, outcome, provider, model_served,
			 request_bytes, input_tokens, output_tokens, total_tokens, usage_source, created_at)
			VALUES (?, 'k_rt2', 'standard', 'succeeded', 'openai-compatible-hermesgate',
			        'claude-opus-5', 506312, 20, 5, 25, 'host', 1)`,
			fmt.Sprintf("req-bad-%d", i)); errExec != nil {
			t.Fatalf("seed bad sample %d: %v", i, errExec)
		}
	}
	if _, errCal := db.CalibrateBytesPerToken(); errCal != nil {
		t.Fatalf("calibrate: %v", errCal)
	}
	if got := db.BytesPerTokenFor("openai-compatible-hermesgate", "claude-opus-5"); got != bytesPerTokenDefault {
		t.Errorf("ti le = %.3f - tap mau da bi nhiem boi chinh nhom khai gia", got)
	}
}
