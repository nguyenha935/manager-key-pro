package catalog

import (
	"database/sql"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// OwnAccount là một credential plugin tự giữ, ghi vào danh mục để gói, hệ số,
// ràng buộc của key và nhật ký gọi nó bằng cùng một tên như mọi credential.
type OwnAccount struct {
	ID       string
	Provider string
	Kind     string
	Label    string
	BaseURL  string
	Disabled bool
}

// UpsertOwn ghi hoặc cập nhật một credential plugin tự giữ, và bật bit
// SourceOwn. Hàng đã 'gone' (từng bị gỡ) sống lại khi được thêm lại.
func UpsertOwn(db *store.DB, acc OwnAccount) error {
	status := "active"
	if acc.Disabled {
		status = "disabled"
	}
	now := store.Now()
	return db.Tx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`
			INSERT INTO upstream_accounts
				(id, auth_index, provider, kind, label, base_url, status, disabled,
				 status_message, unavailable, retry_after, sources,
				 first_seen, last_seen, host_seen_at, config_seen_at)
			VALUES (?, '', ?, ?, ?, ?, ?, ?, '', 0, 0, ?, ?, ?, 0, ?)
			ON CONFLICT(id) DO UPDATE SET
				provider = excluded.provider, kind = excluded.kind,
				label = excluded.label, base_url = excluded.base_url,
				status = excluded.status, disabled = excluded.disabled,
				sources = upstream_accounts.sources | excluded.sources,
				last_seen = excluded.last_seen, config_seen_at = excluded.config_seen_at`,
			acc.ID, acc.Provider, acc.Kind, acc.Label, acc.BaseURL, status, boolInt(acc.Disabled),
			SourceOwn, now, now, now); err != nil {
			return fmt.Errorf("ghi credential riêng %s: %w", acc.ID, err)
		}
		return nil
	})
}

// RemoveOwn gỡ bit SourceOwn; hàng không còn nguồn nào thì thành 'gone'. Hàng
// KHÔNG bị xoá, cùng lý do với markGone: nhật ký và dòng chốt cũ trỏ tới nó.
func RemoveOwn(db *store.DB, id string) error {
	_, err := db.SQL().Exec(`
		UPDATE upstream_accounts
		   SET sources = sources & ~?,
		       status = CASE WHEN (sources & ~?) = 0 THEN ? ELSE status END
		 WHERE id = ?`, SourceOwn, SourceOwn, StatusGone, id)
	if err != nil {
		return fmt.Errorf("gỡ credential riêng %s: %w", id, err)
	}
	return nil
}
