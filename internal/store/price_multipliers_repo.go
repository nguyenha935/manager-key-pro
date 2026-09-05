package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Multiplier scopes.
//
//   - 'provider' là hệ số cho MỘT nhà cung cấp upstream (mọi credential của nhà
//     đó): giá vốn, "nhà này đắt, nhân 1.5".
//   - 'upstream' là hệ số cho MỘT credential cụ thể của CPA (một api-key hoặc
//     một OAuth đã add vào host, id kiểu "claude:apikey:fd74e9378020"). Cùng một
//     nhà cung cấp có thể có credential rẻ và credential đắt — đây là chỗ nói
//     điều đó.
//   - 'key' là hệ số cho MỘT key của user: hợp đồng khách hàng, "khách này giảm
//     50%". Không hiện trong trang bảng giá vì bảng giá nói về NGUỒN CUNG.
const (
	MultiplierScopeProvider = "provider"
	MultiplierScopeUpstream = "upstream"
	MultiplierScopeKey      = "key"
)

// MaxPriceMultiplier is the sanity ceiling. A 1000x markup is already absurd;
// anything above it is far more likely a units mistake (someone typing basis
// points or percent) than an intention, and silently billing it would be real
// money out of a real wallet.
const MaxPriceMultiplier = 1000.0

// PriceMultiplier is one markup/discount factor.
type PriceMultiplier struct {
	Scope      string  `json:"scope"`
	ScopeID    string  `json:"scope_id"`
	Multiplier float64 `json:"multiplier"`
	Note       string  `json:"note"`
	UpdatedAt  int64   `json:"updated_at"`
}

// PriceMultipliersRepo reads and writes the price_multipliers table.
type PriceMultipliersRepo struct{ db *DB }

// PriceMultipliers returns the repository handle.
func (d *DB) PriceMultipliers() *PriceMultipliersRepo { return &PriceMultipliersRepo{db: d} }

// ErrInvalidMultiplierScope means the scope was neither 'provider' nor 'key'.
var ErrInvalidMultiplierScope = errors.New("price multiplier scope must be 'provider', 'upstream' or 'key'")

// ErrInvalidMultiplier means the factor is outside (0, MaxPriceMultiplier].
var ErrInvalidMultiplier = errors.New("price multiplier out of range")

// validateScope normalises and checks a scope/scope_id pair.
func validateScope(scope, scopeID string) (string, string, error) {
	scope = strings.ToLower(strings.TrimSpace(scope))
	scopeID = strings.TrimSpace(scopeID)
	if scope != MultiplierScopeProvider && scope != MultiplierScopeUpstream &&
		scope != MultiplierScopeKey {
		return "", "", fmt.Errorf("%w: got %q", ErrInvalidMultiplierScope, scope)
	}
	if scopeID == "" {
		return "", "", fmt.Errorf("price multiplier scope_id must not be empty (scope %q)", scope)
	}
	return scope, scopeID, nil
}

// Set upserts one multiplier. A zero or negative factor is rejected rather than
// stored: 0 would silently make every request free, and a negative factor would
// credit the customer for spending money.
func (r *PriceMultipliersRepo) Set(scope, scopeID string, mult float64, note string) error {
	scope, scopeID, errScope := validateScope(scope, scopeID)
	if errScope != nil {
		return errScope
	}
	if mult <= 0 {
		return fmt.Errorf("%w: %g must be greater than 0", ErrInvalidMultiplier, mult)
	}
	if mult > MaxPriceMultiplier {
		return fmt.Errorf("%w: %g exceeds the %g ceiling", ErrInvalidMultiplier, mult, MaxPriceMultiplier)
	}
	if _, errExec := r.db.sql.Exec(`
		INSERT INTO price_multipliers (scope, scope_id, multiplier, note, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(scope, scope_id) DO UPDATE SET
			multiplier = excluded.multiplier,
			note       = excluded.note,
			updated_at = excluded.updated_at`,
		scope, scopeID, mult, nullIfEmpty(note), Now()); errExec != nil {
		return fmt.Errorf("set price multiplier %s/%s: %w", scope, scopeID, errExec)
	}
	return nil
}

// Delete removes one multiplier. Deleting a row that is not there is not an
// error: the caller's intent ("this scope has no multiplier") already holds.
func (r *PriceMultipliersRepo) Delete(scope, scopeID string) error {
	scope, scopeID, errScope := validateScope(scope, scopeID)
	if errScope != nil {
		return errScope
	}
	if _, errExec := r.db.sql.Exec(
		`DELETE FROM price_multipliers WHERE scope = ? AND scope_id = ?`, scope, scopeID); errExec != nil {
		return fmt.Errorf("delete price multiplier %s/%s: %w", scope, scopeID, errExec)
	}
	return nil
}

// List returns every multiplier, providers first then keys, alphabetical inside
// each scope, so the admin page can render two stable sections.
func (r *PriceMultipliersRepo) List() ([]PriceMultiplier, error) {
	rows, errQuery := r.db.sql.Query(`
		SELECT scope, scope_id, multiplier, COALESCE(note, ''), updated_at
		FROM price_multipliers ORDER BY scope, scope_id`)
	if errQuery != nil {
		return nil, fmt.Errorf("query price multipliers: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]PriceMultiplier, 0, 8)
	for rows.Next() {
		var row PriceMultiplier
		if errScan := rows.Scan(&row.Scope, &row.ScopeID, &row.Multiplier,
			&row.Note, &row.UpdatedAt); errScan != nil {
			return nil, fmt.Errorf("scan price multiplier: %w", errScan)
		}
		out = append(out, row)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate price multipliers: %w", errRows)
	}
	return out, nil
}

// Get reads one multiplier. The bool reports whether a row exists — the caller
// decides the default, because "no row" means 1.0 here but the repo does not
// invent pricing policy.
func (r *PriceMultipliersRepo) Get(scope, scopeID string) (float64, bool, error) {
	scope, scopeID, errScope := validateScope(scope, scopeID)
	if errScope != nil {
		return 0, false, errScope
	}
	var mult float64
	errRow := r.db.sql.QueryRow(
		`SELECT multiplier FROM price_multipliers WHERE scope = ? AND scope_id = ?`,
		scope, scopeID).Scan(&mult)
	if errors.Is(errRow, sql.ErrNoRows) {
		return 0, false, nil
	}
	if errRow != nil {
		return 0, false, fmt.Errorf("get price multiplier %s/%s: %w", scope, scopeID, errRow)
	}
	// A row that somehow holds a nonsense value (hand-edited database, older
	// build) must not silently zero a charge; report it as missing so the caller
	// falls back to 1.0.
	if mult <= 0 || mult > MaxPriceMultiplier {
		return 0, false, nil
	}
	return mult, true, nil
}
