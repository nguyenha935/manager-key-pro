package billing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// priceGPT4o pins a simple rate so the arithmetic in these tests is exact:
// 1_000_000 micro-credit per 1M tokens in each direction means cost == tokens.
func priceGPT4o(t *testing.T, db *store.DB) {
	t.Helper()
	if errPrice := UpdatePrice(db, Price{
		Model: "gpt-4o", InputPerMtok: 1_000_000, OutputPerMtok: 1_000_000,
		ReasoningPerMtok: 1_000_000, HoldMultiplier: 1.5,
	}); errPrice != nil {
		t.Fatalf("seed price: %v", errPrice)
	}
}

// TestComputeCostScaledOnlyTouchesMoney: the multiplier scales the micro-credit
// figure and nothing else, and scaling happens before the final division so the
// truncation error is not compounded.
func TestComputeCostScaledOnlyTouchesMoney(t *testing.T) {
	price := Price{Model: "gpt-4o", InputPerMtok: 1_000_000, OutputPerMtok: 1_000_000}
	rec := tokenUsage("key_x", "openai:api:a1", 1000)

	if got := ComputeCost(rec, price); got != 1000 {
		t.Fatalf("unscaled cost = %d, want 1000", got)
	}
	for _, tc := range []struct {
		mult float64
		want int64
	}{
		{1, 1000}, {1.5, 1500}, {0.5, 500}, {0.75, 750}, {0, 1000}, {-2, 1000},
	} {
		if got := ComputeCostScaled(rec, price, tc.mult); got != tc.want {
			t.Errorf("cost at multiplier %v = %d, want %d", tc.mult, got, tc.want)
		}
	}

	// Token counts are untouched by construction — the record is the input, not
	// the output — so assert the record still reports what the upstream said.
	if rec.Detail.TotalTokens != 1000 {
		t.Errorf("token count mutated: %d", rec.Detail.TotalTokens)
	}
}

// TestChargeAppliesProviderAndKeyMultipliers is the end-to-end figure: a 1.5x
// provider markup and a 0.5x customer discount land as 0.75x on the charge,
// while the token counts recorded stay exactly as reported.
func TestChargeAppliesProviderAndKeyMultipliers(t *testing.T) {
	db := newTestDB(t)
	priceGPT4o(t, db)
	key, pkg := seedKeyWithPackage(t, db, 1_000_000)

	if errSet := db.PriceMultipliers().Set(store.MultiplierScopeProvider,
		"openai", 1.5, "cost of goods"); errSet != nil {
		t.Fatalf("set provider multiplier: %v", errSet)
	}
	if errSet := db.PriceMultipliers().Set(store.MultiplierScopeKey,
		key.ID, 0.5, "loyal customer"); errSet != nil {
		t.Fatalf("set key multiplier: %v", errSet)
	}

	registerAttempt(t, db, "req-mult", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-mult", key)

	result, errCharge := Charge(db, tokenUsage(key.ID, "openai:api:a1", 1000))
	if errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}
	if result.CostMicro != 750 {
		t.Fatalf("cost = %d, want 750 (1000 x 1.5 x 0.5)", result.CostMicro)
	}
	// The package is token-dimension: its spend is TOKENS, which the multiplier
	// must never touch.
	if result.UnitSpend != 1000 {
		t.Errorf("unit spend = %d, want 1000 tokens (a price factor is not a meter)", result.UnitSpend)
	}
	if used := packageUsed(t, db, pkg.ID); used != 1000 {
		t.Errorf("package used = %d, want 1000 tokens", used)
	}

	// The recorded usage row carries the scaled money and the raw tokens.
	var cost, inTok, outTok, totalTok int64
	if errRow := db.SQL().QueryRow(`
		SELECT cost, input_tokens, output_tokens, COALESCE(cached_tokens,0)
		FROM usage_records WHERE key_id = ?`, key.ID).
		Scan(&cost, &inTok, &outTok, &totalTok); errRow != nil {
		t.Fatalf("read usage row: %v", errRow)
	}
	if cost != 750 {
		t.Errorf("usage_records.cost = %d, want 750", cost)
	}
	if inTok != 500 || outTok != 500 {
		t.Errorf("tokens = %d/%d, want 500/500 unscaled", inTok, outTok)
	}
}

// TestChargeWithoutMultipliersIsUnchanged is the no-regression guard: with an
// empty price_multipliers table the charge is the plain resolved rate.
func TestChargeWithoutMultipliersIsUnchanged(t *testing.T) {
	db := newTestDB(t)
	priceGPT4o(t, db)
	key, _ := seedKeyWithPackage(t, db, 1_000_000)

	registerAttempt(t, db, "req-plain", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-plain", key)

	result, errCharge := Charge(db, tokenUsage(key.ID, "openai:api:a1", 1000))
	if errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}
	if result.CostMicro != 1000 {
		t.Fatalf("cost = %d, want 1000 with no multipliers set", result.CostMicro)
	}
}

// TestChargeProviderMultiplierOnly: the provider factor applies to every key,
// including one with no per-key row.
func TestChargeProviderMultiplierOnly(t *testing.T) {
	db := newTestDB(t)
	priceGPT4o(t, db)
	key, _ := seedKeyWithPackage(t, db, 1_000_000)
	if errSet := db.PriceMultipliers().Set(store.MultiplierScopeProvider, "openai", 2, ""); errSet != nil {
		t.Fatalf("set: %v", errSet)
	}

	registerAttempt(t, db, "req-prov", key.ID, "openai:api:a1")
	mustPlaceHold(t, db, "req-prov", key)

	result, errCharge := Charge(db, tokenUsage(key.ID, "openai:api:a1", 1000))
	if errCharge != nil {
		t.Fatalf("charge: %v", errCharge)
	}
	if result.CostMicro != 2000 {
		t.Fatalf("cost = %d, want 2000 (provider 2x)", result.CostMicro)
	}
}
