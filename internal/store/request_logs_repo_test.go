package store

import (
	"path/filepath"
	"sync"
	"testing"
)

func logTestDB(t *testing.T) *DB {
	t.Helper()
	db, errOpen := Open(filepath.Join(t.TempDir(), "logs.db"))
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

// TestOneCallThreeAttemptsOneLogRow is the headline requirement: a call that
// falls back twice produces exactly one primary row and three attempt rows.
func TestOneCallThreeAttemptsOneLogRow(t *testing.T) {
	db := logTestDB(t)

	if errOpen := db.RequestLogs().Open(OpenLogInput{
		RequestID: "req-fb", TraceID: "trace-1", KeyID: "key-1", UserID: "user-1",
		ModelRequested: "gpt-5", SourceFormat: "openai", Stream: true,
	}); errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}

	// Three attempts across two credentials, as a real fallback chain looks.
	for _, auth := range []string{"openai:api:a1", "openai:api:a2", "anthropic:api:b1"} {
		if _, errRegister := db.RequestAttempts().Register(RegisterAttemptInput{
			RequestID: "req-fb", KeyID: "key-1", UpstreamAccount: auth, Model: "gpt-5(16384)",
		}); errRegister != nil {
			t.Fatalf("register %s: %v", auth, errRegister)
		}
	}

	// Only the last one succeeded, so only it reports tokens.
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: "req-fb", Provider: "anthropic", ModelServed: "claude-sonnet",
		TotalTokens: 900, Cost: 4500, QuotaCharged: 900, Status: "ok",
	}); errAttach != nil {
		t.Fatalf("attach: %v", errAttach)
	}
	if errFinal := db.RequestLogs().Finalize(FinalizeInput{
		RequestID: "req-fb", Outcome: "succeeded", LatencyMs: 2400,
	}); errFinal != nil {
		t.Fatalf("finalize: %v", errFinal)
	}

	var rows int
	if errRow := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM request_logs WHERE request_id = ?`, "req-fb").Scan(&rows); errRow != nil {
		t.Fatalf("count rows: %v", errRow)
	}
	if rows != 1 {
		t.Errorf("primary rows = %d, want exactly 1 per logical call", rows)
	}

	attempts, errList := db.RequestAttempts().ListByRequest("req-fb")
	if errList != nil {
		t.Fatalf("list attempts: %v", errList)
	}
	if len(attempts) != 3 {
		t.Errorf("attempt rows = %d, want 3", len(attempts))
	}
	for i, a := range attempts {
		if a.AttemptNo != i+1 {
			t.Errorf("attempt order broken at %d: attempt_no=%d", i, a.AttemptNo)
		}
	}

	logRow, errLoad := db.RequestLogs().ByRequestID("req-fb")
	if errLoad != nil {
		t.Fatalf("load log: %v", errLoad)
	}
	if logRow.Outcome != "succeeded" {
		t.Errorf("outcome = %q, want succeeded", logRow.Outcome)
	}
	if logRow.TotalTokens != 900 || logRow.Cost != 4500 {
		t.Errorf("tokens=%d cost=%d, want 900/4500", logRow.TotalTokens, logRow.Cost)
	}
	if logRow.TraceID != "trace-1" {
		t.Errorf("trace_id = %q, want trace-1", logRow.TraceID)
	}
	if !logRow.Stream {
		t.Error("stream flag lost")
	}
}

// TestLogWritesAreOrderIndependent is the race the hooks actually have:
// request.complete runs in its own goroutine and can beat the usage record.
func TestLogWritesAreOrderIndependent(t *testing.T) {
	db := logTestDB(t)

	// Finalize FIRST, with no Open having run at all.
	if errFinal := db.RequestLogs().Finalize(FinalizeInput{
		RequestID: "req-reorder", Outcome: "succeeded", LatencyMs: 100,
	}); errFinal != nil {
		t.Fatalf("finalize first: %v", errFinal)
	}
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: "req-reorder", TotalTokens: 500, Cost: 2500, Status: "ok",
	}); errAttach != nil {
		t.Fatalf("attach second: %v", errAttach)
	}
	if errOpen := db.RequestLogs().Open(OpenLogInput{
		RequestID: "req-reorder", KeyID: "key-1", TraceID: "trace-2", ModelRequested: "gpt-5",
	}); errOpen != nil {
		t.Fatalf("open last: %v", errOpen)
	}

	logRow, errLoad := db.RequestLogs().ByRequestID("req-reorder")
	if errLoad != nil {
		t.Fatalf("load: %v", errLoad)
	}
	// Every writer's data must be present regardless of arrival order, and the
	// late Open must not wipe the terminal outcome.
	if logRow.Outcome != "succeeded" {
		t.Errorf("outcome = %q, want succeeded (a late Open must not reset it)", logRow.Outcome)
	}
	if logRow.TotalTokens != 500 {
		t.Errorf("tokens = %d, want 500", logRow.TotalTokens)
	}
	if logRow.KeyID != "key-1" || logRow.TraceID != "trace-2" {
		t.Errorf("open data lost: key=%q trace=%q", logRow.KeyID, logRow.TraceID)
	}

	var rows int
	if errRow := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM request_logs WHERE request_id = ?`, "req-reorder").Scan(&rows); errRow != nil {
		t.Fatalf("count: %v", errRow)
	}
	if rows != 1 {
		t.Errorf("rows = %d, want 1 (upsert must not duplicate)", rows)
	}
}

// TestAttachUsageAccumulatesTokens covers PublishAdditionalModel: several usage
// records for one execution must sum, not overwrite.
func TestAttachUsageAccumulatesTokens(t *testing.T) {
	db := logTestDB(t)
	if errOpen := db.RequestLogs().Open(OpenLogInput{
		RequestID: "req-multi", KeyID: "key-1",
	}); errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}

	for _, tokens := range []int64{100, 250, 50} {
		if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
			RequestID: "req-multi", TotalTokens: tokens, Cost: tokens * 5, QuotaCharged: tokens,
		}); errAttach != nil {
			t.Fatalf("attach %d: %v", tokens, errAttach)
		}
	}

	logRow, errLoad := db.RequestLogs().ByRequestID("req-multi")
	if errLoad != nil {
		t.Fatalf("load: %v", errLoad)
	}
	if logRow.TotalTokens != 400 {
		t.Errorf("tokens = %d, want 400 (100+250+50 must accumulate)", logRow.TotalTokens)
	}
	if logRow.Cost != 2000 {
		t.Errorf("cost = %d, want 2000", logRow.Cost)
	}
	if logRow.QuotaCharged != 400 {
		t.Errorf("quota_charged = %d, want 400", logRow.QuotaCharged)
	}
}

// TestModelServedKeepsVerbatimName is P7 case 19: prefixes and suffixes must
// survive into the log.
func TestModelServedKeepsVerbatimName(t *testing.T) {
	db := logTestDB(t)
	if errOpen := db.RequestLogs().Open(OpenLogInput{
		RequestID: "req-verbatim", KeyID: "key-1", ModelRequested: "cx/gpt-5(16384)",
	}); errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: "req-verbatim", ModelServed: "cx/gpt-5-high", TotalTokens: 10,
	}); errAttach != nil {
		t.Fatalf("attach: %v", errAttach)
	}
	logRow, errLoad := db.RequestLogs().ByRequestID("req-verbatim")
	if errLoad != nil {
		t.Fatalf("load: %v", errLoad)
	}
	if logRow.ModelRequested != "cx/gpt-5(16384)" {
		t.Errorf("model_requested = %q, want the verbatim name with prefix and suffix",
			logRow.ModelRequested)
	}
	if logRow.ModelServed != "cx/gpt-5-high" {
		t.Errorf("model_served = %q, want cx/gpt-5-high", logRow.ModelServed)
	}
}

// TestTraceGroupsMultipleExecutions covers the multi-RequestID case: one HTTP
// call whose handler runs several model executions.
func TestTraceGroupsMultipleExecutions(t *testing.T) {
	db := logTestDB(t)

	for _, reqID := range []string{"exec-1", "exec-2", "exec-3"} {
		if errOpen := db.RequestLogs().Open(OpenLogInput{
			RequestID: reqID, TraceID: "trace-shared", KeyID: "key-1",
		}); errOpen != nil {
			t.Fatalf("open %s: %v", reqID, errOpen)
		}
	}
	// An execution with no trace id (a non-AI path) must stand alone.
	if errOpen := db.RequestLogs().Open(OpenLogInput{
		RequestID: "exec-alone", KeyID: "key-1",
	}); errOpen != nil {
		t.Fatalf("open alone: %v", errOpen)
	}

	grouped, errList := db.RequestLogs().ListByTrace("trace-shared")
	if errList != nil {
		t.Fatalf("list by trace: %v", errList)
	}
	if len(grouped) != 3 {
		t.Errorf("trace group = %d rows, want 3", len(grouped))
	}

	all, errAll := db.RequestLogs().ListByKey("key-1", 50)
	if errAll != nil {
		t.Fatalf("list by key: %v", errAll)
	}
	if len(all) != 4 {
		t.Errorf("key list = %d rows, want 4 (the untraced row still appears)", len(all))
	}
}

// TestPurgeKeepsRowsAndAccounting is the retention guarantee: content goes, the
// billing row and its attempts stay.
func TestPurgeKeepsRowsAndAccounting(t *testing.T) {
	db := logTestDB(t)
	now := Now()

	if errOpen := db.RequestLogs().Open(OpenLogInput{
		RequestID: "req-purge", KeyID: "key-1", Mode: "full",
		RequestExcerpt: "the user's private prompt", PurgeAfter: now - 1000,
	}); errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID: "req-purge", TotalTokens: 700, Cost: 3500, QuotaCharged: 700,
	}); errAttach != nil {
		t.Fatalf("attach: %v", errAttach)
	}
	if _, errRegister := db.RequestAttempts().Register(RegisterAttemptInput{
		RequestID: "req-purge", KeyID: "key-1", UpstreamAccount: "auth-1",
	}); errRegister != nil {
		t.Fatalf("register: %v", errRegister)
	}

	purged, errPurge := db.RequestLogs().PurgeExpired()
	if errPurge != nil {
		t.Fatalf("purge: %v", errPurge)
	}
	if purged != 1 {
		t.Errorf("purged = %d, want 1", purged)
	}

	logRow, errLoad := db.RequestLogs().ByRequestID("req-purge")
	if errLoad != nil {
		t.Fatalf("row was deleted by purge: %v", errLoad)
	}
	if logRow.RequestExcerpt != "" {
		t.Errorf("customer content survived the TTL: %q", logRow.RequestExcerpt)
	}
	if logRow.TotalTokens != 700 || logRow.Cost != 3500 {
		t.Errorf("accounting lost: tokens=%d cost=%d, want 700/3500",
			logRow.TotalTokens, logRow.Cost)
	}
	attempts, errList := db.RequestAttempts().ListByRequest("req-purge")
	if errList != nil {
		t.Fatalf("list attempts: %v", errList)
	}
	if len(attempts) != 1 {
		t.Errorf("attempt rows after purge = %d, want 1", len(attempts))
	}
}

// TestConcurrentLogWritesStaySingleRow hammers the upsert from several writers.
func TestConcurrentLogWritesStaySingleRow(t *testing.T) {
	db := logTestDB(t)

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		if errOpen := db.RequestLogs().Open(OpenLogInput{
			RequestID: "req-conc", KeyID: "key-1", TraceID: "trace-c",
		}); errOpen != nil {
			t.Errorf("open: %v", errOpen)
		}
	}()
	go func() {
		defer wg.Done()
		if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
			RequestID: "req-conc", TotalTokens: 300, Cost: 1500,
		}); errAttach != nil {
			t.Errorf("attach: %v", errAttach)
		}
	}()
	go func() {
		defer wg.Done()
		if errFinal := db.RequestLogs().Finalize(FinalizeInput{
			RequestID: "req-conc", Outcome: "succeeded",
		}); errFinal != nil {
			t.Errorf("finalize: %v", errFinal)
		}
	}()
	wg.Wait()

	var rows int
	if errRow := db.SQL().QueryRow(
		`SELECT COUNT(1) FROM request_logs WHERE request_id = ?`, "req-conc").Scan(&rows); errRow != nil {
		t.Fatalf("count: %v", errRow)
	}
	if rows != 1 {
		t.Errorf("rows = %d, want 1 under concurrent writers", rows)
	}
}

// TestKeyIDByRequestResolvesOwner backs the intercept_after lookup.
func TestKeyIDByRequestResolvesOwner(t *testing.T) {
	db := logTestDB(t)
	if errOpen := db.RequestLogs().Open(OpenLogInput{
		RequestID: "req-owner", KeyID: "key-owner",
	}); errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	keyID, errLookup := db.RequestLogs().KeyIDByRequest("req-owner")
	if errLookup != nil {
		t.Fatalf("lookup: %v", errLookup)
	}
	if keyID != "key-owner" {
		t.Errorf("key id = %q, want key-owner", keyID)
	}
	if _, errMissing := db.RequestLogs().KeyIDByRequest("req-nope"); errMissing == nil {
		t.Error("lookup of an unknown request succeeded")
	}
}
