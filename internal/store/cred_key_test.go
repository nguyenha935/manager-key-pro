package store

import (
	"path/filepath"
	"testing"
)

// Hàng log phải mang ĐUÔI API-KEY và ENDPOINT — hai thứ người vận hành tự gõ
// vào config.yaml. Không có bí danh nào: một cái tên chỉ plugin biết thì không
// đối chiếu được với config, và nó che mất chính cái key cần đọc.
func TestPagedLogCarriesKeyTailAndEndpoint(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "credkey.db"))
	seedKeyForLog(t, db, "k_lbl", "u_lbl")
	if _, errExec := db.SQL().Exec(`INSERT INTO upstream_accounts
		(id, provider, base_url, source, status, first_seen, last_seen)
		VALUES ('claude:apikey:47615d85c637', 'claude', 'https://gorouter.app', 'config', 'active', 1, 1)`); errExec != nil {
		t.Fatalf("seed catalog: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO settings (key, value)
		VALUES ('upstream_tail.claude:apikey:47615d85c637', 'N1')`); errExec != nil {
		t.Fatalf("seed tail: %v", errExec)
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
	if page[0].CredentialTail != "N1" {
		t.Errorf("CredentialTail = %q, muốn \"N1\" (2 ký tự cuối api-key)", page[0].CredentialTail)
	}
	if page[0].BaseURL != "https://gorouter.app" {
		t.Errorf("BaseURL = %q", page[0].BaseURL)
	}
}
