package store

import (
	"path/filepath"
	"testing"
)

// The pricing tab opens with a browse over the whole synced catalog. Before
// ListPaged it could only show a COUNT of these rows, so a model that had never
// seen traffic could not be found, let alone priced.
func TestPricingBaseListPaged(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "pricingbase.db"))
	for _, src := range []string{"litellm", "models.dev"} {
		rows := make([]PricingBase, 0, 3)
		for _, m := range []string{"alpha-1", "beta_2", "gamma-3"} {
			in, out := 1.5, 7.5
			rows = append(rows, PricingBase{Source: src, Model: m, InputPerMtok: &in, OutputPerMtok: &out})
		}
		if err := db.PricingBase().ReplaceSource(src, rows); err != nil {
			t.Fatalf("seed %s: %v", src, err)
		}
	}

	page, err := db.PricingBase().ListPaged(1, 50, "")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if page.Total != 6 {
		t.Fatalf("total = %d, want 6 (both sources)", page.Total)
	}
	if len(page.Rows) != 6 {
		t.Fatalf("rows = %d, want 6", len(page.Rows))
	}
	if page.Rows[0].Model != "alpha-1" {
		t.Fatalf("first row = %q, want alpha-1 (ORDER BY model)", page.Rows[0].Model)
	}

	// A substring filter matches across sources and reports the filtered total.
	page, err = db.PricingBase().ListPaged(1, 50, "beta")
	if err != nil {
		t.Fatalf("filtered list: %v", err)
	}
	if page.Total != 2 || len(page.Rows) != 2 {
		t.Fatalf("filtered total=%d rows=%d, want 2/2", page.Total, len(page.Rows))
	}

	// LIKE metacharacters in the search must match literally: beta_2 has an
	// underscore, and SQL's `_` means "any character".
	page, err = db.PricingBase().ListPaged(1, 50, "beta_2")
	if err != nil {
		t.Fatalf("underscore search: %v", err)
	}
	if page.Total != 2 {
		t.Fatalf(`"beta_2" matched %d rows, want 2 (literal underscore)`, page.Total)
	}

	// Paging actually pages.
	page, err = db.PricingBase().ListPaged(2, 4, "")
	if err != nil {
		t.Fatalf("page 2: %v", err)
	}
	if len(page.Rows) != 2 || page.Total != 6 {
		t.Fatalf("page2 rows=%d total=%d, want 2/6", len(page.Rows), page.Total)
	}
}
