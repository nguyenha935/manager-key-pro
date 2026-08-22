package store

import (
	"fmt"
	"strings"
)

// migrateV5 upgrades schema v4 -> v5 (2026-08-22). Purely ADDITIVE, same
// contract as migrateV4: ADD COLUMN / CREATE TABLE IF NOT EXISTS / CREATE INDEX
// IF NOT EXISTS only. The previous .so keeps running on a v5 database because
// it never reads the new columns, which is the rollback story.
//
// What v5 adds:
//   - group_priority on key_packages: the ORDER a key falls through its
//     packages. Until now the order of packages was derived from the member
//     rows' own priority, so the owner could not say "spend plan A first, then
//     plan B" — the packages were sorted, not the plans. One column per member
//     row (all members of a group share the value) keeps the change additive;
//     SetGroupPriority writes every member in one transaction.
//   - packages.quota_mode: the plan catalog now declares WHICH of the two total
//     kinds it is — 'lifetime' (spend once, never refills) or 'rolling'
//     (refills on a period). The detail rows in package_windows are the
//     sub-quotas inside that choice.
//   - package_windows.period_hours: the period of one sub-quota. 0 means "no
//     period" (a lifetime line). window_hours stays for the older .so; new code
//     reads period_hours and falls back to window_hours when it is NULL.
//
// It also relaxes two v4 constraints on package_windows that made the real quota
// model unexpressible (see rebuildPackageWindows).
//
// Backfill preserves behaviour exactly: group_priority takes the lowest member
// priority already in the group (the value that decided the order before), and
// quota_mode comes from the legacy plan_type/quota_scope pair.
func (d *DB) migrateV5() error {
	stmts := []string{
		`ALTER TABLE key_packages ADD COLUMN group_priority INTEGER`,
		`ALTER TABLE packages ADD COLUMN quota_mode TEXT`,
		`ALTER TABLE package_windows ADD COLUMN period_hours INTEGER`,

		`CREATE INDEX IF NOT EXISTS idx_key_packages_group_prio
			ON key_packages(key_id, group_priority, group_id)`,
	}
	for _, stmt := range stmts {
		if _, errExec := d.sql.Exec(stmt); errExec != nil {
			if isDuplicateColumn(errExec) {
				continue
			}
			return fmt.Errorf("migrate v5 (%s): %w", firstWords(stmt), errExec)
		}
	}

	// The order the key already fell through its groups was "lowest member
	// priority first" (ListByKey ORDER BY priority ASC). Freezing that per group
	// means the fallback order does not shift on the migration.
	if _, errExec := d.sql.Exec(`UPDATE key_packages
		SET group_priority = (
			SELECT MIN(m.priority) FROM key_packages m
			WHERE m.key_id = key_packages.key_id AND m.group_id = key_packages.group_id
		)
		WHERE group_priority IS NULL`); errExec != nil {
		return fmt.Errorf("migrate v5 backfill group_priority: %w", errExec)
	}

	// Catalog plans: 'windowed' plans refill, everything else is spend-once.
	if _, errExec := d.sql.Exec(`UPDATE packages
		SET quota_mode = CASE
			WHEN plan_type = 'windowed' THEN 'rolling'
			WHEN quota_scope IN ('hour','day','week','month') THEN 'rolling'
			ELSE 'lifetime' END
		WHERE quota_mode IS NULL OR quota_mode = ''`); errExec != nil {
		return fmt.Errorf("migrate v5 backfill packages.quota_mode: %w", errExec)
	}

	// Existing window rows keep their hours as the period.
	if _, errExec := d.sql.Exec(`UPDATE package_windows
		SET period_hours = window_hours
		WHERE period_hours IS NULL`); errExec != nil {
		return fmt.Errorf("migrate v5 backfill period_hours: %w", errExec)
	}

	if errRebuild := d.rebuildPackageWindows(); errRebuild != nil {
		return errRebuild
	}

	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 5 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v5 set version: %w", errVersion)
	}
	return nil
}

// rebuildPackageWindows lifts two v4 constraints that contradict the quota model:
//
//   - CHECK (window_hours > 0) forbade a line with no period, which is exactly
//     what a lifetime plan's sub-quota lines are.
//   - UNIQUE (package_id, window_hours) allowed only one line per period, so
//     "100k tokens AND 20 requests, both per 5h" — a completely ordinary offer —
//     could not be declared. Uniqueness belongs on (period, unit).
//
// SQLite cannot ALTER a CHECK, so the table is copied, same dance as
// rebuildLedgerCheck. Idempotent: a table already lacking the CHECK is skipped,
// and both index swaps are IF EXISTS / IF NOT EXISTS.
func (d *DB) rebuildPackageWindows() error {
	var sqlCreate string
	if errQuery := d.sql.QueryRow(
		`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'package_windows'`,
	).Scan(&sqlCreate); errQuery != nil {
		return fmt.Errorf("read package_windows schema: %w", errQuery)
	}

	if strings.Contains(sqlCreate, "window_hours > 0") {
		// period_hours was added by an ALTER above, so it sits at the end of the
		// column list; naming the columns explicitly keeps the copy correct
		// regardless of that order.
		const rebuilt = `CREATE TABLE package_windows (
			id            TEXT PRIMARY KEY,
			package_id    TEXT NOT NULL REFERENCES packages(id) ON DELETE CASCADE,
			window_hours  INTEGER NOT NULL CHECK (window_hours >= 0),
			period_hours  INTEGER,
			dimension     TEXT NOT NULL CHECK (dimension IN ('credit','token','request')),
			total_amount  INTEGER CHECK (total_amount IS NULL OR total_amount >= 0),
			priority      INTEGER NOT NULL DEFAULT 100,
			created_at    INTEGER NOT NULL
		)`
		steps := []string{
			`DROP INDEX IF EXISTS idx_package_windows_pkg`,
			`ALTER TABLE package_windows RENAME TO package_windows_v4`,
			rebuilt,
			`INSERT INTO package_windows
				(id, package_id, window_hours, period_hours, dimension, total_amount, priority, created_at)
			 SELECT id, package_id, window_hours, COALESCE(period_hours, window_hours),
					dimension, total_amount, priority, created_at
			 FROM package_windows_v4`,
			`DROP TABLE package_windows_v4`,
		}
		for _, stmt := range steps {
			if _, errExec := d.sql.Exec(stmt); errExec != nil {
				return fmt.Errorf("migrate v5 rebuild package_windows (%s): %w", firstWords(stmt), errExec)
			}
		}
	}

	if _, errExec := d.sql.Exec(`DROP INDEX IF EXISTS idx_package_windows_pkg`); errExec != nil {
		return fmt.Errorf("migrate v5 drop old window index: %w", errExec)
	}
	if _, errExec := d.sql.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_package_windows_line
		ON package_windows(package_id, window_hours, dimension)`); errExec != nil {
		return fmt.Errorf("migrate v5 window line index: %w", errExec)
	}
	return nil
}
