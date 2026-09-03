package pricing

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func pricingTestDB(t *testing.T) *store.DB {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "pricing.db"))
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

func floatPtr(v float64) *float64 { return &v }

// TestParseModelsDev: provider-blocked catalog, publisher flag from the block
// key, cache rates carried through.
func TestParseModelsDev(t *testing.T) {
	raw := []byte(`{
		"anthropic": {"nid": "x", "models": {
			"claude-fable-5": {"cost": {"input": 3, "output": 15, "cache_read": 0.3, "cache_write": 3.75}}
		}},
		"openrouter": {"models": {
			"anthropic/claude-fable-5": {"cost": {"input": 3.2, "output": 16}}
		}}
	}`)
	rows, errParse := parseModelsDev(raw)
	if errParse != nil {
		t.Fatalf("parse: %v", errParse)
	}
	if len(rows) != 1 {
		t.Fatalf("rows = %d (deduped to the bare name), want 1: %+v", len(rows), rows)
	}
	row := rows[0]
	if row.Model != "claude-fable-5" || !row.IsPublisher {
		t.Fatalf("row = %+v, want publisher claude-fable-5", row)
	}
	if row.InputPerMtok == nil || *row.InputPerMtok != 3 || *row.OutputPerMtok != 15 {
		t.Fatalf("rates = %+v", row)
	}
	if row.CachedPerMtok == nil || *row.CachedPerMtok != 0.3 {
		t.Fatalf("cache_read = %+v", row.CachedPerMtok)
	}
}

// TestParseModelsDevHalfRate: a cost block with only one direction stated is
// dropped at the row level (half a rate is no rate — the resolver checks the
// same invariant, the parser keeps rows honest).
func TestParseModelsDevNoCost(t *testing.T) {
	raw := []byte(`{"openai": {"models": {
		"gpt-6": {"cost": {"input": 1.25}},
		"gpt-6-mini": {"limit": {"context": 8192}}
	}}}`)
	rows, errParse := parseModelsDev(raw)
	if errParse != nil {
		t.Fatalf("parse: %v", errParse)
	}
	// gpt-6's half rate survives parsing (row-level completeness is a
	// resolution concern); gpt-6-mini has no cost block at all.
	if len(rows) != 1 || rows[0].Model != "gpt-6" {
		t.Fatalf("rows = %+v", rows)
	}
	if rowComplete(rows[0]) {
		t.Fatal("half-stated row must not count as complete")
	}
}

// TestParseLiteLLM: per-token costs scaled to per-1M; provider prefix stripped;
// publisher inferred from the prefix.
func TestParseLiteLLM(t *testing.T) {
	raw := []byte(`{
		"anthropic/claude-opus-5": {"input_cost_per_token": 0.000015, "output_cost_per_token": 0.000075},
		"deepseek/deepseek-v4": {"input_cost_per_token": 0.00000027, "output_cost_per_token": 0.0000011}
	}`)
	rows, errParse := parseLiteLLM(raw)
	if errParse != nil {
		t.Fatalf("parse: %v", errParse)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2: %+v", len(rows), rows)
	}
	byName := map[string]store.PricingBase{}
	for _, row := range rows {
		byName[row.Model] = row
	}
	opus := byName["claude-opus-5"]
	if !opus.IsPublisher || *opus.InputPerMtok != 15 || *opus.OutputPerMtok != 75 {
		t.Fatalf("opus = %+v", opus)
	}
	ds := byName["deepseek-v4"]
	if !ds.IsPublisher || *ds.InputPerMtok != 0.27 {
		t.Fatalf("deepseek = %+v", ds)
	}
}

// TestParseOpenRouter: string prices scaled; ids de-prefixed; never publisher.
func TestParseOpenRouter(t *testing.T) {
	raw := []byte(`{"data": [
		{"id": "anthropic/claude-sonnet-5",
		 "pricing": {"prompt": "0.000003", "completion": "0.000015"}},
		{"id": "meta/llama-4",
		 "pricing": {"prompt": "-1", "completion": ""}}
	]}`)
	rows, errParse := parseOpenRouter(raw)
	if errParse != nil {
		t.Fatalf("parse: %v", errParse)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2: %+v", len(rows), rows)
	}
	byName := map[string]store.PricingBase{}
	for _, row := range rows {
		byName[row.Model] = row
	}
	sonnet := byName["claude-sonnet-5"]
	if sonnet.IsPublisher {
		t.Fatal("openrouter rows must never be publisher-flagged")
	}
	if *sonnet.InputPerMtok != 3 || *sonnet.OutputPerMtok != 15 {
		t.Fatalf("sonnet = %+v", sonnet)
	}
}

// TestNormalizeName: prefixes stripped, family inference, unknown stays bare.
func TestNormalizeName(t *testing.T) {
	cases := []struct {
		in       string
		wantName string
		wantPub  bool
	}{
		{"anthropic/claude-opus-5", "claude-opus-5", true},
		{"openai/gpt-6", "gpt-6", true},
		{"gemini/gemini-3-pro", "gemini-3-pro", true},
		{"openrouter/anthropic/claude-haiku-5", "claude-haiku-5", false},
		{"claude-sonnet-5", "claude-sonnet-5", true},
		{"my-relay/custom-model", "my-relay/custom-model", false},
	}
	for _, c := range cases {
		name, pub := normalizeName(c.in)
		if name != c.wantName || pub != c.wantPub {
			t.Errorf("normalizeName(%q) = (%q,%t), want (%q,%t)", c.in, name, pub, c.wantName, c.wantPub)
		}
	}
}

// Cùng một tên xuất hiện ở khối NHÀ PHÁT HÀNH và ở khối nhà bán lại (models.dev
// xếp giá theo provider, normalizeName gỡ tiền tố nên hai khối đụng nhau). Hàng
// giữ lại phải là hàng của nhà phát hành, KHÔNG phụ thuộc thứ tự duyệt map.
//
// Bản trước chỉ có "gặp-trước-thắng", mà Go duyệt map ngẫu nhiên: đo được 3/40
// lần chạy TestParseModelsDev đỏ, và trên pricing_base thật 453/462 hàng thuộc
// họ của chính nhà phát hành đã MẤT cờ publisher. chooseBaseRow chọn theo cờ đó,
// nên mất cờ là dùng báo giá nhà bán lại thay cho giá niêm yết.
func TestDedupePrefersPublisherRegardlessOfMapOrder(t *testing.T) {
	raw := []byte(`{
		"anthropic": {"models": {
			"claude-fable-5": {"cost": {"input": 3, "output": 15, "cache_read": 0.3, "cache_write": 3.75}}
		}},
		"openrouter": {"models": {
			"anthropic/claude-fable-5": {"cost": {"input": 3.2, "output": 16}}
		}},
		"deepinfra": {"models": {
			"anthropic/claude-fable-5": {"cost": {"input": 3.9, "output": 19}}
		}}
	}`)
	// Chạy nhiều lần: thứ tự duyệt map đổi mỗi lần, kết quả không được đổi.
	for run := 0; run < 60; run++ {
		rows, errParse := parseModelsDev(raw)
		if errParse != nil {
			t.Fatalf("parse: %v", errParse)
		}
		if len(rows) != 1 {
			t.Fatalf("rows = %d, want 1: %+v", len(rows), rows)
		}
		if !rows[0].IsPublisher {
			t.Fatalf("lần %d: giữ hàng nhà bán lại (%v/%v) thay vì giá niêm yết",
				run, *rows[0].InputPerMtok, *rows[0].OutputPerMtok)
		}
		if *rows[0].InputPerMtok != 3 || *rows[0].OutputPerMtok != 15 {
			t.Fatalf("lần %d: giá = %v/%v, muốn 3/15", run, *rows[0].InputPerMtok, *rows[0].OutputPerMtok)
		}
	}
}

// Nửa giá là không có giá: hàng ĐỦ HAI CHIỀU thắng hàng của nhà phát hành chỉ
// khai một chiều — nếu không, chooseBaseRow bỏ hàng thiếu và model thành "chưa có
// giá" ở nguồn này dù nguồn đó có số đầy đủ.
func TestDedupeCompleteRowBeatsHalfStatedPublisher(t *testing.T) {
	raw := []byte(`{
		"anthropic": {"models": {
			"anthropic/claude-fable-5": {"cost": {"input": 3}}
		}},
		"openrouter": {"models": {
			"claude-fable-5": {"cost": {"input": 3.2, "output": 16}}
		}}
	}`)
	for run := 0; run < 60; run++ {
		rows, errParse := parseModelsDev(raw)
		if errParse != nil {
			t.Fatalf("parse: %v", errParse)
		}
		if len(rows) != 1 {
			t.Fatalf("rows = %+v", rows)
		}
		if !rowComplete(rows[0]) {
			t.Fatalf("lần %d: giữ hàng nửa giá — model thành chưa có giá ở nguồn này", run)
		}
	}
}
