package store

import "testing"

func TestInputOnlyAttemptIsNotServed(t *testing.T) {
	db := raTestDB(t)
	seedLog(t, db, "req-input-only-attempt", "key-1")
	if _, errRegister := db.RequestAttempts().Register(RegisterAttemptInput{
		RequestID:       "req-input-only-attempt",
		KeyID:           "key-1",
		UpstreamAccount: "openai:api:a1",
	}); errRegister != nil {
		t.Fatalf("register: %v", errRegister)
	}
	_, _, ok, errClaim := db.RequestAttempts().Claim("key-1", "openai:api:a1", AttemptUsage{
		Outcome:     "failed",
		HTTPStatus:  499,
		InputTokens: 380561,
		TotalTokens: 380561,
	}, 0)
	if errClaim != nil || !ok {
		t.Fatalf("claim: ok=%v err=%v", ok, errClaim)
	}
	served, errServed := db.RequestAttempts().AnyOutputServed("req-input-only-attempt")
	if errServed != nil {
		t.Fatalf("served query: %v", errServed)
	}
	if served {
		t.Fatal("input-only failed attempt was marked served")
	}
}
