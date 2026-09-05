package store

import (
	"path/filepath"
	"testing"
)

// Cột Key trong bảng log phải nói bằng TÊN admin đã đặt cho key ("Gio 5h Test"),
// không phải id hệ thống sinh ra — mask chỉ là thông tin phụ.
func TestPagedLogCarriesKeyName(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "keyname.db"))
	if _, errExec := db.SQL().Exec(`INSERT INTO users
		(id, username, role, status, referral_code, created_at)
		VALUES ('u_kn', 'u_kn', 'user', 'active', 'ref-u_kn', 1)`); errExec != nil {
		t.Fatalf("seed user: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO keys
		(id, user_id, key_hash, key_cipher, key_nonce, prefix, name, status, created_at, updated_at, last4)
		VALUES ('k_kn', 'u_kn', 'hash-k_kn', x'00', x'00', 'sk-phauvc3…', 'Gio 5h Test', 'active', 1, 1, '265a')`); errExec != nil {
		t.Fatalf("seed key: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, outcome, created_at)
		VALUES ('r-kn', 'k_kn', 'standard', 'succeeded', 1)`); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}

	page, _, errList := db.RequestLogs().ListPaged(ListPagedInput{Page: 1, PageSize: 10})
	if errList != nil || len(page) != 1 {
		t.Fatalf("list: %v n=%d", errList, len(page))
	}
	if page[0].KeyName != "Gio 5h Test" {
		t.Errorf("KeyName = %q", page[0].KeyName)
	}
	if page[0].KeyMasked == "" {
		t.Error("KeyMasked trống")
	}
}
