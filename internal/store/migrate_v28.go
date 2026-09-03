package store

import "fmt"

// migrateV28 adds immutable accounting metadata. Nullable columns preserve
// historical rows without repricing them.
func (d *DB) migrateV28() error {
	columns := []struct{ table, name, typ string }{
		{"reservations", "price_snapshot_json", "TEXT"},
		{"reservations", "pricing_origin", "TEXT"},
		{"reservations", "pricing_revision", "TEXT"},
		{"reservations", "multiplier_snapshot_json", "TEXT"},
		{"usage_records", "price_snapshot_json", "TEXT"},
		{"usage_records", "pricing_origin", "TEXT"},
		{"usage_records", "pricing_revision", "TEXT"},
		{"usage_records", "multiplier_snapshot_json", "TEXT"},
	}
	for _, c := range columns {
		has, err := d.columnExists(c.table, c.name)
		if err != nil {
			return fmt.Errorf("migrate v28 check %s.%s: %w", c.table, c.name, err)
		}
		if !has {
			if _, err := d.sql.Exec("ALTER TABLE " + c.table + " ADD COLUMN " + c.name + " " + c.typ); err != nil {
				return fmt.Errorf("migrate v28 add %s.%s: %w", c.table, c.name, err)
			}
		}
	}
	if _, err := d.sql.Exec("UPDATE schema_meta SET version = 28 WHERE id = 1"); err != nil {
		return fmt.Errorf("migrate v28 stamp: %w", err)
	}
	return nil
}
