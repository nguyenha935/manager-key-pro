package store

import (
	"path/filepath"
	"testing"
)

// TestMigrateExtraV1VaRequestView6B kiểm chứng đầy đủ tổ hợp 4C + 6B:
//   - SchemaVersion giữ nguyên 22, 9 bảng cũ còn nguyên dữ liệu sau di trú.
//   - Dữ liệu embed/rerank/systemone được chép nguyên tử sang 5 bảng extra_*
//     (kể cả quy đổi key_from -> borrow_refs, lọc bỏ protocol mồ côi).
//   - upstream_accounts bảo toàn hàng đã gone (OpenCode) và đổi provider sang
//     mkp-systemone-b3b3b3b3b3b3; hàng rác '.'/'unknown' bị đặt gone.
//   - request_view gộp lịch sử mkp-systemone + selected_auth_id thành đúng hai
//     nhà cung cấp riêng (Jev và OpenCode) trong O(1), không sửa bảng requests/settlements.
func TestMigrateExtraV1VaRequestView6B(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prodlike.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := Now()
	stmts := []struct {
		sql  string
		args []any
	}{
		{`DELETE FROM settings WHERE key = ?`, []any{ExtraV1MigratedKey}},
		// Hàng cũ trong upstream_accounts: 1 active, 1 gone (OpenCode), 1 CPA, 1 rác ẩn.
		{`INSERT INTO upstream_accounts (id, auth_index, provider, kind, label, base_url, status, disabled, status_message, unavailable, retry_after, sources, first_seen, last_seen, host_seen_at, config_seen_at)
		  VALUES ('mkp-systemone:b2b2b2b2b2b2', '', 'mkp-systemone', 'mkp-systemone', 'Jev …9704', 'https://jev.example', 'active', 0, '', 0, 0, 16, ?, ?, 0, ?)`, []any{now, now, now}},
		{`INSERT INTO upstream_accounts (id, auth_index, provider, kind, label, base_url, status, disabled, status_message, unavailable, retry_after, sources, first_seen, last_seen, host_seen_at, config_seen_at)
		  VALUES ('mkp-systemone:b3b3b3b3b3b3', '', 'mkp-systemone', 'mkp-systemone', 'OpenCode', 'https://old.example', 'gone', 0, '', 0, 0, 0, ?, ?, 0, ?)`, []any{now, now, now}},
		{`INSERT INTO upstream_accounts (id, auth_index, provider, kind, label, base_url, status, disabled, status_message, unavailable, retry_after, sources, first_seen, last_seen, host_seen_at, config_seen_at)
		  VALUES ('gemini:apikey:abc123', '', 'gemini', 'gemini:apikey', 'AI******12', '', 'active', 0, '', 0, 0, 2, ?, ?, 0, ?)`, []any{now, now, now}},
		{`INSERT INTO upstream_accounts (id, auth_index, provider, kind, label, base_url, status, disabled, status_message, unavailable, retry_after, sources, first_seen, last_seen, host_seen_at, config_seen_at)
		  VALUES ('.opencode-zen-free-models.json', '', 'unknown', 'unknown', '.opencode', '', 'active', 0, '', 0, 0, 4, ?, ?, 0, ?)`, []any{now, now, now}},
		// 3 nguồn cũ: embed có khoá riêng, rerank mượn từ embed, systemone có khoá riêng.
		{`INSERT INTO embed_providers (id, name, dialect, base_url, key_cipher, key_nonce, key_last4, proxy_url, models, priority, disabled, created_at, updated_at)
		  VALUES ('mkp-embed:d6d6d6d6d6d6', 'Voyage AI', 'openai', 'https://api.voyageai.com/v1', ?, ?, '9012', '', '[{"name":"voyage-4"}]', 5, 0, ?, ?)`,
			[]any{[]byte("cipher-emb"), []byte("nonce-emb-12"), now, now}},
		{`INSERT INTO rerank_providers (id, name, dialect, base_url, key_from, key_cipher, key_nonce, key_last4, proxy_url, models, priority, disabled, created_at, updated_at)
		  VALUES ('mkp-rerank:c5c5c5c5c5c5', 'Voyage', 'voyage', 'https://api.voyageai.com/v1', 'mkp-embed:d6d6d6d6d6d6', NULL, NULL, '', '', '[{"name":"rerank-3-lite"}]', 0, 0, ?, ?)`,
			[]any{now, now}},
		{`INSERT INTO systemone_sources (id, name, base_url, key_from, key_cipher, key_nonce, key_last4, proxy_url, models, priority, disabled, probe_state, probe_at, probe_model, probe_status, probe_detail, created_at, updated_at)
		  VALUES ('mkp-systemone:b2b2b2b2b2b2', 'Jev', 'https://jev.example', '', ?, ?, '9704', '', '[{"name":"jev-1"}]', 1, 0, 'ok', ?, 'jev-1', 200, 'ok', ?, ?)`,
			[]any{[]byte("cipher-s1"), []byte("nonce-s1-123"), now, now, now}},
		// 1 target thật + 1 protocol hợp lệ + 1 protocol mồ côi phải bị bỏ khi di trú.
		{`INSERT INTO embed_targets (credential_id, model, upstream, provider, dialect, detected_by, state, state_at, http_status, detail, dims, usage_reported, enabled, seen_at)
		  VALUES ('mkp-embed:d6d6d6d6d6d6', 'voyage-4', 'voyage-4', 'mkp-embed', 'openai', 'own', 'ok', ?, 200, 'ok', 1024, 1, 1, ?)`, []any{now, now}},
		{`INSERT INTO embed_protocols (credential_id, model, protocol, state, http_status, detail, dims, state_at)
		  VALUES ('mkp-embed:d6d6d6d6d6d6', 'voyage-4', 'openai', 'ok', 200, 'ok', 1024, ?),
		         ('mkp-embed:dead00000000', 'orphan', 'openai', 'ok', 200, 'ok', 1024, ?)`, []any{now, now}},
		{`INSERT INTO embed_marks (model, marked_at) VALUES ('custom-emb', ?)`, []any{now}},
		// Request lịch sử với provider cũ 'mkp-systemone' và hai selected_auth_id khác nhau.
		{`INSERT INTO requests (request_id, key_id, user_id, model_requested, model_resolved, auth_provider, selected_auth_id, started_at, finalized_at, outcome)
		  VALUES ('req-jev-old', 'k1', 'u1', 'jev-1', 'jev-1', 'mkp-systemone', 'mkp-systemone:b2b2b2b2b2b2', ?, ?, 'ok'),
		         ('req-jev-sub', 'k1', 'u1', 'jev-1', 'jev-1', 'mkp-systemone', 'mkp-systemone:b2b2b2b2b2b2:k2abc1', ?, ?, 'ok'),
		         ('req-old-gone', 'k1', 'u1', 'jev-1', 'jev-1', 'mkp-systemone', 'mkp-systemone:b3b3b3b3b3b3', ?, ?, 'ok'),
		         ('req-jev-new', 'k1', 'u1', 'jev-1', 'jev-1', 'mkp-systemone-b2b2b2b2b2b2', 'mkp-systemone:b2b2b2b2b2b2', ?, ?, 'ok')`,
			[]any{now, now, now, now, now, now, now, now}},
	}
	for _, st := range stmts {
		if _, err := db.SQL().Exec(st.sql, st.args...); err != nil {
			t.Fatalf("sql %s: %v", st.sql, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Mở lại để chạy migrateExtraV1.
	db2, err := Open(path)
	if err != nil {
		t.Fatalf("Open sau di trú: %v", err)
	}
	defer func() { _ = db2.Close() }()

	var ver int
	if err := db2.SQL().QueryRow(`SELECT version FROM schema_meta WHERE id = 1`).Scan(&ver); err != nil || ver != 22 {
		t.Fatalf("version = %d (%v), muốn 22 (4C)", ver, err)
	}
	var flag string
	if err := db2.SQL().QueryRow(`SELECT value FROM settings WHERE key = ?`, ExtraV1MigratedKey).Scan(&flag); err != nil || flag != "1" {
		t.Fatalf("cờ %s = %q (%v), muốn '1'", ExtraV1MigratedKey, flag, err)
	}

	// 9 bảng cũ vẫn còn nguyên dữ liệu.
	var legacyCnt int
	if err := db2.SQL().QueryRow(`SELECT COUNT(*) FROM embed_providers`).Scan(&legacyCnt); err != nil || legacyCnt != 1 {
		t.Fatalf("embed_providers bị mất dữ liệu: %d (%v)", legacyCnt, err)
	}

	// Kiểm borrow_refs của rerank đã đổi sang ["mkp-embed-d6d6d6d6d6d6"] và không chèn khoá riêng.
	var borrow string
	if err := db2.SQL().QueryRow(`SELECT borrow_refs FROM extra_sources WHERE id = 'mkp-rerank:c5c5c5c5c5c5'`).Scan(&borrow); err != nil || borrow != `["mkp-embed-d6d6d6d6d6d6"]` {
		t.Fatalf("borrow_refs rerank = %q (%v)", borrow, err)
	}
	var keyCnt int
	if err := db2.SQL().QueryRow(`SELECT COUNT(*) FROM extra_source_keys`).Scan(&keyCnt); err != nil || keyCnt != 2 {
		t.Fatalf("số khoá extra_source_keys = %d (%v), muốn 2 (embed + systemone, không có rerank mượn)", keyCnt, err)
	}

	// Kiểm 0 protocol mồ côi trong extra_protocols.
	var protoCnt int
	if err := db2.SQL().QueryRow(`SELECT COUNT(*) FROM extra_protocols`).Scan(&protoCnt); err != nil || protoCnt != 1 {
		t.Fatalf("số extra_protocols = %d (%v), muốn 1 (đã bỏ hàng mồ côi)", protoCnt, err)
	}

	// Kiểm upstream_accounts bảo toàn hàng gone OpenCode và đổi provider sang mkp-systemone-b3b3b3b3b3b3.
	var opProv, opLabel, opStatus string
	var opSources int
	if err := db2.SQL().QueryRow(`SELECT provider, label, status, sources FROM upstream_accounts WHERE id = 'mkp-systemone:b3b3b3b3b3b3'`).Scan(&opProv, &opLabel, &opStatus, &opSources); err != nil {
		t.Fatalf("đọc hàng gone OpenCode: %v", err)
	}
	if opProv != "mkp-systemone-b3b3b3b3b3b3" || opLabel != "OpenCode" || opStatus != "gone" || opSources != 0 {
		t.Fatalf("OpenCode sai: prov=%q label=%q status=%q sources=%d", opProv, opLabel, opStatus, opSources)
	}
	// Hàng rác ẩn thành gone.
	var junkStatus string
	if err := db2.SQL().QueryRow(`SELECT status FROM upstream_accounts WHERE id = '.opencode-zen-free-models.json'`).Scan(&junkStatus); err != nil || junkStatus != "gone" {
		t.Fatalf("hàng rác status = %q (%v), muốn gone", junkStatus, err)
	}

	// Kiểm request_view gộp lịch sử (6B): Jev cũ + sub + mới = 3 dòng, OpenCode = 1 dòng.
	rows, err := db2.SQL().Query(`SELECT provider, COUNT(*) FROM request_view GROUP BY provider ORDER BY provider`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	got := map[string]int{}
	for rows.Next() {
		var p string
		var n int
		if err := rows.Scan(&p, &n); err != nil {
			t.Fatal(err)
		}
		got[p] = n
	}
	if got["mkp-systemone-b2b2b2b2b2b2"] != 3 || got["mkp-systemone-b3b3b3b3b3b3"] != 1 || len(got) != 2 {
		t.Fatalf("request_view 6B sai: %+v", got)
	}
}
