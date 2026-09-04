package store

import "fmt"

// migrateV29 separates request outcome from upstream/accounting evidence.
// Nullable columns keep historical rows lossless; no historical token or cost
// is recalculated.
func (d *DB) migrateV29() error {
	columns := []struct{ table, name, typ string }{
		{"request_logs", "upstream_attempted", "INTEGER NOT NULL DEFAULT 0"},
		{"request_logs", "upstream_served", "INTEGER NOT NULL DEFAULT 0"},
		{"request_logs", "token_source", "TEXT"},
		{"request_logs", "token_quality", "TEXT"},
		{"request_logs", "billing_status", "TEXT"},
		{"request_logs", "final_error_code", "TEXT"},
		{"request_attempts", "upstream_served", "INTEGER NOT NULL DEFAULT 0"},
		{"request_attempts", "token_source", "TEXT"},
		{"request_attempts", "token_quality", "TEXT"},
		{"usage_records", "token_source", "TEXT"},
		{"usage_records", "token_quality", "TEXT"},
		{"usage_records", "billing_status", "TEXT"},
	}
	for _, c := range columns {
		has, err := d.columnExists(c.table, c.name)
		if err != nil {
			return fmt.Errorf("migrate v29 check %s.%s: %w", c.table, c.name, err)
		}
		if !has {
			if _, err := d.sql.Exec("ALTER TABLE " + c.table + " ADD COLUMN " + c.name + " " + c.typ); err != nil {
				return fmt.Errorf("migrate v29 add %s.%s: %w", c.table, c.name, err)
			}
		}
	}
	if _, err := d.sql.Exec(`UPDATE schema_meta SET version = 29 WHERE id = 1`); err != nil {
		return fmt.Errorf("migrate v29 stamp: %w", err)
	}
	return nil
}
