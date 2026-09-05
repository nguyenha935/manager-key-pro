package store

import (
	"path/filepath"
	"testing"
)

// Cột credential trên trang log phải giữ NGUYÊN dạng "provider:kind:hash" — đó
// là dạng CPA đặt id, và cũng là dạng upstream_accounts.id lưu. Cắt còn phần băm
// trơ vừa làm tra base_url trượt hết (Base URL trống) vừa làm admin không nhận
// ra credential thuộc nhà cung cấp nào.
func TestPagedLogKeepsFullAuthIDAndResolvesBaseURL(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "acct.db"))
	seedKeyForLog(t, db, "k_acct", "u_acct")

	if _, errExec := db.SQL().Exec(`INSERT INTO upstream_accounts
		(id, provider, base_url, source, status, first_seen, last_seen)
		VALUES ('claude:apikey:fd74e9378020', 'claude', 'https://kiro.pix4k.com', 'config', 'active', 1, 1)`); errExec != nil {
		t.Fatalf("seed catalog: %v", errExec)
	}
	// Hàng cũ chỉ lưu phần băm trơ: vẫn phải tra ra base_url.
	if _, errExec := db.SQL().Exec(`INSERT INTO upstream_accounts
		(id, provider, base_url, source, status, first_seen, last_seen)
		VALUES ('claude:apikey:ea2322723ffa', 'claude', 'https://gorouter.app', 'config', 'active', 1, 1)`); errExec != nil {
		t.Fatalf("seed catalog 2: %v", errExec)
	}
	for _, row := range []struct{ reqID, acct string }{
		{"r-full", "claude:apikey:fd74e9378020"},
		{"r-bare", "ea2322723ffa"},
	} {
		if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
			(request_id, key_id, mode, outcome, upstream_account, created_at)
			VALUES (?, 'k_acct', 'standard', 'succeeded', ?, ?)`,
			row.reqID, row.acct, Now()); errExec != nil {
			t.Fatalf("seed log %s: %v", row.reqID, errExec)
		}
	}

	page, _, errList := db.RequestLogs().ListPaged(ListPagedInput{Page: 1, PageSize: 10})
	if errList != nil {
		t.Fatalf("ListPaged: %v", errList)
	}
	byReq := map[string]PagedLog{}
	for _, row := range page {
		byReq[row.RequestID] = row
	}

	full := byReq["r-full"]
	if full.UpstreamAccount != "claude:apikey:fd74e9378020" {
		t.Errorf("id credential bị cắt mất tiền tố provider: %q", full.UpstreamAccount)
	}
	if full.BaseURL != "https://kiro.pix4k.com" {
		t.Errorf("base URL không tra được từ id đầy đủ: %q", full.BaseURL)
	}

	// Hàng cũ dạng trơ: giữ nguyên giá trị đã lưu, nhưng vẫn khớp được base_url.
	bare := byReq["r-bare"]
	if bare.BaseURL != "https://gorouter.app" {
		t.Errorf("hàng cũ dạng băm trơ mất base URL: %q", bare.BaseURL)
	}
}
