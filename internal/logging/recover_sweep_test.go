package logging

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func sweepTestDB(t *testing.T) *store.DB {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "sweep.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	t.Cleanup(func() {
		if errClose := db.Close(); errClose != nil {
			t.Errorf("close db: %v", errClose)
		}
	})
	return db
}

// seedSweepRow dựng một hàng log đã đóng.
func seedSweepRow(t *testing.T, db *store.DB, requestID string, completedAt, reqBytes int64,
	provider, errorType, body string) {
	t.Helper()
	now := store.Now()
	if _, errExec := db.SQL().Exec(`
		INSERT INTO request_logs (request_id, key_id, mode, created_at, completed_at,
			outcome, error_type, response_body, request_bytes, provider)
		VALUES (?, 'key-sw', 'standard', ?, ?, 'succeeded', ?, ?, ?, ?)`,
		requestID, now, completedAt, errorTypeOrNil(errorType), body,
		reqBytes, provider); errExec != nil {
		t.Fatalf("seed %s: %v", requestID, errExec)
	}
}

// errorTypeOrNil giữ cột error_type NULL khi rỗng, đúng như Finalize ghi.
func errorTypeOrNil(errorType string) any {
	if errorType == "" {
		return nil
	}
	return errorType
}

func tokensOf(t *testing.T, db *store.DB, requestID string) (in, out int64, src string) {
	t.Helper()
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(recovered_input_tokens,0), COALESCE(output_tokens,0),
		       COALESCE(usage_source,'')
		  FROM request_logs WHERE request_id = ?`, requestID).Scan(&in, &out, &src); errRow != nil {
		t.Fatalf("read %s: %v", requestID, errRow)
	}
	return in, out, src
}

// HAI NHÁNH, HẾT: thân khai usage thì dùng luôn; không khai thì tự đếm.
func TestSweepUsesBodyWhenPresentAndCountsWhenNot(t *testing.T) {
	db := sweepTestDB(t)
	now := store.Now()

	// Nhánh 1: upstream CÓ gửi token trong khung cuối.
	seedSweepRow(t, db, "req-body", now, 400000, "hermesgate", "",
		`{"choices":[{"delta":{"content":"xin chao"}}]}
{"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":104324,"completion_tokens":1416}}`)

	// Nhánh 2: upstream KHÔNG gửi token — thân đầy tool_calls, không khung usage.
	// Đây đúng hình dạng credential hermesgate đo trên hệ thật 2026-09-01.
	seedSweepRow(t, db, "req-count", now, 746062, "hermesgate", "",
		`{"choices":[{"delta":{"tool_calls":[{"function":{"name":"exec","arguments":"{\"cmd\":\"ls\"}"}}]}}]}
{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`)

	if _, seen, _ := RecoverBatch(db); seen != 2 {
		t.Fatalf("xét %d hàng, muốn 2", seen)
	}

	inBody, outBody, srcBody := tokensOf(t, db, "req-body")
	if inBody != 104324 || outBody != 1416 {
		t.Errorf("nhánh 1: %d vào / %d ra, muốn 104324/1416 — thân đã khai mà không dùng",
			inBody, outBody)
	}
	if srcBody != "body" {
		t.Errorf("nhánh 1: nguồn %q, muốn 'body'", srcBody)
	}

	inCount, _, srcCount := tokensOf(t, db, "req-count")
	if inCount <= 0 {
		t.Errorf("nhánh 2: token vào = %d — upstream không gửi mà cũng không tự đếm,"+
			" cột In hiện 0 vĩnh viễn", inCount)
	}
	if srcCount != "estimated" {
		t.Errorf("nhánh 2: nguồn %q, muốn 'estimated' — số suy ra phải có nhãn", srcCount)
	}
	// Tỉ lệ mặc định 4: 746.062/4 = 186.515. Tuyệt đối không được là 8.195 (độ dài
	// của CÁI TRẦN 32KB, con số mà cả 164 hàng trên hệ thật cùng mang).
	if inCount == 8195 {
		t.Errorf("nhánh 2 ra đúng 8.195 — đang đo trần 32KB, không đo prompt")
	}
	if want := int64(746062 / 4); inCount != want {
		t.Errorf("nhánh 2: %d, muốn %d", inCount, want)
	}
}

// KHÔNG CON TRỎ: hàng bỏ qua một vòng thì vòng sau VẪN xét lại.
//
// Đây là lỗi đã đo trên hệ thật 2026-09-01: 12 hàng succeeded, thân đã đóng,
// request_bytes 656.527–756.997, token hiện 0 và chấm đỏ — vì con trỏ (81815) đã đi
// qua chúng trong lúc một luật khác đang hoãn việc kết luận. Con trỏ đi một chiều
// nên không ai quay lại.
func TestRowSkippedOnceIsStillReconsidered(t *testing.T) {
	db := sweepTestDB(t)
	now := store.Now()

	// Vòng 1: hàng CHƯA đóng (completed_at = 0) nên không phải ứng viên.
	seedSweepRow(t, db, "req-late", 0, 700000, "hermesgate", "",
		`{"choices":[{"delta":{"content":"dang chay"}}]}`)
	if _, seen, _ := RecoverBatch(db); seen != 0 {
		t.Fatalf("hàng chưa đóng đã bị xét (%d) — thân còn đang dài ra", seen)
	}
	if in, _, _ := tokensOf(t, db, "req-late"); in != 0 {
		t.Fatalf("hàng chưa đóng đã bị ghi token: %d", in)
	}

	// Hàng đóng lại. KHÔNG có con trỏ nào phải đặt lại, không epoch nào phải tăng.
	if _, errClose := db.SQL().Exec(`
		UPDATE request_logs SET completed_at = ?,
			response_body = response_body || char(10) ||
			'{"choices":[{"delta":{},"finish_reason":"stop"}]}'
		 WHERE request_id = 'req-late'`, now); errClose != nil {
		t.Fatalf("close row: %v", errClose)
	}

	// Vòng 2: phải xét lại và đếm được.
	if _, seen, _ := RecoverBatch(db); seen != 1 {
		t.Fatalf("vòng sau xét %d hàng, muốn 1 — hàng bị bước qua vĩnh viễn", seen)
	}
	in, _, src := tokensOf(t, db, "req-late")
	if in <= 0 {
		t.Errorf("token vào = %d sau khi hàng đã đóng — đúng 12 hàng chết trên hệ thật", in)
	}
	if src != "estimated" {
		t.Errorf("nguồn %q, muốn 'estimated'", src)
	}
}

// error_type CỦA HÀNG KHÔNG ĐƯỢC CHẶN VIỆC ĐẾM.
//
// Vòng gán nhãn từng ghi mã lỗi của LƯỢT fallback lên HÀNG request đã phục vụ xong,
// nên 10/12 hàng chết là outcome 'succeeded' mà error_type 'upstream'. Luật "upstream
// lỗi thì miễn phí" đúng, nhưng phải đọc bằng chứng NỘI DUNG trên thân, không đọc
// một cột mà chính hệ này ghi rác.
func TestUpstreamErrorTypeDoesNotBlockCounting(t *testing.T) {
	db := sweepTestDB(t)
	now := store.Now()

	// Hàng đã phục vụ (thân có nội dung) mà vẫn đeo error_type='upstream'.
	seedSweepRow(t, db, "req-served", now, 746062, "hermesgate", "upstream",
		`{"choices":[{"delta":{"content":"da tra loi xong"}}]}
{"choices":[{"delta":{},"finish_reason":"stop"}]}`)

	// Hàng THẬT SỰ chưa phục vụ gì: thân không có nội dung nào. Đây mới là nhóm
	// "upstream lỗi thì miễn phí" — không được đếm.
	seedSweepRow(t, db, "req-empty", now, 500000, "hermesgate", "upstream",
		`{"type":"error","error":{"message":"upstream failing"}}`)

	if _, seen, _ := RecoverBatch(db); seen != 2 {
		t.Fatalf("xét %d hàng, muốn 2", seen)
	}
	if in, _, _ := tokensOf(t, db, "req-served"); in <= 0 {
		t.Errorf("hàng ĐÃ phục vụ bị loại khỏi đường đếm vì error_type='upstream' —"+
			" đúng 10/12 hàng chết trên hệ thật (token vào = %d)", in)
	}
	if in, _, _ := tokensOf(t, db, "req-empty"); in != 0 {
		t.Errorf("hàng CHƯA phục vụ gì mà vẫn đếm %d token — tính tiền một việc"+
			" chưa xảy ra", in)
	}
}

// Thân nhập nhằng (khung của nhiều lượt) thì KHÔNG đoán, và cũng không tự đếm đè:
// số của lượt khác không thuộc hàng này, mà tự đếm cho một hàng có thân của nhiều
// lượt cũng là đếm sai.
func TestAmbiguousBodyIsNotGuessed(t *testing.T) {
	db := sweepTestDB(t)
	now := store.Now()
	seedSweepRow(t, db, "req-amb", now, 400000, "hermesgate", "",
		`{"usage":{"prompt_tokens":1000,"completion_tokens":10}}
{"choices":[{"delta":{"content":"x"}}]}
{"usage":{"prompt_tokens":9000,"completion_tokens":90}}`)
	_, _, _ = RecoverBatch(db)
	in, _, _ := tokensOf(t, db, "req-amb")
	if in == 1000 || in == 9000 {
		t.Errorf("chọn một trong hai giá trị nhập nhằng (%d) — đó là đoán", in)
	}
}

// KHUNG USAGE GIẢ PHẢI BỊ TỪ CHỐI VÀ ĐẾM LẠI.
//
// Hình dạng đo trên hệ thật 2026-09-02: 107 hàng qua openai-compatible-hermesgate
// khai đúng một khung cố định {"completion_tokens":5,"prompt_tokens":20,
// "total_tokens":25} cho request dài 457.000–506.312 byte. Cả hai đường — host gấp
// vào input_tokens, thân phản hồi mang đúng khung đó — đều mang CÙNG con số giả,
// nên không đường nào tự phát hiện được. Phép kiểm chéo với request_bytes là thứ
// phân biệt: 25.315 byte/token không phải tỉ lệ của tokenizer nào.
//
// Hàng phải ra ~126.578 token theo tỉ lệ của provider (mặc định 4 trong test),
// KHÔNG phải 20.
func TestSweepRejectsFakeUsageFrameAndCountsInstead(t *testing.T) {
	db := sweepTestDB(t)
	now := store.Now()

	seedSweepRow(t, db, "req-fake", now, 506312, "openai-compatible-hermesgate", "upstream",
		`{"choices":[{"finish_reason":"stop","index":0,"message":{"content":"<block>no</block>","role":"assistant"}}],
{"usage":{"completion_tokens":5,"prompt_tokens":20,"total_tokens":25}}`)
	// Cột của host ĐÃ mang con số giả — usage về trước vòng dọn, đúng thứ tự thật.
	if _, errExec := db.SQL().Exec(`UPDATE request_logs
		SET input_tokens = 20, output_tokens = 5, total_tokens = 25, usage_source = 'host'
		 WHERE request_id = 'req-fake'`); errExec != nil {
		t.Fatalf("seed host numbers: %v", errExec)
	}

	if _, seen, _ := RecoverBatch(db); seen != 1 {
		t.Fatalf("xét %d hàng, muốn 1 — hàng khai giả phải vẫn là ứng viên", seen)
	}
	in, _, src := tokensOf(t, db, "req-fake")
	if src != "estimated" {
		t.Fatalf("nguồn %q, muốn 'estimated' — khung khai 20 token cho 506.312 byte"+
			" được dùng như số đo", src)
	}
	if in == 20 {
		t.Fatal("cột In giữ đúng 20 — con số giả đứng vĩnh viễn, đúng 107 hàng trên hệ thật")
	}
	if want := int64(506312 / 4); in != want {
		t.Errorf("token vào = %d, muốn %d theo tỉ lệ của provider", in, want)
	}
}

// Phần RA của một khung khai giả KHÔNG bị vứt cùng phần vào: 5 token cho 17 byte
// nội dung là con số HỢP LÝ — không có thước nào phủ nhận nó. Thay cả hai chiều là
// bỏ một số đo đúng để lấy một số suy ra.
func TestSweepKeepsPlausibleOutputOfAFakeFrame(t *testing.T) {
	db := sweepTestDB(t)
	now := store.Now()

	seedSweepRow(t, db, "req-half-fake", now, 506312, "openai-compatible-hermesgate", "",
		`{"choices":[{"finish_reason":"stop","message":{"content":"<block>no</block>"}}],
{"usage":{"completion_tokens":5,"prompt_tokens":20,"total_tokens":25}}`)
	if _, errExec := db.SQL().Exec(`UPDATE request_logs
		SET input_tokens = 20, output_tokens = 5, total_tokens = 25, usage_source = 'host'
		 WHERE request_id = 'req-half-fake'`); errExec != nil {
		t.Fatalf("seed host numbers: %v", errExec)
	}

	_, _, _ = RecoverBatch(db)
	_, out, src := tokensOf(t, db, "req-half-fake")
	if out != 5 {
		t.Errorf("token ra = %d, muốn giữ 5 — con số của chiều này không bị bằng chứng"+
			" nào phủ nhận mà vẫn bị thay", out)
	}
	if src != "estimated" {
		t.Errorf("nguồn %q, muốn 'estimated'", src)
	}
}
