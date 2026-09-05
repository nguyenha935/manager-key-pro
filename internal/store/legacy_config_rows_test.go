package store

import (
	"path/filepath"
	"testing"
)

// Hàng catalog id "config-*" là id bản cũ tự bịa trước khi biết CPA tính ID bằng
// hash. Chúng khiến CÙNG một api-key hiện hai dòng ở mọi bảng và picker, nên
// phải xoá — nhưng chỉ hàng KHÔNG còn binding nào trỏ tới, vì xoá hàng còn
// binding sẽ làm binding trỏ vào hư không mà không ai thấy.
func TestDeleteLegacyConfigRowsKeepsBoundRows(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "mkp.db"))

	rows := []UpstreamAccount{
		{ID: "config-claude-0", Provider: "claude", Source: AccountSourceConfig},
		{ID: "config-claude-1", Provider: "claude", Source: AccountSourceConfig},
		{ID: "claude:apikey:fd74e9378020", Provider: "claude", Source: AccountSourceConfig},
	}
	for _, acc := range rows {
		if err := db.UpstreamAccounts().Upsert(acc); err != nil {
			t.Fatalf("upsert %s: %v", acc.ID, err)
		}
	}
	// Binding có FK sang keys(id), keys có FK sang users(id) — phải dựng đủ chuỗi.
	if _, err := db.SQL().Exec(`INSERT INTO users (id, username, role, status, referral_code, created_at)
		VALUES ('u1', 'u1', 'user', 'active', 'ref1', 1)`); err != nil {
		t.Fatalf("seed user: %v", err)
	}
	if _, err := db.SQL().Exec(`INSERT INTO keys
		(id, user_id, key_hash, key_cipher, key_nonce, prefix, name, status, created_at, updated_at)
		VALUES ('key_test', 'u1', 'hash-test', x'00', x'00', 'sk-t', 'k', 'active', 1, 1)`); err != nil {
		t.Fatalf("seed key: %v", err)
	}
	// config-claude-1 còn một binding trỏ tới → phải được giữ lại.
	if _, err := db.SQL().Exec(
		`INSERT INTO key_account_bindings (key_id, account_ref, account_type, share_percent, priority, enabled, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		"key_test", "config-claude-1", "apikey", 100, 0, 1, Now()); err != nil {
		t.Fatalf("insert binding: %v", err)
	}

	n, err := db.UpstreamAccounts().DeleteLegacyConfigRows()
	if err != nil {
		t.Fatalf("delete legacy: %v", err)
	}
	if n != 1 {
		t.Fatalf("phải xoá đúng 1 hàng, xoá %d", n)
	}

	left := map[string]bool{}
	all, errList := db.UpstreamAccounts().List()
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	for _, acc := range all {
		left[acc.ID] = true
	}
	if left["config-claude-0"] {
		t.Error("config-claude-0 không còn binding mà vẫn nằm lại")
	}
	if !left["config-claude-1"] {
		t.Error("config-claude-1 còn binding mà bị xoá — binding sẽ trỏ vào hư không")
	}
	if !left["claude:apikey:fd74e9378020"] {
		t.Error("xoá lây sang credential thật")
	}

	// Gọi lại phải không xoá thêm gì — chạy mỗi lần sync nên buộc phải idempotent.
	again, errAgain := db.UpstreamAccounts().DeleteLegacyConfigRows()
	if errAgain != nil {
		t.Fatalf("gọi lại: %v", errAgain)
	}
	if again != 0 {
		t.Fatalf("gọi lần hai xoá thêm %d hàng", again)
	}
}
