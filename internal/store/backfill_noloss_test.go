package store

import (
	"testing"
)

// TestBackfillNeverLosesTokens là test của LỖI ĐÃ XẢY RA THẬT trên production:
// backfill cộng-trừ token tăng dần, chọn sai chủ (cửa sổ nới ±30s quá rộng), trừ
// khỏi hàng gốc mà không ai cộng lại → 9 hàng mất 1.974.146 token / 9,90 credit.
//
// Bất biến phải giữ: tổng token/tiền trên request_attempts LUÔN bằng tổng trên
// usage_records, trước và sau mọi lần dọn. usage_records là nguồn; không lô nào
// được làm bốc hơi số của nó.
func TestBackfillNeverLosesTokens(t *testing.T) {
	db := raTestDB(t)
	const cred = "claude:apikey:noloss01"
	base := Now()

	sumUsage := func() (int64, int64) {
		var tok, cost int64
		if errRow := db.SQL().QueryRow(`
			SELECT COALESCE(SUM(input_tokens+output_tokens),0), COALESCE(SUM(cost),0)
			  FROM usage_records`).Scan(&tok, &cost); errRow != nil {
			t.Fatalf("sum usage: %v", errRow)
		}
		return tok, cost
	}
	sumAttempts := func() (int64, int64) {
		var tok, cost int64
		if errRow := db.SQL().QueryRow(`
			SELECT COALESCE(SUM(input_tokens+output_tokens),0), COALESCE(SUM(cost),0)
			  FROM request_attempts`).Scan(&tok, &cost); errRow != nil {
			t.Fatalf("sum attempts: %v", errRow)
		}
		return tok, cost
	}

	// Hình dạng đã gây lỗi: usage có mốc bắt đầu lệch 5,3 giây so với attempt
	// thật của nó — ngoài ±2s. Cửa sổ nới ±30s từng bắt attempt của REQUEST KHÁC
	// làm chủ rồi trừ mất số của hàng này.
	seedLog(t, db, "req-far1", "key-nl")
	seedLog(t, db, "req-far2", "key-nl")
	registerAt(t, db, "req-far1", "key-nl", cred, base)
	registerAt(t, db, "req-far2", "key-nl", cred, base+20_000)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET input_tokens = 201603, output_tokens = 33,
			total_tokens = 201636, cost = 1008840, claimed_at = ?, outcome = 'succeeded'
		 WHERE request_id = 'req-far1' AND attempt_no = 1`, base+5_300); errExec != nil {
		t.Fatalf("seed far1: %v", errExec)
	}
	// usage của req-far1, mốc bắt đầu lệch 5,3s so với started_at của nó.
	seedUsage(t, db, "key-nl", cred, "req-far1", 1,
		base+9_000, 3_700, 201603, 1008840)
	if _, errExec := db.SQL().Exec(`
		UPDATE usage_records SET output_tokens = 33 WHERE request_id = 'req-far1'`); errExec != nil {
		t.Fatalf("seed far1 usage out: %v", errExec)
	}

	tokBefore, costBefore := sumUsage()
	if tokBefore == 0 {
		t.Fatal("fixture không có token")
	}

	// Dọn hết bảng theo lô nhỏ.
	for round := 0; round < 20 && !db.BackfillDone(); round++ {
		if _, errBatch := db.BackfillUsageAttribution(2); errBatch != nil {
			t.Fatalf("lô %d: %v", round+1, errBatch)
		}
	}

	tokUsage, costUsage := sumUsage()
	tokAtt, costAtt := sumAttempts()

	if tokUsage != tokBefore || costUsage != costBefore {
		t.Errorf("usage_records bị thay đổi: token %d→%d, cost %d→%d — nguồn không được sửa",
			tokBefore, tokUsage, costBefore, costUsage)
	}
	if tokAtt != tokUsage {
		t.Errorf("TOKEN BỐC HƠI: attempt có %d, usage có %d (lệch %d)",
			tokAtt, tokUsage, tokUsage-tokAtt)
	}
	if costAtt != costUsage {
		t.Errorf("TIỀN BỐC HƠI: attempt có %d, usage có %d (lệch %d)",
			costAtt, costUsage, costUsage-costAtt)
	}

	// Và sau khi tổng hợp lên hàng request, tổng vẫn phải khớp.
	if _, errAgg := db.ReaggregateRequestLogs(); errAgg != nil {
		t.Fatalf("reaggregate: %v", errAgg)
	}
	var tokLog, costLog int64
	if errRow := db.SQL().QueryRow(`
		SELECT COALESCE(SUM(input_tokens+output_tokens),0), COALESCE(SUM(cost),0)
		  FROM request_logs`).Scan(&tokLog, &costLog); errRow != nil {
		t.Fatalf("sum logs: %v", errRow)
	}
	if tokLog != tokUsage {
		t.Errorf("hàng request có %d token, usage có %d", tokLog, tokUsage)
	}
	if costLog != costUsage {
		t.Errorf("hàng request có %d cost, usage có %d", costLog, costUsage)
	}
}

// TestBackfillDoesNotStealAcrossRequests: usage lệch mốc quá xa thì PHẢI để
// nguyên, không được dồn sang request khác. Đây chính là cửa sổ ±30s đã bị bỏ.
func TestBackfillDoesNotStealAcrossRequests(t *testing.T) {
	db := raTestDB(t)
	const cred = "claude:apikey:nosteal"
	base := Now()

	seedLog(t, db, "req-own", "key-ns")
	seedLog(t, db, "req-other", "key-ns")
	registerAt(t, db, "req-own", "key-ns", cred, base)
	// Attempt của request KHÁC, cách 10 giây — trong ±30s cũ, ngoài ±2s.
	registerAt(t, db, "req-other", "key-ns", cred, base+10_000)
	if _, errExec := db.SQL().Exec(`
		UPDATE request_attempts SET input_tokens = 500, total_tokens = 500, cost = 1200,
			claimed_at = ?, outcome = 'succeeded'
		 WHERE request_id = 'req-own' AND attempt_no = 1`, base+6_000); errExec != nil {
		t.Fatalf("seed own: %v", errExec)
	}
	// usage của req-own, mốc lệch 6 giây so với started_at của nó.
	seedUsage(t, db, "key-ns", cred, "req-own", 1, base+9_000, 3_000, 500, 1200)

	for round := 0; round < 10 && !db.BackfillDone(); round++ {
		if _, errBatch := db.BackfillUsageAttribution(5); errBatch != nil {
			t.Fatalf("lô %d: %v", round+1, errBatch)
		}
	}

	var gotRID string
	if errRow := db.SQL().QueryRow(`
		SELECT request_id FROM usage_records LIMIT 1`).Scan(&gotRID); errRow != nil {
		t.Fatalf("read usage: %v", errRow)
	}
	if gotRID != "req-own" {
		t.Errorf("usage bị dồn sang %q — lệch mốc quá xa thì phải ĐỂ NGUYÊN, không đoán",
			gotRID)
	}
	ownTok, ownCost := attemptTokens(t, db, "req-own", 1)
	if ownTok != 500 || ownCost != 1200 {
		t.Errorf("req-own còn %d token / %d cost, muốn 500/1200", ownTok, ownCost)
	}
	otherTok, _ := attemptTokens(t, db, "req-other", 1)
	if otherTok != 0 {
		t.Errorf("req-other bị cộng %d token không phải của nó", otherTok)
	}
}
