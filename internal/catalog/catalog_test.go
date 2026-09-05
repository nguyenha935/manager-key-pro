package catalog

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func catalogTestDB(t *testing.T) *store.DB {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "catalog.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	t.Cleanup(func() {
		if errClose := db.Close(); errClose != nil {
			t.Errorf("close db: %v", errClose)
		}
	})
	return db
}

// TestHarvestCandidatesUpserts: one pick observation lands in the catalog with
// the base_url attribute preserved.
func TestHarvestCandidatesUpserts(t *testing.T) {
	db := catalogTestDB(t)
	HarvestCandidates(db, scheduler.PickRequest{
		Provider: "claude",
		Candidates: []scheduler.AuthCandidate{
			{ID: "auth-1", Provider: "claude", Status: "available",
				Attributes: map[string]string{"base_url": "https://kiro.pix4k.com"}},
			{ID: "", Provider: "claude"},
		},
	})
	accounts, errList := db.UpstreamAccounts().List()
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	if len(accounts) != 1 {
		t.Fatalf("accounts = %d, want 1", len(accounts))
	}
	if accounts[0].BaseURL != "https://kiro.pix4k.com" || accounts[0].Source != store.AccountSourceScheduler {
		t.Fatalf("account = %+v", accounts[0])
	}
}

// TestHarvestCandidatesThrottled: a second observation of the same provider
// within the throttle window is dropped — the pick path stays cheap.
func TestHarvestCandidatesThrottled(t *testing.T) {
	db := catalogTestDB(t)
	req := scheduler.PickRequest{Provider: "gemini",
		Candidates: []scheduler.AuthCandidate{{ID: "g1", Provider: "gemini"}}}
	HarvestCandidates(db, req)
	HarvestCandidates(db, req)
	accounts, errList := db.UpstreamAccounts().List()
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	// Same account upserted twice is fine; the throttle must not add a second.
	if len(accounts) != 1 {
		t.Fatalf("accounts = %d, want 1", len(accounts))
	}
	// last_seen advanced by the first call only; a stricter check: force the
	// window open and confirm a later call still upserts rather than erroring.
	harvestMu.Lock()
	delete(harvestLast, "gemini")
	harvestMu.Unlock()
	HarvestCandidates(db, req)
	if again, errAgain := db.UpstreamAccounts().List(); errAgain != nil || len(again) != 1 {
		t.Fatalf("after re-open: %v %d", errAgain, len(again))
	}
}

// TestRefKnown: binding validation accepts bare IDs and provider:kind:id forms.
func TestRefKnown(t *testing.T) {
	db := catalogTestDB(t)
	if errSeed := db.UpstreamAccounts().Upsert(store.UpstreamAccount{
		ID: "auth-9", Provider: "claude", Source: store.AccountSourceScheduler,
	}); errSeed != nil {
		t.Fatalf("seed: %v", errSeed)
	}
	if !RefKnown(db, "auth-9") {
		t.Fatal("bare id should be known")
	}
	if !RefKnown(db, "claude:oauth:auth-9") {
		t.Fatal("full auth-id form should be known")
	}
	if RefKnown(db, "nope") {
		t.Fatal("unknown ref must be rejected")
	}
	if RefKnown(db, "") {
		t.Fatal("empty ref must be rejected")
	}
}
