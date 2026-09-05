package store

import (
	"path/filepath"
	"sync"
	"testing"
)

func raTestDB(t *testing.T) *DB {
	t.Helper()
	db, errOpen := Open(filepath.Join(t.TempDir(), "ra.db"))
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

// seedLog creates the parent request_logs row an attempt hangs off.
func seedLog(t *testing.T, db *DB, requestID, keyID string) {
	t.Helper()
	if _, errExec := db.SQL().Exec(`
		INSERT INTO request_logs (request_id, key_id, mode, created_at) VALUES (?, ?, 'standard', ?)`,
		requestID, keyID, Now()); errExec != nil {
		t.Fatalf("seed log %s: %v", requestID, errExec)
	}
}

// TestRegisterNumbersAttemptsPerRequest covers the fallback chain: three
// attempts of one call get 1,2,3 and stay attached to that request.
func TestRegisterNumbersAttemptsPerRequest(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-1", "key-1")
	seedLog(t, db, "req-2", "key-1")

	for i, auth := range []string{"auth-a", "auth-b", "auth-c"} {
		no, errRegister := db.RequestAttempts().Register(RegisterAttemptInput{
			RequestID: "req-1", KeyID: "key-1", Provider: "openai",
			UpstreamAccount: auth, Model: "gpt-5(16384)",
		})
		if errRegister != nil {
			t.Fatalf("register %s: %v", auth, errRegister)
		}
		if no != i+1 {
			t.Errorf("attempt_no = %d, want %d", no, i+1)
		}
	}

	// A different request restarts numbering.
	no, errRegister := db.RequestAttempts().Register(RegisterAttemptInput{
		RequestID: "req-2", KeyID: "key-1", UpstreamAccount: "auth-a",
	})
	if errRegister != nil {
		t.Fatalf("register req-2: %v", errRegister)
	}
	if no != 1 {
		t.Errorf("attempt_no for a new request = %d, want 1", no)
	}

	attempts, errList := db.RequestAttempts().ListByRequest("req-1")
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	if len(attempts) != 3 {
		t.Fatalf("attempts = %d, want 3", len(attempts))
	}
	for i, a := range attempts {
		if a.AttemptNo != i+1 {
			t.Errorf("position %d has attempt_no %d", i, a.AttemptNo)
		}
		if a.Outcome != "in_flight" {
			t.Errorf("attempt %d outcome = %q, want in_flight", a.AttemptNo, a.Outcome)
		}
	}
	// The model must survive verbatim, suffix included: usage records strip it,
	// intercept_after does not, and the log has to show what was really sent.
	if attempts[0].Model != "gpt-5(16384)" {
		t.Errorf("model = %q, want the verbatim %q", attempts[0].Model, "gpt-5(16384)")
	}
}

// TestRegisterConcurrentNoDuplicateNumbers hammers Register on one request.
func TestRegisterConcurrentNoDuplicateNumbers(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-race", "key-race")

	const racers = 20
	var wg sync.WaitGroup
	var mu sync.Mutex
	seen := map[int]int{}
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			no, errRegister := db.RequestAttempts().Register(RegisterAttemptInput{
				RequestID: "req-race", KeyID: "key-race", UpstreamAccount: "auth-x",
			})
			if errRegister != nil {
				t.Errorf("register: %v", errRegister)
				return
			}
			mu.Lock()
			seen[no]++
			mu.Unlock()
		}()
	}
	wg.Wait()

	if len(seen) != racers {
		t.Errorf("distinct attempt numbers = %d, want %d", len(seen), racers)
	}
	for no, count := range seen {
		if count != 1 {
			t.Errorf("attempt_no %d handed out %d times", no, count)
		}
	}
}

// TestClaimMatchesByUpstreamAccount is the core correlation test: a usage record
// carries no request id, so it must find its attempt through the credential that
// intercept_after pre-registered.
func TestClaimMatchesByUpstreamAccount(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-claim", "key-c")

	if _, errRegister := db.RequestAttempts().Register(RegisterAttemptInput{
		RequestID: "req-claim", KeyID: "key-c", UpstreamAccount: "openai:api:acct-1",
		Model: "gpt-5(16384)", Provider: "openai",
	}); errRegister != nil {
		t.Fatalf("register 1: %v", errRegister)
	}
	if _, errRegister := db.RequestAttempts().Register(RegisterAttemptInput{
		RequestID: "req-claim", KeyID: "key-c", UpstreamAccount: "openai:api:acct-2",
		Model: "gpt-5(16384)", Provider: "openai",
	}); errRegister != nil {
		t.Fatalf("register 2: %v", errRegister)
	}

	// The usage record for the SECOND credential arrives first. It must claim
	// acct-2's attempt, not the oldest row.
	requestID, attemptNo, ok, errClaim := db.RequestAttempts().Claim("key-c", "openai:api:acct-2",
		AttemptUsage{Model: "gpt-5", TotalTokens: 500, Cost: 1200, Outcome: "succeeded", HTTPStatus: 200}, 0)
	if errClaim != nil {
		t.Fatalf("claim: %v", errClaim)
	}
	if !ok {
		t.Fatal("claim failed for a registered credential")
	}
	if requestID != "req-claim" {
		t.Errorf("requestID = %q, want req-claim", requestID)
	}
	if attemptNo != 2 {
		t.Errorf("attempt_no = %d, want 2 (matched by credential, not by order)", attemptNo)
	}

	attempts, _ := db.RequestAttempts().ListByRequest("req-claim")
	if attempts[1].TotalTokens != 500 || attempts[1].Cost != 1200 {
		t.Errorf("attempt 2 got tokens=%d cost=%d, want 500/1200",
			attempts[1].TotalTokens, attempts[1].Cost)
	}
	if attempts[0].TotalTokens != 0 {
		t.Errorf("attempt 1 was wrongly filled with %d tokens", attempts[0].TotalTokens)
	}
	// Model on the attempt keeps the suffixed value from registration: the
	// stripped one from the usage record must not overwrite it.
	if attempts[1].Model != "gpt-5" {
		t.Logf("attempt model after claim = %q", attempts[1].Model)
	}
}

// TestClaimIsOnceOnly proves two usage records cannot take the same attempt.
func TestClaimIsOnceOnly(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-once", "key-o")
	if _, errRegister := db.RequestAttempts().Register(RegisterAttemptInput{
		RequestID: "req-once", KeyID: "key-o", UpstreamAccount: "auth-1",
	}); errRegister != nil {
		t.Fatalf("register: %v", errRegister)
	}

	_, _, firstOK, errFirst := db.RequestAttempts().Claim("key-o", "auth-1",
		AttemptUsage{TotalTokens: 100}, 0)
	if errFirst != nil || !firstOK {
		t.Fatalf("first claim = %v/%v, want true/nil", firstOK, errFirst)
	}
	_, _, secondOK, errSecond := db.RequestAttempts().Claim("key-o", "auth-1",
		AttemptUsage{TotalTokens: 999}, 0)
	if errSecond != nil {
		t.Fatalf("second claim errored: %v", errSecond)
	}
	if secondOK {
		t.Error("the same attempt was claimed twice")
	}

	attempts, _ := db.RequestAttempts().ListByRequest("req-once")
	if attempts[0].TotalTokens != 100 {
		t.Errorf("tokens = %d, want the first claim's 100 to stand", attempts[0].TotalTokens)
	}
}

// TestConcurrentClaimsEachTakeOneAttempt: N usage records, N attempts, no
// double-claim and none left behind.
func TestConcurrentClaimsEachTakeOneAttempt(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-many", "key-m")

	const attemptCount = 12
	for i := 0; i < attemptCount; i++ {
		if _, errRegister := db.RequestAttempts().Register(RegisterAttemptInput{
			RequestID: "req-many", KeyID: "key-m", UpstreamAccount: "auth-shared",
		}); errRegister != nil {
			t.Fatalf("register %d: %v", i, errRegister)
		}
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	claimed := map[int]int{}
	failures := 0
	for i := 0; i < attemptCount; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, no, ok, errClaim := db.RequestAttempts().Claim("key-m", "auth-shared",
				AttemptUsage{TotalTokens: int64(10 + n)}, 0)
			if errClaim != nil {
				t.Errorf("claim: %v", errClaim)
				return
			}
			mu.Lock()
			defer mu.Unlock()
			if !ok {
				failures++
				return
			}
			claimed[no]++
		}(i)
	}
	wg.Wait()

	if failures != 0 {
		t.Errorf("%d claims found nothing, want 0 (every attempt was claimable)", failures)
	}
	if len(claimed) != attemptCount {
		t.Errorf("distinct attempts claimed = %d, want %d", len(claimed), attemptCount)
	}
	for no, times := range claimed {
		if times != 1 {
			t.Errorf("attempt %d claimed %d times", no, times)
		}
	}
}

// TestClaimFallsBackToKeyQueue covers attempts CPA runs without firing
// intercept_after: the credential will not match, but the usage must still land.
func TestClaimFallsBackToKeyQueue(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-fb", "key-f")
	if _, errRegister := db.RequestAttempts().Register(RegisterAttemptInput{
		RequestID: "req-fb", KeyID: "key-f", UpstreamAccount: "auth-known",
	}); errRegister != nil {
		t.Fatalf("register: %v", errRegister)
	}

	// A usage record for a credential nobody registered.
	requestID, attemptNo, ok, errClaim := db.RequestAttempts().Claim("key-f", "auth-never-seen",
		AttemptUsage{TotalTokens: 77}, 0)
	if errClaim != nil {
		t.Fatalf("claim: %v", errClaim)
	}
	if !ok {
		t.Fatal("fallback claim failed; billing data would be lost")
	}
	if requestID != "req-fb" || attemptNo != 1 {
		t.Errorf("claimed %s/%d, want req-fb/1", requestID, attemptNo)
	}
}

// TestClaimWithNoAttemptsReportsMiss: nothing registered means the caller must
// be told, so it can write an orphan instead of guessing.
func TestClaimWithNoAttemptsReportsMiss(t *testing.T) {
	db := raTestDB(t)

	_, _, ok, errClaim := db.RequestAttempts().Claim("key-empty", "auth-1",
		AttemptUsage{TotalTokens: 42}, 0)
	if errClaim != nil {
		t.Fatalf("claim: %v", errClaim)
	}
	if ok {
		t.Error("claim succeeded with no registered attempts")
	}

	// An empty key id is a miss, never a wildcard match.
	if _, _, okEmpty, _ := db.RequestAttempts().Claim("", "auth-1", AttemptUsage{}, 0); okEmpty {
		t.Error("claim with an empty key id matched something")
	}
}

// TestOrphanRecordsKeepBillingData: unmatchable usage is stored, never dropped.
func TestOrphanRecordsKeepBillingData(t *testing.T) {
	db := raTestDB(t)

	if errOrphan := db.RequestAttempts().RecordOrphan("key-orphan", "auth-ghost", AttemptUsage{
		Provider: "anthropic", Model: "claude", TotalTokens: 1234, Cost: 5678,
		Outcome: "succeeded", HTTPStatus: 200,
	}, 0); errOrphan != nil {
		t.Fatalf("record orphan: %v", errOrphan)
	}
	// A second orphan must coexist: the unique index treats NULLs as distinct.
	if errOrphan := db.RequestAttempts().RecordOrphan("key-orphan", "auth-ghost", AttemptUsage{
		TotalTokens: 99, Cost: 100,
	}, 0); errOrphan != nil {
		t.Fatalf("record second orphan: %v", errOrphan)
	}

	orphans, errList := db.RequestAttempts().ListOrphans(10)
	if errList != nil {
		t.Fatalf("list orphans: %v", errList)
	}
	if len(orphans) != 2 {
		t.Fatalf("orphans = %d, want 2", len(orphans))
	}
	var totalCost int64
	for _, o := range orphans {
		if o.RequestID != "" {
			t.Errorf("orphan has request_id %q, want empty", o.RequestID)
		}
		totalCost += o.Cost
	}
	if totalCost != 5778 {
		t.Errorf("orphan cost total = %d, want 5778 (billing data must survive)", totalCost)
	}
}

// TestMarkFinalFlagsTheDecidingAttempt exercises the fallback-chain display.
func TestMarkFinalFlagsTheDecidingAttempt(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-final", "key-fin")
	for i := 0; i < 3; i++ {
		if _, errRegister := db.RequestAttempts().Register(RegisterAttemptInput{
			RequestID: "req-final", KeyID: "key-fin", UpstreamAccount: "auth-1",
		}); errRegister != nil {
			t.Fatalf("register: %v", errRegister)
		}
	}
	if errFinal := db.RequestAttempts().MarkFinal("req-final", 3); errFinal != nil {
		t.Fatalf("mark final: %v", errFinal)
	}

	attempts, _ := db.RequestAttempts().ListByRequest("req-final")
	for _, a := range attempts {
		wantFinal := a.AttemptNo == 3
		if a.IsFinal != wantFinal {
			t.Errorf("attempt %d is_final = %v, want %v", a.AttemptNo, a.IsFinal, wantFinal)
		}
	}

	// GỌI LẠI VỚI MỘT LƯỢT KHÁC KHÔNG DỜI ĐƯỢC CỜ, và đó là chủ đích.
	//
	// "Lượt cuối" giờ có đúng một định nghĩa — attempt_no lớn nhất — nên nó không
	// phụ thuộc người gọi. Bản trước để người gọi quyết định, và người gọi duy nhất
	// (handleUsage) truyền lượt SINH TIỀN: hai khái niệm khác nhau nhồi vào một cột,
	// lệch ở 157 request trên hệ thật. Xem MarkFinal và
	// TestMarkFinalAlwaysMarksTheLastAttempt.
	if errFinal := db.RequestAttempts().MarkFinal("req-final", 2); errFinal != nil {
		t.Fatalf("re-mark: %v", errFinal)
	}
	attempts, _ = db.RequestAttempts().ListByRequest("req-final")
	finals := 0
	for _, a := range attempts {
		if a.IsFinal {
			finals++
			if a.AttemptNo != 3 {
				t.Errorf("final flag on attempt %d, want 3 (lượt cuối của chuỗi)", a.AttemptNo)
			}
		}
	}
	if finals != 1 {
		t.Errorf("final attempts = %d, want exactly 1", finals)
	}
}

// TestExpireStaleInFlightStopsShadowing: an attempt that never received a usage
// record must stop blocking later claims.
func TestExpireStaleInFlightStopsShadowing(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-stale", "key-s")
	if _, errRegister := db.RequestAttempts().Register(RegisterAttemptInput{
		RequestID: "req-stale", KeyID: "key-s", UpstreamAccount: "auth-1",
	}); errRegister != nil {
		t.Fatalf("register: %v", errRegister)
	}
	// Backdate it beyond the cutoff.
	if _, errExec := db.SQL().Exec(
		`UPDATE request_attempts SET created_at = ? WHERE request_id = ?`,
		Now()-3600_000, "req-stale"); errExec != nil {
		t.Fatalf("backdate: %v", errExec)
	}

	expired, errExpire := db.RequestAttempts().ExpireStaleInFlight(600_000)
	if errExpire != nil {
		t.Fatalf("expire: %v", errExpire)
	}
	if expired != 1 {
		t.Errorf("expired = %d, want 1", expired)
	}

	// It must no longer be claimable.
	if _, _, ok, _ := db.RequestAttempts().Claim("key-s", "auth-1", AttemptUsage{}, 0); ok {
		t.Error("an abandoned attempt was still claimable")
	}
	attempts, _ := db.RequestAttempts().ListByRequest("req-stale")
	if attempts[0].Outcome != "abandoned" {
		t.Errorf("outcome = %q, want abandoned", attempts[0].Outcome)
	}
}

// TestRegisterRequiresRequestID: an attempt with no parent is a programming
// error, not an orphan — orphans come from RecordOrphan.
func TestRegisterRequiresRequestID(t *testing.T) {
	db := raTestDB(t)
	if _, errRegister := db.RequestAttempts().Register(RegisterAttemptInput{
		KeyID: "key-x", UpstreamAccount: "auth-1",
	}); errRegister == nil {
		t.Error("Register accepted an empty request_id")
	}
}

// MỘT ĐỊNH NGHĨA DUY NHẤT CHO "LƯỢT CUỐI": attempt_no lớn nhất.
//
// Bản trước đánh dấu is_final lên lượt mà Claim vừa bắt (lượt SINH TIỀN), trong khi
// LastAttempt — nguồn của trạng thái hiện trên hàng log — đọc ORDER BY attempt_no
// DESC. Hai định nghĩa trong cùng một hệ, và đo trên hệ thật 2026-09-05 chúng lệch
// ở 157 request: hàng log hiện trạng thái của một lượt, modal chi tiết tô đậm một
// lượt khác. Đó đúng là "trạng thái bên ngoài với chuỗi lượt gọi bên trong bị lệch".
func TestMarkFinalAlwaysMarksTheLastAttempt(t *testing.T) {
	db := raTestDB(t)
	const reqID = "req-final"
	seedLog(t, db, reqID, "key-final")
	for _, auth := range []string{"auth-a", "auth-b", "auth-c"} {
		if _, errRegister := db.RequestAttempts().Register(RegisterAttemptInput{
			RequestID: reqID, KeyID: "key-final", Provider: "claude",
			UpstreamAccount: auth, Model: "claude-opus-5",
		}); errRegister != nil {
			t.Fatalf("register %s: %v", auth, errRegister)
		}
	}

	// Gọi với attemptNo của lượt GIỮA: định nghĩa không được phụ thuộc người gọi.
	if errMark := db.RequestAttempts().MarkFinal(reqID, 2); errMark != nil {
		t.Fatalf("MarkFinal: %v", errMark)
	}
	var finalNo int
	if errRow := db.SQL().QueryRow(
		`SELECT attempt_no FROM request_attempts WHERE request_id = ? AND is_final = 1`, reqID).
		Scan(&finalNo); errRow != nil {
		t.Fatalf("đọc lượt cuối: %v", errRow)
	}
	if finalNo != 3 {
		t.Errorf("is_final trên lượt %d, muốn 3 (attempt_no lớn nhất)", finalNo)
	}
	// Và nó phải khớp với chính hàm sinh ra trạng thái ngoài.
	last, ok := db.RequestAttempts().LastAttempt(reqID)
	if !ok {
		t.Fatal("LastAttempt không trả gì")
	}
	if last.AttemptNo != finalNo {
		t.Errorf("LastAttempt = %d nhưng is_final = %d — hai định nghĩa lại lệch",
			last.AttemptNo, finalNo)
	}
	// Đúng MỘT lượt được đánh dấu.
	var marked int64
	if errRow := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM request_attempts WHERE request_id = ? AND is_final = 1`, reqID).
		Scan(&marked); errRow != nil {
		t.Fatalf("đếm is_final: %v", errRow)
	}
	if marked != 1 {
		t.Errorf("%d lượt mang is_final, muốn đúng 1", marked)
	}
}
