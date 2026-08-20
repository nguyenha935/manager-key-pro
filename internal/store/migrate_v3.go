package store

import (
	"fmt"
	"strings"
)

// migrateV3 upgrades schema v2 -> v3 (2026-08-20). It moves quota off the keys
// table and makes one log row correspond to one model execution.
//
// Design notes that are easy to get wrong later:
//
//   - key_packages replaces the three overlapping period columns on keys
//     (quota_scope + plan_type + window_hours). Legacy columns are FROZEN, not
//     dropped: they keep their values so a bad migration can be diagnosed, but
//     no new code reads them.
//
//   - request_attempts.request_id is NULLABLE on purpose. A usage record that
//     cannot be matched to a pre-registered attempt still carries billing data,
//     so it is written as an orphan row rather than dropped.
//
//   - The FK on request_attempts.request_id uses ON DELETE SET NULL, never
//     CASCADE. Purge deletes expired full-mode request_logs rows, and a cascade
//     there would destroy token/cost history.
//
//   - request_logs.request_id needs a FULL unique index for the FK to resolve
//     (a partial index does not satisfy one), which is why legacy rows are
//     backfilled with a synthetic 'legacy-<id>' value before the index is made.
//
//   - plan_type / window_hours are added by migrateV2, not by schema.sql. This
//     migration must not assume they exist, so every read of them goes through
//     a pragma check first.
func (d *DB) migrateV3() error {
	hasPlanType, errPlan := d.columnExists("keys", "plan_type")
	if errPlan != nil {
		return fmt.Errorf("migrate v3 probe plan_type: %w", errPlan)
	}
	hasWindowHours, errWindow := d.columnExists("keys", "window_hours")
	if errWindow != nil {
		return fmt.Errorf("migrate v3 probe window_hours: %w", errWindow)
	}

	stmts := []string{
		// One row per quota package attached to a key. Multiple packages may be
		// active at once; priority decides which is consumed first.
		`CREATE TABLE IF NOT EXISTS key_packages (
			id            TEXT PRIMARY KEY,
			key_id        TEXT NOT NULL REFERENCES keys(id) ON DELETE CASCADE,
			user_id       TEXT NOT NULL,                       -- snapshot of the owner at assignment
			package_id    TEXT REFERENCES packages(id),        -- NULL for ad-hoc packages
			quota_mode    TEXT NOT NULL,                       -- lifetime = use-count + deadline, rolling = renewing window
			dimension     TEXT NOT NULL,                       -- credit | token | request
			total_amount  INTEGER,                             -- NULL = unlimited, 0 = block
			used_amount   INTEGER NOT NULL DEFAULT 0,
			window_hours  INTEGER,                             -- rolling only: 5 | 168 | 720
			cycle_start   INTEGER,                             -- rolling only
			cycle_end     INTEGER,
			next_renewal  INTEGER,
			valid_from    INTEGER,                             -- lifetime only
			valid_until   INTEGER,                             -- NULL = no deadline
			priority      INTEGER NOT NULL DEFAULT 100,        -- lower is consumed first
			status        TEXT NOT NULL DEFAULT 'active',
			created_at    INTEGER NOT NULL,
			updated_at    INTEGER NOT NULL,
			created_by    TEXT,
			CHECK (quota_mode IN ('lifetime','rolling')),
			CHECK (dimension IN ('credit','token','request')),
			CHECK (status IN ('active','exhausted','expired','awaiting_renewal','disabled','removed')),
			CHECK (used_amount >= 0),
			CHECK (total_amount IS NULL OR total_amount >= 0),
			CHECK (quota_mode <> 'rolling' OR (window_hours IS NOT NULL AND window_hours > 0))
		)`,
		// Consumption order: priority, then earliest deadline, then age.
		`CREATE INDEX IF NOT EXISTS idx_key_packages_order
			ON key_packages(key_id, status, priority, created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_key_packages_renewal
			ON key_packages(status, quota_mode, cycle_end)`,
		`CREATE INDEX IF NOT EXISTS idx_key_packages_user ON key_packages(user_id)`,

		// request_logs becomes the primary one-row-per-model-execution record.
		`ALTER TABLE request_logs ADD COLUMN request_id TEXT`,
		`ALTER TABLE request_logs ADD COLUMN trace_id TEXT`,
		`ALTER TABLE request_logs ADD COLUMN model_requested TEXT`,
		`ALTER TABLE request_logs ADD COLUMN model_served TEXT`,
		`ALTER TABLE request_logs ADD COLUMN source_format TEXT`,
		`ALTER TABLE request_logs ADD COLUMN stream INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE request_logs ADD COLUMN outcome TEXT`,
		`ALTER TABLE request_logs ADD COLUMN error_type TEXT`,
		`ALTER TABLE request_logs ADD COLUMN error_message TEXT`,
		`ALTER TABLE request_logs ADD COLUMN upstream_request_id TEXT`,
		`ALTER TABLE request_logs ADD COLUMN retry_after_ms INTEGER`,
		`ALTER TABLE request_logs ADD COLUMN ttft_ms INTEGER`,
		`ALTER TABLE request_logs ADD COLUMN latency_ms INTEGER`,
		`ALTER TABLE request_logs ADD COLUMN reasoning_tokens INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE request_logs ADD COLUMN cached_tokens INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE request_logs ADD COLUMN total_tokens INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE request_logs ADD COLUMN quota_reserved INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE request_logs ADD COLUMN quota_charged INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE request_logs ADD COLUMN quota_refunded INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE request_logs ADD COLUMN key_package_id TEXT`,
		`ALTER TABLE request_logs ADD COLUMN client_ip TEXT`,
		`ALTER TABLE request_logs ADD COLUMN started_at INTEGER`,
		`ALTER TABLE request_logs ADD COLUMN completed_at INTEGER`,

		// Legacy rows predate request_id. Give them a synthetic one so the unique
		// index below can cover every row.
		`UPDATE request_logs SET request_id = 'legacy-' || id WHERE request_id IS NULL OR request_id = ''`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_reqlog_request_id ON request_logs(request_id)`,
		`CREATE INDEX IF NOT EXISTS idx_reqlog_trace ON request_logs(trace_id)`,

		// One row per upstream attempt. Pre-registered by intercept_after, then
		// claimed by usage.handle.
		`CREATE TABLE IF NOT EXISTS request_attempts (
			id                    INTEGER PRIMARY KEY AUTOINCREMENT,
			request_id            TEXT REFERENCES request_logs(request_id) ON DELETE SET NULL,
			attempt_no            INTEGER NOT NULL,
			key_id                TEXT,
			provider              TEXT,
			upstream_account      TEXT,                        -- Metadata["selected_auth_id"]
			model                 TEXT,
			upstream_model        TEXT,
			started_at            INTEGER,
			ended_at              INTEGER,
			duration_ms           INTEGER,
			http_status           INTEGER,
			outcome               TEXT,
			error_code            TEXT,
			error_type            TEXT,
			error_message         TEXT,                        -- redacted
			upstream_body_excerpt TEXT,                        -- redacted, honours log_mode
			input_tokens          INTEGER NOT NULL DEFAULT 0,
			output_tokens         INTEGER NOT NULL DEFAULT 0,
			reasoning_tokens      INTEGER NOT NULL DEFAULT 0,
			cached_tokens         INTEGER NOT NULL DEFAULT 0,
			cache_read_tokens     INTEGER NOT NULL DEFAULT 0,
			cache_creation_tokens INTEGER NOT NULL DEFAULT 0,
			total_tokens          INTEGER NOT NULL DEFAULT 0,
			cost                  INTEGER NOT NULL DEFAULT 0,
			is_final              INTEGER NOT NULL DEFAULT 0,
			claimed_at            INTEGER,                     -- set when a usage record claims this attempt
			created_at            INTEGER NOT NULL
		)`,
		// attempt_no is unique per request, but orphan rows (request_id IS NULL)
		// must all be allowed to coexist — SQLite treats NULLs as distinct here.
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_attempts_request_no
			ON request_attempts(request_id, attempt_no)`,
		// The claim query filters on account + unclaimed, so index that path.
		`CREATE INDEX IF NOT EXISTS idx_attempts_claim
			ON request_attempts(upstream_account, claimed_at)`,
		`CREATE INDEX IF NOT EXISTS idx_attempts_key ON request_attempts(key_id, created_at)`,

		// Attribution: which package paid for this call.
		`ALTER TABLE reservations ADD COLUMN key_package_id TEXT`,
		`ALTER TABLE usage_records ADD COLUMN key_package_id TEXT`,
		`ALTER TABLE usage_records ADD COLUMN request_id TEXT`,
		`ALTER TABLE usage_records ADD COLUMN ref_id TEXT`,
		`ALTER TABLE credit_ledger ADD COLUMN key_package_id TEXT`,
		`ALTER TABLE credit_ledger ADD COLUMN attempt_no INTEGER`,
		// Deterministic ref_id (usage:<request_id>:<attempt_no>) makes charging
		// idempotent: a replayed usage record cannot debit twice.
		//
		// The index must be FULL, not partial. SQLite refuses a partial index as an
		// ON CONFLICT target ("does not match any PRIMARY KEY or UNIQUE
		// constraint") exactly as it refuses one as an FK target. A full unique
		// index still allows many NULLs, so legacy rows without a ref_id coexist.
		// The DROP handles databases that already got the partial version.
		`DROP INDEX IF EXISTS idx_usage_ref_id`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_usage_ref_id ON usage_records(ref_id)`,
		`CREATE INDEX IF NOT EXISTS idx_usage_request ON usage_records(request_id)`,
		`CREATE INDEX IF NOT EXISTS idx_usage_package ON usage_records(key_package_id)`,
	}

	for _, stmt := range stmts {
		if _, errExec := d.sql.Exec(stmt); errExec != nil {
			if isDuplicateColumn(errExec) {
				continue
			}
			return fmt.Errorf("migrate v3 (%s): %w", firstWords(stmt), errExec)
		}
	}

	if errBackfill := d.backfillKeyPackages(hasPlanType, hasWindowHours); errBackfill != nil {
		return errBackfill
	}

	if _, errVersion := d.sql.Exec(`UPDATE schema_meta SET version = 3 WHERE id = 1`); errVersion != nil {
		return fmt.Errorf("migrate v3 set version: %w", errVersion)
	}
	return nil
}

// rebuildLedgerCheck widens credit_ledger's reason CHECK to include 'hold'.
// Databases created before v0.3 carry the v1 constraint without 'hold', and
// SQLite cannot ALTER a CHECK in place — the table must be copied. Idempotent:
// a database whose constraint already lists 'hold' is left untouched.
func (d *DB) rebuildLedgerCheck() error {
	var sqlCreate string
	if errQuery := d.sql.QueryRow(
		`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'credit_ledger'`,
	).Scan(&sqlCreate); errQuery != nil {
		return fmt.Errorf("read credit_ledger schema: %w", errQuery)
	}
	if strings.Contains(sqlCreate, "'hold'") {
		return nil
	}
	widened := strings.Replace(sqlCreate,
		`'referral_bonus','adjust')`,
		`'referral_bonus','adjust','hold')`, 1)
	if widened == sqlCreate {
		// Constraint text drifted from expectation: fail loudly rather than
		// write a second mismatched copy.
		return fmt.Errorf("credit_ledger CHECK does not match the v1 text; refusing blind rebuild")
	}
	// Copy-in-place dance: FKs must be off while the table is swapped, and the
	// version bump below runs inside the caller's connection so foreign_keys
	// pragma state is per-connection and restored on next open anyway.
	if _, errExec := d.sql.Exec(`ALTER TABLE credit_ledger RENAME TO credit_ledger_v1check`); errExec != nil {
		return fmt.Errorf("rename old ledger: %w", errExec)
	}
	if _, errExec := d.sql.Exec(widened); errExec != nil {
		return fmt.Errorf("create widened ledger: %w", errExec)
	}
	if _, errExec := d.sql.Exec(`INSERT INTO credit_ledger SELECT * FROM credit_ledger_v1check`); errExec != nil {
		return fmt.Errorf("copy ledger rows: %w", errExec)
	}
	if _, errExec := d.sql.Exec(`DROP TABLE credit_ledger_v1check`); errExec != nil {
		return fmt.Errorf("drop old ledger: %w", errExec)
	}
	return nil
}

// columnExists reports whether table.column is present, so the migration can run
// on a database where migrateV2's ALTERs never landed.
func (d *DB) columnExists(table, column string) (bool, error) {
	rows, errQuery := d.sql.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if errQuery != nil {
		return false, fmt.Errorf("table_info %s: %w", table, errQuery)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			cid        int
			name       string
			ctype      string
			notNull    int
			dfltValue  any
			primaryKey int
		)
		if errScan := rows.Scan(&cid, &name, &ctype, &notNull, &dfltValue, &primaryKey); errScan != nil {
			return false, fmt.Errorf("scan table_info %s: %w", table, errScan)
		}
		if name == column {
			return true, nil
		}
	}
	if errRows := rows.Err(); errRows != nil {
		return false, fmt.Errorf("iterate table_info %s: %w", table, errRows)
	}
	return false, nil
}

// legacyKeyQuota is one key's frozen quota columns, read before conversion.
type legacyKeyQuota struct {
	KeyID       string
	UserID      string
	QuotaKind   string
	QuotaScope  string
	QuotaAmount int64
	QuotaUsed   int64
	PeriodStart int64
	PeriodEnd   int64
	PlanType    string
	WindowHours int64
	PackageID   string
}

// backfillKeyPackages converts each key's legacy quota into exactly one
// key_packages row. It is idempotent: keys that already have a package are
// skipped, so running the migration twice does not double a key's allowance.
func (d *DB) backfillKeyPackages(hasPlanType, hasWindowHours bool) error {
	planExpr := `'lifetime'`
	if hasPlanType {
		planExpr = `COALESCE(plan_type, 'lifetime')`
	}
	windowExpr := `0`
	if hasWindowHours {
		windowExpr = `COALESCE(window_hours, 0)`
	}

	query := fmt.Sprintf(`
		SELECT id, user_id, COALESCE(quota_kind,'credit'), COALESCE(quota_scope,'lifetime'),
			COALESCE(quota_amount,0), COALESCE(quota_used,0),
			COALESCE(period_start,0), COALESCE(period_end,0),
			%s, %s, COALESCE(package_id,'')
		FROM keys
		WHERE id NOT IN (SELECT key_id FROM key_packages)`, planExpr, windowExpr)

	rows, errQuery := d.sql.Query(query)
	if errQuery != nil {
		return fmt.Errorf("migrate v3 read legacy quotas: %w", errQuery)
	}
	legacy := make([]legacyKeyQuota, 0, 16)
	for rows.Next() {
		var k legacyKeyQuota
		if errScan := rows.Scan(&k.KeyID, &k.UserID, &k.QuotaKind, &k.QuotaScope,
			&k.QuotaAmount, &k.QuotaUsed, &k.PeriodStart, &k.PeriodEnd,
			&k.PlanType, &k.WindowHours, &k.PackageID); errScan != nil {
			_ = rows.Close()
			return fmt.Errorf("migrate v3 scan legacy quota: %w", errScan)
		}
		legacy = append(legacy, k)
	}
	if errRows := rows.Err(); errRows != nil {
		_ = rows.Close()
		return fmt.Errorf("migrate v3 iterate legacy quotas: %w", errRows)
	}
	if errClose := rows.Close(); errClose != nil {
		return fmt.Errorf("migrate v3 close legacy quotas: %w", errClose)
	}

	now := Now()
	for _, k := range legacy {
		pkg := legacyToPackage(k, now)
		if _, errExec := d.sql.Exec(`
			INSERT INTO key_packages (id, key_id, user_id, package_id, quota_mode, dimension,
				total_amount, used_amount, window_hours, cycle_start, cycle_end, next_renewal,
				valid_from, valid_until, priority, status, created_at, updated_at, created_by)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'migrate_v3')`,
			pkg.id, k.KeyID, k.UserID, nullIfEmpty(k.PackageID), pkg.mode, pkg.dimension,
			pkg.totalAmount, k.QuotaUsed, pkg.windowHours, pkg.cycleStart, pkg.cycleEnd,
			pkg.nextRenewal, pkg.validFrom, pkg.validUntil, 100, "active",
			now, now); errExec != nil {
			return fmt.Errorf("migrate v3 insert package for key %s: %w", k.KeyID, errExec)
		}
	}
	return nil
}

// convertedPackage is the shape a legacy key maps onto.
type convertedPackage struct {
	id          string
	mode        string
	dimension   string
	totalAmount any
	windowHours any
	cycleStart  any
	cycleEnd    any
	nextRenewal any
	validFrom   any
	validUntil  any
}

// legacyToPackage decides mode/dimension/window for one legacy key.
//
// A key is "rolling" when its scope names a period or plan_type says windowed;
// everything else is a lifetime allowance. quota_kind 'unlimited' has no
// equivalent dimension, so it becomes credit with a NULL (unlimited) total.
func legacyToPackage(k legacyKeyQuota, now int64) convertedPackage {
	out := convertedPackage{id: newID("kpkg"), dimension: k.QuotaKind}

	var total any = k.QuotaAmount
	if k.QuotaKind == "unlimited" {
		out.dimension = "credit"
		total = nil // NULL total = unlimited, matching the 9Router convention
	}
	out.totalAmount = total

	windowed := k.PlanType == "windowed" ||
		k.QuotaScope == "hour" || k.QuotaScope == "day" ||
		k.QuotaScope == "week" || k.QuotaScope == "month"

	if !windowed {
		out.mode = "lifetime"
		out.validFrom = now
		if k.PeriodEnd > 0 {
			out.validUntil = k.PeriodEnd
		}
		return out
	}

	hours := k.WindowHours
	if hours <= 0 {
		hours = scopeHours(k.QuotaScope)
	}
	if hours <= 0 {
		// A windowed key with no resolvable length cannot renew safely; keep the
		// allowance as a lifetime package instead of inventing a cycle.
		out.mode = "lifetime"
		out.validFrom = now
		if k.PeriodEnd > 0 {
			out.validUntil = k.PeriodEnd
		}
		return out
	}

	start := k.PeriodStart
	if start <= 0 {
		start = now
	}
	end := k.PeriodEnd
	// Trust the stored window only when it matches the declared length: live data
	// has a key whose scope says 5h while the stored period spans 20 minutes.
	expected := hours * 3600 * 1000
	if end <= start || end-start != expected {
		end = start + expected
	}
	out.mode = "rolling"
	out.windowHours = hours
	out.cycleStart = start
	out.cycleEnd = end
	out.nextRenewal = end
	return out
}

// scopeHours maps a legacy quota_scope onto a window length in hours. It mirrors
// billing.WindowHours, duplicated here because store must not import billing.
func scopeHours(scope string) int64 {
	switch scope {
	case "hour":
		return 1
	case "day":
		return 24
	case "week":
		return 168
	case "month":
		return 24 * 30
	default:
		return 0
	}
}
