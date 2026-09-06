package pricing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// withSources swaps the source registry and HTTP layer for the test, restoring
// both afterwards. No test touches the network.
func withSources(t *testing.T, srcs []Source, urls map[string]string) {
	t.Helper()
	origSources, origGet := sources, httpGet
	sources = srcs
	httpGet = func(url string) ([]byte, error) {
		if body, ok := urls[url]; ok {
			return []byte(body), nil
		}
		return nil, &HTTPError{Status: 404, URL: url}
	}
	t.Cleanup(func() { sources, httpGet = origSources, origGet })
}

// HTTPError is the fetch failure httpGet returns in tests.
type HTTPError struct {
	Status int
	URL    string
}

func (e *HTTPError) Error() string { return "GET " + e.URL + ": status 404" }

// TestSyncSourcesFailureIsolation: a dead source keeps its previous rows; the
// healthy source still lands.
func TestSyncSourcesFailureIsolation(t *testing.T) {
	db := pricingTestDB(t)
	if errSeed := db.PricingBase().ReplaceSource("dead", toStoreRows(store.PricingBase{
		Source: "dead", Model: "old-model", InputPerMtok: floatPtr(1), OutputPerMtok: floatPtr(2),
	})); errSeed != nil {
		t.Fatalf("seed: %v", errSeed)
	}
	withSources(t, []Source{
		{ID: "dead", Priority: 10, URL: "https://dead.example/x", Parse: parseModelsDev},
		{ID: "alive", Priority: 20, URL: "https://alive.example/x", Parse: parseModelsDev},
	}, map[string]string{
		"https://alive.example/x": `{"anthropic":{"models":{"claude-fable-5":{"cost":{"input":3,"output":15}}}}}`,
	})
	result := SyncSources(db)
	if len(result.Sources) != 2 {
		t.Fatalf("sources = %+v", result.Sources)
	}
	if result.Sources[0].OK || result.Sources[0].Error == "" {
		t.Fatalf("dead source should fail: %+v", result.Sources[0])
	}
	if !result.Sources[1].OK || result.Sources[1].Models != 1 {
		t.Fatalf("alive source: %+v", result.Sources[1])
	}
	// Old rows of the dead source survive untouched.
	rows, errRows := db.PricingBase().ListSource("dead")
	if errRows != nil || len(rows) != 1 || rows[0].Model != "old-model" {
		t.Fatalf("dead rows after sync: %v %+v", errRows, rows)
	}
}

// TestSyncSourcesEmptyCatalog: a 200 with zero parsed models is a failure —
// never a license to wipe the source's rows.
func TestSyncSourcesEmptyCatalog(t *testing.T) {
	db := pricingTestDB(t)
	if errSeed := db.PricingBase().ReplaceSource("empty", toStoreRows(store.PricingBase{
		Source: "empty", Model: "keep-me", InputPerMtok: floatPtr(1), OutputPerMtok: floatPtr(2),
	})); errSeed != nil {
		t.Fatalf("seed: %v", errSeed)
	}
	withSources(t, []Source{
		{ID: "empty", Priority: 10, URL: "https://empty.example/x", Parse: parseModelsDev},
	}, map[string]string{
		"https://empty.example/x": `{"anthropic":{"models":{}}}`,
	})
	result := SyncSources(db)
	if result.Sources[0].OK || result.Sources[0].Error != "empty catalog" {
		t.Fatalf("source result: %+v", result.Sources[0])
	}
	rows, errRows := db.PricingBase().ListSource("empty")
	if errRows != nil || len(rows) != 1 {
		t.Fatalf("rows after empty sync: %v %+v", errRows, rows)
	}
}

// A single malformed record must not hide valid models from the same provider
// feed. This guards the production failure where one incomplete row rejected an
// otherwise usable catalog and left newly published models unpriced.
func TestSyncSourcesKeepsValidRowsWhenOneRowIsMalformed(t *testing.T) {
	db := pricingTestDB(t)
	withSources(t, []Source{{ID: "mixed", Priority: 10, URL: "https://mixed.example/x", Parse: parseModelsDev}}, map[string]string{
		"https://mixed.example/x": `{"openai":{"models":{"gpt-6-astra":{"cost":{"input":1.25,"output":10}},"broken":{"cost":{"input":1.25}}}}}`,
	})
	result := SyncSources(db)
	if got := result.Sources[0]; !got.OK || got.Models != 1 || got.Rejected != 1 {
		t.Fatalf("mixed source result = %+v", got)
	}
	rows, errRows := db.PricingBase().ListSource("mixed")
	if errRows != nil || len(rows) != 1 || rows[0].Model != "gpt-6-astra" {
		t.Fatalf("valid row was not synced: %v %+v", errRows, rows)
	}
}

// TestSyncFX: first source wins; total failure reports error.
func TestSyncFX(t *testing.T) {
	withSources(t, nil, map[string]string{
		"https://open.er-api.com/v6/latest/USD": `{"result":"success","rates":{"VND":26195.5}}`,
	})
	fx := SyncFX()
	if !fx.OK || fx.Rate != 26195.5 {
		t.Fatalf("fx = %+v", fx)
	}

	withSources(t, nil, map[string]string{
		"https://api.exchangerate.host/latest?base=USD&symbols=VND": `{"rates":{"VND":26200}}`,
	})
	fx = SyncFX()
	if !fx.OK || fx.Rate != 26200 {
		t.Fatalf("fx fallback = %+v", fx)
	}

	withSources(t, nil, map[string]string{})
	fx = SyncFX()
	if fx.OK || fx.Error == "" {
		t.Fatalf("fx total failure = %+v", fx)
	}
}

// TestParseFXRateRange: absurd rates are rejected, not persisted.
func TestParseFXRateRange(t *testing.T) {
	if _, err := parseFXRate([]byte(`{"rates":{"VND":5}}`)); err == nil {
		t.Fatal("rate 5 must be rejected")
	}
	if _, err := parseFXRate([]byte(`{"rates":{"VND":999999}}`)); err == nil {
		t.Fatal("rate 999999 must be rejected")
	}
	if _, err := parseFXRate([]byte(`{"rates":{}}`)); err == nil {
		t.Fatal("missing VND must be rejected")
	}
}
