package store

import (
	"path/filepath"
	"testing"
)

// Đua thứ tự hook thật: request.complete về trước usage record cuối. Lúc complete
// chạy, chưa lượt nào có token nên nó đánh no_tokens; usage về sau đem 191K token
// và tiền tới — nhãn phải tự gỡ, không đợi janitor hay migrate.
func TestLateUsageClearsNoTokensMark(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "late.db"))
	seedKeyForLog(t, db, "k_late", "u_late")

	const reqID = "req-late-usage"
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, outcome, created_at)
		VALUES (?, 'k_late', 'standard', 'in_flight', 1)`, reqID); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}
	if _, errReg := db.RequestAttempts().Register(RegisterAttemptInput{
		RequestID: reqID, KeyID: "k_late", UpstreamAccount: "claude:apikey:a",
	}); errReg != nil {
		t.Fatalf("register: %v", errReg)
	}

	// complete về TRƯỚC usage: chưa thấy token nào → đánh no_tokens.
	if errFinal := db.RequestLogs().Finalize(FinalizeInput{
		RequestID: reqID, Outcome: "succeeded",
		ErrorType: "empty", ErrorCode: "no_tokens",
	}); errFinal != nil {
		t.Fatalf("finalize: %v", errFinal)
	}
	var code string
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(error_code,'') FROM request_logs WHERE request_id = ?`, reqID).Scan(&code); errRow != nil {
		t.Fatalf("read after finalize: %v", errRow)
	}
	if code != "no_tokens" {
		t.Fatalf("chuẩn bị sai: muốn no_tokens, có %q", code)
	}

	// usage record cuối về sau, mang token và tiền.
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: reqID, TotalTokens: 191550, Cost: 962830,
		InputTokens: 190000, OutputTokens: 1550,
	}); errAttach != nil {
		t.Fatalf("attach usage: %v", errAttach)
	}

	var tokens, cost int64
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(error_code,''), total_tokens, cost
		   FROM request_logs WHERE request_id = ?`, reqID).Scan(&code, &tokens, &cost); errRow != nil {
		t.Fatalf("read final: %v", errRow)
	}
	if code != "" {
		t.Errorf("usage đã sinh token mà nhãn no_tokens còn nguyên: %q", code)
	}
	if tokens != 191550 || cost != 962830 {
		t.Errorf("số liệu bị lệch: tokens=%d cost=%d", tokens, cost)
	}
}

// Cùng cuộc đua đó nhưng plugin ĐÃ CỨU token vào trước: usage của host về sau
// mang CHÍNH lượng token đó qua đường khác. Giữ cả hai là đếm hai lần.
//
// Đo trên DB thật: hàng 39624 (22:44:35 ngày 29-08) có input_tokens 159.358 VÀ
// recovered_input_tokens 117.508 cho cùng một lượt gọi; hàng 39158 có total
// 421.717 trong khi đúng là 253.488. Vòng dọn ở janitor sửa được hậu quả nhưng
// đường sinh vẫn hở, nên lỗi tái sinh mỗi vài phút — test này giữ chỗ bịt.
func TestLateHostUsageSupersedesRecoveredInput(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "dup.db"))
	seedKeyForLog(t, db, "k_dup", "u_dup")

	const reqID = "req-dup-input"
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, outcome, output_tokens, total_tokens, created_at)
		VALUES (?, 'k_dup', 'standard', 'succeeded', 1567, 1567, 1)`, reqID); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}
	// Plugin cứu token vào từ thân phản hồi (host chưa khai gì).
	if _, errSave := db.RequestLogs().SaveRecoveredInput(RecoveredInput{
		RequestID: reqID, InputTokens: 251921,
	}); errSave != nil {
		t.Fatalf("save recovered: %v", errSave)
	}
	var recovered, total int64
	if errRow := db.SQL().QueryRow(`SELECT COALESCE(recovered_input_tokens,0), total_tokens
		  FROM request_logs WHERE request_id = ?`, reqID).Scan(&recovered, &total); errRow != nil {
		t.Fatalf("read after recover: %v", errRow)
	}
	if recovered != 251921 || total != 1567+251921 {
		t.Fatalf("chuẩn bị sai: recovered=%d total=%d", recovered, total)
	}

	// Usage của host về SAU, mang CHÍNH lượng token vào đó.
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: reqID, InputTokens: 251921, OutputTokens: 0,
		TotalTokens: 251921,
	}); errAttach != nil {
		t.Fatalf("attach usage: %v", errAttach)
	}

	var input, source string
	var recoveredAfter, totalAfter int64
	if errRow := db.SQL().QueryRow(`SELECT CAST(input_tokens AS TEXT),
		    COALESCE(recovered_input_tokens,0), total_tokens, COALESCE(usage_source,'')
		  FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&input, &recoveredAfter, &totalAfter, &source); errRow != nil {
		t.Fatalf("read final: %v", errRow)
	}
	if recoveredAfter != 0 {
		t.Errorf("recovered_input_tokens phải về 0 khi host đã khai, còn %d", recoveredAfter)
	}
	if source != "host" {
		t.Errorf("usage_source = %q, muốn 'host' — số của host thắng và nhãn đi theo"+
			" con số", source)
	}
	// 1567 (out cũ) + 251921 (tổng host mang tới) − 251921 (phần cứu bị thay thế).
	if totalAfter != 1567+251921 {
		t.Errorf("total_tokens = %d, muốn %d (không được đếm token vào hai lần)",
			totalAfter, 1567+251921)
	}
}
