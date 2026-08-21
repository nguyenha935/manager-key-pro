package pricing

import (
	"errors"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Rate is a resolved per-model rate in micro-credit per million tokens — the
// same shape billing.Price carries, declared here so pricing does not import
// billing (billing imports pricing; the reverse would cycle).
type Rate struct {
	InputPerMtok      float64
	OutputPerMtok     float64
	ReasoningPerMtok  float64
	CacheReadPerMtok  float64
	CacheWritePerMtok float64
	PerCallCredit     float64
	HoldMultiplier    float64
}

// ErrUnpriced means no source — admin table, synced base, or built-in default
// — states a full rate for the model. Billing treats it as cost 0 plus an
// unpriced tally rather than inventing a fallback price.
var ErrUnpriced = errors.New("model has no stated price")

// ResolvedPrice is the effective price with its origin, mirroring the 9router
// patch's origin taxonomy so the admin page can label every row.
type ResolvedPrice struct {
	Rate
	Model  string `json:"model"`
	Origin string `json:"origin"` // admin | base:<source> | default | unpriced
}

// usdPerMtokToMicro converts a USD-per-1M-token rate to micro-credit per 1M
// tokens. 1 USD = 1,000,000 micro-credit, so the numbers coincide 1:1.
func usdPerMtokToMicro(v float64) float64 { return v * 1_000_000 }

// resolveBaseRow builds a resolved rate from one synced base row. A nil input
// rate means the source states no rate for that direction.
func resolveBaseRow(row store.PricingBase) Rate {
	p := Rate{HoldMultiplier: 1.5}
	if row.InputPerMtok != nil {
		p.InputPerMtok = usdPerMtokToMicro(*row.InputPerMtok)
	}
	if row.OutputPerMtok != nil {
		p.OutputPerMtok = usdPerMtokToMicro(*row.OutputPerMtok)
		p.ReasoningPerMtok = p.OutputPerMtok
	}
	if row.CachedPerMtok != nil {
		p.CacheReadPerMtok = usdPerMtokToMicro(*row.CachedPerMtok)
	}
	if row.CacheCreationPerMtok != nil {
		p.CacheWritePerMtok = usdPerMtokToMicro(*row.CacheCreationPerMtok)
	}
	return p
}

// Resolve finds the effective price for a model name. Precedence:
//
//  1. admin `pricing` row            (origin "admin")
//  2. publisher quote in pricing_base (origin "base:<source>")
//  3. cheapest complete reseller row (origin "base:<source>")
//  4. built-in DefaultPrices          (origin "default")
//  5. ErrUnpriced
//
// Name lookup degrades exactly like the 9router patch: exact name, then each
// "/"-suffix, then variant suffixes (-thinking/-agentic) stripped. Nothing is
// guessed beyond that — a name nobody prices is reported unpriced, not billed
// at another model's rate.
// defaultRates mirrors billing.DefaultPrices without importing billing. The
// values are the same seed table; both sides note the pairing.
var defaultRates = map[string]Rate{
	"claude-sonnet-5": {InputPerMtok: 3_000_000, OutputPerMtok: 15_000_000, ReasoningPerMtok: 15_000_000, CacheReadPerMtok: 1_000_000, CacheWritePerMtok: 4_000_000, HoldMultiplier: 1.5},
	"claude-opus-5":   {InputPerMtok: 15_000_000, OutputPerMtok: 75_000_000, ReasoningPerMtok: 75_000_000, CacheReadPerMtok: 2_000_000, CacheWritePerMtok: 19_000_000, HoldMultiplier: 1.5},
	"claude-haiku-5":  {InputPerMtok: 1_000_000, OutputPerMtok: 4_000_000, ReasoningPerMtok: 4_000_000, CacheReadPerMtok: 1_000_000, CacheWritePerMtok: 1_000_000, HoldMultiplier: 1.5},
}

// Resolve finds the effective rate for a model name. Precedence:
//
//  1. admin `pricing` row             (origin "admin")
//  2. publisher quote in pricing_base (origin "base:<source>")
//  3. best reseller row in pricing_base, by source priority (origin "base:<source>")
//  4. built-in defaults               (origin "default")
//  5. ErrUnpriced
//
// Name lookup degrades exactly like the 9router patch: exact name, then each
// "/"-suffix, then variant suffixes (-thinking/-agentic) stripped. Nothing is
// guessed beyond that — a name nobody prices is reported unpriced, not billed
// at another model's rate.
func Resolve(db *store.DB, model string) (ResolvedPrice, error) {
	for _, candidate := range lookupNames(model) {
		if p, err := loadAdminRow(db, candidate); err == nil {
			return ResolvedPrice{Rate: p, Model: model, Origin: "admin"}, nil
		}
	}
	for _, candidate := range lookupNames(model) {
		rows, errRows := db.PricingBase().ByModel(candidate)
		if errRows == nil {
			if chosen, ok := chooseBaseRow(rows); ok {
				return ResolvedPrice{
					Rate: resolveBaseRow(chosen), Model: model,
					Origin: "base:" + chosen.Source,
				}, nil
			}
		}
	}
	for _, candidate := range lookupNames(model) {
		if p, ok := defaultRates[candidate]; ok {
			return ResolvedPrice{Rate: p, Model: model, Origin: "default"}, nil
		}
	}
	return ResolvedPrice{Model: model, Origin: "unpriced"}, ErrUnpriced
}

// loadAdminRow reads the operator-owned pricing table directly. Reading via
// billing would need the billing import — cycle — so the SELECT lives here.
func loadAdminRow(db *store.DB, model string) (Rate, error) {
	var r Rate
	err := db.SQL().QueryRow(`
		SELECT input_per_mtok, output_per_mtok, reasoning_per_mtok,
			cache_read_per_mtok, cache_write_per_mtok, COALESCE(per_call_credit,0), hold_multiplier
		FROM pricing WHERE model = ?`, model).
		Scan(&r.InputPerMtok, &r.OutputPerMtok, &r.ReasoningPerMtok,
			&r.CacheReadPerMtok, &r.CacheWritePerMtok, &r.PerCallCredit, &r.HoldMultiplier)
	return r, err
}

// chooseBaseRow applies publisher-outranks-reseller and price tie-breaking
// over one model's synced rows. Only complete rows (both directions stated)
// qualify — half a rate is no rate.
func chooseBaseRow(rows []store.PricingBase) (store.PricingBase, bool) {
	best := store.PricingBase{}
	found := false
	for _, row := range rows {
		if !rowComplete(row) {
			continue
		}
		if !found {
			best, found = row, true
			continue
		}
		if row.IsPublisher && !best.IsPublisher {
			best = row
			continue
		}
		if row.IsPublisher == best.IsPublisher {
			if SourcePriority(row.Source) < SourcePriority(best.Source) {
				best = row
			}
		}
	}
	return best, found
}

// lookupNames degrades a model name for lookup: the exact lowercased name,
// then progressively shorter "/"-prefixes, then variant suffixes stripped.
func lookupNames(model string) []string {
	name := strings.ToLower(strings.TrimSpace(model))
	if name == "" {
		return nil
	}
	seen := map[string]bool{}
	out := []string{name}
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for i := len(name) - 1; i > 0; i-- {
		if name[i] == '/' {
			add(name[i+1:])
		}
	}
	for _, suffix := range []string{"-thinking", "-agentic", "-reasoning"} {
		if strings.HasSuffix(name, suffix) {
			add(strings.TrimSuffix(name, suffix))
		}
	}
	return out
}

// UnpricedModels returns the distinct model names seen in usage that resolve
// to ErrUnpriced, newest first, for the admin pricing page.
type UnpricedRow struct {
	Model    string `json:"model"`
	Requests int64  `json:"requests"`
	LastSeen int64  `json:"last_seen"`
}

func UnpricedModels(db *store.DB) ([]UnpricedRow, error) {
	models, errModels := db.RequestAttempts().DistinctModels()
	if errModels != nil {
		return nil, errModels
	}
	out := make([]UnpricedRow, 0, 8)
	for _, m := range models {
		if _, err := Resolve(db, m); errors.Is(err, ErrUnpriced) {
			out = append(out, UnpricedRow{Model: m})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Model < out[j].Model })
	return out, nil
}
