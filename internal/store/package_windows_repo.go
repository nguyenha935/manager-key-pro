package store

import (
	"database/sql"
	"fmt"
)

// PackageWindow is ONE sub-quota line of a catalog plan: an allowance in one
// unit, optionally over a period. A plan with N rows issues N AND-gated
// key_packages, so whichever line runs out first stops the request; 0 rows means
// the legacy single-package shape.
//
// TotalAmount nil means the line is unlimited: declared, but never blocking.
type PackageWindow struct {
	ID        string
	PackageID string
	// WindowHours is the line's period in hours, 0 for a line with no period
	// (a lifetime plan's lines). The column keeps its v1 name so the older .so
	// still reads these rows; v5 mirrors it into period_hours.
	WindowHours int64
	Dimension   string
	TotalAmount *int64 // nil = unlimited line
	Priority    int
	CreatedAt   int64
}

// WindowPresets are the period lengths the editor offers as buttons: 5h, 10h,
// 1d, 7d, 10d, 30d. They are shortcuts, NOT a whitelist — a plan may declare any
// positive period, because which periods a seller wants to meter on is their
// decision and the market's lengths do not fit a fixed list.
var WindowPresets = []int64{5, 10, 24, 168, 240, 720}

// maxWindowHours caps a period at ten years. There is no product reason for a
// longer one, and it catches a millisecond value pasted into an hours field.
const maxWindowHours = 24 * 365 * 10

// maxPlanWindows caps how many sub-quota lines one plan may declare. Every line
// is checked and debited on every request, so the ceiling exists to bound that
// work, not to shape the offer.
const maxPlanWindows = 12

// PackageWindowsRepo maintains the plan catalog's window declarations.
type PackageWindowsRepo struct{ db *DB }

// PackageWindows returns the repository handle.
func (d *DB) PackageWindows() *PackageWindowsRepo { return &PackageWindowsRepo{db: d} }

// ListByPackage returns a plan's sub-quota lines ordered by priority then period.
func (r *PackageWindowsRepo) ListByPackage(packageID string) ([]PackageWindow, error) {
	rows, errQuery := r.db.sql.Query(`SELECT `+packageWindowColumns+`
		FROM package_windows WHERE package_id = ? ORDER BY priority ASC, window_hours ASC`, packageID)
	if errQuery != nil {
		return nil, fmt.Errorf("query package windows: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	var out []PackageWindow
	for rows.Next() {
		w, errScan := scanPackageWindow(rows)
		if errScan != nil {
			return nil, errScan
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// ReplaceWindows swaps a plan's whole set of sub-quota lines atomically.
//
// What is rejected: a period outside (0, maxWindowHours], an unknown unit, a
// negative allowance, more than maxPlanWindows lines, and two lines that meter
// the SAME unit over the SAME period (one of them could never bind).
//
// What is deliberately allowed, and used to be refused:
//   - Any positive period, not just the presets. A seller metering on 6h or 90d
//     is a normal offer, and the editor's preset buttons are a convenience.
//   - Several lines sharing a period as long as their units differ — "100k
//     tokens AND 20 requests, both per 5h" is one of the commonest shapes on the
//     market and the old per-period uniqueness check made it impossible.
//   - A period of 0, which is a line with no period: what a lifetime plan's
//     lines look like, bounded by the allowance and the plan's deadline.
func (r *PackageWindowsRepo) ReplaceWindows(packageID string, windows []PackageWindow) error {
	if packageID == "" {
		return fmt.Errorf("package_id required")
	}
	if len(windows) > maxPlanWindows {
		return fmt.Errorf("a plan may declare at most %d quota lines, got %d", maxPlanWindows, len(windows))
	}
	type line struct {
		hours     int64
		dimension string
	}
	seen := make(map[line]bool, len(windows))
	for _, w := range windows {
		if w.WindowHours < 0 || w.WindowHours > maxWindowHours {
			return fmt.Errorf("quota line period %dh is out of range (0 = no period, max %dh)", w.WindowHours, maxWindowHours)
		}
		switch w.Dimension {
		case DimensionCredit, DimensionToken, DimensionRequest:
		default:
			return fmt.Errorf("quota line %dh has invalid unit %q", w.WindowHours, w.Dimension)
		}
		key := line{hours: w.WindowHours, dimension: w.Dimension}
		if seen[key] {
			return fmt.Errorf("duplicate quota line: %s per %dh declared twice", w.Dimension, w.WindowHours)
		}
		seen[key] = true
		if w.TotalAmount != nil && *w.TotalAmount < 0 {
			return fmt.Errorf("quota line %s per %dh must be >= 0", w.Dimension, w.WindowHours)
		}
	}
	return r.db.Tx(func(tx *sql.Tx) error {
		if _, errExec := tx.Exec(`DELETE FROM package_windows WHERE package_id = ?`, packageID); errExec != nil {
			return fmt.Errorf("clear windows: %w", errExec)
		}
		for i, w := range windows {
			priority := w.Priority
			if priority <= 0 {
				priority = 100 + i
			}
			var total any
			if w.TotalAmount != nil {
				total = *w.TotalAmount
			}
			// window_hours and period_hours carry the same number on purpose:
			// the old column is what the previous .so reads, the new one is the
			// name the model actually uses.
			if _, errExec := tx.Exec(`INSERT INTO package_windows
				(id, package_id, window_hours, period_hours, dimension, total_amount, priority, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				newID("pw"), packageID, w.WindowHours, w.WindowHours, w.Dimension, total, priority, Now()); errExec != nil {
				return fmt.Errorf("insert window: %w", errExec)
			}
		}
		return nil
	})
}

// The read prefers period_hours and falls back to window_hours, so rows written
// by the pre-v5 .so still report a period.
const packageWindowColumns = `id, package_id,
	COALESCE(period_hours, window_hours, 0), dimension, total_amount, priority, created_at`

func scanPackageWindow(row interface{ Scan(...any) error }) (PackageWindow, error) {
	var w PackageWindow
	var total sql.NullInt64
	if errScan := row.Scan(&w.ID, &w.PackageID, &w.WindowHours, &w.Dimension,
		&total, &w.Priority, &w.CreatedAt); errScan != nil {
		return PackageWindow{}, errScan
	}
	if total.Valid {
		v := total.Int64
		w.TotalAmount = &v
	}
	return w, nil
}
