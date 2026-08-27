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

// TestReaggregatePreservesCanceled: client TỰ NGẮT là sự thật riêng, không được
// biến thành 'failed' khi không có lỗi upstream nào để nói. Con đã từng xoá sạch
// trạng thái này một lần — test khoá lại.
func TestReaggregatePreservesCanceled(t *testing.T) {
	db := raTestDB(t)
	now := Now()

	// A: client ngắt, mọi lượt bị bỏ, KHÔNG lỗi upstream ⇒ vẫn canceled.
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

	// B: client ngắt SAU KHI mọi lượt đều lỗi upstream ⇒ phải nói lỗi upstream,
	// không được che bằng "client ngắt".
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

	// C: client ngắt SAU KHI đã nhận token ⇒ đã phục vụ thật.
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
		var outcome string
		var code any
		var tok, in int64
		if errRow := db.SQL().QueryRow(`
			SELECT outcome, error_code, COALESCE(total_tokens,0), COALESCE(input_tokens,0)
			  FROM request_logs WHERE request_id = ?`, rid).
			Scan(&outcome, &code, &tok, &in); errRow != nil {
			t.Fatalf("read %s: %v", rid, errRow)
		}
		codeStr := ""
		if code != nil {
			codeStr, _ = code.(string)
		}
		return outcome, codeStr, tok, in
	}

	if oc, code, tok, in := read("req-cx"); oc != "canceled" || code != "client_canceled" {
		t.Errorf("client ngắt không lỗi upstream: outcome=%q code=%q — muốn canceled/client_canceled",
			oc, code)
	} else if tok != 0 || in != 0 {
		t.Errorf("hàng client_canceled mang token=%d in=%d — nhãn 'ngắt sớm' phải đi cùng 0 token",
			tok, in)
	}

	if oc, code, _, _ := read("req-cf"); oc != "failed" || code != "upstream_gateway_error" {
		t.Errorf("client ngắt sau khi upstream lỗi: outcome=%q code=%q — phải nói lỗi upstream, không che",
			oc, code)
	}

	if oc, code, tok, _ := read("req-cs"); oc != "succeeded" || code != "" {
		t.Errorf("client ngắt sau khi đã nhận token: outcome=%q code=%q — muốn succeeded, không nhãn lỗi",
			oc, code)
	} else if tok != 700 {
		t.Errorf("token = %d, muốn 700", tok)
	}
}

// TestDeriveAttemptTotalsMatchesParts: cột tổng là số DẪN XUẤT, phải luôn khớp
// các cột thành phần. Đây là bất biến mà lỗi "ngắt sớm mà vẫn có in/out" đã phá.
func TestDeriveAttemptTotalsMatchesParts(t *testing.T) {
	db := raTestDB(t)
	now := Now()
	seedLog(t, db, "req-dv", "key-h")
	registerAt(t, db, "req-dv", "key-h", "claude:apikey:d1", now)
	// Hình dạng thật của một lượt dùng cache: in nhỏ, phần lớn nằm ở cache.
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET input_tokens = 2, output_tokens = 106,
			cache_read_tokens = 751480, cache_creation_tokens = 973,
			total_tokens = 0, claimed_at = ?
		 WHERE request_id = 'req-dv'`, now); errExec != nil {
		t.Fatalf("seed dv: %v", errExec)
	}

	if _, errDer := db.DeriveAttemptTotals(); errDer != nil {
		t.Fatalf("derive: %v", errDer)
	}
	tok, _ := attemptTokens(t, db, "req-dv", 1)
	if tok != 2+106+751480+973 {
		t.Errorf("total_tokens = %d, muốn %d (in+out+cache_read+cache_creation)",
			tok, 2+106+751480+973)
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
