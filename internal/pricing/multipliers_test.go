package pricing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestEffectiveMultiplierDefaultsToOne: an empty table must not change any
// price. 1 is the identity, so billing behaves exactly as before the feature.
func TestEffectiveMultiplierDefaultsToOne(t *testing.T) {
	db := pricingTestDB(t)
	if got := EffectiveMultiplier(db, "anthropic", "key_abc"); got != 1 {
		t.Fatalf("multiplier = %v, want 1 with nothing configured", got)
	}
	// Empty identifiers are also a no-op rather than a lookup for "".
	if got := EffectiveMultiplier(db, "", ""); got != 1 {
		t.Fatalf("multiplier = %v, want 1 for empty scopes", got)
	}
}

// TestEffectiveMultiplierScopes covers provider-only, key-only, and the product
// of the two.
func TestEffectiveMultiplierScopes(t *testing.T) {
	cases := []struct {
		name     string
		provider *float64
		key      *float64
		want     float64
	}{
		{"provider only", floatPtr(1.5), nil, 1.5},
		{"key only", nil, floatPtr(0.5), 0.5},
		{"both multiply", floatPtr(1.5), floatPtr(0.5), 0.75},
		{"both above one compound", floatPtr(2), floatPtr(3), 6},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := pricingTestDB(t)
			if tc.provider != nil {
				if errSet := db.PriceMultipliers().Set(store.MultiplierScopeProvider,
					"anthropic", *tc.provider, "markup"); errSet != nil {
					t.Fatalf("set provider: %v", errSet)
				}
			}
			if tc.key != nil {
				if errSet := db.PriceMultipliers().Set(store.MultiplierScopeKey,
					"key_abc", *tc.key, "discount"); errSet != nil {
					t.Fatalf("set key: %v", errSet)
				}
			}
			if got := EffectiveMultiplier(db, "anthropic", "key_abc"); got != tc.want {
				t.Fatalf("multiplier = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestEffectiveMultiplierIgnoresOtherScopeIDs: a multiplier belongs to the
// provider or key it names and must not leak onto its neighbours.
func TestEffectiveMultiplierIgnoresOtherScopeIDs(t *testing.T) {
	db := pricingTestDB(t)
	if errSet := db.PriceMultipliers().Set(store.MultiplierScopeProvider, "anthropic", 1.5, ""); errSet != nil {
		t.Fatalf("set: %v", errSet)
	}
	if errSet := db.PriceMultipliers().Set(store.MultiplierScopeKey, "key_abc", 0.5, ""); errSet != nil {
		t.Fatalf("set: %v", errSet)
	}
	if got := EffectiveMultiplier(db, "openai", "key_other"); got != 1 {
		t.Fatalf("multiplier for unconfigured pair = %v, want 1", got)
	}
	if got := EffectiveMultiplier(db, "openai", "key_abc"); got != 0.5 {
		t.Fatalf("multiplier = %v, want 0.5 (key only)", got)
	}
	if got := EffectiveMultiplier(db, "anthropic", "key_other"); got != 1.5 {
		t.Fatalf("multiplier = %v, want 1.5 (provider only)", got)
	}
}
