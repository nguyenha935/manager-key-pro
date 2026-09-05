package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func udTestDB(t *testing.T) *DB {
	t.Helper()
	db, errOpen := Open(filepath.Join(t.TempDir(), "ud.db"))
	if errOpen != nil {
		t.Fatalf("mở db: %v", errOpen)
	}
	t.Cleanup(func() {
		if errClose := db.Close(); errClose != nil {
			t.Errorf("đóng db: %v", errClose)
		}
	})
	return db
}

// TestDeleteUserOnlyWhenNothingPointsAtIt là ranh giới chính của cả đường xoá.
//
// Một user sạch phải xoá được. Một user còn BẤT KỲ dấu vết nào phải bị từ chối, và
// bản đếm phải nêu ĐÚNG bảng nào chặn — không phải một câu "không xoá được" mà
// admin không làm gì tiếp được.
func TestDeleteUserOnlyWhenNothingPointsAtIt(t *testing.T) {
	db := udTestDB(t)

	clean, errClean := db.Users().Create("sach", "hash", "", "user")
	if errClean != nil {
		t.Fatalf("tạo user sạch: %v", errClean)
	}
	pre, errPre := db.Users().DeletePreflight(clean.ID, "system")
	if errPre != nil {
		t.Fatalf("đếm trước: %v", errPre)
	}
	if !pre.Allowed || len(pre.Blockers) != 0 {
		t.Fatalf("user sạch bị chặn: %+v", pre.Blockers)
	}
	if _, errDel := db.Users().Delete(clean.ID, "system"); errDel != nil {
		t.Fatalf("xoá user sạch: %v", errDel)
	}
	if _, errGet := db.Users().ByID(clean.ID); !errors.Is(errGet, ErrNotFound) {
		t.Fatalf("user vẫn còn sau khi xoá: %v", errGet)
	}

	// Mỗi bảng một user riêng, nên khi một nhánh đỏ thì biết ngay nhánh nào.
	//
	// Bốn bảng cuối (key_packages, usage_records, request_logs, sessions) KHÔNG có
	// khoá ngoại về users hoặc có nhưng là CASCADE, tức là SQLite sẽ để câu DELETE
	// đi qua. Chúng có mặt ở đây vì host phải tự chặn: xoá một user còn log là làm
	// hỏng đúng ba việc plugin này tồn tại để làm.
	cases := []struct {
		name  string
		table string
		seed  func(t *testing.T, userID string)
	}{
		{"sổ cái ví", "credit_ledger", func(t *testing.T, userID string) {
			mustExecUD(t, db, `INSERT INTO credit_ledger (user_id, delta, balance_after, reason, created_at)
				VALUES (?, 1000, 1000, 'recharge', 1)`, userID)
		}},
		{"đơn mua gói", "orders", func(t *testing.T, userID string) {
			mustExecUD(t, db, `INSERT INTO packages (id, name, quota_kind, quota_scope, quota_amount,
				price_credit, created_at) VALUES ('p1', 'Gói A', 'token', 'lifetime', 100, 1000, 1)`)
			mustExecUD(t, db, `INSERT INTO orders (id, user_id, package_id, kind, price_credit, status, created_at)
				VALUES ('o1', ?, 'p1', 'new_key', 1000, 'paid', 1)`, userID)
		}},
		{"bản ghi thu tiền", "usage_records", func(t *testing.T, userID string) {
			mustExecUD(t, db, `INSERT INTO usage_records (key_id, user_id, status, created_at)
				VALUES ('k1', ?, 'ok', 1)`, userID)
		}},
		{"bản ghi log", "request_logs", func(t *testing.T, userID string) {
			mustExecUD(t, db, `INSERT INTO request_logs (request_id, user_id, mode, created_at)
				VALUES ('rq1', ?, 'standard', 1)`, userID)
		}},
		{"key đang sở hữu", "keys", func(t *testing.T, userID string) {
			isoSeedKeyUD(t, db, userID, "k-"+userID)
		}},
		{"phiên đăng nhập", "sessions", func(t *testing.T, userID string) {
			mustExecUD(t, db, `INSERT INTO sessions (token_hash, user_id, created_at, expires_at)
				VALUES ('s-'||?, ?, 1, 9999999999999)`, userID, userID)
		}},
	}
	for i, tc := range cases {
		t.Run(tc.table, func(t *testing.T) {
			u, errUser := db.Users().Create("co-"+tc.table, "hash", "", "user")
			if errUser != nil {
				t.Fatalf("tạo user: %v", errUser)
			}
			tc.seed(t, u.ID)
			got, errDel := db.Users().Delete(u.ID, "system")
			if !errors.Is(errDel, ErrUserHasHistory) {
				t.Fatalf("case %d: xoá được user còn %s (err=%v)", i, tc.table, errDel)
			}
			found := false
			for _, b := range got.Blockers {
				if b.Table == tc.table {
					found = true
					if b.Count < 1 {
						t.Errorf("vật chặn %s đếm ra %d", tc.table, b.Count)
					}
				}
			}
			if !found {
				t.Fatalf("bản đếm không nêu %s: %+v", tc.table, got.Blockers)
			}
			// Và user PHẢI còn đó: một lần từ chối không được xoá nửa vời.
			if _, errGet := db.Users().ByID(u.ID); errGet != nil {
				t.Fatalf("user mất dù bị từ chối: %v", errGet)
			}
		})
	}
}

// TestDeleteUserRefusesDownline khoá riêng nhánh tuyến giới thiệu.
//
// users.referred_by trỏ vào chính bảng users, nên nó là vật chặn duy nhất mà bản
// đếm phải tìm ở cùng bảng với chủ thể.
func TestDeleteUserRefusesDownline(t *testing.T) {
	db := udTestDB(t)
	upline, _ := db.Users().Create("tren", "hash", "", "user")
	down, _ := db.Users().Create("duoi", "hash", "", "user")
	mustExecUD(t, db, `UPDATE users SET referred_by = ? WHERE id = ?`, upline.ID, down.ID)

	got, errDel := db.Users().Delete(upline.ID, "system")
	if !errors.Is(errDel, ErrUserHasHistory) {
		t.Fatalf("xoá được user còn tuyến dưới: %v", errDel)
	}
	if len(got.Blockers) != 1 || got.Blockers[0].Table != "users" {
		t.Fatalf("bản đếm không nêu tuyến dưới: %+v", got.Blockers)
	}
	// Tuyến dưới xoá trước thì tuyến trên xoá được — chuỗi phải mở ra được.
	if _, errDown := db.Users().Delete(down.ID, "system"); errDown != nil {
		t.Fatalf("xoá tuyến dưới: %v", errDown)
	}
	if _, errUp := db.Users().Delete(upline.ID, "system"); errUp != nil {
		t.Fatalf("xoá tuyến trên sau khi tuyến dưới đã đi: %v", errUp)
	}
}

// TestDeleteUserProtectsSystemAccount: user hệ thống giữ mọi key không có chủ.
func TestDeleteUserProtectsSystemAccount(t *testing.T) {
	db := udTestDB(t)
	sys, errSys := db.Users().Create("system", "", "", "admin")
	if errSys != nil {
		t.Fatalf("tạo user hệ thống: %v", errSys)
	}

	pre, errPre := db.Users().DeletePreflight(sys.ID, "system")
	if errPre != nil {
		t.Fatalf("đếm trước: %v", errPre)
	}
	if !pre.Protected || pre.Allowed || pre.Reason == "" {
		t.Fatalf("user hệ thống không được đánh dấu bảo vệ: %+v", pre)
	}
	got, errDel := db.Users().Delete(sys.ID, "system")
	if !errors.Is(errDel, ErrUserHasHistory) {
		t.Fatalf("xoá được user hệ thống: %v", errDel)
	}
	if !got.Protected {
		t.Fatalf("lý do từ chối không phải vì được bảo vệ: %+v", got)
	}
	if _, errGet := db.Users().ByID(sys.ID); errGet != nil {
		t.Fatalf("user hệ thống mất: %v", errGet)
	}

	// Cùng hàng đó, khi KHÔNG khai tên bảo vệ, thì xoá được — chứng minh lá chắn
	// đến từ tham số chứ không từ một chuỗi 'system' cắm cứng ở đâu đó.
	if _, errNoGuard := db.Users().Delete(sys.ID, ""); errNoGuard != nil {
		t.Fatalf("không khai tên bảo vệ mà vẫn chặn: %v", errNoGuard)
	}
}

// TestUpdateFieldsIsAllOrNothing khoá lỗi lưu nửa vời.
//
// Bản trước ở mgmt_extra.go chạy mỗi cột một câu UPDATE riêng, lặp trên một map:
// đổi username sang tên đã có người dùng thì câu username nổ vì UNIQUE, còn các
// câu chạy trước nó ĐÃ commit. Thứ tự lặp trên map lại ngẫu nhiên nên lần nào cũng
// hỏng một nửa khác.
func TestUpdateFieldsIsAllOrNothing(t *testing.T) {
	db := udTestDB(t)
	a, _ := db.Users().Create("nguoi-a", "hash", "", "user")
	if _, errB := db.Users().Create("nguoi-b", "hash", "", "user"); errB != nil {
		t.Fatalf("tạo user b: %v", errB)
	}

	errUpdate := db.Users().UpdateFields(a.ID,
		[]string{"wallet_mode", "credit_limit", "username"},
		[]any{"postpaid", int64(500), "nguoi-b"})
	if !errors.Is(errUpdate, ErrDuplicate) {
		t.Fatalf("trùng username không trả ErrDuplicate: %v", errUpdate)
	}
	after, errGet := db.Users().ByID(a.ID)
	if errGet != nil {
		t.Fatalf("đọc lại user: %v", errGet)
	}
	if after.Username != "nguoi-a" {
		t.Errorf("username đổi dù lần lưu thất bại: %q", after.Username)
	}
	if after.WalletMode != "prepaid" {
		t.Errorf("wallet_mode đã commit dù lần lưu thất bại: %q", after.WalletMode)
	}
	if after.CreditLimit != 0 {
		t.Errorf("credit_limit đã commit dù lần lưu thất bại: %d", after.CreditLimit)
	}

	// Đường thuận: cả ba cột vào cùng lúc.
	if errOK := db.Users().UpdateFields(a.ID,
		[]string{"wallet_mode", "credit_limit", "status"},
		[]any{"postpaid", int64(500), "disabled"}); errOK != nil {
		t.Fatalf("lưu hợp lệ thất bại: %v", errOK)
	}
	ok, _ := db.Users().ByID(a.ID)
	if ok.WalletMode != "postpaid" || ok.CreditLimit != 500 || ok.Status != "disabled" {
		t.Fatalf("lưu hợp lệ không vào đủ: %+v", ok)
	}
}

// TestClearLockUnlocksWithoutALogin: trước hàm này locked_until chỉ được xoá bởi
// một lần đăng nhập THÀNH CÔNG — thứ mà người đang bị khoá không làm được.
func TestClearLockUnlocksWithoutALogin(t *testing.T) {
	db := udTestDB(t)
	u, _ := db.Users().Create("bi-khoa", "hash", "", "user")
	for i := 0; i < 5; i++ {
		if _, errFail := db.Users().RecordFailedLogin(u.ID, 5, 15*60*1000); errFail != nil {
			t.Fatalf("ghi lần sai thứ %d: %v", i, errFail)
		}
	}
	locked, _ := db.Users().ByID(u.ID)
	if locked.LockedUntil <= 0 {
		t.Fatalf("năm lần sai mà không bị khoá: %+v", locked)
	}
	if errClear := db.Users().ClearLock(u.ID); errClear != nil {
		t.Fatalf("mở khoá: %v", errClear)
	}
	after, _ := db.Users().ByID(u.ID)
	if after.LockedUntil != 0 || after.FailedLogins != 0 {
		t.Fatalf("mở khoá không sạch: locked=%d failed=%d", after.LockedUntil, after.FailedLogins)
	}
	if errMissing := db.Users().ClearLock("khong-co-user-nay"); !errors.Is(errMissing, ErrNotFound) {
		t.Errorf("mở khoá user không tồn tại không báo not found: %v", errMissing)
	}
}

func mustExecUD(t *testing.T, db *DB, query string, args ...any) {
	t.Helper()
	if _, errExec := db.SQL().Exec(query, args...); errExec != nil {
		t.Fatalf("exec %q: %v", query, errExec)
	}
}

func isoSeedKeyUD(t *testing.T, db *DB, userID, suffix string) Key {
	t.Helper()
	key, errKey := db.Keys().Create(CreateKeyInput{
		UserID: userID, KeyHash: "hash-" + suffix, KeyCipher: []byte("c"),
		KeyNonce: []byte("n"), Prefix: "sk-" + suffix, Name: "key " + suffix,
		QuotaKind: "token", QuotaScope: "lifetime", ExpiresAt: -1,
	})
	if errKey != nil {
		t.Fatalf("tạo key %s: %v", suffix, errKey)
	}
	return key
}
