package store

import (
	"path/filepath"
	"testing"
)

// migrateV8 dọn nhãn cho dữ liệu log cũ: credential đã phục vụ, mã lỗi, và cờ
// "không có token". Nó KHÔNG được đụng vào cost/token — những cột đó đúng.
func TestMigrateV8BackfillsLogLabels(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "v8.db"))

	if _, errExec := db.SQL().Exec(`INSERT INTO users
		(id, username, role, status, referral_code, created_at)
		VALUES ('u8', 'u8', 'user', 'active', 'ref8', 1)`); errExec != nil {
		t.Fatalf("seed user: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO keys
		(id, user_id, key_hash, key_cipher, key_nonce, prefix, name, status, created_at, updated_at)
		VALUES ('k8', 'u8', 'hash8', x'00', x'00', 'sk-8', 'k', 'active', 1, 1)`); errExec != nil {
		t.Fatalf("seed key: %v", errExec)
	}

	// Mỗi hàng một tình huống thật lấy từ server.
	rows := []struct {
		reqID    string
		outcome  string
		message  string
		tokens   int64
		usageTok int64
		usageSt  string
		acct     string
		wantCode string
	}{
		{"r-cool", "failed",
			`{"error":{"code":"model_cooldown","message":"All credentials for model claude-opus-5 are cooling down","reset_seconds":2}}`,
			0, 0, "failed", "claude:apikey:fd74e9378020", "model_cooldown"},
		{"r-auth", "failed",
			"auth_unavailable: no auth available (providers=claude); check cooldown state",
			0, 0, "failed", "claude:apikey:ea2322723ffa", "auth_unavailable"},
		{"r-cancel", "canceled", "context canceled",
			1000, 1000, "ok", "claude:apikey:fd74e9378020", "client_canceled"},
		// Không token, không lỗi, outcome 'succeeded' — hai bảng nói ngược nhau.
		{"r-zero", "succeeded", "", 0, 0, "failed", "claude:apikey:fd74e9378020", "no_tokens"},
		// Thành công thật: KHÔNG được gán mã lỗi nào.
		{"r-ok", "succeeded", "", 5000, 5000, "ok", "claude:apikey:fd74e9378020", ""},
	}
	for i, r := range rows {
		if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
			(request_id, key_id, mode, outcome, error_message, total_tokens, cost, created_at)
			VALUES (?, 'k8', 'standard', ?, ?, ?, 500, 1)`,
			r.reqID, r.outcome, nullIfEmpty(r.message), r.tokens); errExec != nil {
			t.Fatalf("seed log %s: %v", r.reqID, errExec)
		}
		if _, errExec := db.SQL().Exec(`INSERT INTO usage_records
			(key_id, user_id, provider, model, upstream_account, input_tokens, output_tokens,
			 cost, billed, status, created_at, request_id, ref_id)
			VALUES ('k8', 'u8', 'claude', 'claude-opus-5', ?, ?, 0, 500, 1, ?, 1, ?, ?)`,
			r.acct, r.usageTok, r.usageSt, r.reqID, "usage:"+r.reqID+":1"); errExec != nil {
			t.Fatalf("seed usage %d: %v", i, errExec)
		}
	}

	if _, errExec := db.SQL().Exec(`UPDATE schema_meta SET version = 7 WHERE id = 1`); errExec != nil {
		t.Fatalf("ha version: %v", errExec)
	}
	if errMigrate := db.migrateV8(); errMigrate != nil {
		t.Fatalf("migrateV8: %v", errMigrate)
	}

	for _, r := range rows {
		var code, acct string
		var cost, tokens int64
		if errRow := db.SQL().QueryRow(`
			SELECT COALESCE(error_code,''), COALESCE(upstream_account,''), cost, total_tokens
			  FROM request_logs WHERE request_id = ?`, r.reqID).
			Scan(&code, &acct, &cost, &tokens); errRow != nil {
			t.Fatalf("doc %s: %v", r.reqID, errRow)
		}
		if code != r.wantCode {
			t.Errorf("%s: error_code = %q, muon %q", r.reqID, code, r.wantCode)
		}
		if acct != r.acct {
			t.Errorf("%s: credential = %q, muon %q", r.reqID, acct, r.acct)
		}
		// Migration chỉ sửa NHÃN: cost và token phải nguyên vẹn.
		if cost != 500 {
			t.Errorf("%s: cost bi doi thanh %d", r.reqID, cost)
		}
		if tokens != r.tokens {
			t.Errorf("%s: total_tokens bi doi thanh %d", r.reqID, tokens)
		}
	}

	// Gọi lại không đổi gì thêm.
	before := count(t, db, `SELECT COUNT(1) FROM request_logs WHERE error_code IS NOT NULL AND error_code <> ''`)
	if errAgain := db.migrateV8(); errAgain != nil {
		t.Fatalf("migrateV8 lan hai: %v", errAgain)
	}
	if after := count(t, db, `SELECT COUNT(1) FROM request_logs WHERE error_code IS NOT NULL AND error_code <> ''`); after != before {
		t.Errorf("goi lan hai doi tu %d thanh %d hang co ma loi", before, after)
	}

	var version int
	if errRow := db.SQL().QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&version); errRow != nil {
		t.Fatalf("doc version: %v", errRow)
	}
	if version != 8 {
		t.Errorf("schema version = %d, muon 8", version)
	}
}
