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
