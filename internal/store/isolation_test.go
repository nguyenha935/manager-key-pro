package store

import (
	"path/filepath"
	"testing"
)

func isoTestDB(t *testing.T) *DB {
	t.Helper()
	db, errOpen := Open(filepath.Join(t.TempDir(), "iso.db"))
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

func isoSeedKey(t *testing.T, db *DB, userID, suffix string) Key {
	t.Helper()
	key, errKey := db.Keys().Create(CreateKeyInput{
		UserID: userID, KeyHash: "hash-" + suffix, KeyCipher: []byte("c"),
		KeyNonce: []byte("n"), Prefix: "sk-" + suffix, Name: "key " + suffix,
		QuotaKind: "token", QuotaScope: "lifetime", ExpiresAt: -1,
	})
	if errKey != nil {
		t.Fatalf("create key %s: %v", suffix, errKey)
	}
	return key
}

// TestKeysAreScopedToTheirOwner is the tenant boundary: the portal lists keys via
// ListByUser, so that query must never leak another account's keys.
func TestKeysAreScopedToTheirOwner(t *testing.T) {
	db := isoTestDB(t)

	alice, errAlice := db.Users().Create("alice", "hash", "", "user")
	if errAlice != nil {
		t.Fatalf("create alice: %v", errAlice)
	}
	bob, errBob := db.Users().Create("bob", "hash", "", "user")
	if errBob != nil {
		t.Fatalf("create bob: %v", errBob)
	}

	aliceKey := isoSeedKey(t, db, alice.ID, "alice-1")
	isoSeedKey(t, db, alice.ID, "alice-2")
	bobKey := isoSeedKey(t, db, bob.ID, "bob-1")

	aliceKeys, errList := db.Keys().ListByUser(alice.ID, 100)
	if errList != nil {
		t.Fatalf("list alice keys: %v", errList)
	}
	if len(aliceKeys) != 2 {
		t.Errorf("alice sees %d keys, want 2", len(aliceKeys))
	}
	for _, k := range aliceKeys {
		if k.UserID != alice.ID {
			t.Errorf("alice's list contains a key owned by %s", k.UserID)
		}
		if k.ID == bobKey.ID {
			t.Error("bob's key appeared in alice's list")
		}
	}

	bobKeys, errBobList := db.Keys().ListByUser(bob.ID, 100)
	if errBobList != nil {
		t.Fatalf("list bob keys: %v", errBobList)
	}
	if len(bobKeys) != 1 || bobKeys[0].ID != bobKey.ID {
		t.Errorf("bob sees %v, want only his own key", bobKeys)
	}
	_ = aliceKey
}

// TestPackagesFollowTheirKeyOnly checks quota packages cannot be read across keys,
// which is what the per-key page and the portal both rely on.
func TestPackagesFollowTheirKeyOnly(t *testing.T) {
	db := isoTestDB(t)

	alice, _ := db.Users().Create("alice-pkg", "hash", "", "user")
	bob, _ := db.Users().Create("bob-pkg", "hash", "", "user")
	aliceKey := isoSeedKey(t, db, alice.ID, "ap")
	bobKey := isoSeedKey(t, db, bob.ID, "bp")

	total := int64(1000)
	if _, errPkg := db.KeyPackages().Create(CreateKeyPackageInput{
		KeyID: aliceKey.ID, UserID: alice.ID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: &total,
	}); errPkg != nil {
		t.Fatalf("create alice package: %v", errPkg)
	}

	bobPackages, errBob := db.KeyPackages().ListByKey(bobKey.ID)
	if errBob != nil {
		t.Fatalf("list bob packages: %v", errBob)
	}
	if len(bobPackages) != 0 {
		t.Errorf("bob's key reports %d packages, want 0", len(bobPackages))
	}

	// Eligibility is also per key: bob's key must find nothing to spend.
	eligible, errEligible := db.KeyPackages().Eligible(bobKey.ID, Now())
	if errEligible != nil {
		t.Fatalf("eligible: %v", errEligible)
	}
	if len(eligible) != 0 {
		t.Error("bob's key found alice's quota eligible")
	}
}

// TestDeletingAKeyRemovesItsPackages verifies the FK cascade on key_packages, so a
// deleted key leaves no spendable quota behind.
func TestDeletingAKeyRemovesItsPackages(t *testing.T) {
	db := isoTestDB(t)
	user, _ := db.Users().Create("deleter", "hash", "", "user")
	key := isoSeedKey(t, db, user.ID, "del")

	total := int64(500)
	pkg, errPkg := db.KeyPackages().Create(CreateKeyPackageInput{
		KeyID: key.ID, UserID: user.ID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: &total,
	})
	if errPkg != nil {
		t.Fatalf("create package: %v", errPkg)
	}

	if errDelete := db.Keys().Delete(key.ID); errDelete != nil {
		t.Fatalf("delete key: %v", errDelete)
	}
	if _, errLoad := db.KeyPackages().ByID(pkg.ID); errLoad == nil {
		t.Error("the package outlived its key; that quota would be unreachable but present")
	}
}

// TestRevokedKeyKeepsItsHistory is the other side of the coin: revoking must not
// erase what the key already spent.
func TestRevokedKeyKeepsItsHistory(t *testing.T) {
	db := isoTestDB(t)
	user, _ := db.Users().Create("revoked-user", "hash", "", "user")
	key := isoSeedKey(t, db, user.ID, "rev")

	total := int64(500)
	pkg, errPkg := db.KeyPackages().Create(CreateKeyPackageInput{
		KeyID: key.ID, UserID: user.ID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: &total,
	})
	if errPkg != nil {
		t.Fatalf("create package: %v", errPkg)
	}
	if _, errConsume := db.KeyPackages().Consume(pkg.ID, 120); errConsume != nil {
		t.Fatalf("consume: %v", errConsume)
	}
	// 'banned' is what the keys CHECK constraint calls a permanent revocation.
	if errStatus := db.Keys().SetStatus(key.ID, "banned"); errStatus != nil {
		t.Fatalf("revoke: %v", errStatus)
	}

	reloaded, errLoad := db.KeyPackages().ByID(pkg.ID)
	if errLoad != nil {
		t.Fatalf("package vanished on revoke: %v", errLoad)
	}
	if reloaded.UsedAmount != 120 {
		t.Errorf("used = %d, want 120 kept for the record", reloaded.UsedAmount)
	}
}

// TestTransferMovesPackagesButNotUsageHistory pins the ownership rule: packages
// follow the key to its new owner, historical usage keeps the old snapshot.
func TestTransferMovesPackagesButNotUsageHistory(t *testing.T) {
	db := isoTestDB(t)
	oldOwner, _ := db.Users().Create("old-owner", "hash", "", "user")
	newOwner, _ := db.Users().Create("new-owner", "hash", "", "user")
	key := isoSeedKey(t, db, oldOwner.ID, "xfer")

	total := int64(1000)
	pkg, errPkg := db.KeyPackages().Create(CreateKeyPackageInput{
		KeyID: key.ID, UserID: oldOwner.ID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: &total,
	})
	if errPkg != nil {
		t.Fatalf("create package: %v", errPkg)
	}
	// A usage row recorded under the original owner.
	if _, errUsage := db.SQL().Exec(`
		INSERT INTO usage_records (key_id, user_id, cost, billed, status, created_at)
		VALUES (?, ?, 100, 1, 'ok', ?)`, key.ID, oldOwner.ID, Now()); errUsage != nil {
		t.Fatalf("insert usage: %v", errUsage)
	}

	// Một lần gọi, một transaction: chính quy tắc mà test này ghim (gói đi theo key,
	// lịch sử usage giữ chủ cũ) từng phải do người gọi tự nhớ bằng hai câu rời.
	if errTransfer := db.Keys().TransferWithPackages(key.ID, newOwner.ID); errTransfer != nil {
		t.Fatalf("transfer: %v", errTransfer)
	}

	movedPkg, errLoad := db.KeyPackages().ByID(pkg.ID)
	if errLoad != nil {
		t.Fatalf("load package: %v", errLoad)
	}
	if movedPkg.UserID != newOwner.ID {
		t.Errorf("package owner = %s, want the new owner", movedPkg.UserID)
	}

	var historicalOwner string
	if errRow := db.SQL().QueryRow(
		`SELECT user_id FROM usage_records WHERE key_id = ?`, key.ID).Scan(&historicalOwner); errRow != nil {
		t.Fatalf("read usage: %v", errRow)
	}
	if historicalOwner != oldOwner.ID {
		t.Errorf("historical usage now credited to %s; it must keep the original owner",
			historicalOwner)
	}
}
