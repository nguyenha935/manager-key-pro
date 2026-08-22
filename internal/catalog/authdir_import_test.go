package catalog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// OAuth-style credentials (antigravity, claude oauth, …) live as files in CPA's
// state directory, not in config.yaml. The catalog used to read only config.yaml,
// so accounts the host was actively serving were invisible here — an operator saw
// a provider picker that could not name a single one of their real providers.
func TestImportFromAuthDir(t *testing.T) {
	db := catalogTestDB(t)
	dir := t.TempDir()

	write := func(name string, v any) {
		t.Helper()
		raw, _ := json.Marshal(v)
		if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("antigravity-one@example.com.json", map[string]any{"type": "antigravity", "email": "one@example.com"})
	write("antigravity-two@example.com.json", map[string]any{"type": "antigravity", "email": "two@example.com", "disabled": true})
	write("claude-oauth-three.json", map[string]any{"type": "claude"})
	// The bare "gemini" type is renamed by CPA at synthesis; the catalog must
	// agree or provider filters never match.
	write("gemini-four.json", map[string]any{"type": "gemini"})
	// Not credentials: state caches share the directory.
	write("_state.json", map[string]any{"some": "cache"})

	if _, err := ImportFromAuthDir(db, dir); err != nil {
		t.Fatalf("import: %v", err)
	}

	rows, err := db.UpstreamAccounts().List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	byID := map[string]store.UpstreamAccount{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	if len(byID) != 4 {
		t.Fatalf("imported %d rows, want 4: %v", len(byID), rows)
	}
	got, ok := byID["antigravity-one@example.com.json"]
	if !ok || got.Provider != "antigravity" {
		t.Fatalf("antigravity row wrong: %+v", got)
	}
	if got.Status != "active" {
		t.Fatalf("healthy account status = %q", got.Status)
	}
	if two := byID["antigravity-two@example.com.json"]; two.Status != "disabled" {
		t.Fatalf("disabled account status = %q", two.Status)
	}
	if g := byID["gemini-four.json"]; g.Provider != "gemini-cli" {
		t.Fatalf("gemini file imported as %q, want gemini-cli", g.Provider)
	}

	// IDs must be exactly what the host uses: the filename relative to auth-dir.
	// A hash here would match nothing in scheduler.pick's candidates.
	if _, ok := byID["claude-oauth-three.json"]; !ok {
		t.Fatal("file id is not the host's auth id")
	}
}
