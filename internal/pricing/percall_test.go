package pricing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

func TestFormatRerankUuTienHonEmbedding(t *testing.T) {
	for _, m := range []string{
		"baai/bge-reranker-v2-m3",
		"bge-reranker-large",
		"voyage-rerank-2.5",
		"rerank-2.5-lite",
		"salesforce/llama-rank-v1",
	} {
		if got := FormatOf(m); got != FormatRerank {
			t.Errorf("FormatOf(%q) = %q, muốn %q", m, got, FormatRerank)
		}
	}
	for _, m := range []string{"baai/bge-m3", "voyage-4", "voyage-multimodal-3.5"} {
		if got := FormatOf(m); got != FormatEmbedding {
			t.Errorf("FormatOf(%q) = %q, muốn %q", m, got, FormatEmbedding)
		}
	}
}

func TestLiteLLMInputCostPerQueryVaSearchUnits(t *testing.T) {
	raw := []byte(`{
		"cohere/rerank-v3.5": {
			"input_cost_per_query": 0.002,
			"mode": "rerank"
		},
		"voyage/rerank-2.5": {
			"input_cost_per_token": 0.00000005,
			"output_cost_per_token": 0,
			"mode": "rerank"
		}
	}`)
	parsed, err := parseLiteLLM(raw)
	if err != nil {
		t.Fatalf("parseLiteLLM: %v", err)
	}
	rows, rejected := normalizeRows(parsed)
	if rejected != 0 || len(rows) != 2 {
		t.Fatalf("normalizeRows = %d hàng (%d loại), muốn 2 (0 loại)", len(rows), rejected)
	}
	db := newDB(t)
	if err := replaceSource(db, "litellm", rows); err != nil {
		t.Fatalf("replaceSource: %v", err)
	}
	res, err := Resolve(db, "rerank-v3.5")
	if err != nil {
		t.Fatalf("Resolve(rerank-v3.5): %v", err)
	}
	if res.PerCallCredit != 2000 {
		t.Fatalf("PerCallCredit = %v, muốn 2000 micro", res.PerCallCredit)
	}
	if got := Cost(tokens.Shape{SearchUnits: 1}, res.Rate, 1); got != 2000 {
		t.Fatalf("Cost(1 search_unit) = %d, muốn 2000", got)
	}
	if got := Cost(tokens.Shape{SearchUnits: 3}, res.Rate, 1); got != 6000 {
		t.Fatalf("Cost(3 search_units) = %d, muốn 6000", got)
	}
	if got := HoldAmount(res.Rate); got != 3000 {
		t.Fatalf("HoldAmount(default 1.5x) = %d, muốn 3000", got)
	}
	var mode string
	if err := db.SQL().QueryRow(`SELECT mode FROM model_modes WHERE model = 'rerank-v3.5'`).Scan(&mode); err != nil || mode != "rerank" {
		t.Fatalf("model_modes rerank-v3.5 = %q (%v), muốn rerank", mode, err)
	}
}

func TestAdminRowMotChieuVaPerCall(t *testing.T) {
	db := newDB(t)
	now := store.Now()
	if _, err := db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('voyage-custom-embed', 60000, NULL, 'admin', ?)`, now); err != nil {
		t.Fatal(err)
	}
	if res, err := Resolve(db, "voyage-custom-embed"); err != nil || res.InputPerMtok != 60000 || res.OutputPerMtok != 0 {
		t.Fatalf("Resolve(voyage-custom-embed) = %+v (%v)", res, err)
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO pricing (model, per_call_credit, origin, updated_at)
		VALUES ('rerank-cohere-custom', 2000, 'admin', ?)`, now); err != nil {
		t.Fatal(err)
	}
	res, err := Resolve(db, "rerank-cohere-custom")
	if err != nil || res.PerCallCredit != 2000 {
		t.Fatalf("Resolve(rerank-cohere-custom) = %+v (%v)", res, err)
	}
	if got := Cost(tokens.Shape{SearchUnits: 2}, res.Rate, 1); got != 4000 {
		t.Fatalf("Cost = %d, muốn 4000", got)
	}
}

func TestOwnServedModelsHienTrongUnpriced(t *testing.T) {
	db := newDB(t)
	now := store.Now()
	if _, err := db.SQL().Exec(`
		INSERT INTO extra_sources (id, kind, provider, name, base_url, models, disabled, created_at, updated_at)
		VALUES ('mkp-systemone:abc', 'systemone', 'mkp-systemone-abc', 'Jev', 'https://x', '[{"name":"jev-unpriced-99"}]', 0, ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	rows, err := Unpriced(db)
	if err != nil {
		t.Fatalf("Unpriced: %v", err)
	}
	found := false
	for _, r := range rows {
		if r.Model == "jev-unpriced-99" && r.Served {
			found = true
		}
	}
	if !found {
		t.Fatalf("Unpriced thiếu model nguồn riêng chưa có giá: %+v", rows)
	}
}

func TestResolveModelCoTienToPrefix(t *testing.T) {
	db := newDB(t)
	now := store.Now()
	if _, err := db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('voyage-4', 60000, 0, 'admin', ?)`, now); err != nil {
		t.Fatal(err)
	}
	// Không có giá riêng cho teamA/voyage-4 -> rơi về giá gốc voyage-4.
	res, err := Resolve(db, "teamA/voyage-4")
	if err != nil || res.InputPerMtok != 60000 {
		t.Fatalf("Resolve(teamA/voyage-4) fallback = %+v (%v), muốn InputPerMtok=60000", res, err)
	}
	// Có giá riêng cho teamA/voyage-4 -> ưu tiên giá riêng.
	if _, err := db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('teama/voyage-4', 90000, 0, 'admin', ?)`, now); err != nil {
		t.Fatal(err)
	}
	res2, err := Resolve(db, "teamA/voyage-4")
	if err != nil || res2.InputPerMtok != 90000 {
		t.Fatalf("Resolve(teamA/voyage-4) exact = %+v (%v), muốn InputPerMtok=90000", res2, err)
	}
}
