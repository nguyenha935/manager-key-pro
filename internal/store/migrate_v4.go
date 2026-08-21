package store

import "fmt"

// migrateV4 upgrades schema v3 -> v4 (2026-08-21). It is purely ADDITIVE:
// ADD COLUMN, CREATE TABLE IF NOT EXISTS, CREATE INDEX IF NOT EXISTS. No table
// is rebuilt, nothing is dropped. That constraint is what makes the in-place
// production migration safe on a WAL database, and it is also the rollback
// story: the previous .so runs fine on a v4 database because it never reads
// the new columns.
//
// What v4 adds, per feature:
//   - Multi-window AND-gated quotas: key_packages.group_id groups the windows
//     of one plan; package_windows declares them in the plan catalog;
//     reservation_packages holds one reservation's take on EVERY member window.
//   - Key masking: keys.last4 (suffix for sk******1234 display) and
//     base_url_hint (cache of the last upstream base url seen for the key).
//   - Upstream account catalog: upstream_accounts, harvested from
//     scheduler.pick candidates and parsed from the CPA config file.
//   - Synced model base prices: pricing_base, one row per (source, model),
//     never overlaid onto the operator-owned `pricing` table.
//
// Backfill is deliberately behaviour-preserving: every existing key_package
// becomes a single-member group, so AND-gating a one-element group is exactly
// the pre-v4 behaviour and the three production packages keep their semantics.
func (d *DB) migrateV4() error {
	stmts := []string{
		`ALTER TABLE key_packages ADD COLUMN group_id TEXT`,
		`ALTER TABLE key_packages ADD COLUMN group_label TEXT`,
		`ALTER TABLE keys ADD COLUMN last4 TEXT`,
		`ALTER TABLE keys ADD COLUMN base_url_hint TEXT`,

		`CREATE TABLE IF NOT EXISTS package_windows (
			id            TEXT PRIMARY KEY,
			package_id    TEXT NOT NULL REFERENCES packages(id) ON DELETE CASCADE,
			window_hours  INTEGER NOT NULL CHECK (window_hours > 0),
			dimension     TEXT NOT NULL CHECK (dimension IN ('credit','token','request')),
			total_amount  INTEGER CHECK (total_amount IS NULL OR total_amount >= 0),
			priority      INTEGER NOT NULL DEFAULT 100,
			created_at    INTEGER NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_package_windows_pkg
			ON package_windows(package_id, window_hours)`,

		`CREATE TABLE IF NOT EXISTS reservation_packages (
			reservation_id TEXT NOT NULL REFERENCES reservations(reservation_id) ON DELETE CASCADE,
			key_package_id TEXT NOT NULL,
			dimension      TEXT NOT NULL,
			amount         INTEGER NOT NULL DEFAULT 0,
			settled        INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (reservation_id, key_package_id)
		)`,
		// reservations.key_package_id is kept (first member of the group) for
		// backward compatibility with attribution queries, but THIS table is
		// the source of truth for multi-window holds.

		`CREATE TABLE IF NOT EXISTS upstream_accounts (
			id           TEXT NOT NULL,
			provider     TEXT NOT NULL,
			base_url     TEXT,
			account_type TEXT,
			models       TEXT NOT NULL DEFAULT '[]',
			source       TEXT NOT NULL CHECK (source IN ('scheduler','config')),
			status       TEXT,
			first_seen   INTEGER NOT NULL,
			last_seen    INTEGER NOT NULL,
			PRIMARY KEY (id, provider)
		)`,

		`CREATE TABLE IF NOT EXISTS pricing_base (
			source                 TEXT NOT NULL,
			model                  TEXT NOT NULL,
			input_per_mtok         REAL,
			output_per_mtok        REAL,
			cached_per_mtok        REAL,
			cache_creation_per_mtok REAL,
			is_publisher           INTEGER NOT NULL DEFAULT 0,
			synced_at              INTEGER NOT NULL,
			PRIMARY KEY (source, model)
		)`,

		`CREATE INDEX IF NOT EXISTS idx_key_packages_group
			ON key_packages(key_id, group_id, status)`,
		`CREATE INDEX IF NOT EXISTS idx_reqlog_created ON request_logs(created_at DESC)`,
		`CREATE INDEX IF NOT EXISTS idx_reqlog_outcome ON request_logs(outcome, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_upstream_last_seen ON upstream_accounts(last_seen)`,
		`CREATE INDEX IF NOT EXISTS idx_pricing_base_model ON pricing_base(model)`,
	}
	for _, stmt := range stmts {
		if _, errExec := d.sql.Exec(stmt); errExec != nil {
			if isDuplicateColumn(errExec) {
				continue
			}
			return fmt.Errorf("migrate v4 (%s): %w", firstWords(stmt), errExec)
		}
	}

	// Behaviour-preserving backfill: singleton group per existing package.
	if _, errExec := d.sql.Exec(`UPDATE key_packages
		SET group_id = 'grp-' || id
		WHERE group_id IS NULL OR group_id = ''`); errExec != nil {
		return fmt.Errorf("migrate v4 backfill group_id: %w", errExec)
	}
	// In-flight holds must survive the restart into reservation_packages.
	if _, errExec := d.sql.Exec(`INSERT OR IGNORE INTO reservation_packages
			(reservation_id, key_package_id, dimension, amount, settled)
		SELECT r.reservation_id, r.key_package_id,
		       COALESCE(kp.dimension, 'credit'), r.hold, 0
		FROM reservations r
		LEFT JOIN key_packages kp ON kp.id = r.key_package_id
		WHERE r.status = 'open' AND r.key_package_id IS NOT NULL`); errExec != nil {
		return fmt.Errorf("migrate v4 backfill reservation_packages: %w", errExec)
	}
	// Legacy windowed catalog plans get one package_windows row so the plan
	// editor has something to show; lifetime plans declare none. The hours come
	// from window_hours on v2-era databases, else from the scope mapping.
	hasPkgWindowHours, errProbe := d.columnExists("packages", "window_hours")
	if errProbe != nil {
		return fmt.Errorf("migrate v4 probe packages.window_hours: %w", errProbe)
	}
	windowExpr := `CASE p.quota_scope
		WHEN 'hour' THEN 1 WHEN 'day' THEN 24 WHEN 'week' THEN 168 WHEN 'month' THEN 720
		ELSE 0 END`
	if hasPkgWindowHours {
		windowExpr = `COALESCE(p.window_hours, ` + windowExpr + `)`
	}
	if _, errExec := d.sql.Exec(`INSERT OR IGNORE INTO package_windows
			(id, package_id, window_hours, dimension, total_amount, priority, created_at)
		SELECT 'pw-' || p.id, p.id, ` + windowExpr + `,
		       CASE p.quota_kind WHEN 'token' THEN 'token' WHEN 'request' THEN 'request'
		                         ELSE 'credit' END,
		       CASE WHEN p.quota_kind = 'unlimited' THEN NULL ELSE p.quota_amount END,
		       100, ?
		FROM packages p
		WHERE ` + windowExpr + ` > 0`, Now()); errExec != nil {
		return fmt.Errorf("migrate v4 backfill package_windows: %w", errExec)
	}

	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 4 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v4 set version: %w", errVersion)
	}
	return nil
}
