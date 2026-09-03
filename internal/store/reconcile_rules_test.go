package store

import (
	"testing"
)

// TestReconcileAttemptOutcomeFollowsEvidence khoá bốn luật Q49 đặt cho nhãn của
// MỘT LƯỢT GỌI. Không có test này thì lần sửa sau dễ xoá mất một luật, đúng như
// con đã tự xoá mất trạng thái canceled một lần.
func TestReconcileAttemptOutcomeFollowsEvidence(t *testing.T) {
	db := raTestDB(t)
	now := Now()

	// Luật 1: có token ⇒ succeeded, và nhãn lỗi cũ bị xoá (nhãn đó là của lượt
	// khác, dồn sang đây theo token là sai).
	seedLog(t, db, "req-tok", "key-e")
	registerAt(t, db, "req-tok", "key-e", "claude:apikey:t1", now)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET input_tokens = 900, total_tokens = 900,
			outcome = 'failed', http_status = 502,
			error_code = 'upstream_gateway_error',
			error_message = 'pix4k.com | 502: Bad gateway', claimed_at = ?
		 WHERE request_id = 'req-tok'`, now); errExec != nil {
		t.Fatalf("seed tok: %v", errExec)
	}

	// Luật 2: 0 token + HTTP 4xx/5xx ⇒ failed.
	seedLog(t, db, "req-5xx", "key-e")
	registerAt(t, db, "req-5xx", "key-e", "claude:apikey:t2", now)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET outcome = 'succeeded', http_status = 500,
			claimed_at = ?
		 WHERE request_id = 'req-5xx'`, now); errExec != nil {
		t.Fatalf("seed 5xx: %v", errExec)
	}

	// Luật 3: 0 token + usage record CỦA CHÍNH LƯỢT NÀY nói failed ⇒ failed.
	seedLog(t, db, "req-uf", "key-e")
	registerAt(t, db, "req-uf", "key-e", "claude:apikey:t3", now)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET outcome = 'succeeded', claimed_at = ?
		 WHERE request_id = 'req-uf'`, now); errExec != nil {
		t.Fatalf("seed uf: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`
		INSERT INTO usage_records (key_id, user_id, provider, model, upstream_account,
			input_tokens, output_tokens, cost, billed, attempt_no, status, created_at, request_id)
		VALUES ('key-e', 'u_t', 'claude', 'm', 'claude:apikey:t3', 0, 0, 0, 0, 1,
			'failed', ?, 'req-uf')`, now); errExec != nil {
		t.Fatalf("seed uf usage: %v", errExec)
	}

	// Luật 4: 0 token + chưa claim + request cha đã kết thúc ⇒ abandoned.
	seedLog(t, db, "req-ab", "key-e")
	registerAt(t, db, "req-ab", "key-e", "claude:apikey:t4", now)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_logs SET completed_at = ? WHERE request_id = 'req-ab'`,
		now); errExec != nil {
		t.Fatalf("seed ab log: %v", errExec)
	}

	if _, errRec := db.ReconcileAttemptOutcomes(); errRec != nil {
		t.Fatalf("reconcile: %v", errRec)
	}

	read := func(rid string) (string, string, int64) {
		var outcome string
		var code, status any
		if errRow := db.SQL().QueryRow(`
			SELECT outcome, error_code, COALESCE(http_status,0) FROM request_attempts
			 WHERE request_id = ?`, rid).Scan(&outcome, &code, &status); errRow != nil {
			t.Fatalf("read %s: %v", rid, errRow)
		}
		codeStr := ""
		if code != nil {
			codeStr, _ = code.(string)
		}
		st, _ := status.(int64)
		return outcome, codeStr, st
	}

	if oc, code, st := read("req-tok"); oc != "succeeded" || code != "" || st != 0 {
		t.Errorf("lượt có token: outcome=%q code=%q status=%d — muốn succeeded, không nhãn lỗi, không status lỗi",
			oc, code, st)
	}
	if oc, _, _ := read("req-5xx"); oc != "failed" {
		t.Errorf("lượt 0 token + HTTP 500: outcome=%q, muốn failed", oc)
	}
	if oc, _, _ := read("req-uf"); oc != "failed" {
		t.Errorf("lượt 0 token + usage nói failed: outcome=%q, muốn failed", oc)
	}
	if oc, _, _ := read("req-ab"); oc != "abandoned" {
		t.Errorf("lượt chưa claim + request đã xong: outcome=%q, muốn abandoned", oc)
	}
}

// TestReaggregateKeepsNumbersAndLeavesLabels: sau Q51, hàm này CHỈ tổng hợp con
// số. Ba hình dạng "client ngắt" dưới đây từng được nó tự dán nhãn bằng khối
// CASE trong SQL; nhãn giờ do logging.RelabelBatch đặt (xem
// TestRelabelBatchFollowsLastFallback), nên ở đây phải giữ NGUYÊN nhãn — không
// sửa, không xoá — trong khi token/cost vẫn phải khớp tổng các lượt.
func TestReaggregateKeepsNumbersAndLeavesLabels(t *testing.T) {
	db := raTestDB(t)
	now := Now()

	// A: client ngắt, lượt bị bỏ, KHÔNG lỗi upstream, 0 token.
	seedLog(t, db, "req-cx", "key-g")
	registerAt(t, db, "req-cx", "key-g", "claude:apikey:c1", now)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET outcome = 'abandoned', claimed_at = ?
		 WHERE request_id = 'req-cx'`, now); errExec != nil {
		t.Fatalf("seed cx attempt: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`
		UPDATE request_logs SET outcome = 'canceled', error_code = 'client_canceled',
			completed_at = ? WHERE request_id = 'req-cx'`, now); errExec != nil {
		t.Fatalf("seed cx log: %v", errExec)
	}

	// B: client ngắt SAU KHI lượt cuối lỗi upstream, 0 token.
	seedLog(t, db, "req-cf", "key-g")
	registerAt(t, db, "req-cf", "key-g", "claude:apikey:c2", now)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET outcome = 'failed', http_status = 502,
			error_code = 'upstream_gateway_error', claimed_at = ?
		 WHERE request_id = 'req-cf'`, now); errExec != nil {
		t.Fatalf("seed cf attempt: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`
		UPDATE request_logs SET outcome = 'canceled', error_code = 'client_canceled',
			completed_at = ? WHERE request_id = 'req-cf'`, now); errExec != nil {
		t.Fatalf("seed cf log: %v", errExec)
	}

	// C: client ngắt SAU KHI đã nhận token.
	seedLog(t, db, "req-cs", "key-g")
	registerAt(t, db, "req-cs", "key-g", "claude:apikey:c3", now)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET input_tokens = 700, total_tokens = 700, cost = 3500,
			outcome = 'succeeded', claimed_at = ?
		 WHERE request_id = 'req-cs'`, now); errExec != nil {
		t.Fatalf("seed cs attempt: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`
		UPDATE request_logs SET outcome = 'canceled', error_code = 'client_canceled',
			completed_at = ? WHERE request_id = 'req-cs'`, now); errExec != nil {
		t.Fatalf("seed cs log: %v", errExec)
	}

	if _, errAgg := db.ReaggregateRequestLogs(); errAgg != nil {
		t.Fatalf("reaggregate: %v", errAgg)
	}

	read := func(rid string) (string, string, int64, int64) {
		var outcome, code string
		var tok, in int64
		if errRow := db.SQL().QueryRow(`
			SELECT COALESCE(outcome,''), COALESCE(error_code,''),
			       COALESCE(total_tokens,0), COALESCE(input_tokens,0)
			  FROM request_logs WHERE request_id = ?`, rid).
			Scan(&outcome, &code, &tok, &in); errRow != nil {
			t.Fatalf("read %s: %v", rid, errRow)
		}
		return outcome, code, tok, in
	}

	// CON SỐ: tổng hợp đúng từ lượt gọi.
	if _, _, tok, in := read("req-cx"); tok != 0 || in != 0 {
		t.Errorf("req-cx token=%d in=%d — lượt bị bỏ thì phải 0", tok, in)
	}
	if _, _, tok, in := read("req-cs"); tok != 700 || in != 700 {
		t.Errorf("req-cs token=%d in=%d, muốn 700/700", tok, in)
	}

	// NHÃN: cả ba hàng giữ nguyên nhãn cũ. Sửa chúng là việc của RelabelBatch.
	for _, rid := range []string{"req-cx", "req-cf", "req-cs"} {
		if oc, code, _, _ := read(rid); oc != "canceled" || code != "client_canceled" {
			t.Errorf("%s: nhãn thành %q/%q — Reaggregate không được đặt nhãn nữa",
				rid, oc, code)
		}
	}
}

// TestDeriveAttemptTotalsMatchesParts: DeriveAttemptTotals KHÔNG được suy lại quy
// ước cache.
//
// Bản trước ghi đè total_tokens của MỌI lượt bằng phép so `input >= cache`. Hai
// chuyện sai: nó là bản thứ hai của một luật (cạnh SaveRecoveredInput và hai file
// UI), và nó ghi đè con số CPA đã tính từ THÂN GỐC — nơi duy nhất còn biết hình
// dạng usage. Đo được hậu quả: 2.281/2.307 hàng claude:apikey có input > cache CHỈ
// VÌ prompt lớn hơn phần cache, phép so kết luận sai "đã gồm" và bỏ mất
// 254.371.691 token; 14 hàng CÙNG nhà cung cấp có input=2 / cache=748.437 thì nó
// kết luận ngược lại.
//
// Hợp đồng mới, và cả ba vế đều không cần biết quy ước:
//   - có total của CPA + còn khoản  → GIỮ NGUYÊN
//   - total trống + có khoản        → cộng trơn in+out
//   - hết khoản mà total còn dương  → XOÁ (số của lần gán cũ, sau khi
//     BackfillUsageAttribution chuyển usage sang chủ thật)
func TestDeriveAttemptTotalsMatchesParts(t *testing.T) {
	db := raTestDB(t)
	now := Now()

	// Ca A — total ĐANG TRỐNG: điền bằng phép cộng trơn in+out. Không cộng cache:
	// hàng không có total của CPA cũng không còn hình dạng để biết cache là tập con
	// hay tách rời, và đoán ở đây là mở lại đúng con lỗi vừa xoá.
	seedLog(t, db, "req-dv", "key-h")
	registerAt(t, db, "req-dv", "key-h", "claude:apikey:d1", now)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET input_tokens = 2, output_tokens = 106,
			cache_read_tokens = 751480, cache_creation_tokens = 973,
			total_tokens = 0, claimed_at = ?
		 WHERE request_id = 'req-dv'`, now); errExec != nil {
		t.Fatalf("seed dv: %v", errExec)
	}

	// Ca B — CPA ĐÃ CHO total: giữ nguyên, dù phép cộng lại ở đây ra số khác. Con
	// số của CPA đến từ thân gốc nên nó đúng hơn mọi suy diễn từ các cột đã rời
	// khỏi ngữ cảnh.
	seedLog(t, db, "req-x2", "key-h")
	registerAt(t, db, "req-x2", "key-h", "openai-compatible-genspark:apikey:g", now)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET input_tokens = 73188, output_tokens = 419,
			cache_read_tokens = 22094, cache_creation_tokens = 51092,
			total_tokens = 146793, claimed_at = ?
		 WHERE request_id = 'req-x2'`, now); errExec != nil {
		t.Fatalf("seed x2: %v", errExec)
	}

	if _, errDer := db.DeriveAttemptTotals(); errDer != nil {
		t.Fatalf("derive: %v", errDer)
	}
	if tok, _ := attemptTokens(t, db, "req-dv", 1); tok != 2+106 {
		t.Errorf("total trống: điền %d, muốn %d (in+out, KHÔNG đoán cache)", tok, 2+106)
	}
	if tok, _ := attemptTokens(t, db, "req-x2", 1); tok != 146793 {
		t.Errorf("total của CPA = %d, muốn giữ nguyên 146793 — tầng dọn không có hình"+
			" dạng usage nên không được ghi đè con số tính từ thân gốc", tok)
	}

	// Ca C — hết khoản mà total còn dương: phải XOÁ. Đây là hình dạng sau khi
	// BackfillUsageAttribution chuyển usage sang chủ thật — usage rời đi, các cột
	// thành phần về 0, total đứng lại và bảng log cộng lại số của lần gán sai.
	seedLog(t, db, "req-dead", "key-h")
	registerAt(t, db, "req-dead", "key-h", "claude:apikey:d2", now)
	if _, errDead := db.SQL().Exec(`
		UPDATE request_attempts SET input_tokens = 0, output_tokens = 0,
			cache_read_tokens = 0, cache_creation_tokens = 0, reasoning_tokens = 0,
			total_tokens = 500, claimed_at = ?
		 WHERE request_id = 'req-dead'`, now); errDead != nil {
		t.Fatalf("seed dead: %v", errDead)
	}
	if _, errDer2 := db.DeriveAttemptTotals(); errDer2 != nil {
		t.Fatalf("derive 2: %v", errDer2)
	}
	if tok, _ := attemptTokens(t, db, "req-dead", 1); tok != 0 {
		t.Errorf("total = %d sau khi hết khoản — số của lần gán cũ đứng lại và bảng"+
			" log cộng lại nó", tok)
	}

	// Chạy lần hai không đổi gì.
	changed, errDer2 := db.DeriveAttemptTotals()
	if errDer2 != nil {
		t.Fatalf("derive lần 2: %v", errDer2)
	}
	if changed != 0 {
		t.Errorf("lần 2 sửa %d hàng — không idempotent", changed)
	}
}

// Reaggregate KHÔNG ĐƯỢC xóa token vòng cứu vừa điền.
//
// Phát hiện trên live sau khi deploy Q56: tick janitor chạy q49 backfill đến
// XONG rồi Reaggregate đúng lúc q56 vừa ghi output_tokens = 2.495 cho hàng mà
// attempt 'abandoned' không token — Reaggregate ghi đè bằng SUM(attempts) = 0.
// Hai vòng dọn đánh nhau trong cùng một tick, kết quả của vòng sau xóa vòng trước.
func TestReaggregateKeepsRecoveredOutput(t *testing.T) {
	db := raTestDB(t)

	if _, errSeed := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, outcome, created_at, recovered_output_tokens, output_tokens)
		VALUES ('probe-agg', 'k', 'standard', 'failed', ?, 2495, 2495)`, Now()); errSeed != nil {
		t.Fatalf("seed log: %v", errSeed)
	}
	if _, errAttempt := db.RequestAttempts().Register(RegisterAttemptInput{
		RequestID: "probe-agg", KeyID: "k", UpstreamAccount: "claude:apikey:x",
	}); errAttempt != nil {
		t.Fatalf("register: %v", errAttempt)
	}
	if _, errMark := db.SQL().Exec(
		`UPDATE request_attempts SET outcome='abandoned' WHERE request_id='probe-agg'`,
	); errMark != nil {
		t.Fatalf("mark abandoned: %v", errMark)
	}

	if _, errAgg := db.ReaggregateRequestLogs(); errAgg != nil {
		t.Fatalf("reaggregate: %v", errAgg)
	}
	var out, rec, total int64
	if errRow := db.SQL().QueryRow(`SELECT COALESCE(output_tokens,0),
		COALESCE(recovered_output_tokens,0), COALESCE(total_tokens,0)
		FROM request_logs WHERE request_id='probe-agg'`).Scan(&out, &rec, &total); errRow != nil {
		t.Fatalf("read: %v", errRow)
	}
	if out != 2495 {
		t.Errorf("output_tokens = %d sau tổng hợp, muốn 2495 — vòng tổng hợp xóa token vòng cứu đã ghi", out)
	}
	if total < out {
		t.Errorf("total_tokens = %d nhỏ hơn cả output_tokens = %d", total, out)
	}

	// Host KHAI token: số của host thắng, phần cứu không cộng chồng.
	if _, errHost := db.SQL().Exec(
		`UPDATE request_attempts SET outcome='succeeded', output_tokens=100, total_tokens=100
		  WHERE request_id='probe-agg'`); errHost != nil {
		t.Fatalf("seed host token: %v", errHost)
	}
	if _, errAgg2 := db.ReaggregateRequestLogs(); errAgg2 != nil {
		t.Fatalf("reaggregate 2: %v", errAgg2)
	}
	var out2 int64
	if errRow := db.SQL().QueryRow(`SELECT COALESCE(output_tokens,0)
		FROM request_logs WHERE request_id='probe-agg'`).Scan(&out2); errRow != nil {
		t.Fatalf("read 2: %v", errRow)
	}
	if out2 != 100 {
		t.Errorf("host khai 100 mà output_tokens = %d — số host phải thắng", out2)
	}
}

// Backfill KHÔNG ĐƯỢC cưỡng chuyển usage đã gán ĐÚNG.
//
// Lỗi HIGH đo được trên DB thật 2026-08-30: findRightAttempt loại chỗ usage đang
// nằm ra khỏi danh sách ứng viên bằng `request_id <> ?`, nên nó LUÔN tìm một
// request khác. Chỉ cần có một lượt gọi song song cùng credential trong cửa sổ ±2s
// là usage gán đúng bị chuyển sang chủ sai — usage 16497 lệch 64ms bị chuyển sang
// attempt lệch 1914ms. Hậu quả: chuỗi attempt loạn (lượt đầu succeeded rồi vẫn còn
// lượt failed phía sau), 16 attempt succeeded không còn usage, hàng có in/out mà
// không thu được tiền.
func TestBackfillKeepsCorrectlyAttachedUsage(t *testing.T) {
	db := raTestDB(t)
	now := Now()

	// Hai request song song trên CÙNG credential, attempt cách nhau 1,85s —
	// đúng hình dạng c9c324b7 / acb5ba3b trên DB thật.
	seedAttempt := func(rid string, startedAt int64) {
		t.Helper()
		// seedLog truoc: request_attempts co khoa ngoi toi request_logs.
		seedLog(t, db, rid, "key-e")
		registerAt(t, db, rid, "key-e", "claude:apikey:same", startedAt)
		if _, errMark := db.SQL().Exec(
			`UPDATE request_attempts SET outcome = 'succeeded' WHERE request_id = ?`,
			rid); errMark != nil {
			t.Fatalf("mark %s: %v", rid, errMark)
		}
	}
	const baseTime = int64(1788040321893)
	seedAttempt("req-near", baseTime)     // lệch 64ms so với ref bên dưới
	seedAttempt("req-far", baseTime+1850) // lệch 1786ms

	// usage GÁN ĐÚNG cho req-near: ref chỉ lệch 64ms.
	ref := baseTime + 64
	if _, errUsage := db.SQL().Exec(`
		INSERT INTO usage_records (key_id, user_id, upstream_account, provider, model,
			input_tokens, output_tokens, cost, status, attempt_no, request_id,
			ref_requested_at, latency_ms, created_at)
		VALUES ('key-e', 'u_bf', 'claude:apikey:same', 'claude', 'claude-opus-5',
			87818, 8, 100, 'ok', 1, 'req-near', ?, 500, ?)`,
		ref, now); errUsage != nil {
		t.Fatalf("seed usage: %v", errUsage)
	}

	moved, errBackfill := db.BackfillUsageAttribution(100)
	if errBackfill != nil {
		t.Fatalf("backfill: %v", errBackfill)
	}
	if moved != 0 {
		t.Errorf("chuyển %d usage — usage đã gán ĐÚNG (lệch 64ms) không được chuyển sang lượt lệch 1786ms", moved)
	}
	var owner string
	if errRow := db.SQL().QueryRow(
		`SELECT request_id FROM usage_records WHERE input_tokens = 87818`).Scan(&owner); errRow != nil {
		t.Fatalf("read owner: %v", errRow)
	}
	if owner != "req-near" {
		t.Errorf("usage đổi chủ sang %q — phải ở req-near", owner)
	}

	// Ngược lại: usage gán SAI THẬT (ref sát req-far, đang nằm ở req-near) PHẢI
	// được chuyển. Không có vế này thì bản sửa chỉ là "tắt hàm".
	if _, errWrong := db.SQL().Exec(`
		UPDATE usage_records SET ref_requested_at = ? WHERE input_tokens = 87818`,
		baseTime+1850+30); errWrong != nil {
		t.Fatalf("seed sai chủ: %v", errWrong)
	}
	if errCursor := db.Settings().SetInt(SettingBackfillCursor, 0); errCursor != nil {
		t.Fatalf("reset cursor: %v", errCursor)
	}
	movedBack, errBack2 := db.BackfillUsageAttribution(100)
	if errBack2 != nil {
		t.Fatalf("backfill 2: %v", errBack2)
	}
	if movedBack != 1 {
		t.Errorf("chuyển %d usage — usage gán SAI thật phải được chuyển đúng 1", movedBack)
	}
	if errRow := db.SQL().QueryRow(
		`SELECT request_id FROM usage_records WHERE input_tokens = 87818`).Scan(&owner); errRow != nil {
		t.Fatalf("read owner 2: %v", errRow)
	}
	if owner != "req-far" {
		t.Errorf("usage sai chủ không được sửa: đang ở %q, phải là req-far", owner)
	}
}

// TestReaggregateDoesNotDoubleCountRecovered khoá lỗi MEDIUM đo được trên DB thật
// 2026-08-30: total_tokens cộng recovered_input + recovered_output VÔ ĐIỀU KIỆN,
// trong khi attempt đã mang số thật. Nguyên do là usage về MUỘN đi qua
// RequestAttempts().Claim chứ không qua AttachUsage (nơi có vế trừ recovered), nên
// cột cứu nằm lại. 21 hàng có total vượt in+out+cache, thừa 80.827 token, 20/21
// hàng thừa ĐÚNG BẰNG phần cứu. Hàng 47196: attempt SUM 183.339, recovered_output
// 6, total ghi 183.345, trong khi usage khai đủ 183.333/6 và billed=1.
func TestReaggregateDoesNotDoubleCountRecovered(t *testing.T) {
	db := raTestDB(t)

	seedLog(t, db, "probe-dbl", "key-e")
	if _, errSeed := db.SQL().Exec(`UPDATE request_logs
		   SET recovered_output_tokens = 6, recovered_input_tokens = 0
		 WHERE request_id = 'probe-dbl'`); errSeed != nil {
		t.Fatalf("seed recovered: %v", errSeed)
	}
	registerAt(t, db, "probe-dbl", "key-e", "claude:apikey:d", Now())
	// Attempt mang số THẬT cho CẢ HAI chiều — đúng hình dạng hàng 47196.
	if _, errHost := db.SQL().Exec(`UPDATE request_attempts
		   SET outcome = 'succeeded', input_tokens = 183333, output_tokens = 6,
		       total_tokens = 183339, claimed_at = ?
		 WHERE request_id = 'probe-dbl'`, Now()); errHost != nil {
		t.Fatalf("seed attempt: %v", errHost)
	}

	if _, errAgg := db.ReaggregateRequestLogs(); errAgg != nil {
		t.Fatalf("reaggregate: %v", errAgg)
	}
	var in, out, total int64
	if errRow := db.SQL().QueryRow(`SELECT COALESCE(input_tokens,0),
		COALESCE(output_tokens,0), COALESCE(total_tokens,0)
		FROM request_logs WHERE request_id = 'probe-dbl'`).
		Scan(&in, &out, &total); errRow != nil {
		t.Fatalf("read: %v", errRow)
	}
	if total != 183339 {
		t.Errorf("total_tokens = %d, muốn 183339 — phần cứu bị cộng chồng lên số thật", total)
	}
	if total < in+out {
		t.Errorf("total = %d nhỏ hơn in+out = %d", total, in+out)
	}

	// Chiều RA còn trống thì phần cứu VẪN phải được cộng: đó là lý do vế cộng
	// tồn tại, và bản sửa không được đánh mất nó.
	seedLog(t, db, "probe-gap", "key-e")
	if _, errGap := db.SQL().Exec(`UPDATE request_logs
		   SET recovered_output_tokens = 2495 WHERE request_id = 'probe-gap'`); errGap != nil {
		t.Fatalf("seed gap: %v", errGap)
	}
	registerAt(t, db, "probe-gap", "key-e", "claude:apikey:g", Now())
	if _, errAb := db.SQL().Exec(`UPDATE request_attempts
		   SET outcome = 'abandoned' WHERE request_id = 'probe-gap'`); errAb != nil {
		t.Fatalf("mark abandoned: %v", errAb)
	}
	if _, errAgg2 := db.ReaggregateRequestLogs(); errAgg2 != nil {
		t.Fatalf("reaggregate 2: %v", errAgg2)
	}
	var gapOut, gapTotal int64
	if errRow := db.SQL().QueryRow(`SELECT COALESCE(output_tokens,0),
		COALESCE(total_tokens,0) FROM request_logs WHERE request_id = 'probe-gap'`).
		Scan(&gapOut, &gapTotal); errRow != nil {
		t.Fatalf("read gap: %v", errRow)
	}
	if gapOut != 2495 || gapTotal != 2495 {
		t.Errorf("khoảng trống: out = %d total = %d, muốn 2495/2495 — phần cứu phải điền vào chỗ host không khai",
			gapOut, gapTotal)
	}
}
