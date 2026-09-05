package store

import "fmt"

// migrateV6 upgrades schema v5 -> v6 (2026-08-22). Purely ADDITIVE, same
// contract as migrateV4/migrateV5: CREATE TABLE IF NOT EXISTS only, no column
// is dropped and no existing row is rewritten. The previous .so keeps running on
// a v6 database because it never reads the new table, which is the rollback
// story.
//
// What v6 adds:
//   - price_multipliers: a markup/discount factor applied to the MONEY figure of
//     a charge, keyed by scope. Two scopes exist and they answer two different
//     questions:
//     'provider' — "how much do we mark this upstream up?" (a business-wide
//     decision about one provider's cost of goods)
//     'key'      — "what does THIS customer pay?" (a per-contract discount)
//     Both are stored in one table because they are the same kind of value; the
//     primary key (scope, scope_id) is what keeps them apart.
//
// The multiplier bound (> 0, and the sane ceiling) is deliberately NOT a schema
// CHECK: the repo layer validates it so the error message can say which value
// was wrong and why, and so tightening the bound later does not need a table
// rebuild (SQLite cannot ALTER a CHECK — see rebuildPackageWindows for the
// dance that avoiding it saves us).
func (d *DB) migrateV6() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS price_multipliers (
			scope      TEXT NOT NULL,
			scope_id   TEXT NOT NULL,
			multiplier REAL NOT NULL,
			note       TEXT,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (scope, scope_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_price_multipliers_scope
			ON price_multipliers(scope)`,
	}
	for _, stmt := range stmts {
		if _, errExec := d.sql.Exec(stmt); errExec != nil {
			return fmt.Errorf("migrate v6 (%s): %w", firstWords(stmt), errExec)
		}
	}

	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 6 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v6 set version: %w", errVersion)
	}
	return nil
}
