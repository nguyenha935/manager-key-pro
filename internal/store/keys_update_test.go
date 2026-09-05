package store

import (
	"path/filepath"
	"strings"
	"testing"
)

// Ba rào mới của KeysRepo: trạng thái phải nằm trong tập đã biết, nhiều cột phải
// đổi trong một câu, và chuyển key phải kéo gói đi cùng hoặc không đổi gì cả.

func keysTestDB(t *testing.T) *DB {
	t.Helper()
	db, errOpen := Open(filepath.Join(t.TempDir(), "keys.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func seedOwnedKey(t *testing.T, db *DB, username string) (User, Key) {
	t.Helper()
	user, errUser := db.Users().Create(username, "hash", "", "user")
	if errUser != nil {
		t.Fatalf("create user: %v", errUser)
	}
	key, errKey := db.Keys().Create(CreateKeyInput{
		UserID: user.ID, KeyHash: "hash-" + username,
		KeyCipher: []byte("cipher"), KeyNonce: []byte("nonce12bytes"),
		Prefix: "sk-test", Name: "key cũ", QuotaKind: "credit", ExpiresAt: -1, RPM: 60,
	})
	if errKey != nil {
		t.Fatalf("create key: %v", errKey)
	}
	return user, key
}

func TestSetStatusAcceptsOnlyKnownStatuses(t *testing.T) {
	db := keysTestDB(t)
	_, key := seedOwnedKey(t, db, "u-status")
	for _, ok := range []string{KeyStatusDisabled, KeyStatusActive, KeyStatusBanned} {
		if errSet := db.Keys().SetStatus(key.ID, ok); errSet != nil {
			t.Fatalf("trạng thái %q phải nhận được: %v", ok, errSet)
		}
		got, _ := db.Keys().ByID(key.ID)
		if got.Status != ok {
			t.Fatalf("đặt %q nhưng DB giữ %q", ok, got.Status)
		}
	}
	// Một chuỗi lạ ghi được vào DB là một key bị chặn im lặng: IsActive so đúng
	// chữ 'active', mà không màn hình nào dịch nổi cái trạng thái đó.
	for _, bad := range []string{"revoked", "Disabled", "ban", "", "suspended", "expired"} {
		if errSet := db.Keys().SetStatus(key.ID, bad); errSet == nil {
			t.Fatalf("trạng thái %q phải bị từ chối", bad)
		}
	}
	got, _ := db.Keys().ByID(key.ID)
	if got.Status != KeyStatusBanned {
		t.Fatalf("lần đặt bị từ chối vẫn đổi trạng thái thành %q", got.Status)
	}
}

func TestUpdateFieldsWritesEveryColumnAtOnce(t *testing.T) {
	db := keysTestDB(t)
	_, key := seedOwnedKey(t, db, "u-fields")
	errUpdate := db.Keys().UpdateFields(key.ID,
		[]string{"name", "rpm", "expires_at", "allowed_models", "log_mode", "overflow_to_wallet"},
		[]any{"key mới", 5, int64(-1), EncodeJSONList([]string{"claude-fable-5"}), "full", 1})
	if errUpdate != nil {
		t.Fatalf("update: %v", errUpdate)
	}
	got, errGet := db.Keys().ByID(key.ID)
	if errGet != nil {
		t.Fatalf("read back: %v", errGet)
	}
	if got.Name != "key mới" || got.RPM != 5 || got.ExpiresAt != -1 || got.LogMode != "full" {
		t.Fatalf("cột không vào hết: %+v", got)
	}
	if len(got.AllowedModels) != 1 || got.AllowedModels[0] != "claude-fable-5" {
		t.Fatalf("danh sách model không mã hoá đúng: %v", got.AllowedModels)
	}
	if !got.OverflowToWallet {
		t.Fatal("cờ tràn ví không vào")
	}
	if got.UpdatedAt <= 0 {
		t.Fatal("updated_at không được ghi")
	}
}

func TestUpdateFieldsRejectsMismatchedArgsWithoutWriting(t *testing.T) {
	db := keysTestDB(t)
	_, key := seedOwnedKey(t, db, "u-mismatch")
	// Khẳng định trên CÂU LỖI, không chỉ trên "có lỗi": bỏ rào này đi thì driver
	// SQLite vẫn nổ, nhưng bằng "sql: expected 4 arguments, got 3" — một câu không
	// nói gì về cột nào của key, tức người sửa phải đi đọc lại cả hàm mới hiểu.
	errUpdate := db.Keys().UpdateFields(key.ID, []string{"name", "rpm"}, []any{"chỉ có một"})
	if errUpdate == nil {
		t.Fatal("số cột khác số giá trị phải bị từ chối")
	}
	if !strings.Contains(errUpdate.Error(), "số cột") {
		t.Fatalf("câu lỗi %q không nói vấn đề là số cột lệch số giá trị", errUpdate)
	}
	got, _ := db.Keys().ByID(key.ID)
	if got.Name != "key cũ" {
		t.Fatalf("lần gọi sai vẫn ghi được: name = %q", got.Name)
	}
	if errEmpty := db.Keys().UpdateFields(key.ID, nil, nil); errEmpty != nil {
		t.Fatalf("không có cột nào thì phải là no-op: %v", errEmpty)
	}
}

func TestTransferWithPackagesMovesPackagesToo(t *testing.T) {
	db := keysTestDB(t)
	_, key := seedOwnedKey(t, db, "u-from")
	to, errTo := db.Users().Create("u-to", "hash", "", "user")
	if errTo != nil {
		t.Fatalf("create target: %v", errTo)
	}
	total := int64(1000)
	pkg, errPkg := db.KeyPackages().Create(CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: &total,
	})
	if errPkg != nil {
		t.Fatalf("create package: %v", errPkg)
	}
	if errMove := db.Keys().TransferWithPackages(key.ID, to.ID); errMove != nil {
		t.Fatalf("transfer: %v", errMove)
	}
	got, _ := db.Keys().ByID(key.ID)
	if got.UserID != to.ID {
		t.Fatalf("key vẫn thuộc %s", got.UserID)
	}
	var owner string
	if errRow := db.SQL().QueryRow(`SELECT user_id FROM key_packages WHERE id = ?`, pkg.ID).Scan(&owner); errRow != nil {
		t.Fatalf("read package owner: %v", errRow)
	}
	if owner != to.ID {
		t.Fatalf("gói vẫn ghi chủ cũ %s: mọi lượt trừ tiền sau đó trừ sai ví", owner)
	}
}

func TestTransferWithPackagesRollsBackOnBadTarget(t *testing.T) {
	db := keysTestDB(t)
	from, key := seedOwnedKey(t, db, "u-rollback")
	total := int64(1000)
	pkg, errPkg := db.KeyPackages().Create(CreateKeyPackageInput{
		KeyID: key.ID, UserID: key.UserID, QuotaMode: QuotaModeLifetime,
		Dimension: DimensionToken, TotalAmount: &total,
	})
	if errPkg != nil {
		t.Fatalf("create package: %v", errPkg)
	}
	if errMove := db.Keys().TransferWithPackages(key.ID, "u_khong_ton_tai"); errMove == nil {
		t.Fatal("chuyển sang user không tồn tại phải lỗi (khoá ngoại)")
	}
	got, _ := db.Keys().ByID(key.ID)
	if got.UserID != from.ID {
		t.Fatalf("key đã đổi chủ dù transaction lỗi: %s", got.UserID)
	}
	var owner string
	_ = db.SQL().QueryRow(`SELECT user_id FROM key_packages WHERE id = ?`, pkg.ID).Scan(&owner)
	if owner != from.ID {
		t.Fatalf("gói đã đổi chủ dù transaction lỗi: %s", owner)
	}
}
