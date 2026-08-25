package store

import (
	"path/filepath"
	"testing"
)

// Nhãn credential do admin đặt phải đi kèm từng hàng log — cột Credential nói
// bằng tên admin đã đặt, băm chỉ là tooltip.
func TestPagedLogCarriesCredentialLabel(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "label.db"))
	seedKeyForLog(t, db, "k_lbl", "u_lbl")
	if _, errExec := db.SQL().Exec(`INSERT INTO upstream_accounts
		(id, provider, base_url, source, status, first_seen, last_seen)
		VALUES ('claude:apikey:47615d85c637', 'claude', 'https://gorouter.app', 'config', 'active', 1, 1)`); errExec != nil {
		t.Fatalf("seed catalog: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO settings (key, value)
		VALUES ('upstream_label.claude:apikey:47615d85c637', 'Gorouter dự phòng')`); errExec != nil {
		t.Fatalf("seed label: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, key_id, mode, outcome, upstream_account, created_at)
		VALUES ('r-lbl', 'k_lbl', 'standard', 'succeeded', 'claude:apikey:47615d85c637', 1)`); errExec != nil {
		t.Fatalf("seed log: %v", errExec)
	}

	page, _, errList := db.RequestLogs().ListPaged(ListPagedInput{Page: 1, PageSize: 10})
	if errList != nil || len(page) != 1 {
		t.Fatalf("list: %v n=%d", errList, len(page))
	}
	if page[0].CredentialLabel != "Gorouter dự phòng" {
		t.Errorf("CredentialLabel = %q", page[0].CredentialLabel)
	}
	if page[0].BaseURL != "https://gorouter.app" {
		t.Errorf("BaseURL = %q", page[0].BaseURL)
	}
}
