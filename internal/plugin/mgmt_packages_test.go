package plugin

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func total(v int64) *int64 { return &v }

// TestKeyStatePriority pins the label the per-key page shows. The server owns this
// vocabulary so the admin UI and the portal cannot drift apart.
func TestKeyStatePriority(t *testing.T) {
	const now int64 = 1_800_000_000_000

	activePkg := store.KeyPackage{
		QuotaMode: store.QuotaModeLifetime, Status: store.PackageActive,
		TotalAmount: total(100), UsedAmount: 10,
	}
	drainedPkg := store.KeyPackage{
		QuotaMode: store.QuotaModeLifetime, Status: store.PackageExhausted,
		TotalAmount: total(100), UsedAmount: 100,
	}
	waitingPkg := store.KeyPackage{
		QuotaMode: store.QuotaModeRolling, Status: store.PackageAwaitingRenewal,
		TotalAmount: total(100), UsedAmount: 100, WindowHours: 5,
	}

	cases := []struct {
		name     string
		key      store.Key
		packages []store.KeyPackage
		want     string
	}{
		{
			name: "revoked beats everything",
			key:  store.Key{Status: "revoked"},
			// Even with usable quota, a revoked key is revoked.
			packages: []store.KeyPackage{activePkg},
			want:     stateRevoked,
		},
		{
			name:     "suspended beats quota",
			key:      store.Key{Status: "suspended"},
			packages: []store.KeyPackage{activePkg},
			want:     stateSuspended,
		},
		{
			name:     "key expiry beats quota",
			key:      store.Key{Status: "active", ExpiresAt: now - 1},
			packages: []store.KeyPackage{activePkg},
			want:     stateExpired,
		},
		{
			name:     "usable package is active",
			key:      store.Key{Status: "active"},
			packages: []store.KeyPackage{drainedPkg, activePkg},
			want:     stateActive,
		},
		{
			name:     "no package at all",
			key:      store.Key{Status: "active"},
			packages: nil,
			want:     stateNoPackage,
		},
		{
			name: "only removed packages counts as none",
			key:  store.Key{Status: "active"},
			packages: []store.KeyPackage{
				{QuotaMode: store.QuotaModeLifetime, Status: store.PackageRemoved},
			},
			want: stateNoPackage,
		},
		{
			name:     "drained rolling package waits for its cycle",
			key:      store.Key{Status: "active"},
			packages: []store.KeyPackage{waitingPkg},
			want:     stateWaitingRenewal,
		},
		{
			name:     "all drained, none renewing",
			key:      store.Key{Status: "active"},
			packages: []store.KeyPackage{drainedPkg},
			want:     stateQuotaExhausted,
		},
		{
			name: "rolling package with no window is an admin mistake",
			key:  store.Key{Status: "active"},
			packages: []store.KeyPackage{
				{QuotaMode: store.QuotaModeRolling, Status: store.PackageExhausted,
					TotalAmount: total(10), UsedAmount: 10, WindowHours: 0},
			},
			want: stateInvalidAssignment,
		},
		{
			name: "a blocking package (total 0) is not usable quota",
			key:  store.Key{Status: "active"},
			packages: []store.KeyPackage{
				{QuotaMode: store.QuotaModeLifetime, Status: store.PackageActive,
					TotalAmount: total(0)},
			},
			want: stateQuotaExhausted,
		},
		{
			name: "unlimited package is active",
			key:  store.Key{Status: "active"},
			packages: []store.KeyPackage{
				{QuotaMode: store.QuotaModeLifetime, Status: store.PackageActive, TotalAmount: nil},
			},
			want: stateActive,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := keyState(tc.key, tc.packages, now); got != tc.want {
				t.Errorf("keyState = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestPackageViewDerivesDisplayFields checks the server computes what the UI used
// to compute in four different places.
func TestPackageViewDerivesDisplayFields(t *testing.T) {
	t.Run("bounded package reports remaining and percent", func(t *testing.T) {
		view := toPackageView(store.KeyPackage{
			QuotaMode: store.QuotaModeLifetime, Dimension: store.DimensionToken,
			Status: store.PackageActive, TotalAmount: total(1000), UsedAmount: 250,
		})
		if view.Remaining == nil || *view.Remaining != 750 {
			t.Errorf("remaining = %v, want 750", view.Remaining)
		}
		if view.UsedPercent != 25 {
			t.Errorf("used_percent = %d, want 25", view.UsedPercent)
		}
		if view.Unlimited {
			t.Error("bounded package reported as unlimited")
		}
	})

	t.Run("unlimited package has no remaining", func(t *testing.T) {
		view := toPackageView(store.KeyPackage{
			QuotaMode: store.QuotaModeLifetime, Dimension: store.DimensionCredit,
			Status: store.PackageActive, TotalAmount: nil, UsedAmount: 5000,
		})
		if !view.Unlimited {
			t.Error("unlimited package not flagged")
		}
		if view.Remaining != nil {
			t.Errorf("remaining = %v, want nil for unlimited", *view.Remaining)
		}
		if view.UsedPercent != 0 {
			t.Errorf("used_percent = %d, want 0 for unlimited", view.UsedPercent)
		}
	})

	t.Run("overspent package caps at 100 percent", func(t *testing.T) {
		// The live database has exactly this: quota_used 509 against a limit of 500.
		view := toPackageView(store.KeyPackage{
			QuotaMode: store.QuotaModeLifetime, Dimension: store.DimensionToken,
			Status: store.PackageExhausted, TotalAmount: total(500), UsedAmount: 509,
		})
		if view.UsedPercent != 100 {
			t.Errorf("used_percent = %d, want it capped at 100", view.UsedPercent)
		}
		if view.Remaining == nil || *view.Remaining != 0 {
			t.Errorf("remaining = %v, want 0 rather than negative", view.Remaining)
		}
	})

	t.Run("blocking package reads as full", func(t *testing.T) {
		view := toPackageView(store.KeyPackage{
			QuotaMode: store.QuotaModeLifetime, Dimension: store.DimensionCredit,
			Status: store.PackageActive, TotalAmount: total(0),
		})
		if view.UsedPercent != 100 {
			t.Errorf("used_percent = %d, want 100 for a blocking package", view.UsedPercent)
		}
		if view.StatusLabel != "Bị chặn (hạn mức 0)" {
			t.Errorf("status label = %q, want the blocked label", view.StatusLabel)
		}
	})

	t.Run("status labels are human readable", func(t *testing.T) {
		wants := map[string]string{
			store.PackageExhausted:       stateQuotaExhausted,
			store.PackageExpired:         stateExpired,
			store.PackageAwaitingRenewal: stateWaitingRenewal,
		}
		for status, want := range wants {
			view := toPackageView(store.KeyPackage{
				QuotaMode: store.QuotaModeLifetime, Status: status, TotalAmount: total(10),
			})
			if view.StatusLabel != want {
				t.Errorf("status %q labelled %q, want %q", status, view.StatusLabel, want)
			}
		}
	})
}

// TestKeyStatusVocabularyMatchesSchema locks the status names this file switches
// on to the ones the keys table actually permits.
//
// The CHECK constraint allows: active, disabled, banned, expired, exhausted.
// An earlier version of keyState switched on "revoked" and "suspended", which no
// row can ever hold — so a banned key would have been labelled Active.
func TestKeyStatusVocabularyMatchesSchema(t *testing.T) {
	const now int64 = 1_800_000_000_000
	usable := []store.KeyPackage{{
		QuotaMode: store.QuotaModeLifetime, Status: store.PackageActive,
		TotalAmount: total(100), UsedAmount: 0,
	}}

	// Every status the schema permits, with usable quota present, so only the
	// lifecycle mapping can decide the label.
	wants := map[string]string{
		"active":    stateActive,
		"banned":    stateRevoked,
		"disabled":  stateSuspended,
		"expired":   stateExpired,
		"exhausted": stateActive, // quota is what decides; the column is advisory
	}
	for status, want := range wants {
		got := keyState(store.Key{Status: status}, usable, now)
		if got != want {
			t.Errorf("status %q labelled %q, want %q", status, got, want)
		}
	}
}
