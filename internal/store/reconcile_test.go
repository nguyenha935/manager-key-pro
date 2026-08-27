package store

import (
	"testing"
)

// seedUsage chèn một usage record đã gán vào (requestID, attemptNo) — mô phỏng
// đúng cách Claim cũ đã ghi (có thể sai chủ).
func seedUsage(t *testing.T, db *DB, keyID, cred, requestID string, attemptNo int,
	createdAt, latencyMs, tok, cost int64) int64 {
	t.Helper()
	res, errExec := db.SQL().Exec(`
		INSERT INTO usage_records (key_id, user_id, provider, model, upstream_account,
			input_tokens, output_tokens, cost, billed,
			attempt_no, status, latency_ms, created_at, request_id)
		VALUES (?, 'u_test', 'claude', 'claude-opus-5', ?, ?, 0, ?, 1, ?, 'ok', ?, ?, ?)`,
		keyID, cred, tok, cost, attemptNo, latencyMs, createdAt, requestID)
	if errExec != nil {
		t.Fatalf("seed usage: %v", errExec)
	}
	id, _ := res.LastInsertId()
	return id
}

// attemptTokens đọc token/cost của một attempt. Trả về tổng ĐÃ DẪN XUẤT và cũng
// khẳng định nó khớp các cột thành phần — hai bên lệch nhau chính là lỗi
// "nhãn nói không có token mà cột In/Out vẫn có số".
func attemptTokens(t *testing.T, db *DB, requestID string, attemptNo int) (int64, int64) {
	t.Helper()
	var tok, cost, in, out, cread, ccreate int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(total_tokens,0), COALESCE(cost,0),
		       COALESCE(input_tokens,0), COALESCE(output_tokens,0),
		       COALESCE(cache_read_tokens,0), COALESCE(cache_creation_tokens,0)
		  FROM request_attempts
		 WHERE request_id = ? AND attempt_no = ?`, requestID, attemptNo).
		Scan(&tok, &cost, &in, &out, &cread, &ccreate); errRow != nil {
		t.Fatalf("read attempt %s/%d: %v", requestID, attemptNo, errRow)
	}
	if want := in + out + cread + ccreate; tok != want {
		t.Errorf("%s/%d: total_tokens=%d nhưng in+out+cache=%d — số dẫn xuất lệch",
			requestID, attemptNo, tok, want)
	}
	return tok, cost
}

// TestBackfillMovesUsageToTrueOwner là test dọn lịch sử của Q49: usage bị gán
// vào request A trong khi mốc bắt đầu của nó khớp request B.
func TestBackfillMovesUsageToTrueOwner(t *testing.T) {
	db := raTestDB(t)
	const cred = "claude:apikey:owner001"
	base := Now()

	seedLog(t, db, "req-wrong", "key-b")
	seedLog(t, db, "req-right", "key-b")
	registerAt(t, db, "req-wrong", "key-b", cred, base)
	registerAt(t, db, "req-right", "key-b", cred, base+60_000)

	// Mô phỏng lỗi cũ: token của req-right bị Claim cũ dồn vào req-wrong.
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET input_tokens = 500, output_tokens = 0,
			total_tokens = 500, cost = 1200,
			claimed_at = ?, outcome = 'succeeded'
		 WHERE request_id = 'req-wrong' AND attempt_no = 1`, base+61_000); errExec != nil {
		t.Fatalf("seed wrong attempt: %v", errExec)
	}
	// usage record: created_at = mốc kết thúc, latency 1s ⇒ mốc bắt đầu khớp
	// started_at của req-right.
	seedUsage(t, db, "key-b", cred, "req-wrong", 1,
		base+61_000, 1_000, 500, 1200)

	moved, errFix := db.BackfillUsageAttribution(1000)
	if errFix != nil {
		t.Fatalf("backfill: %v", errFix)
	}
	if moved != 1 {
		t.Fatalf("moved = %d, muốn 1", moved)
	}

	wrongTok, wrongCost := attemptTokens(t, db, "req-wrong", 1)
	if wrongTok != 0 || wrongCost != 0 {
		t.Errorf("req-wrong vẫn giữ %d token / %d cost sau khi dọn", wrongTok, wrongCost)
	}
	rightTok, rightCost := attemptTokens(t, db, "req-right", 1)
	if rightTok != 500 || rightCost != 1200 {
		t.Errorf("req-right nhận %d token / %d cost, muốn 500/1200", rightTok, rightCost)
	}

	var gotRID string
	var gotANO int
	if errRow := db.SQL().QueryRow(`
		SELECT request_id, attempt_no FROM usage_records LIMIT 1`).
		Scan(&gotRID, &gotANO); errRow != nil {
		t.Fatalf("read usage: %v", errRow)
	}
	if gotRID != "req-right" || gotANO != 1 {
		t.Errorf("usage trỏ về %s/%d, muốn req-right/1", gotRID, gotANO)
	}

	// Chạy lần hai: idempotent, không dồn tiếp.
	moved2, errFix2 := db.BackfillUsageAttribution(1000)
	if errFix2 != nil {
		t.Fatalf("backfill lần 2: %v", errFix2)
	}
	if moved2 != 0 {
		t.Errorf("lần 2 chuyển thêm %d hàng — không idempotent", moved2)
	}
	rightTok2, rightCost2 := attemptTokens(t, db, "req-right", 1)
	if rightTok2 != 500 || rightCost2 != 1200 {
		t.Errorf("lần 2 làm sai số: %d/%d", rightTok2, rightCost2)
	}
}

// TestBackfillKeepsBilledFlag: hạn mức/ví đã bị trừ thật, dọn gán KHÔNG được
// đổi cờ billed (không hoàn, không thu lại).
func TestBackfillKeepsBilledFlag(t *testing.T) {
	db := raTestDB(t)
	const cred = "claude:apikey:billed01"
	base := Now()
	seedLog(t, db, "req-b1", "key-c")
	seedLog(t, db, "req-b2", "key-c")
	registerAt(t, db, "req-b1", "key-c", cred, base)
	registerAt(t, db, "req-b2", "key-c", cred, base+50_000)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET input_tokens = 100, total_tokens = 100, cost = 200,
			claimed_at = ?, outcome = 'succeeded'
		 WHERE request_id = 'req-b1' AND attempt_no = 1`, base+51_000); errExec != nil {
		t.Fatalf("seed b1 attempt: %v", errExec)
	}
	seedUsage(t, db, "key-c", cred, "req-b1", 1, base+51_000, 1_000, 100, 200)

	if _, errFix := db.BackfillUsageAttribution(1000); errFix != nil {
		t.Fatalf("backfill: %v", errFix)
	}
	var billed int
	if errRow := db.SQL().QueryRow(`SELECT billed FROM usage_records LIMIT 1`).
		Scan(&billed); errRow != nil {
		t.Fatalf("read billed: %v", errRow)
	}
	if billed != 1 {
		t.Errorf("billed = %d, muốn 1 (dọn gán không được đổi cờ đã thu)", billed)
	}
}

// TestReaggregateStateFromAttempts: trạng thái request phải suy ra TỪ attempt,
// không phải từ hook nào ghi sau.
func TestReaggregateStateFromAttempts(t *testing.T) {
	db := raTestDB(t)
	now := Now()

	// 1. Request có attempt mang token ⇒ succeeded, xoá nhãn lỗi.
	seedLog(t, db, "req-served", "key-r")
	registerAt(t, db, "req-served", "key-r", "claude:apikey:aa", now)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET total_tokens = 900, cost = 4500,
			outcome = 'succeeded', http_status = 200, claimed_at = ?
		 WHERE request_id = 'req-served'`, now); errExec != nil {
		t.Fatalf("seed served: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`
		UPDATE request_logs SET outcome = 'canceled', error_code = 'client_canceled',
			error_message = 'context canceled'
		 WHERE request_id = 'req-served'`); errExec != nil {
		t.Fatalf("seed served log: %v", errExec)
	}

	// 2. Mọi attempt đều lỗi upstream ⇒ failed + mã lỗi của lượt cuối, KHÔNG
	//    phải "client ngắt" (chính lỗi Cậu bắt: 249/254 hàng che lỗi upstream).
	seedLog(t, db, "req-allfail", "key-r")
	registerAt(t, db, "req-allfail", "key-r", "claude:apikey:bb", now)
	registerAt(t, db, "req-allfail", "key-r", "claude:apikey:cc", now+1_000)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET outcome = 'failed', http_status = 502,
			error_code = 'upstream_gateway_error', claimed_at = ?
		 WHERE request_id = 'req-allfail' AND attempt_no = 1`, now); errExec != nil {
		t.Fatalf("seed fail 1: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET outcome = 'failed', http_status = 500,
			error_code = 'upstream_failing', claimed_at = ?
		 WHERE request_id = 'req-allfail' AND attempt_no = 2`, now+1_000); errExec != nil {
		t.Fatalf("seed fail 2: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`
		UPDATE request_logs SET outcome = 'canceled', error_code = 'client_canceled'
		 WHERE request_id = 'req-allfail'`); errExec != nil {
		t.Fatalf("seed fail log: %v", errExec)
	}

	// 3. rejected (quota deny) KHÔNG được đụng.
	seedLog(t, db, "req-denied", "key-r")
	registerAt(t, db, "req-denied", "key-r", "claude:apikey:dd", now)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_logs SET outcome = 'rejected', error_code = 'quota_exhausted',
			upstream_status = 402
		 WHERE request_id = 'req-denied'`); errExec != nil {
		t.Fatalf("seed denied: %v", errExec)
	}

	if _, errAgg := db.ReaggregateRequestLogs(); errAgg != nil {
		t.Fatalf("reaggregate: %v", errAgg)
	}

	type row struct {
		outcome, code string
		tok           int64
	}
	read := func(rid string) row {
		var r row
		var code, outcome interface{}
		if errRow := db.SQL().QueryRow(`
			SELECT outcome, error_code, COALESCE(total_tokens,0) FROM request_logs
			 WHERE request_id = ?`, rid).Scan(&outcome, &code, &r.tok); errRow != nil {
			t.Fatalf("read %s: %v", rid, errRow)
		}
		if outcome != nil {
			r.outcome, _ = outcome.(string)
		}
		if code != nil {
			r.code, _ = code.(string)
		}
		return r
	}

	served := read("req-served")
	if served.outcome != "succeeded" {
		t.Errorf("req-served outcome = %q, muốn succeeded (có attempt mang token)", served.outcome)
	}
	if served.code != "" {
		t.Errorf("req-served vẫn mang nhãn lỗi %q dù đã phục vụ", served.code)
	}
	if served.tok != 900 {
		t.Errorf("req-served token = %d, muốn 900", served.tok)
	}

	allfail := read("req-allfail")
	if allfail.outcome != "failed" {
		t.Errorf("req-allfail outcome = %q, muốn failed (mọi lượt đều lỗi upstream)", allfail.outcome)
	}
	if allfail.code != "upstream_failing" {
		t.Errorf("req-allfail mã lỗi = %q, muốn upstream_failing (lượt cuối), không phải client_canceled",
			allfail.code)
	}

	denied := read("req-denied")
	if denied.outcome != "rejected" || denied.code != "quota_exhausted" {
		t.Errorf("req-denied bị đổi thành %q/%q — rejected phải giữ nguyên",
			denied.outcome, denied.code)
	}
}

// TestReaggregateTotalsMatchAttempts: tổng token/cost của request phải bằng tổng
// các attempt của nó — bất biến mà mọi vòng sửa phải giữ.
func TestReaggregateTotalsMatchAttempts(t *testing.T) {
	db := raTestDB(t)
	now := Now()
	seedLog(t, db, "req-sum", "key-s")
	registerAt(t, db, "req-sum", "key-s", "claude:apikey:e1", now)
	registerAt(t, db, "req-sum", "key-s", "claude:apikey:e2", now+2_000)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET total_tokens = 111, cost = 222,
			outcome = 'succeeded', claimed_at = ?
		 WHERE request_id = 'req-sum' AND attempt_no = 1`, now); errExec != nil {
		t.Fatalf("seed 1: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET total_tokens = 333, cost = 444,
			outcome = 'succeeded', claimed_at = ?
		 WHERE request_id = 'req-sum' AND attempt_no = 2`, now+2_000); errExec != nil {
		t.Fatalf("seed 2: %v", errExec)
	}

	if _, errAgg := db.ReaggregateRequestLogs(); errAgg != nil {
		t.Fatalf("reaggregate: %v", errAgg)
	}

	var tok, cost int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(total_tokens,0), COALESCE(cost,0) FROM request_logs
		 WHERE request_id = 'req-sum'`).Scan(&tok, &cost); errRow != nil {
		t.Fatalf("read: %v", errRow)
	}
	if tok != 444 {
		t.Errorf("total_tokens = %d, muốn 444 (111+333)", tok)
	}
	if cost != 666 {
		t.Errorf("cost = %d, muốn 666 (222+444)", cost)
	}
}
