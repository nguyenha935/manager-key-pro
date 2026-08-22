package catalog

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestImportFromCPAConfig: the import reads base-url and model names/aliases
// from every credential block, and names each row by the ID CPA itself will use.
// The api-key values in the fixture are hashed into those IDs and must not be
// stored anywhere — TestImportNeverLeaksKeyValues is what enforces that.
func TestImportFromCPAConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	fixture := `port: 8317
auth-dir: /root/.cli-proxy-api
gemini-api-key:
  - api-key: "GEM_SECRET_HASHED_ONLY"
    base-url: https://gem.example.com
    models:
      - name: gemini-3-pro
        alias: g3p
claude-api-key:
  - api-key: "CLAUDE_SECRET"
    base-url: https://kiro.pix4k.com
    models:
      - name: claude-fable-5
      - name: claude-opus-4.8
        alias: opus
codex-api-key:
  - api-key: "CODEX_SECRET"
openai-compatibility:
  - name: my-relay
    base-url: https://relay.example.com/v1
    models:
      - name: deepseek-v4
        alias: ds
`
	if errWrite := os.WriteFile(path, []byte(fixture), 0o600); errWrite != nil {
		t.Fatalf("write fixture: %v", errWrite)
	}
	db := catalogTestDB(t)
	if errImport := ImportFromCPAConfig(db, path); errImport != nil {
		t.Fatalf("import: %v", errImport)
	}
	accounts, errList := db.UpstreamAccounts().List()
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	// 1 gemini + 1 claude + 1 codex (no base-url, no models — still an account)
	// + 1 compat relay.
	if len(accounts) != 4 {
		t.Fatalf("accounts = %d, want 4: %+v", len(accounts), accounts)
	}
	byProvider := map[string]store.UpstreamAccount{}
	for _, acc := range accounts {
		byProvider[acc.Provider] = acc
	}
	gem := byProvider["gemini"]
	if gem.BaseURL != "https://gem.example.com" {
		t.Fatalf("gemini base_url = %q", gem.BaseURL)
	}
	if len(gem.Models) != 2 { // name + alias
		t.Fatalf("gemini models = %v", gem.Models)
	}
	claude := byProvider["claude"]
	if claude.BaseURL != "https://kiro.pix4k.com" || len(claude.Models) != 3 {
		t.Fatalf("claude = %+v", claude)
	}
	// CPA namespaces an openai-compatible provider as "openai-compatible-<name>"
	// (util.OpenAICompatibleProviderKey), so that is the provider the catalog
	// must record — matching the host is the whole point of these rows.
	relay := byProvider["openai-compatible-my-relay"]
	if relay.BaseURL != "https://relay.example.com/v1" || len(relay.Models) != 2 {
		t.Fatalf("relay = %+v (providers seen: %v)", relay, providerNames(byProvider))
	}
	models, errModels := db.UpstreamAccounts().Models()
	if errModels != nil {
		t.Fatalf("models: %v", errModels)
	}
	wantModels := map[string]bool{
		"gemini-3-pro": false, "g3p": false, "claude-fable-5": false,
		"claude-opus-4.8": false, "opus": false, "deepseek-v4": false, "ds": false,
	}
	if len(models) != len(wantModels) {
		t.Fatalf("catalog models = %v, want %d", models, len(wantModels))
	}
	for _, m := range models {
		wantModels[m] = true
	}
	for m, seen := range wantModels {
		if !seen {
			t.Fatalf("model %q missing from catalog", m)
		}
	}
}

// TestImportMissingFile: a missing config path is an error for the caller to
// warn about — boot continues, the scheduler feed remains.
func TestImportMissingFile(t *testing.T) {
	db := catalogTestDB(t)
	if errImport := ImportFromCPAConfig(db, "/nonexistent/config.yaml"); errImport == nil {
		t.Fatal("missing file must be an error")
	}
	accounts, errList := db.UpstreamAccounts().List()
	if errList != nil || len(accounts) != 0 {
		t.Fatalf("accounts after failed import: %v %d", errList, len(accounts))
	}
}

// TestImportIdempotent: importing the same config twice leaves one row per
// credential block (upsert, not duplicate).
func TestImportIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if errWrite := os.WriteFile(path, []byte("claude-api-key:\n  - api-key: X\n    base-url: https://a.example\n"), 0o600); errWrite != nil {
		t.Fatalf("write: %v", errWrite)
	}
	db := catalogTestDB(t)
	for i := 0; i < 2; i++ {
		if errImport := ImportFromCPAConfig(db, path); errImport != nil {
			t.Fatalf("import %d: %v", i, errImport)
		}
	}
	accounts, errList := db.UpstreamAccounts().List()
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	if len(accounts) != 1 {
		t.Fatalf("accounts = %d, want 1", len(accounts))
	}
}

func providerNames(byProvider map[string]store.UpstreamAccount) []string {
	out := make([]string, 0, len(byProvider))
	for name := range byProvider {
		out = append(out, name)
	}
	return out
}
