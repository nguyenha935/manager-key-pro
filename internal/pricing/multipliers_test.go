package pricing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestEffectiveMultiplierDefaultsToOne: an empty table must not change any
// price. 1 is the identity, so billing behaves exactly as before the feature.
func TestEffectiveMultiplierDefaultsToOne(t *testing.T) {
	db := pricingTestDB(t)
	if got := EffectiveMultiplier(db, "anthropic", "", "key_abc"); got != 1 {
		t.Fatalf("multiplier = %v, want 1 with nothing configured", got)
	}
	// Empty identifiers are also a no-op rather than a lookup for "".
	if got := EffectiveMultiplier(db, "", "", ""); got != 1 {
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
			if got := EffectiveMultiplier(db, "anthropic", "", "key_abc"); got != tc.want {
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
	if got := EffectiveMultiplier(db, "openai", "", "key_other"); got != 1 {
		t.Fatalf("multiplier for unconfigured pair = %v, want 1", got)
	}
	if got := EffectiveMultiplier(db, "openai", "", "key_abc"); got != 0.5 {
		t.Fatalf("multiplier = %v, want 0.5 (key only)", got)
	}
	if got := EffectiveMultiplier(db, "anthropic", "", "key_other"); got != 1.5 {
		t.Fatalf("multiplier = %v, want 1.5 (provider only)", got)
	}
}

// Cậu chỉ ra: hệ số trong trang bảng giá là của KEY/OAUTH ĐÃ ADD VÀO CPA, không
// phải key của user. Scope 'upstream' mang đúng nghĩa đó, và nó nhân tiếp vào hệ
// số nhà cung cấp — một credential đắt trong một nhà cung cấp đã bị đánh dấu đắt
// thì phải cộng dồn cả hai quyết định, không được cái nào ghi đè cái nào.
func TestEffectiveMultiplierUpstreamScopeCompounds(t *testing.T) {
	db := pricingTestDB(t)
	const authID = "claude:apikey:fd74e9378020"
	if errSet := db.PriceMultipliers().Set(store.MultiplierScopeProvider, "claude", 1.5, ""); errSet != nil {
		t.Fatalf("set provider: %v", errSet)
	}
	if errSet := db.PriceMultipliers().Set(store.MultiplierScopeUpstream, authID, 2, ""); errSet != nil {
		t.Fatalf("set upstream: %v", errSet)
	}
	if errSet := db.PriceMultipliers().Set(store.MultiplierScopeKey, "key_abc", 0.5, ""); errSet != nil {
		t.Fatalf("set key: %v", errSet)
	}
	// 1.5 (nhà) × 2 (credential) × 0.5 (khách) = 1.5
	if got := EffectiveMultiplier(db, "claude", authID, "key_abc"); got != 1.5 {
		t.Errorf("ba scope phai nhan nhau ra 1.5, ra %v", got)
	}
	// Credential khác của cùng nhà: chỉ hệ số nhà áp.
	if got := EffectiveMultiplier(db, "claude", "claude:apikey:ea2322723ffa", ""); got != 1.5 {
		t.Errorf("credential khac phai ra 1.5, ra %v", got)
	}
	// Không truyền credential: hệ số credential không được áp bừa.
	if got := EffectiveMultiplier(db, "claude", "", ""); got != 1.5 {
		t.Errorf("khong co credential phai ra 1.5, ra %v", got)
	}
}
