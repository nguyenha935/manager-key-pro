package store

import (
	"path/filepath"
	"testing"
)

// CPA retry sang credential khác khi một lượt gọi lỗi — đó là việc đúng của một
// router. Plugin phải bám theo: lỗi của LƯỢT GỌI thuộc request_attempts, còn
// hàng request_logs chỉ mang kết quả cuối do request.complete ghi.
//
// Trước đây cả hai cùng ghi vào request_logs.error_*, nên một request bị retry
// (lượt 1 lỗi 502, lượt 3 thành công với 300.568 token và 1.529.560 micro đã trừ)
// mang mã lỗi của lượt 1 — log báo "Thất bại · upstream đang lỗi" cho một request
// đã thu tiền thành công.
func TestAttachUsageNeverWritesRequestLevelErrors(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "split.db"))
	seedKeyForLog(t, db, "k_clr", "u_clr")

	const reqID = "req-retry-ok"
	// Lượt 1 lỗi, lượt 2 lỗi, lượt 3 thành công — cùng một request.
	for _, st := range []string{"failed", "failed", "ok"} {
		in := UsageUpdate{RequestID: reqID, Status: st, UpstreamAccount: "claude:apikey:a"}
		if st == "ok" {
			in.InputTokens, in.OutputTokens, in.TotalTokens = 300000, 568, 300568
			in.Cost, in.QuotaCharged = 1529560, 1
			in.Provider, in.ModelServed = "claude", "claude-opus-5"
		}
		if errAttach := db.RequestLogs().AttachUsage(in); errAttach != nil {
			t.Fatalf("attach %s: %v", st, errAttach)
		}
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
	// AttachUsage KHÔNG được chạm vào error_* của hàng request, kể cả lượt lỗi.
	if code != "" || errType != "" || errMsg != "" || httpStatus != 0 {
		t.Errorf("AttachUsage ghi loi len hang request: code=%q type=%q msg=%q status=%d",
			code, errType, errMsg, httpStatus)
	}
	// Token và tiền vẫn cộng dồn đủ.
	if tokens != 300568 {
		t.Errorf("total_tokens = %d, muon 300568", tokens)
	}
	if cost != 1529560 {
		t.Errorf("cost = %d, muon 1529560", cost)
	}
}

// Lỗi của từng lượt gọi phải nằm ở request_attempts — mỗi attempt giữ lỗi của
// chính nó, nên chuỗi attempt trong modal chi tiết nói đúng lượt nào lỗi vì sao.
func TestAttemptKeepsItsOwnError(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "att.db"))
	seedKeyForLog(t, db, "k_att", "u_att")
	const reqID = "req-attempts"
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, created_at) VALUES (?, 'k_att', 'standard', 1)`,
		reqID); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}
	for i := 1; i <= 2; i++ {
		if _, errReg := db.RequestAttempts().Register(RegisterAttemptInput{
			RequestID: reqID, KeyID: "k_att", UpstreamAccount: "claude:apikey:a",
		}); errReg != nil {
			t.Fatalf("register %d: %v", i, errReg)
		}
	}
	// Lượt 1: lỗi có mã. Lượt 2: thành công.
	if _, _, ok, errClaim := db.RequestAttempts().Claim("k_att", "claude:apikey:a", AttemptUsage{
		Outcome: "failed", HTTPStatus: 502, ErrorCode: "upstream_failing",
		ErrorType: "upstream", ErrorMessage: "upstream is failing",
	}, 0); errClaim != nil || !ok {
		t.Fatalf("claim 1: %v ok=%v", errClaim, ok)
	}
	if _, _, ok, errClaim := db.RequestAttempts().Claim("k_att", "claude:apikey:a", AttemptUsage{
		Outcome: "succeeded", TotalTokens: 1000, Cost: 5000,
	}, 0); errClaim != nil || !ok {
		t.Fatalf("claim 2: %v ok=%v", errClaim, ok)
	}

	rows, errList := db.RequestAttempts().ListByRequest(reqID)
	if errList != nil {
		t.Fatalf("list attempts: %v", errList)
	}
	if len(rows) != 2 {
		t.Fatalf("phai co 2 attempt, co %d", len(rows))
	}
	if rows[0].ErrorCode != "upstream_failing" {
		t.Errorf("attempt 1 mat ma loi: %q", rows[0].ErrorCode)
	}
	if rows[1].ErrorCode != "" {
		t.Errorf("attempt 2 thanh cong ma mang ma loi: %q", rows[1].ErrorCode)
	}
	// Và hàng request vẫn sạch: chưa ai gọi Finalize.
	var code string
	if errRow := db.SQL().QueryRow(
		`SELECT COALESCE(error_code,'') FROM request_logs WHERE request_id = ?`, reqID).
		Scan(&code); errRow != nil {
		t.Fatalf("doc log: %v", errRow)
	}
	if code != "" {
		t.Errorf("hang request mang ma loi cua attempt: %q", code)
	}
}

// Finalize là nơi DUY NHẤT ghi error_* của request, và nó ghi theo kết quả CUỐI
// mà CPA báo — không phải theo lượt gọi nào đó ở giữa.
func TestFinalizeOwnsRequestLevelError(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "fin.db"))
	seedKeyForLog(t, db, "k_fin", "u_fin")

	for _, tc := range []struct {
		reqID, outcome, code, want string
	}{
		// Request thành công: không mã lỗi, dù các lượt giữa đường có lỗi.
		{"r-ok", "succeeded", "", ""},
		// Request thất bại: mã lỗi của request.
		{"r-fail", "failed", "upstream_failing", "upstream_failing"},
		// Client ngắt.
		{"r-cancel", "canceled", "client_canceled", "client_canceled"},
	} {
		// Một lượt gọi lỗi đã đi qua trước đó.
		if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
			RequestID: tc.reqID, Status: "failed", UpstreamAccount: "claude:apikey:a",
		}); errAttach != nil {
			t.Fatalf("attach %s: %v", tc.reqID, errAttach)
		}
		if errFinal := db.RequestLogs().Finalize(FinalizeInput{
			RequestID: tc.reqID, Outcome: tc.outcome, ErrorCode: tc.code,
		}); errFinal != nil {
			t.Fatalf("finalize %s: %v", tc.reqID, errFinal)
		}
		var got, outcome string
		if errRow := db.SQL().QueryRow(`
			SELECT COALESCE(error_code,''), COALESCE(outcome,'')
			  FROM request_logs WHERE request_id = ?`, tc.reqID).
			Scan(&got, &outcome); errRow != nil {
			t.Fatalf("doc %s: %v", tc.reqID, errRow)
		}
		if got != tc.want {
			t.Errorf("%s: error_code = %q, muon %q", tc.reqID, got, tc.want)
		}
		if outcome != tc.outcome {
			t.Errorf("%s: outcome = %q, muon %q", tc.reqID, outcome, tc.outcome)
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

// migrateV10 dọn nốt nhóm mà v9 bỏ sót: request kết thúc 'succeeded' nhưng KHÔNG
// sinh token nào (CPA retry hết credential rồi trả rỗng). v9 có điều kiện
// total_tokens > 0 vì giả định "thành công thì phải có token" — giả định sai, và
// 38 hàng như thế còn lại trên DB thật mang mã 'upstream_failing'.
func TestMigrateV10RelabelsZeroTokenSuccesses(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "v10.db"))
	seedKeyForLog(t, db, "k_v10", "u_v10")

	rows := []struct {
		reqID, outcome, code string
		tokens               int64
		wantCode, wantType   string
	}{
		// Nhóm v9 bỏ sót: succeeded, 0 token, mang mã của lượt gọi đã retry qua.
		{"r-zero-mislabel", "succeeded", "upstream_failing", 0, "no_tokens", "empty"},
		{"r-zero-rate", "succeeded", "rate_limited", 0, "no_tokens", "empty"},
		// Đã đúng: giữ nguyên.
		{"r-zero-ok", "succeeded", "no_tokens", 0, "no_tokens", "empty"},
		// Có token mà vẫn mang mã lỗi: xoá sạch.
		{"r-token-mislabel", "succeeded", "upstream_failing", 5000, "", ""},
		// Thất bại thật: giữ nguyên mã.
		{"r-failed", "failed", "upstream_failing", 0, "upstream_failing", "upstream"},
	}
	for _, r := range rows {
		if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
			(request_id, key_id, mode, outcome, error_code, error_type, error_message,
			 upstream_status, total_tokens, cost, created_at)
			VALUES (?, 'k_v10', 'standard', ?, ?, 'upstream', 'raw upstream body', 502, ?, 7777, 1)`,
			r.reqID, r.outcome, r.code, r.tokens); errExec != nil {
			t.Fatalf("seed %s: %v", r.reqID, errExec)
		}
	}
	if _, errExec := db.SQL().Exec(`UPDATE schema_meta SET version = 9 WHERE id = 1`); errExec != nil {
		t.Fatalf("ha version: %v", errExec)
	}
	if errMigrate := db.migrateV10(); errMigrate != nil {
		t.Fatalf("migrateV10: %v", errMigrate)
	}
	for _, r := range rows {
		var code, errType string
		var cost int64
		if errRow := db.SQL().QueryRow(`
			SELECT COALESCE(error_code,''), COALESCE(error_type,''), cost
			  FROM request_logs WHERE request_id = ?`, r.reqID).
			Scan(&code, &errType, &cost); errRow != nil {
			t.Fatalf("doc %s: %v", r.reqID, errRow)
		}
		if code != r.wantCode {
			t.Errorf("%s: error_code = %q, muon %q", r.reqID, code, r.wantCode)
		}
		if errType != r.wantType {
			t.Errorf("%s: error_type = %q, muon %q", r.reqID, errType, r.wantType)
		}
		// Migration chỉ sửa NHÃN: tiền phải nguyên vẹn.
		if cost != 7777 {
			t.Errorf("%s: cost bi doi thanh %d", r.reqID, cost)
		}
	}

	// Gọi lại không đổi gì.
	before := count(t, db, `SELECT COUNT(1) FROM request_logs WHERE error_code = 'no_tokens'`)
	if errAgain := db.migrateV10(); errAgain != nil {
		t.Fatalf("goi lan hai: %v", errAgain)
	}
	if after := count(t, db, `SELECT COUNT(1) FROM request_logs WHERE error_code = 'no_tokens'`); after != before {
		t.Errorf("goi lan hai doi tu %d thanh %d", before, after)
	}

	var version int
	if errRow := db.SQL().QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); errRow != nil {
		t.Fatalf("doc version: %v", errRow)
	}
	if version != 10 {
		t.Errorf("schema version = %d, muon 10", version)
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
