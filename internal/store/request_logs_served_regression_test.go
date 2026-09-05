package store

import "testing"

func TestAttachInputOnlyUsageDoesNotMarkCanceledRequestServed(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-canceled-input-only", "key-1")
	if _, errExec := db.SQL().Exec(`UPDATE request_logs
		SET outcome = 'canceled', error_code = 'client_canceled',
			error_type = 'client', request_bytes = 936182
		WHERE request_id = ?`, "req-canceled-input-only"); errExec != nil {
		t.Fatalf("seed canceled log: %v", errExec)
	}

	if errAttach := db.RequestLogs().AttachUsage(UsageUpdate{
		RequestID:      "req-canceled-input-only",
		InputTokens:    380561,
		TotalTokens:    380561,
		Status:         "failed",
		UpstreamServed: false,
		TokenSource:    "provider",
		TokenQuality:   "partial",
		BillingStatus:  "unverified",
	}); errAttach != nil {
		t.Fatalf("attach usage: %v", errAttach)
	}

	var outcome, code string
	var served int
	if errRow := db.SQL().QueryRow(`SELECT outcome, error_code, upstream_served
		FROM request_logs WHERE request_id = ?`, "req-canceled-input-only").
		Scan(&outcome, &code, &served); errRow != nil {
		t.Fatalf("read log: %v", errRow)
	}
	if outcome != "canceled" || code != "client_canceled" || served != 0 {
		t.Fatalf("input-only usage changed verdict: outcome=%q code=%q served=%d",
			outcome, code, served)
	}
}
