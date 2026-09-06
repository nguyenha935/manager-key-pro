package pricing

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// maxModelsPerSource caps rows accepted from one source, the same guard the
// 9router patch uses against a hostile or corrupted catalog.
const maxModelsPerSource = 20_000

// httpClient is the sync-only client: 15s timeout and a dedicated UA. It never
// touches the request path — sync runs from the janitor or the admin button.
var httpClient = &http.Client{
	Timeout: 15 * time.Second,
}

// userAgent identifies sync traffic to public catalogs.
const userAgent = "manager-key-pro/0.4 (price sync)"

// httpGet is a seam for tests.
var httpGet = func(url string) ([]byte, error) {
	req, errReq := http.NewRequest(http.MethodGet, url, nil)
	if errReq != nil {
		return nil, errReq
	}
	req.Header.Set("User-Agent", userAgent)
	resp, errDo := httpClient.Do(req)
	if errDo != nil {
		return nil, errDo
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: status %d", url, resp.StatusCode)
	}
	body, errRead := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if errRead != nil {
		return nil, errRead
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("GET %s: empty body", url)
	}
	return body, nil
}

// SourceResult reports one source's sync outcome.
type SourceResult struct {
	Source   string `json:"source"`
	OK       bool   `json:"ok"`
	Models   int    `json:"models"`
	Rejected int    `json:"rejected,omitempty"`
	Error    string `json:"error,omitempty"`
	SyncedAt int64  `json:"synced_at"`
	State    string `json:"state,omitempty"`
}

// SyncResult reports the whole sweep plus the FX leg.
type SyncResult struct {
	Sources []SourceResult `json:"sources"`
	FX      *FXResult      `json:"fx,omitempty"`
	At      int64          `json:"at"`
}

// SyncSources fetches every registered source and replaces its pricing_base
// rows. Per-source failure isolation: one dead source neither aborts the sweep
// nor wipes its own previous rows — ReplaceSource is only called on success,
// and a zero-row parse counts as failure (an empty response is an error, not a
// new truth).
func SyncSources(db *store.DB) SyncResult {
	result := SyncResult{At: store.Now()}
	for _, src := range sources {
		raw, errFetch := httpGet(src.URL)
		if errFetch != nil {
			result.Sources = append(result.Sources, SourceResult{
				Source: src.ID, OK: false, State: "error", Error: errFetch.Error(), SyncedAt: store.Now(),
			})
			log.Printf("[mkp] pricing sync %s: %v", src.ID, errFetch)
			continue
		}
		rows, errParse := src.Parse(raw)
		if errParse != nil {
			result.Sources = append(result.Sources, SourceResult{
				Source: src.ID, OK: false, State: "error", Error: errParse.Error(), SyncedAt: store.Now(),
			})
			log.Printf("[mkp] pricing sync %s: %v", src.ID, errParse)
			continue
		}
		if len(rows) == 0 {
			result.Sources = append(result.Sources, SourceResult{
				Source: src.ID, OK: false, State: "error", Error: "empty catalog", SyncedAt: store.Now(),
			})
			log.Printf("[mkp] pricing sync %s: empty catalog, keeping previous rows", src.ID)
			continue
		}
		rows, rejected, errNormalize := normalizeSourceRowsPartial(rows)
		if errNormalize != nil {
			result.Sources = append(result.Sources, SourceResult{Source: src.ID, OK: false, State: "error", Error: errNormalize.Error(), SyncedAt: store.Now()})
			log.Printf("[mkp] pricing sync %s: %v", src.ID, errNormalize)
			continue
		}
		if len(rows) == 0 {
			result.Sources = append(result.Sources, SourceResult{Source: src.ID, OK: false, Rejected: rejected, State: "error", Error: "no valid priced models", SyncedAt: store.Now()})
			log.Printf("[mkp] pricing sync %s: no valid rows (%d rejected), keeping previous rows", src.ID, rejected)
			continue
		}
		// Never replace a healthy snapshot with a suspiciously truncated feed.
		// Public catalogs occasionally return a partial page while still returning
		// HTTP 200; retaining the last good snapshot is safer than silently making
		// hundreds of models unpriced.
		if previous, errPrev := db.PricingBase().ListSource(src.ID); errPrev == nil && len(previous) >= 100 {
			minimum := len(previous) / 2
			if minimum < 100 {
				minimum = 100
			}
			if len(rows) < minimum {
				result.Sources = append(result.Sources, SourceResult{Source: src.ID, OK: false,
					Rejected: rejected,
					State:    "degraded", Error: fmt.Sprintf("degraded catalog: %d rows, previous %d", len(rows), len(previous)), SyncedAt: store.Now()})
				log.Printf("[mkp] pricing sync %s: degraded catalog (%d rows, previous %d), keeping previous", src.ID, len(rows), len(previous))
				continue
			}
		}
		if len(rows) > maxModelsPerSource {
			rows = rows[:maxModelsPerSource]
		}
		if errReplace := db.PricingBase().ReplaceSource(src.ID, rows); errReplace != nil {
			result.Sources = append(result.Sources, SourceResult{
				Source: src.ID, OK: false, State: "error", Error: errReplace.Error(), SyncedAt: store.Now(),
			})
			log.Printf("[mkp] pricing sync %s: %v", src.ID, errReplace)
			continue
		}
		result.Sources = append(result.Sources, SourceResult{
			Source: src.ID, OK: true, State: "ok", Models: len(rows), Rejected: rejected, SyncedAt: store.Now(),
		})
	}
	return result
}

func normalizeSourceRows(rows []store.PricingBase) ([]store.PricingBase, error) {
	valid, _, err := normalizeSourceRowsPartial(rows)
	return valid, err
}

// normalizeSourceRowsPartial isolates malformed records from a valid catalog.
// A source-level error is reserved for an unusable payload; one bad row must not
// discard every other provider/model in the same feed.
func normalizeSourceRowsPartial(rows []store.PricingBase) ([]store.PricingBase, int, error) {
	out := make([]store.PricingBase, 0, len(rows))
	rejected := 0
	for _, row := range rows {
		row.Model = CanonicalModelName(row.Model)
		if row.Model == "" || len(row.Model) > 200 {
			rejected++
			continue
		}
		if !rowComplete(row) {
			rejected++
			continue
		}
		out = append(out, row)
	}
	return dedupeRows(out), rejected, nil
}

// ---- FX ----

// fxSources is the free-FX registry: first success wins.
var fxSources = []string{
	"https://open.er-api.com/v6/latest/USD",
	"https://api.exchangerate.host/latest?base=USD&symbols=VND",
}

// FXResult reports the FX leg of a sync.
type FXResult struct {
	Rate     float64 `json:"rate"`
	Source   string  `json:"source"`
	OK       bool    `json:"ok"`
	Error    string  `json:"error,omitempty"`
	SyncedAt int64   `json:"synced_at"`
}

// SyncFX fetches the USD→VND rate from the first source that answers. The
// previous good rate survives total failure — FX rows are settings, so there
// is nothing to wipe.
func SyncFX() FXResult {
	for _, url := range fxSources {
		raw, errFetch := httpGet(url)
		if errFetch != nil {
			log.Printf("[mkp] fx %s: %v", url, errFetch)
			continue
		}
		rate, errRate := parseFXRate(raw)
		if errRate != nil {
			log.Printf("[mkp] fx %s: %v", url, errRate)
			continue
		}
		return FXResult{Rate: rate, Source: url, OK: true, SyncedAt: store.Now()}
	}
	return FXResult{OK: false, Error: "all fx sources failed", SyncedAt: store.Now()}
}

// parseFXRate accepts both shapes: er-api's {"rates":{"VND":…}} and
// exchangerate.host's {"rates":{"VND":…}} (identical after 2024 schema
// unification; both handled defensively).
func parseFXRate(raw []byte) (float64, error) {
	var doc struct {
		Rates map[string]float64 `json:"rates"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return 0, fmt.Errorf("parse fx: %w", err)
	}
	rate, ok := doc.Rates["VND"]
	if !ok || rate <= 1000 || rate > 100000 {
		return 0, fmt.Errorf("fx rate out of plausible range: %v", rate)
	}
	return rate, nil
}

// SyncAll runs the model sweep then the FX leg, persisting FX into settings
// when it succeeds. Called by the janitor (daily) and the admin button.
func SyncAll(db *store.DB) SyncResult {
	result := SyncSources(db)
	if strings.EqualFold(db.Settings().Get(store.SettingFXMode), "auto") {
		fx := SyncFX()
		result.FX = &fx
		if fx.OK {
			if errSet := db.Settings().Set(store.SettingVNDPerUSD,
				fmt.Sprintf("%.2f", fx.Rate)); errSet != nil {
				log.Printf("[mkp] fx persist: %v", errSet)
			}
		} else {
			if errSet := db.Settings().Set("fx_last_error", fx.Error); errSet != nil {
				log.Printf("[mkp] fx error persist: %v", errSet)
			}
		}
	}
	return result
}
