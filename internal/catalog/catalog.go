// Package catalog maintains the discovered upstream account list: which
// credentials CPA actually routes to, their base URLs and models. Two feeds
// populate it (design §R7): observations from scheduler.pick, and a boot-time
// parse of the host's config.yaml. It never stores api-key values.
package catalog

import (
	"log"
	"strings"
	"sync"

	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// harvestInterval throttles the pick feed: scheduler.pick fires per request,
// and one observation per provider per interval is plenty for a catalog whose
// consumers are admin selectors and log display.
var (
	harvestMu       sync.Mutex
	harvestLast     = map[string]int64{}
	harvestInterval = int64(30_000)
)

// HarvestCandidates upserts the candidate list of one scheduler.pick call.
// Called fire-and-forget from the pick hook: a slow write must never sit on
// the request path, and a failure is only worth a log line.
func HarvestCandidates(db *store.DB, req scheduler.PickRequest) {
	if db == nil || len(req.Candidates) == 0 {
		return
	}
	provider := req.Provider
	if provider == "" && len(req.Providers) > 0 {
		provider = req.Providers[0]
	}
	if provider != "" {
		harvestMu.Lock()
		now := store.Now()
		if last, seen := harvestLast[provider]; seen && now-last < harvestInterval {
			harvestMu.Unlock()
			return
		}
		harvestLast[provider] = now
		harvestMu.Unlock()
	}
	for _, cand := range req.Candidates {
		if strings.TrimSpace(cand.ID) == "" {
			continue
		}
		acc := store.UpstreamAccount{
			ID:       cand.ID,
			Provider: orDefault(cand.Provider, provider),
			Status:   cand.Status,
			Source:   store.AccountSourceScheduler,
		}
		if baseURL, ok := cand.Attributes["base_url"]; ok && baseURL != "" {
			acc.BaseURL = baseURL
		}
		if acc.Provider == "" {
			continue
		}
		if errUpsert := db.UpstreamAccounts().Upsert(acc); errUpsert != nil {
			log.Printf("[mkp] catalog harvest %s/%s: %v", acc.Provider, acc.ID, errUpsert)
		}
	}
}

// RefKnown reports whether an account_ref (bare auth ID or "provider:kind:id")
// matches a catalog row. SetBindings uses it to catch typos before a key
// silently routes nowhere.
func RefKnown(db *store.DB, ref string) bool {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return false
	}
	if parts := strings.Split(ref, ":"); len(parts) == 3 {
		ref = parts[2]
	}
	known, errKnown := db.UpstreamAccounts().ExistsID(ref)
	return errKnown == nil && known
}

func orDefault(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
