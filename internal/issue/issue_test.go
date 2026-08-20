package issue

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func issueTestDB(t *testing.T) *store.DB {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "issue.db"))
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

func testSecret() []byte {
	secret := make([]byte, 32)
	for i := range secret {
		secret[i] = byte(i + 1)
	}
	return secret
}

func seedUser(t *testing.T, db *store.DB, name string, balance int64) store.User {
	t.Helper()
	user, errUser := db.Users().Create(name, "hash", "", "user")
	if errUser != nil {
		t.Fatalf("create user: %v", errUser)
	}
	if balance > 0 {
		if _, errTopUp := db.Users().AdjustBalance(user.ID, balance, store.ReasonRecharge,
			"seed:"+name, "test", ""); errTopUp != nil {
			t.Fatalf("fund user: %v", errTopUp)
		}
	}
	reloaded, errReload := db.Users().ByID(user.ID)
	if errReload != nil {
		t.Fatalf("reload user: %v", errReload)
	}
	return reloaded
}

// TestIssuedKeyAlwaysGetsAPackage is the regression test for the gap this change
// closes: quota lives in key_packages, so a key issued without one is admitted
// nowhere — the gate answers 402 for every request against it.
func TestIssuedKeyAlwaysGetsAPackage(t *testing.T) {
	db := issueTestDB(t)
	user := seedUser(t, db, "issue-user", 0)

	key, plain, errIssue := Key(db, testSecret(), user.ID, Spec{
		Name: "test key", QuotaKind: "token", QuotaScope: "lifetime",
		QuotaAmount: 5000, ExpiresAt: -1, RPM: 60,
	}, "admin")
	if errIssue != nil {
		t.Fatalf("issue key: %v", errIssue)
	}
	if plain == "" {
		t.Error("plaintext key was not returned")
	}

	packages, errList := db.KeyPackages().ListByKey(key.ID)
	if errList != nil {
		t.Fatalf("list packages: %v", errList)
	}
	if len(packages) != 1 {
		t.Fatalf("packages = %d, want exactly 1 (a key with none is unusable)", len(packages))
	}
	pkg := packages[0]
	if pkg.QuotaMode != store.QuotaModeLifetime {
		t.Errorf("mode = %q, want lifetime", pkg.QuotaMode)
	}
	if pkg.Dimension != store.DimensionToken {
		t.Errorf("dimension = %q, want token", pkg.Dimension)
	}
	if pkg.TotalAmount == nil || *pkg.TotalAmount != 5000 {
		t.Errorf("total = %v, want 5000", pkg.TotalAmount)
	}
	if pkg.UserID != user.ID {
		t.Errorf("package owner = %q, want %q", pkg.UserID, user.ID)
	}
}

// TestSpecToPackageMapping pins how the legacy spec fields become a package. The
// mapping must match migration v3 so a key issued today and one migrated from v2
// describe their quota identically.
func TestSpecToPackageMapping(t *testing.T) {
	key := store.Key{ID: "key-1", UserID: "user-1"}

	cases := []struct {
		name       string
		spec       Spec
		wantMode   string
		wantDim    string
		wantWindow int64
		check      func(t *testing.T, in store.CreateKeyPackageInput)
	}{
		{
			name:     "lifetime token key",
			spec:     Spec{QuotaKind: "token", QuotaScope: "lifetime", QuotaAmount: 100},
			wantMode: store.QuotaModeLifetime, wantDim: store.DimensionToken,
			check: func(t *testing.T, in store.CreateKeyPackageInput) {
				if in.TotalAmount == nil || *in.TotalAmount != 100 {
					t.Errorf("total = %v, want 100", in.TotalAmount)
				}
			},
		},
		{
			name: "lifetime with an expiry becomes a deadline",
			spec: Spec{QuotaKind: "credit", QuotaScope: "lifetime", QuotaAmount: 50,
				ExpiresAt: 1_800_000_000_000},
			wantMode: store.QuotaModeLifetime, wantDim: store.DimensionCredit,
			check: func(t *testing.T, in store.CreateKeyPackageInput) {
				if in.ValidUntil != 1_800_000_000_000 {
					t.Errorf("valid_until = %d, want the key expiry", in.ValidUntil)
				}
			},
		},
		{
			name: "explicit window wins over scope",
			spec: Spec{QuotaKind: "token", QuotaScope: "day", QuotaAmount: 1000,
				PlanType: "windowed", WindowHours: 5},
			wantMode: store.QuotaModeRolling, wantDim: store.DimensionToken, wantWindow: 5,
		},
		{
			name:     "cyclic scope alone is enough to renew",
			spec:     Spec{QuotaKind: "credit", QuotaScope: "week", QuotaAmount: 10},
			wantMode: store.QuotaModeRolling, wantDim: store.DimensionCredit, wantWindow: 168,
		},
		{
			name:     "unlimited becomes credit with no ceiling",
			spec:     Spec{QuotaKind: "unlimited", QuotaScope: "lifetime"},
			wantMode: store.QuotaModeLifetime, wantDim: store.DimensionCredit,
			check: func(t *testing.T, in store.CreateKeyPackageInput) {
				if in.TotalAmount != nil {
					t.Errorf("total = %v, want nil for unlimited", *in.TotalAmount)
				}
			},
		},
		{
			name: "windowed with no resolvable length falls back to use-count",
			spec: Spec{QuotaKind: "token", QuotaScope: "weird", QuotaAmount: 7,
				PlanType: "windowed"},
			wantMode: store.QuotaModeLifetime, wantDim: store.DimensionToken,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := packageInputFor(key, tc.spec)
			if in.QuotaMode != tc.wantMode {
				t.Errorf("mode = %q, want %q", in.QuotaMode, tc.wantMode)
			}
			if in.Dimension != tc.wantDim {
				t.Errorf("dimension = %q, want %q", in.Dimension, tc.wantDim)
			}
			if in.WindowHours != tc.wantWindow {
				t.Errorf("window_hours = %d, want %d", in.WindowHours, tc.wantWindow)
			}
			// A rolling package with no window can never renew, so the mapping must
			// never produce one.
			if in.QuotaMode == store.QuotaModeRolling && in.WindowHours <= 0 {
				t.Error("produced a self-renewing package with no window")
			}
			if tc.check != nil {
				tc.check(t, in)
			}
		})
	}
}

// TestBuyPackageIssuesUsableKey covers the user-purchase path end to end.
func TestBuyPackageIssuesUsableKey(t *testing.T) {
	db := issueTestDB(t)
	user := seedUser(t, db, "buyer", 1_000_000)

	pkg, errPkg := db.Packages().Create(store.CreatePackageInput{
		Name: "Pro 30 ngày", QuotaKind: "token", QuotaScope: "lifetime",
		QuotaAmount: 200_000, DurationDays: 30, PriceCredit: 100_000,
		PlanType: "lifetime", RPM: 120, Visible: true,
	})
	if errPkg != nil {
		t.Fatalf("create package template: %v", errPkg)
	}

	orderID, keyID, plain, errBuy := BuyPackage(db, testSecret(), user.ID, pkg.ID, "new_key", "")
	if errBuy != nil {
		t.Fatalf("buy: %v", errBuy)
	}
	if orderID == "" || keyID == "" || plain == "" {
		t.Fatalf("buy returned order=%q key=%q plain len=%d", orderID, keyID, len(plain))
	}

	packages, errList := db.KeyPackages().ListByKey(keyID)
	if errList != nil {
		t.Fatalf("list packages: %v", errList)
	}
	if len(packages) != 1 {
		t.Fatalf("packages = %d, want 1 — a purchased key must be usable", len(packages))
	}
	if packages[0].TotalAmount == nil || *packages[0].TotalAmount != 200_000 {
		t.Errorf("total = %v, want the package's 200000", packages[0].TotalAmount)
	}

	// The wallet was debited exactly once.
	after, errUser := db.Users().ByID(user.ID)
	if errUser != nil {
		t.Fatalf("reload user: %v", errUser)
	}
	if after.Balance != 900_000 {
		t.Errorf("balance = %d, want 900000 after one purchase", after.Balance)
	}
}

// TestRenewTopsUpEnforcedQuota is the second half of the same bug: a renewal that
// only wrote keys.quota_amount would take the money and grant nothing, because
// that column is frozen and the gate reads packages.
func TestRenewTopsUpEnforcedQuota(t *testing.T) {
	db := issueTestDB(t)
	user := seedUser(t, db, "renewer", 1_000_000)

	pkg, errPkg := db.Packages().Create(store.CreatePackageInput{
		Name: "Token pack", QuotaKind: "token", QuotaScope: "lifetime",
		QuotaAmount: 1000, DurationDays: 7, PriceCredit: 10_000,
		PlanType: "lifetime", RPM: 60, Visible: true,
	})
	if errPkg != nil {
		t.Fatalf("create template: %v", errPkg)
	}

	_, keyID, _, errBuy := BuyPackage(db, testSecret(), user.ID, pkg.ID, "new_key", "")
	if errBuy != nil {
		t.Fatalf("initial buy: %v", errBuy)
	}
	before, errBefore := db.KeyPackages().ListByKey(keyID)
	if errBefore != nil || len(before) != 1 {
		t.Fatalf("packages after buy = %v (%v)", len(before), errBefore)
	}
	firstTotal := *before[0].TotalAmount

	// Spend some, then renew.
	if _, errConsume := db.KeyPackages().Consume(before[0].ID, 800); errConsume != nil {
		t.Fatalf("consume: %v", errConsume)
	}

	if _, _, _, errRenew := BuyPackage(db, testSecret(), user.ID, pkg.ID, "renew", keyID); errRenew != nil {
		t.Fatalf("renew: %v", errRenew)
	}

	after, errAfter := db.KeyPackages().ListByKey(keyID)
	if errAfter != nil {
		t.Fatalf("list after renew: %v", errAfter)
	}
	if len(after) != 1 {
		t.Fatalf("packages after renew = %d, want the existing one topped up", len(after))
	}
	if after[0].TotalAmount == nil || *after[0].TotalAmount != firstTotal+1000 {
		t.Errorf("total = %v, want %d after renewal", after[0].TotalAmount, firstTotal+1000)
	}
	if after[0].Status != store.PackageActive {
		t.Errorf("status = %q, want active after a renewal", after[0].Status)
	}
	// The used amount is untouched: a renewal adds allowance, it does not erase
	// what was already spent.
	if after[0].UsedAmount != 800 {
		t.Errorf("used = %d, want 800 kept", after[0].UsedAmount)
	}
}

// TestRenewRevivesExhaustedPackage is the practical case: a user renews precisely
// because their quota ran out.
func TestRenewRevivesExhaustedPackage(t *testing.T) {
	db := issueTestDB(t)
	user := seedUser(t, db, "exhausted", 1_000_000)

	pkg, errPkg := db.Packages().Create(store.CreatePackageInput{
		Name: "Small", QuotaKind: "token", QuotaScope: "lifetime",
		QuotaAmount: 100, DurationDays: 7, PriceCredit: 1000,
		PlanType: "lifetime", RPM: 60, Visible: true,
	})
	if errPkg != nil {
		t.Fatalf("create template: %v", errPkg)
	}
	_, keyID, _, errBuy := BuyPackage(db, testSecret(), user.ID, pkg.ID, "new_key", "")
	if errBuy != nil {
		t.Fatalf("buy: %v", errBuy)
	}
	packages, _ := db.KeyPackages().ListByKey(keyID)
	if _, errConsume := db.KeyPackages().Consume(packages[0].ID, 100); errConsume != nil {
		t.Fatalf("drain: %v", errConsume)
	}
	if errMark := db.KeyPackages().MarkStates(keyID, store.Now()); errMark != nil {
		t.Fatalf("mark: %v", errMark)
	}
	drained, _ := db.KeyPackages().ListByKey(keyID)
	if drained[0].Status != store.PackageExhausted {
		t.Fatalf("status = %q, want exhausted before the renewal", drained[0].Status)
	}

	if _, _, _, errRenew := BuyPackage(db, testSecret(), user.ID, pkg.ID, "renew", keyID); errRenew != nil {
		t.Fatalf("renew: %v", errRenew)
	}
	revived, _ := db.KeyPackages().ListByKey(keyID)
	if revived[0].Status != store.PackageActive {
		t.Errorf("status = %q, want active — a paid renewal must restore service",
			revived[0].Status)
	}
	if revived[0].Remaining() != 100 {
		t.Errorf("remaining = %d, want 100 from the renewal", revived[0].Remaining())
	}
}
