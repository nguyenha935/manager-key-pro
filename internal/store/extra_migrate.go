package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// ExtraV1MigratedKey là khoá cờ trong bảng settings ghi nhận 9 bảng API bổ sung
// cũ (embed_*, rerank_*, systemone_sources) đã được chép một lần sang 5 bảng
// extra_* hợp nhất. Giữ nguyên SchemaVersion = 22 và giữ nguyên 9 bảng cũ để
// rollback tức thì về bản trước không làm hỏng DB (Phương án 4C).
const ExtraV1MigratedKey = "extra_v1_migrated"

func ownProviderFromID(id string) string {
	id = strings.TrimSpace(id)
	for _, fam := range []string{"mkp-embed", "mkp-rerank", "mkp-live", "mkp-systemone"} {
		prefix := fam + ":"
		if !strings.HasPrefix(id, prefix) {
			continue
		}
		rest := id[len(prefix):]
		if j := strings.IndexByte(rest, ':'); j > 0 {
			rest = rest[:j]
		}
		rest = strings.TrimSpace(rest)
		if rest != "" {
			return fam + "-" + rest
		}
	}
	return ""
}

func inferLegacyCPAProvider(credID string) string {
	credID = strings.TrimSpace(credID)
	if credID == "" {
		return ""
	}
	if strings.HasPrefix(credID, "openai-compatibility:") {
		rest := strings.TrimPrefix(credID, "openai-compatibility:")
		name := rest
		if i := strings.IndexByte(rest, ':'); i >= 0 {
			name = rest[:i]
		}
		name = strings.ToLower(strings.TrimSpace(name))
		if name == "" || name == "openai-compatibility" {
			return "openai-compatibility"
		}
		if strings.HasPrefix(name, "openai-compatible-") {
			return name
		}
		return "openai-compatible-" + name
	}
	if strings.HasPrefix(credID, "gemini-interactions:apikey:") {
		return "interactions"
	}
	if i := strings.IndexByte(credID, ':'); i > 0 {
		return strings.TrimSpace(credID[:i])
	}
	return ""
}

func legacyKeyFromToBorrowRefs(tx *sql.Tx, keyFrom string) string {
	keyFrom = strings.TrimSpace(keyFrom)
	if keyFrom == "" {
		return "[]"
	}
	var ref string
	if strings.HasPrefix(keyFrom, "mkp-") {
		if prov := ownProviderFromID(keyFrom); prov != "" {
			ref = prov
		} else {
			ref = keyFrom
		}
	} else {
		var prov string
		if err := tx.QueryRow(`SELECT COALESCE(provider, '') FROM upstream_accounts WHERE id = ?`, keyFrom).Scan(&prov); err != nil {
			prov = ""
		}
		prov = strings.TrimSpace(prov)
		if prov == "" {
			prov = inferLegacyCPAProvider(keyFrom)
		}
		if prov != "" {
			ref = prov + ":" + keyFrom
		} else {
			ref = keyFrom
		}
	}
	b, err := json.Marshal([]string{ref})
	if err != nil {
		return "[]"
	}
	return string(b)
}

func tableExistsTx(tx *sql.Tx, name string) bool {
	var one int
	err := tx.QueryRow(`SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&one)
	return err == nil && one == 1
}

// migrateExtraV1 chép dữ liệu một lần nguyên tử từ 9 bảng cũ sang 5 bảng extra_*
// và chuẩn hoá provider của nguồn riêng trong upstream_accounts theo Phương án
// 4C + 6B. Không chạm bảng requests hay settlements nên chạy O(số nguồn), <20ms.
func migrateExtraV1(ctx context.Context, raw *sql.DB) error {
	var flag string
	if err := raw.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, ExtraV1MigratedKey).Scan(&flag); err == nil && flag == "1" {
		return nil
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("đọc cờ %s: %w", ExtraV1MigratedKey, err)
	}

	tx, errBegin := raw.BeginTx(ctx, nil)
	if errBegin != nil {
		return fmt.Errorf("mở giao dịch di trú extra_v1: %w", errBegin)
	}
	defer func() { _ = tx.Rollback() }()

	flag = ""
	if err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, ExtraV1MigratedKey).Scan(&flag); err == nil && flag == "1" {
		return nil
	}

	// 1. embed_providers -> extra_sources + extra_source_keys.
	if tableExistsTx(tx, "embed_providers") {
		type epRow struct {
			id, name, dialect, baseURL, keyLast4, proxyURL, models string
			keyCipher, keyNonce                                    []byte
			priority, disabled                                     int
			createdAt, updatedAt                                   int64
		}
		rows, err := tx.Query(`SELECT id, name, dialect, base_url, key_cipher, key_nonce, key_last4, proxy_url, models, priority, disabled, created_at, updated_at FROM embed_providers`)
		if err != nil {
			return fmt.Errorf("đọc embed_providers: %w", err)
		}
		var list []epRow
		for rows.Next() {
			var r epRow
			if err := rows.Scan(&r.id, &r.name, &r.dialect, &r.baseURL, &r.keyCipher, &r.keyNonce, &r.keyLast4, &r.proxyURL, &r.models, &r.priority, &r.disabled, &r.createdAt, &r.updatedAt); err != nil {
				_ = rows.Close()
				return fmt.Errorf("quét embed_providers: %w", err)
			}
			list = append(list, r)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return fmt.Errorf("duyệt embed_providers: %w", err)
		}
		_ = rows.Close()
		for _, r := range list {
			prov := ownProviderFromID(r.id)
			if prov == "" {
				prov = strings.ReplaceAll(r.id, ":", "-")
			}
			if _, err := tx.Exec(`
				INSERT OR IGNORE INTO extra_sources
					(id, kind, provider, name, dialect, base_url, proxy_url, prefix, headers, models, excluded, borrow_refs, priority, disabled, created_at, updated_at)
				VALUES (?, 'embed', ?, ?, ?, ?, ?, '', '{}', ?, '[]', '[]', ?, ?, ?, ?)`,
				r.id, prov, r.name, r.dialect, r.baseURL, r.proxyURL, r.models, r.priority, r.disabled, r.createdAt, r.updatedAt); err != nil {
				return fmt.Errorf("di trú embed_providers %s: %w", r.id, err)
			}
			if len(r.keyCipher) > 0 && len(r.keyNonce) > 0 {
				if _, err := tx.Exec(`
					INSERT OR IGNORE INTO extra_source_keys
						(id, source_id, seq, label, key_cipher, key_nonce, key_last4, proxy_url, disabled, created_at, updated_at)
					VALUES (?, ?, 0, '', ?, ?, ?, '', 0, ?, ?)`,
					r.id, r.id, r.keyCipher, r.keyNonce, r.keyLast4, r.createdAt, r.updatedAt); err != nil {
					return fmt.Errorf("di trú khoá embed_providers %s: %w", r.id, err)
				}
			}
		}
	}

	// 2. rerank_providers -> extra_sources + extra_source_keys.
	if tableExistsTx(tx, "rerank_providers") {
		type rpRow struct {
			id, name, dialect, baseURL, keyFrom, keyLast4, proxyURL, models string
			keyCipher, keyNonce                                             []byte
			priority, disabled                                              int
			createdAt, updatedAt                                            int64
		}
		rows, err := tx.Query(`SELECT id, name, dialect, base_url, key_from, key_cipher, key_nonce, key_last4, proxy_url, models, priority, disabled, created_at, updated_at FROM rerank_providers`)
		if err != nil {
			return fmt.Errorf("đọc rerank_providers: %w", err)
		}
		var list []rpRow
		for rows.Next() {
			var r rpRow
			if err := rows.Scan(&r.id, &r.name, &r.dialect, &r.baseURL, &r.keyFrom, &r.keyCipher, &r.keyNonce, &r.keyLast4, &r.proxyURL, &r.models, &r.priority, &r.disabled, &r.createdAt, &r.updatedAt); err != nil {
				_ = rows.Close()
				return fmt.Errorf("quét rerank_providers: %w", err)
			}
			list = append(list, r)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return fmt.Errorf("duyệt rerank_providers: %w", err)
		}
		_ = rows.Close()
		for _, r := range list {
			prov := ownProviderFromID(r.id)
			if prov == "" {
				prov = strings.ReplaceAll(r.id, ":", "-")
			}
			borrow := legacyKeyFromToBorrowRefs(tx, r.keyFrom)
			if _, err := tx.Exec(`
				INSERT OR IGNORE INTO extra_sources
					(id, kind, provider, name, dialect, base_url, proxy_url, prefix, headers, models, excluded, borrow_refs, priority, disabled, created_at, updated_at)
				VALUES (?, 'rerank', ?, ?, ?, ?, ?, '', '{}', ?, '[]', ?, ?, ?, ?, ?)`,
				r.id, prov, r.name, r.dialect, r.baseURL, r.proxyURL, r.models, borrow, r.priority, r.disabled, r.createdAt, r.updatedAt); err != nil {
				return fmt.Errorf("di trú rerank_providers %s: %w", r.id, err)
			}
			if strings.TrimSpace(r.keyFrom) == "" && len(r.keyCipher) > 0 && len(r.keyNonce) > 0 {
				if _, err := tx.Exec(`
					INSERT OR IGNORE INTO extra_source_keys
						(id, source_id, seq, label, key_cipher, key_nonce, key_last4, proxy_url, disabled, created_at, updated_at)
					VALUES (?, ?, 0, '', ?, ?, ?, '', 0, ?, ?)`,
					r.id, r.id, r.keyCipher, r.keyNonce, r.keyLast4, r.createdAt, r.updatedAt); err != nil {
					return fmt.Errorf("di trú khoá rerank_providers %s: %w", r.id, err)
				}
			}
		}
	}

	// 3. systemone_sources -> extra_sources + extra_source_keys.
	if tableExistsTx(tx, "systemone_sources") {
		type s1Row struct {
			id, name, baseURL, keyFrom, keyLast4, proxyURL, models string
			keyCipher, keyNonce                                    []byte
			priority, disabled                                     int
			probeState, probeModel, probeDetail                    string
			probeAt                                                int64
			probeStatus                                            int
			createdAt, updatedAt                                   int64
		}
		rows, err := tx.Query(`SELECT id, name, base_url, key_from, key_cipher, key_nonce, key_last4, proxy_url, models, priority, disabled, probe_state, probe_at, probe_model, probe_status, probe_detail, created_at, updated_at FROM systemone_sources`)
		if err != nil {
			return fmt.Errorf("đọc systemone_sources: %w", err)
		}
		var list []s1Row
		for rows.Next() {
			var r s1Row
			if err := rows.Scan(&r.id, &r.name, &r.baseURL, &r.keyFrom, &r.keyCipher, &r.keyNonce, &r.keyLast4, &r.proxyURL, &r.models, &r.priority, &r.disabled, &r.probeState, &r.probeAt, &r.probeModel, &r.probeStatus, &r.probeDetail, &r.createdAt, &r.updatedAt); err != nil {
				_ = rows.Close()
				return fmt.Errorf("quét systemone_sources: %w", err)
			}
			list = append(list, r)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return fmt.Errorf("duyệt systemone_sources: %w", err)
		}
		_ = rows.Close()
		for _, r := range list {
			prov := ownProviderFromID(r.id)
			if prov == "" {
				prov = strings.ReplaceAll(r.id, ":", "-")
			}
			borrow := legacyKeyFromToBorrowRefs(tx, r.keyFrom)
			if _, err := tx.Exec(`
				INSERT OR IGNORE INTO extra_sources
					(id, kind, provider, name, dialect, base_url, proxy_url, prefix, headers, models, excluded, borrow_refs, priority, disabled, probe_state, probe_at, probe_model, probe_status, probe_detail, created_at, updated_at)
				VALUES (?, 'systemone', ?, ?, '', ?, ?, '', '{}', ?, '[]', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				r.id, prov, r.name, r.baseURL, r.proxyURL, r.models, borrow, r.priority, r.disabled, r.probeState, r.probeAt, r.probeModel, r.probeStatus, r.probeDetail, r.createdAt, r.updatedAt); err != nil {
				return fmt.Errorf("di trú systemone_sources %s: %w", r.id, err)
			}
			if strings.TrimSpace(r.keyFrom) == "" && len(r.keyCipher) > 0 && len(r.keyNonce) > 0 {
				if _, err := tx.Exec(`
					INSERT OR IGNORE INTO extra_source_keys
						(id, source_id, seq, label, key_cipher, key_nonce, key_last4, proxy_url, disabled, created_at, updated_at)
					VALUES (?, ?, 0, '', ?, ?, ?, '', 0, ?, ?)`,
					r.id, r.id, r.keyCipher, r.keyNonce, r.keyLast4, r.createdAt, r.updatedAt); err != nil {
					return fmt.Errorf("di trú khoá systemone_sources %s: %w", r.id, err)
				}
			}
		}
	}

	// 4. embed_targets & rerank_targets -> extra_targets.
	if tableExistsTx(tx, "embed_targets") {
		if _, err := tx.Exec(`
			INSERT OR IGNORE INTO extra_targets
				(kind, unit_id, model, upstream, provider, dialect, detected_by,
				 state, state_at, http_status, detail, dims, usage_reported, enabled, disabled_members, seen_at)
			SELECT 'embed', credential_id, model, upstream,
			       CASE WHEN credential_id LIKE 'mkp-embed:%' THEN replace(credential_id, ':', '-') ELSE provider END,
			       dialect, detected_by, state, state_at, http_status, detail, dims, usage_reported, enabled, '[]', seen_at
			  FROM embed_targets`); err != nil {
			return fmt.Errorf("di trú embed_targets: %w", err)
		}
	}
	if tableExistsTx(tx, "rerank_targets") {
		if _, err := tx.Exec(`
			INSERT OR IGNORE INTO extra_targets
				(kind, unit_id, model, upstream, provider, dialect, detected_by,
				 state, state_at, http_status, detail, dims, usage_reported, enabled, disabled_members, seen_at)
			SELECT 'rerank', credential_id, model, upstream,
			       CASE WHEN credential_id LIKE 'mkp-rerank:%' THEN replace(credential_id, ':', '-') ELSE provider END,
			       dialect, detected_by, state, state_at, http_status, detail, 0, usage_reported, enabled, '[]', seen_at
			  FROM rerank_targets`); err != nil {
			return fmt.Errorf("di trú rerank_targets: %w", err)
		}
	}

	// 5. embed_protocols & rerank_protocols -> extra_protocols (0 hàng mồ côi).
	if tableExistsTx(tx, "embed_protocols") {
		if _, err := tx.Exec(`
			INSERT OR IGNORE INTO extra_protocols
				(kind, unit_id, model, protocol, state, http_status, detail, dims, state_at)
			SELECT 'embed', p.credential_id, p.model, p.protocol, p.state, p.http_status, p.detail, p.dims, p.state_at
			  FROM embed_protocols p
			 WHERE EXISTS (
			       SELECT 1 FROM extra_targets t
			        WHERE t.kind = 'embed' AND t.unit_id = p.credential_id AND t.model = p.model
			 )`); err != nil {
			return fmt.Errorf("di trú embed_protocols: %w", err)
		}
	}
	if tableExistsTx(tx, "rerank_protocols") {
		if _, err := tx.Exec(`
			INSERT OR IGNORE INTO extra_protocols
				(kind, unit_id, model, protocol, state, http_status, detail, dims, state_at)
			SELECT 'rerank', p.credential_id, p.model, p.protocol, p.state, p.http_status, p.detail, 0, p.state_at
			  FROM rerank_protocols p
			 WHERE EXISTS (
			       SELECT 1 FROM extra_targets t
			        WHERE t.kind = 'rerank' AND t.unit_id = p.credential_id AND t.model = p.model
			 )`); err != nil {
			return fmt.Errorf("di trú rerank_protocols: %w", err)
		}
	}

	// 6. embed_marks & rerank_marks -> extra_marks.
	if tableExistsTx(tx, "embed_marks") {
		if _, err := tx.Exec(`
			INSERT OR IGNORE INTO extra_marks (kind, model, marked_at)
			SELECT 'embed', model, marked_at FROM embed_marks`); err != nil {
			return fmt.Errorf("di trú embed_marks: %w", err)
		}
	}
	if tableExistsTx(tx, "rerank_marks") {
		if _, err := tx.Exec(`
			INSERT OR IGNORE INTO extra_marks (kind, model, marked_at)
			SELECT 'rerank', model, marked_at FROM rerank_marks`); err != nil {
			return fmt.Errorf("di trú rerank_marks: %w", err)
		}
	}

	// 7. Đồng bộ upstream_accounts (6B): đổi provider mọi hàng mkp-* (kể cả hàng đã gone
	// như mkp-systemone:b3b3b3b3b3b3 OpenCode) sang mkp-<kind>-<hex12> mà giữ nguyên
	// label/status/sources; upsert mọi nguồn trong extra_sources; dọn hàng rác '.'/'unknown'.
	{
		type uaRow struct{ id, provider string }
		rows, err := tx.Query(`
			SELECT id, provider FROM upstream_accounts
			 WHERE id LIKE 'mkp-embed:%' OR id LIKE 'mkp-rerank:%'
			    OR id LIKE 'mkp-live:%'  OR id LIKE 'mkp-systemone:%'`)
		if err != nil {
			return fmt.Errorf("đọc upstream_accounts nguồn riêng: %w", err)
		}
		var uas []uaRow
		for rows.Next() {
			var r uaRow
			if err := rows.Scan(&r.id, &r.provider); err != nil {
				_ = rows.Close()
				return fmt.Errorf("quét upstream_accounts: %w", err)
			}
			uas = append(uas, r)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return fmt.Errorf("duyệt upstream_accounts: %w", err)
		}
		_ = rows.Close()
		for _, r := range uas {
			if nextProv := ownProviderFromID(r.id); nextProv != "" && nextProv != r.provider {
				if _, err := tx.Exec(`UPDATE upstream_accounts SET provider = ? WHERE id = ?`, nextProv, r.id); err != nil {
					return fmt.Errorf("đổi provider upstream_accounts %s: %w", r.id, err)
				}
			}
		}
	}
	{
		type srcRow struct {
			id, kind, provider, name, baseURL string
			disabled                          int
			createdAt, updatedAt              int64
		}
		rows, err := tx.Query(`SELECT id, kind, provider, name, base_url, disabled, created_at, updated_at FROM extra_sources`)
		if err != nil {
			return fmt.Errorf("đọc extra_sources: %w", err)
		}
		var srcs []srcRow
		for rows.Next() {
			var s srcRow
			if err := rows.Scan(&s.id, &s.kind, &s.provider, &s.name, &s.baseURL, &s.disabled, &s.createdAt, &s.updatedAt); err != nil {
				_ = rows.Close()
				return fmt.Errorf("quét extra_sources: %w", err)
			}
			srcs = append(srcs, s)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return fmt.Errorf("duyệt extra_sources: %w", err)
		}
		_ = rows.Close()
		now := Now()
		for _, s := range srcs {
			status := "active"
			if s.disabled != 0 {
				status = "disabled"
			}
			seen := s.updatedAt
			if seen <= 0 {
				seen = now
			}
			first := s.createdAt
			if first <= 0 {
				first = seen
			}
			if _, err := tx.Exec(`
				INSERT INTO upstream_accounts
					(id, auth_index, provider, kind, label, base_url, status, disabled,
					 status_message, unavailable, retry_after, sources,
					 first_seen, last_seen, host_seen_at, config_seen_at)
				VALUES (?, '', ?, ?, ?, ?, ?, ?, '', 0, 0, 16, ?, ?, 0, ?)
				ON CONFLICT(id) DO UPDATE SET
					provider = excluded.provider,
					kind = excluded.kind,
					label = CASE WHEN upstream_accounts.label <> '' THEN upstream_accounts.label ELSE excluded.label END,
					base_url = excluded.base_url,
					status = excluded.status,
					disabled = excluded.disabled,
					sources = upstream_accounts.sources | 16,
					last_seen = excluded.last_seen,
					config_seen_at = excluded.config_seen_at`,
				s.id, s.provider, "mkp-"+s.kind, s.name, s.baseURL, status, s.disabled, first, seen, seen); err != nil {
				return fmt.Errorf("đồng bộ upstream_accounts cho %s: %w", s.id, err)
			}
		}
	}
	if _, err := tx.Exec(`
		UPDATE upstream_accounts
		   SET status = 'gone', sources = 0
		 WHERE id LIKE '.%' OR lower(provider) = 'unknown'`); err != nil {
		return fmt.Errorf("dọn hàng rác upstream_accounts: %w", err)
	}

	// 8. Đóng dấu cờ hoàn tất di trú một lần.
	if _, err := tx.Exec(`
		INSERT INTO settings (key, value) VALUES (?, '1')
		ON CONFLICT(key) DO UPDATE SET value = '1'`, ExtraV1MigratedKey); err != nil {
		return fmt.Errorf("ghi cờ %s: %w", ExtraV1MigratedKey, err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("kết giao dịch di trú extra_v1: %w", err)
	}
	return nil
}
