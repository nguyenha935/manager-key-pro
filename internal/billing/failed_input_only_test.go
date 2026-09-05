package billing

import "testing"

// A failed or canceled input-only attempt must keep its evidence without
// turning a large prompt into a customer debit.
func TestChargeFailedInputOnlyIsFree(t *testing.T) {
	db := newTestDB(t)
	key, _ := seedKeyWithPackage(t, db, 100_000_000)
	registerAttempt(t, db, "req-input-only-fail", key.ID, "openai:api:a1")

	rec := UsageRecord{APIKey: key.ID, AuthID: "openai:api:a1", Failed: true, Model: "gpt-4o"}
	rec.Detail.InputTokens = 380_561
	rec.Detail.TotalTokens = 380_561
	rec.Failure.StatusCode = 499
	rec.Failure.Body = "context canceled"

	result, errCharge := Charge(db, rec)
	if errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}
	if result.Billed || result.CostMicro != 0 || len(result.Charged) != 0 {
		t.Fatalf("failed input-only record was charged: %+v", result)
	}

	var input, output, cost int64
	var billed int
	if errRow := db.SQL().QueryRow(`SELECT input_tokens, output_tokens, cost, billed
		FROM usage_records WHERE request_id = ?`, "req-input-only-fail").
		Scan(&input, &output, &cost, &billed); errRow != nil {
		t.Fatalf("read usage: %v", errRow)
	}
	if input != 380_561 || output != 0 || cost != 0 || billed != 0 {
		t.Fatalf("usage changed or charged: in=%d out=%d cost=%d billed=%d",
			input, output, cost, billed)
	}
}
