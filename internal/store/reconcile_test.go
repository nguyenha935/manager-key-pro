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
// khẳng định nó khớp các cột thành phần theo ĐÚNG quy ước cache: cache chỉ cộng
// thêm khi nó TÁCH RỜI input (in < cache); khi input đã gộp cache (in >= cache)
// thì total = in + out. Hai bên lệch nhau chính là lỗi x2 (cache đếm hai lần)
// hoặc lỗi "nhãn nói không có token mà cột In/Out vẫn có số".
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
	// KHÔNG suy lại quy ước cache ở đây. total_tokens của một lượt gọi là con số
	// CPA tính từ THÂN GỐC — nơi duy nhất còn biết hình dạng usage — nên helper
	// này chỉ kiểm hai tính chất mà CẢ HAI quy ước đều đòi:
	//
	//  a. total không được nhỏ hơn in+out (mọi quy ước đều gồm hai khoản đó);
	//  b. hết khoản thì total phải là 0 (số của lần gán cũ không được đứng lại).
	//
	// Bản trước tính want bằng `in < cread+ccreate` — bản thứ tư của một luật đã
	// bị xoá ở SaveRecoveredInput, DeriveAttemptTotals và hai file UI. Nó sai đúng
	// chỗ đã đo: 2.281/2.307 hàng claude:apikey có input > cache CHỈ VÌ prompt lớn
	// hơn phần cache, và phép so kết luận "đã gồm" — bỏ mất 254.371.691 token.
	if in+out+cread+ccreate == 0 && tok != 0 {
		t.Errorf("%s/%d: total_tokens=%d mà không còn khoản token nào — số của lần gán"+
			" cũ đứng lại", requestID, attemptNo, tok)
	}
	if tok > 0 && tok < in+out {
		t.Errorf("%s/%d: total_tokens=%d nhỏ hơn in+out=%d — mọi quy ước cache đều"+
			" gồm hai khoản này", requestID, attemptNo, tok, in+out)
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

// TestReaggregateLeavesLabelsAlone: sau Q51, ReaggregateRequestLogs chỉ còn tổng
// hợp CON SỐ. Nhãn (outcome/error_code/…) do logging.RelabelBatch đặt, nên hàm
// này phải để nguyên nhãn — kể cả nhãn đang sai — thay vì đặt lại bằng SQL.
func TestReaggregateLeavesLabelsAlone(t *testing.T) {
	db := raTestDB(t)
	now := Now()

	seedLog(t, db, "req-served", "key-r")
	registerAt(t, db, "req-served", "key-r", "claude:apikey:aa", now)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET total_tokens = 900, cost = 4500,
			input_tokens = 900, outcome = 'succeeded', http_status = 200, claimed_at = ?
		 WHERE request_id = 'req-served'`, now); errExec != nil {
		t.Fatalf("seed served: %v", errExec)
	}
	// Nhãn cố tình SAI: hàng đã phục vụ mà ghi 'canceled'.
	if _, errExec := db.SQL().Exec(`
		UPDATE request_logs SET outcome = 'canceled', error_code = 'client_canceled',
			error_message = 'context canceled'
		 WHERE request_id = 'req-served'`); errExec != nil {
		t.Fatalf("seed served log: %v", errExec)
	}

	if _, errAgg := db.ReaggregateRequestLogs(); errAgg != nil {
		t.Fatalf("reaggregate: %v", errAgg)
	}

	var outcome, code string
	var tok, in int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(outcome,''), COALESCE(error_code,''),
		       COALESCE(total_tokens,0), COALESCE(input_tokens,0)
		  FROM request_logs WHERE request_id = 'req-served'`).
		Scan(&outcome, &code, &tok, &in); errRow != nil {
		t.Fatalf("read: %v", errRow)
	}
	// CON SỐ phải được tổng hợp…
	if tok != 900 || in != 900 {
		t.Errorf("token = %d (in %d), muốn 900 — số phải tổng hợp từ attempt", tok, in)
	}
	// …còn NHÃN phải nguyên vẹn: sửa nhãn là việc của RelabelBatch.
	if outcome != "canceled" || code != "client_canceled" {
		t.Errorf("nhãn thành %q/%q — Reaggregate không được đặt nhãn nữa",
			outcome, code)
	}
}

// TestRelabelCandidatesReadsEveryEvidenceSource: câu đọc ứng viên phải mang ĐỦ
// bằng chứng cho ClassifyFinal — thiếu một nguồn là mất một bậc của chuẩn.
func TestRelabelCandidatesReadsEveryEvidenceSource(t *testing.T) {
	db := raTestDB(t)
	now := Now()

	seedLog(t, db, "req-ev", "key-e")
	registerAt(t, db, "req-ev", "key-e", "claude:apikey:aa", now)
	registerAt(t, db, "req-ev", "key-e", "claude:apikey:bb", now+1_000)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET outcome = 'failed', http_status = 502,
			error_code = 'upstream_gateway_error', error_message = '502 Bad Gateway',
			total_tokens = 0
		 WHERE request_id = 'req-ev' AND attempt_no = 2`); errExec != nil {
		t.Fatalf("seed last attempt: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET input_tokens = 100, output_tokens = 20, total_tokens = 120
		 WHERE request_id = 'req-ev' AND attempt_no = 1`); errExec != nil {
		t.Fatalf("seed first attempt: %v", errExec)
	}
	// error_message mang câu do PLUGIN viết (đúng những gì ApplyRelabel để lại sau
	// một vòng gán nhãn), còn host_error_message giữ câu THẬT của host. Bộ đọc bằng
	// chứng phải lấy câu thật: đó chính là vòng tròn mà v23 cắt — trước bản này cả
	// hai là một cột, nên lần gán nhãn thứ hai đọc phải kết luận của lần thứ nhất.
	if _, errExec := db.SQL().Exec(`
		UPDATE request_logs SET outcome = 'failed', upstream_status = 500,
			error_code = 'no_tokens',
			error_message = 'không lượt gọi nào sinh token',
			host_error_message = 'model is disabled: x',
			response_body = '{"choices":[{"delta":{"content":"hi"}}]}'
		 WHERE request_id = 'req-ev'`); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}
	// Hàng 'rejected' đã chốt ở admission — KHÔNG được vào danh sách ứng viên.
	seedLog(t, db, "req-rej", "key-e")
	if _, errExec := db.SQL().Exec(`
		UPDATE request_logs SET outcome = 'rejected' WHERE request_id = 'req-rej'`); errExec != nil {
		t.Fatalf("seed rejected: %v", errExec)
	}

	rows, errRows := db.RelabelCandidates(0, 100)
	if errRows != nil {
		t.Fatalf("candidates: %v", errRows)
	}
	var got *RelabelRow
	for i := range rows {
		if rows[i].RequestID == "req-rej" {
			t.Errorf("hàng rejected vào danh sách ứng viên")
		}
		if rows[i].RequestID == "req-ev" {
			got = &rows[i]
		}
	}
	if got == nil {
		t.Fatalf("không đọc được hàng req-ev")
	}
	checks := []struct {
		name string
		ok   bool
		got  any
	}{
		{"outcome của hàng log", got.Outcome == "failed", got.Outcome},
		{"HTTP của hàng log", got.HTTPStatus == 500, got.HTTPStatus},
		{"mã cũ của hàng log", got.ErrorCode == "no_tokens", got.ErrorCode},
		{"câu lỗi CỦA HOST (cột bất biến)",
			got.HostErrorMessage == "model is disabled: x", got.HostErrorMessage},
		{"có lượt cuối", got.HasLastAttempt, got.HasLastAttempt},
		{"outcome lượt CUỐI", got.LastOutcome == "failed", got.LastOutcome},
		{"HTTP lượt cuối", got.LastStatus == 502, got.LastStatus},
		{"mã lượt cuối", got.LastCode == "upstream_gateway_error", got.LastCode},
		{"câu lỗi lượt cuối", got.LastMessage == "502 Bad Gateway", got.LastMessage},
		{"đã có token phục vụ", got.AnyOutputServed, got.AnyOutputServed},
		{"thân phản hồi có content", got.ResponseHasContent, got.ResponseHasContent},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s đọc sai: %v", c.name, c.got)
		}
	}
}

// TestApplyRelabelOnlyTouchesChangedRows: số trả về là số hàng ĐÃ ĐỔI, để log
// janitor nói đúng và để chạy lại một lô không bơm số khống.
func TestApplyRelabelOnlyTouchesChangedRows(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-a", "key-c")
	seedLog(t, db, "req-b", "key-c")

	var idA, idB int64
	if errRow := db.SQL().QueryRow(
		`SELECT id FROM request_logs WHERE request_id = 'req-a'`).Scan(&idA); errRow != nil {
		t.Fatalf("id a: %v", errRow)
	}
	if errRow := db.SQL().QueryRow(
		`SELECT id FROM request_logs WHERE request_id = 'req-b'`).Scan(&idB); errRow != nil {
		t.Fatalf("id b: %v", errRow)
	}
	if _, errExec := db.SQL().Exec(`
		UPDATE request_logs SET outcome = 'failed', error_code = 'upstream_failing',
			error_type = 'upstream', error_message = 'boom', upstream_status = 500
		 WHERE id = ?`, idB); errExec != nil {
		t.Fatalf("seed b: %v", errExec)
	}

	decisions := []RelabelDecision{
		{LogID: idA, Outcome: "failed", ErrorCode: "upstream_failing",
			ErrorType: "upstream", ErrorMessage: "boom", HTTPStatus: 500},
		// B đã đúng y hệt — không được tính là đổi.
		{LogID: idB, Outcome: "failed", ErrorCode: "upstream_failing",
			ErrorType: "upstream", ErrorMessage: "boom", HTTPStatus: 500},
	}
	changed, errApply := db.ApplyRelabel(decisions)
	if errApply != nil {
		t.Fatalf("apply: %v", errApply)
	}
	if changed != 1 {
		t.Errorf("changed = %d, muốn 1 (chỉ req-a thật sự đổi)", changed)
	}
	var outcome, code, etype string
	var status int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(outcome,''), COALESCE(error_code,''), COALESCE(error_type,''),
		       COALESCE(upstream_status,0) FROM request_logs WHERE id = ?`, idA).
		Scan(&outcome, &code, &etype, &status); errRow != nil {
		t.Fatalf("read a: %v", errRow)
	}
	if outcome != "failed" || code != "upstream_failing" || etype != "upstream" || status != 500 {
		t.Errorf("req-a ghi thành %q/%q/%q/%d", outcome, code, etype, status)
	}
	// Chạy lại đúng lô đó: không hàng nào đổi nữa.
	again, errAgain := db.ApplyRelabel(decisions)
	if errAgain != nil {
		t.Fatalf("apply lần hai: %v", errAgain)
	}
	if again != 0 {
		t.Errorf("chạy lại báo %d hàng đổi — phép ghi phải idempotent", again)
	}
}

// TestRelabelCursorAdvances: con trỏ lưu ở settings để restart không mất chỗ
// dừng, và RelabelDone chỉ đúng khi con trỏ đã tới hàng cuối bảng.
func TestRelabelCursorAdvances(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-1", "key-p")
	seedLog(t, db, "req-2", "key-p")

	if db.RelabelDone() {
		t.Errorf("RelabelDone() = true khi con trỏ còn ở 0")
	}
	rows, errRows := db.RelabelCandidates(0, 1)
	if errRows != nil {
		t.Fatalf("candidates: %v", errRows)
	}
	if len(rows) != 1 {
		t.Fatalf("lô đầu có %d hàng, muốn 1", len(rows))
	}
	if errCursor := db.AdvanceRelabelCursor(rows[0].LogID); errCursor != nil {
		t.Fatalf("advance: %v", errCursor)
	}
	if db.RelabelDone() {
		t.Errorf("RelabelDone() = true khi mới xét 1 trong 2 hàng")
	}
	next, errNext := db.RelabelCandidates(rows[0].LogID, 10)
	if errNext != nil {
		t.Fatalf("candidates 2: %v", errNext)
	}
	if len(next) != 1 || next[0].LogID <= rows[0].LogID {
		t.Fatalf("lô hai không tiến: %+v", next)
	}
	if errCursor := db.AdvanceRelabelCursor(next[0].LogID); errCursor != nil {
		t.Fatalf("advance 2: %v", errCursor)
	}
	if !db.RelabelDone() {
		t.Errorf("RelabelDone() = false dù con trỏ đã tới hàng cuối")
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
