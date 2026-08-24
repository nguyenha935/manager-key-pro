package store

import (
	"path/filepath"
	"testing"
)

// Một request retry-rồi-thành-công KHÔNG được mang dấu lỗi của attempt đầu.
//
// Lỗi thật: attempt 1 lỗi 502, attempt 2 lỗi 500, attempt 3 thành công với
// 300.568 token và cost 1.529.560 micro đã trừ. Nhưng UPSERT dùng COALESCE nên
// mã lỗi của attempt 1 dính lại, và bảng log báo "Thất bại · upstream đang lỗi"
// cho một request đã thu tiền thành công.
func TestAttachUsageSuccessClearsEarlierErrorMarks(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "clear.db"))
	seedKeyForLog(t, db, "k_clr", "u_clr")

	const reqID = "req-retry-ok"
	// Attempt 1: lỗi upstream.
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: reqID, Provider: "claude", ModelServed: "claude-opus-5",
		Status: "failed", HTTPStatus: 502,
		ErrorCode: "upstream_failing", ErrorType: "upstream",
		ErrorMessage: "The upstream provider is failing right now.",
	}); errAttach != nil {
		t.Fatalf("attach attempt 1: %v", errAttach)
	}
	// Attempt 2: lỗi khác.
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: reqID, Status: "failed", HTTPStatus: 500,
		ErrorCode: "upstream_other", ErrorType: "upstream",
	}); errAttach != nil {
		t.Fatalf("attach attempt 2: %v", errAttach)
	}
	// Attempt 3: THÀNH CÔNG, có token, có tiền.
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: reqID, Status: "ok",
		InputTokens: 300000, OutputTokens: 568, TotalTokens: 300568,
		Cost: 1529560, QuotaCharged: 1,
	}); errAttach != nil {
		t.Fatalf("attach attempt 3: %v", errAttach)
	}

	var code, errType, errMsg string
	var httpStatus, tokens, cost int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(error_code,''), COALESCE(error_type,''), COALESCE(error_message,''),
			COALESCE(upstream_status,0), total_tokens, cost
		  FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&code, &errType, &errMsg, &httpStatus, &tokens, &cost); errRow != nil {
		t.Fatalf("doc log: %v", errRow)
	}
	if code != "" || errType != "" || errMsg != "" || httpStatus != 0 {
		t.Errorf("luot thanh cong van mang dau loi: code=%q type=%q msg=%q status=%d",
			code, errType, errMsg, httpStatus)
	}
	// Token và tiền vẫn phải cộng dồn đủ cả ba attempt.
	if tokens != 300568 {
		t.Errorf("total_tokens = %d, muon 300568", tokens)
	}
	if cost != 1529560 {
		t.Errorf("cost = %d, muon 1529560", cost)
	}
}

// Lượt thất bại vẫn phải giữ dấu lỗi — không được xoá oan.
func TestAttachUsageFailureKeepsErrorMarks(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "keep.db"))
	seedKeyForLog(t, db, "k_keep", "u_keep")

	const reqID = "req-all-failed"
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: reqID, Status: "failed", HTTPStatus: 502,
		ErrorCode: "upstream_failing", ErrorType: "upstream",
	}); errAttach != nil {
		t.Fatalf("attach: %v", errAttach)
	}
	if errFinal := db.RequestLogs().Finalize(FinalizeInput{
		RequestID: reqID, Outcome: "failed",
	}); errFinal != nil {
		t.Fatalf("finalize: %v", errFinal)
	}
	var code string
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(error_code,'') FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&code); errRow != nil {
		t.Fatalf("doc log: %v", errRow)
	}
	if code != "upstream_failing" {
		t.Errorf("luot that bai mat dau loi: %q", code)
	}
}

// Finalize với outcome 'succeeded' cũng phải xoá dấu lỗi cũ, nhưng GIỮ
// 'no_tokens' — mã đó nói đúng rằng lượt gọi không sinh token nào.
func TestFinalizeSucceededKeepsNoTokensCode(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "notok.db"))
	seedKeyForLog(t, db, "k_nt", "u_nt")

	for _, tc := range []struct {
		reqID, code, want string
	}{
		{"req-stale-err", "upstream_failing", ""},
		{"req-no-tokens", "no_tokens", "no_tokens"},
	} {
		if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
			RequestID: tc.reqID, Status: "failed", ErrorCode: tc.code, ErrorType: "upstream",
		}); errAttach != nil {
			t.Fatalf("attach %s: %v", tc.reqID, errAttach)
		}
		if errFinal := db.RequestLogs().Finalize(FinalizeInput{
			RequestID: tc.reqID, Outcome: "succeeded",
		}); errFinal != nil {
			t.Fatalf("finalize %s: %v", tc.reqID, errFinal)
		}
		var got string
		if errRow := db.SQL().QueryRow(
			`SELECT COALESCE(error_code,'') FROM request_logs WHERE request_id = ?`, tc.reqID).
			Scan(&got); errRow != nil {
			t.Fatalf("doc %s: %v", tc.reqID, errRow)
		}
		if got != tc.want {
			t.Errorf("%s: error_code = %q, muon %q", tc.reqID, got, tc.want)
		}
	}
}

// migrateV9 dọn dữ liệu cũ đã bị đóng dấu sai.
func TestMigrateV9ClearsStaleErrorMarks(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "v9.db"))
	seedKeyForLog(t, db, "k_v9", "u_v9")

	rows := []struct {
		reqID, outcome, code string
		tokens               int64
		wantCode             string
	}{
		// Thành công, có token, mang mã lỗi sai → phải xoá.
		{"r-wrong", "succeeded", "upstream_failing", 300568, ""},
		// Thành công nhưng không token: 'no_tokens' nói đúng → giữ.
		{"r-zero", "succeeded", "no_tokens", 0, "no_tokens"},
		// Thất bại thật → giữ.
		{"r-failed", "failed", "upstream_failing", 0, "upstream_failing"},
	}
	for _, r := range rows {
		if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
			(request_id, key_id, mode, outcome, error_code, error_type, upstream_status,
			 total_tokens, cost, created_at)
			VALUES (?, 'k_v9', 'standard', ?, ?, 'upstream', 502, ?, 1500000, 1)`,
			r.reqID, r.outcome, r.code, r.tokens); errExec != nil {
			t.Fatalf("seed %s: %v", r.reqID, errExec)
		}
	}
	if _, errExec := db.SQL().Exec(`UPDATE schema_meta SET version = 8 WHERE id = 1`); errExec != nil {
		t.Fatalf("ha version: %v", errExec)
	}
	if errMigrate := db.migrateV9(); errMigrate != nil {
		t.Fatalf("migrateV9: %v", errMigrate)
	}
	for _, r := range rows {
		var code string
		var cost int64
		if errRow := db.SQL().QueryRow(
			`SELECT COALESCE(error_code,''), cost FROM request_logs WHERE request_id = ?`, r.reqID).
			Scan(&code, &cost); errRow != nil {
			t.Fatalf("doc %s: %v", r.reqID, errRow)
		}
		if code != r.wantCode {
			t.Errorf("%s: error_code = %q, muon %q", r.reqID, code, r.wantCode)
		}
		// Migration chỉ sửa NHÃN: tiền phải nguyên vẹn.
		if cost != 1500000 {
			t.Errorf("%s: cost bi doi thanh %d", r.reqID, cost)
		}
	}
}

// seedKeyForLog dựng user + key để request_logs có FK hợp lệ.
func seedKeyForLog(t *testing.T, db *DB, keyID, userID string) {
	t.Helper()
	if _, errExec := db.SQL().Exec(`INSERT INTO users
		(id, username, role, status, referral_code, created_at)
		VALUES (?, ?, 'user', 'active', ?, 1)`, userID, userID, "ref-"+userID); errExec != nil {
		t.Fatalf("seed user: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO keys
		(id, user_id, key_hash, key_cipher, key_nonce, prefix, name, status, created_at, updated_at)
		VALUES (?, ?, ?, x'00', x'00', 'sk-t', 'k', 'active', 1, 1)`,
		keyID, userID, "hash-"+keyID); errExec != nil {
		t.Fatalf("seed key: %v", errExec)
	}
}
