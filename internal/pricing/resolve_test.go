package pricing

import (
	"errors"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestResolveTiers pins the precedence chain: admin > publisher base >
// reseller base > default > unpriced.
func TestResolveTiers(t *testing.T) {
	db := pricingTestDB(t)

	// No data anywhere: known default model resolves as default.
	got, err := Resolve(db, "claude-sonnet-5")
	if err != nil || got.Origin != "default" {
		t.Fatalf("default tier: %+v %v", got, err)
	}
	// Unknown model: unpriced, never a family fallback.
	got, err = Resolve(db, "totally-unknown-model")
	if !errors.Is(err, ErrUnpriced) || got.Origin != "unpriced" {
		t.Fatalf("unpriced: %+v %v", got, err)
	}

	// Synced reseller row beats built-in default? No — defaults only cover
	// three Claude names; a synced reseller row for an unknown name wins by
	// existing at all.
	if errSync := db.PricingBase().ReplaceSource("openrouter", toStoreRows(store.PricingBase{
		Source: "openrouter", Model: "mystery-model",
		InputPerMtok: floatPtr(1), OutputPerMtok: floatPtr(2),
	})); errSync != nil {
		t.Fatalf("seed reseller: %v", errSync)
	}
	got, err = Resolve(db, "mystery-model")
	if err != nil || got.Origin != "base:openrouter" || got.InputPerMtok != 1_000_000 {
		t.Fatalf("reseller tier: %+v %v", got, err)
	}

	// A publisher quote outranks the reseller even at a higher source number.
	if errSync := db.PricingBase().ReplaceSource("models.dev", toStoreRows(store.PricingBase{
		Source: "models.dev", Model: "mystery-model", IsPublisher: true,
		InputPerMtok: floatPtr(3), OutputPerMtok: floatPtr(6),
	})); errSync != nil {
		t.Fatalf("seed publisher: %v", errSync)
	}
	got, err = Resolve(db, "mystery-model")
	if err != nil || got.Origin != "base:models.dev" || got.InputPerMtok != 3_000_000 {
		t.Fatalf("publisher tier: %+v %v", got, err)
	}

	// Admin override outranks everything.
	if _, errExec := db.SQL().Exec(`INSERT INTO pricing
		(model, input_per_mtok, output_per_mtok, hold_multiplier, updated_at)
		VALUES ('mystery-model', 9, 9, 1.5, 1)`); errExec != nil {
		t.Fatalf("seed admin: %v", errExec)
	}
	got, err = Resolve(db, "mystery-model")
	if err != nil || got.Origin != "admin" || got.InputPerMtok != 9 {
		t.Fatalf("admin tier: %+v %v", got, err)
	}
}

// TestResolveHalfRateIsNoRate: a base row stating only one direction is
// skipped entirely — not billed on the stated side with zeros on the other.
func TestResolveHalfRateIsNoRate(t *testing.T) {
	db := pricingTestDB(t)
	if errSync := db.PricingBase().ReplaceSource("litellm", toStoreRows(store.PricingBase{
		Source: "litellm", Model: "half-model", InputPerMtok: floatPtr(2),
	})); errSync != nil {
		t.Fatalf("seed: %v", errSync)
	}
	if _, err := Resolve(db, "half-model"); !errors.Is(err, ErrUnpriced) {
		t.Fatal("half-stated row must resolve unpriced")
	}
}

// TestResolveNameDegradation: "/"-namespaces and variant suffixes peel away,
// but nothing is guessed past that.
func TestResolveNameDegradation(t *testing.T) {
	db := pricingTestDB(t)
	if errSync := db.PricingBase().ReplaceSource("litellm", toStoreRows(store.PricingBase{
		Source: "litellm", Model: "claude-sonnet-5",
		InputPerMtok: floatPtr(2), OutputPerMtok: floatPtr(10),
	})); errSync != nil {
		t.Fatalf("seed: %v", errSync)
	}
	for _, name := range []string{
		"anthropic/claude-sonnet-5", "openrouter/anthropic/claude-sonnet-5",
		"claude-sonnet-5-thinking",
	} {
		got, err := Resolve(db, name)
		if err != nil || got.Origin != "base:litellm" {
			t.Fatalf("Resolve(%q) = %+v %v, want base:litellm", name, got, err)
		}
	}
}

// TestUnpricedModels: only models seen in traffic with tokens show up.
func TestUnpricedModels(t *testing.T) {
	db := pricingTestDB(t)
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(key_id, mode, created_at) VALUES ('k1', 'standard', 1)`); errExec != nil {
		t.Fatalf("seed request log: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO request_attempts
		(attempt_no, key_id, model, input_tokens, output_tokens, created_at)
		VALUES (1, 'k1', 'weird-model', 100, 50, 1)`); errExec != nil {
		t.Fatalf("seed attempt: %v", errExec)
	}
	rows, errRows := UnpricedModels(db)
	if errRows != nil {
		t.Fatalf("unpriced: %v", errRows)
	}
	if len(rows) != 1 || rows[0].Model != "weird-model" {
		t.Fatalf("rows = %+v", rows)
	}
}
