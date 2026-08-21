package store

import (
	"database/sql"
	"fmt"
)

// PackageWindow is one declared window of a catalog plan. A plan with N rows
// issues N AND-gated key_packages; 0 rows means the legacy single-package shape.
type PackageWindow struct {
	ID          string
	PackageID   string
	WindowHours int64
	Dimension   string
	TotalAmount *int64 // nil = unlimited window
	Priority    int
	CreatedAt   int64
}

// WindowPresets are the supported rolling window lengths (hours): 5h, 7d, 10d,
// 30d. The plan editor and the key form both draw from this list.
var WindowPresets = []int64{5, 168, 240, 720}

// IsValidWindowPreset reports whether hours is one of the supported presets.
func IsValidWindowPreset(hours int64) bool {
	for _, p := range WindowPresets {
		if p == hours {
			return true
		}
	}
	return false
}

// PackageWindowsRepo maintains the plan catalog's window declarations.
type PackageWindowsRepo struct{ db *DB }

// PackageWindows returns the repository handle.
func (d *DB) PackageWindows() *PackageWindowsRepo { return &PackageWindowsRepo{db: d} }

// ListByPackage returns a plan's windows ordered by priority then length.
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

// ReplaceWindows swaps a plan's window set atomically. Validation: each window
// needs a valid preset length and a dimension; duplicate lengths are rejected;
// at most 4 windows per plan.
func (r *PackageWindowsRepo) ReplaceWindows(packageID string, windows []PackageWindow) error {
	if packageID == "" {
		return fmt.Errorf("package_id required")
	}
	if len(windows) > 4 {
		return fmt.Errorf("a plan may declare at most 4 windows, got %d", len(windows))
	}
	seen := make(map[int64]bool, len(windows))
	for _, w := range windows {
		if !IsValidWindowPreset(w.WindowHours) {
			return fmt.Errorf("window %dh is not one of the supported presets (5/168/240/720)", w.WindowHours)
		}
		if seen[w.WindowHours] {
			return fmt.Errorf("duplicate window %dh", w.WindowHours)
		}
		seen[w.WindowHours] = true
		switch w.Dimension {
		case DimensionCredit, DimensionToken, DimensionRequest:
		default:
			return fmt.Errorf("window %dh has invalid dimension %q", w.WindowHours, w.Dimension)
		}
		if w.TotalAmount != nil && *w.TotalAmount < 0 {
			return fmt.Errorf("window %dh total must be >= 0", w.WindowHours)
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
			if _, errExec := tx.Exec(`INSERT INTO package_windows
				(id, package_id, window_hours, dimension, total_amount, priority, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?)`,
				newID("pw"), packageID, w.WindowHours, w.Dimension, total, priority, Now()); errExec != nil {
				return fmt.Errorf("insert window: %w", errExec)
			}
		}
		return nil
	})
}

const packageWindowColumns = `id, package_id, window_hours, dimension, total_amount, priority, created_at`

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
