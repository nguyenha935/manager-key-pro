package store

import (
	"database/sql"
	"fmt"
	"strings"
)

// PricingBase is one source's published price for one model, in USD per 1M
// tokens. Rows are synced wholesale by the pricing worker and are NEVER merged
// into the operator-owned `pricing` table — resolution happens at read time.
type PricingBase struct {
	Source               string
	Model                string
	InputPerMtok         *float64 // nil = source states no rate (treated as unpriced)
	OutputPerMtok        *float64
	CachedPerMtok        *float64
	CacheCreationPerMtok *float64
	IsPublisher          bool
	SyncedAt             int64
}

// PricingBaseRepo reads and writes the synced base-price table.
type PricingBaseRepo struct{ db *DB }

// PricingBase returns the repository handle.
func (d *DB) PricingBase() *PricingBaseRepo { return &PricingBaseRepo{db: d} }

// ReplaceSource swaps every row of one source inside a single transaction. An
// empty payload deletes the source's rows: the caller decides policy (sources
// themselves never clear on fetch failure — see sync.go).
func (r *PricingBaseRepo) ReplaceSource(source string, rows []PricingBase) error {
	if source == "" {
		return fmt.Errorf("pricing base source must not be empty")
	}
	return r.db.Tx(func(tx *sql.Tx) error {
		if _, errExec := tx.Exec(`DELETE FROM pricing_base WHERE source = ?`, source); errExec != nil {
			return fmt.Errorf("clear source %s: %w", source, errExec)
		}
		const insert = `INSERT INTO pricing_base
			(source, model, input_per_mtok, output_per_mtok, cached_per_mtok,
			 cache_creation_per_mtok, is_publisher, synced_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`
		for _, row := range rows {
			if row.Model == "" {
				continue
			}
			if _, errExec := tx.Exec(insert, source, row.Model,
				floatPtrToAny(row.InputPerMtok), floatPtrToAny(row.OutputPerMtok),
				floatPtrToAny(row.CachedPerMtok), floatPtrToAny(row.CacheCreationPerMtok),
				boolToInt(row.IsPublisher), Now()); errExec != nil {
				return fmt.Errorf("insert pricing base %s/%s: %w", source, row.Model, errExec)
			}
		}
		return nil
	})
}

// ByModel returns every source's latest word on one model.
func (r *PricingBaseRepo) ByModel(model string) ([]PricingBase, error) {
	rows, errQuery := r.db.sql.Query(`SELECT `+pricingBaseColumns+`
		FROM pricing_base WHERE model = ? ORDER BY source`, model)
	if errQuery != nil {
		return nil, fmt.Errorf("query pricing base: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]PricingBase, 0, 4)
	for rows.Next() {
		var row PricingBase
		var in, outp, cached, cacheCreation sql.NullFloat64
		if errScan := rows.Scan(&row.Source, &row.Model, &in, &outp, &cached,
			&cacheCreation, &row.IsPublisher, &row.SyncedAt); errScan != nil {
			return nil, fmt.Errorf("scan pricing base: %w", errScan)
		}
		row.InputPerMtok = nullFloatToPtr(in)
		row.OutputPerMtok = nullFloatToPtr(outp)
		row.CachedPerMtok = nullFloatToPtr(cached)
		row.CacheCreationPerMtok = nullFloatToPtr(cacheCreation)
		out = append(out, row)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate pricing base: %w", errRows)
	}
	return out, nil
}

// ListSource returns every row of one source, for the admin pricing page.
func (r *PricingBaseRepo) ListSource(source string) ([]PricingBase, error) {
	rows, errQuery := r.db.sql.Query(`SELECT `+pricingBaseColumns+`
		FROM pricing_base WHERE source = ? ORDER BY model`, source)
	if errQuery != nil {
		return nil, fmt.Errorf("query pricing base source: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]PricingBase, 0, 64)
	for rows.Next() {
		row, errScan := scanPricingBase(rows)
		if errScan != nil {
			return nil, errScan
		}
		out = append(out, row)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate pricing base: %w", errRows)
	}
	return out, nil
}

// PriceBasePaged is one page of the merged catalog with the unfiltered total, so
// a UI can paginate without a second request.
type PriceBasePage struct {
	Rows  []PricingBase
	Total int
}

// ListPaged returns one page of the merged catalog, optionally filtered by a
// model-name substring. The base table holds thousands of synced rows — every
// model the sources publish, not just models this deployment has seen — and
// sending all of them to a browser serves nobody.
func (r *PricingBaseRepo) ListPaged(page, pageSize int, modelContains string) (PriceBasePage, error) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 50
	}
	where := ""
	args := []any{}
	if q := strings.TrimSpace(modelContains); q != "" {
		where = " WHERE model LIKE ? ESCAPE '\\'"
		args = append(args, "%"+escapeLike(q)+"%")
	}
	var total int
	if errScan := r.db.sql.QueryRow(
		`SELECT COUNT(1) FROM pricing_base`+where, args...).Scan(&total); errScan != nil {
		return PriceBasePage{}, fmt.Errorf("count pricing base: %w", errScan)
	}
	args = append(args, pageSize, (page-1)*pageSize)
	rows, errQuery := r.db.sql.Query(
		`SELECT `+pricingBaseColumns+` FROM pricing_base`+where+
			` ORDER BY model LIMIT ? OFFSET ?`, args...)
	if errQuery != nil {
		return PriceBasePage{}, fmt.Errorf("query pricing base paged: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]PricingBase, 0, pageSize)
	for rows.Next() {
		row, errScan := scanPricingBase(rows)
		if errScan != nil {
			return PriceBasePage{}, errScan
		}
		out = append(out, row)
	}
	if errRows := rows.Err(); errRows != nil {
		return PriceBasePage{}, errRows
	}
	return PriceBasePage{Rows: out, Total: total}, nil
}

// ListPagedModels returns the merged catalog filtered by an explicit model set
// before pagination. This avoids dropping served models after LIMIT/OFFSET.
func (r *PricingBaseRepo) ListPagedModels(page, pageSize int, modelContains string, models map[string]bool) (PriceBasePage, error) {
	rows, err := r.db.sql.Query(`SELECT ` + pricingBaseColumns + ` FROM pricing_base ORDER BY model`)
	if err != nil {
		return PriceBasePage{}, fmt.Errorf("query pricing base models: %w", err)
	}
	defer rows.Close()
	needle := strings.ToLower(strings.TrimSpace(modelContains))
	filtered := make([]PricingBase, 0, 128)
	seen := map[string]bool{}
	for rows.Next() {
		row, scanErr := scanPricingBase(rows)
		if scanErr != nil {
			return PriceBasePage{}, scanErr
		}
		if needle != "" && !strings.Contains(strings.ToLower(row.Model), needle) {
			continue
		}
		key := CanonicalModel(row.Model)
		if len(models) > 0 && !models[key] {
			continue
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		filtered = append(filtered, row)
	}
	if errRows := rows.Err(); errRows != nil {
		return PriceBasePage{}, errRows
	}
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 50
	}
	total := len(filtered)
	start := (page - 1) * pageSize
	if start >= total {
		filtered = nil
	} else {
		end := start + pageSize
		if end > total {
			end = total
		}
		filtered = filtered[start:end]
	}
	return PriceBasePage{Rows: filtered, Total: total}, nil
}

func CanonicalModel(model string) string { return strings.ToLower(strings.TrimSpace(model)) }

// escapeLike neutralises LIKE metacharacters so a model name containing % or _
// still matches literally.
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	return strings.ReplaceAll(s, `_`, `\_`)
}

// SourceSyncState reports when each source last landed successfully.
// JSON tags: the panel reads st.source/st.count/st.synced_at. Without tags Go
// marshals the exported names and every cell rendered "undefined".
type SourceSyncState struct {
	Source   string `json:"source"`
	Count    int    `json:"count"`
	SyncedAt int64  `json:"synced_at"`
}

// SourceStates lists per-source row count and last sync time.
func (r *PricingBaseRepo) SourceStates() ([]SourceSyncState, error) {
	rows, errQuery := r.db.sql.Query(
		`SELECT source, COUNT(*), MAX(synced_at) FROM pricing_base GROUP BY source ORDER BY source`)
	if errQuery != nil {
		return nil, fmt.Errorf("query source states: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]SourceSyncState, 0, 4)
	for rows.Next() {
		var item SourceSyncState
		if errScan := rows.Scan(&item.Source, &item.Count, &item.SyncedAt); errScan != nil {
			return nil, fmt.Errorf("scan source state: %w", errScan)
		}
		out = append(out, item)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate source states: %w", errRows)
	}
	return out, nil
}

const pricingBaseColumns = `source, model, input_per_mtok, output_per_mtok,
	cached_per_mtok, cache_creation_per_mtok, is_publisher, synced_at`

func scanPricingBase(row interface{ Scan(...any) error }) (PricingBase, error) {
	var rowOut PricingBase
	var in, outp, cached, cacheCreation sql.NullFloat64
	if errScan := row.Scan(&rowOut.Source, &rowOut.Model, &in, &outp, &cached,
		&cacheCreation, &rowOut.IsPublisher, &rowOut.SyncedAt); errScan != nil {
		return PricingBase{}, errScan
	}
	rowOut.InputPerMtok = nullFloatToPtr(in)
	rowOut.OutputPerMtok = nullFloatToPtr(outp)
	rowOut.CachedPerMtok = nullFloatToPtr(cached)
	rowOut.CacheCreationPerMtok = nullFloatToPtr(cacheCreation)
	return rowOut, nil
}

func floatPtrToAny(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

func nullFloatToPtr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	val := v.Float64
	return &val
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}
