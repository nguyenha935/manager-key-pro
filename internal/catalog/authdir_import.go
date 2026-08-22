package catalog

import (
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// CPA keeps OAuth-style credentials as JSON files in auth-dir, not in config.yaml:
// antigravity, claude oauth, codex, gemini-cli and the rest. The catalog only ever
// read config.yaml, so an operator who added four antigravity accounts saw an
// empty provider list and a models picker with nothing but the two claude api-key
// blocks in it — the accounts existed, the host was serving them (CPA logged
// "loaded 4 file-based clients"), and this plugin did not know they were there.
//
// The ID must be the one the host uses or bindings match nothing: CPA takes the
// path RELATIVE to auth-dir as the auth id (synthesizer/file.go), e.g.
// "antigravity-someone@example.com.json". Not a hash — that is only for api-key
// credentials, whose id has to be derived from the secret itself.
//
// Nothing secret is read out of these files. access_token and refresh_token are
// present in them and are deliberately never touched: the fields used are type,
// email, disabled and the filename.

// authFileMeta is the subset of an auth file this import looks at. The token
// fields are intentionally absent — a struct that cannot hold a secret cannot
// leak one.
type authFileMeta struct {
	Type     string `json:"type"`
	Email    string `json:"email"`
	Disabled bool   `json:"disabled"`
	// Expired is a timestamp string in real files ("2026-08-22T20:56:08+07:00")
	// and a bool in some older ones. Decoding it as either concrete type makes
	// the WHOLE object fail to parse, which silently dropped every credential.
	Expired json.RawMessage `json:"expired"`
	Prefix  string          `json:"prefix"`
}

// expiredFlag interprets the two shapes `expired` appears in: a bool, or a
// timestamp whose presence means the credential has an expiry recorded. A
// timestamp alone is not "expired now" — CPA refreshes these — so only an
// explicit true counts.
func (m authFileMeta) expiredFlag() bool {
	if len(m.Expired) == 0 {
		return false
	}
	var asBool bool
	if json.Unmarshal(m.Expired, &asBool) == nil {
		return asBool
	}
	return false
}

// ImportFromAuthDir upserts one catalog row per credential file in dir and
// returns how many it wrote. Missing or unreadable directories are not an error:
// an install with only api-key credentials has no auth-dir at all.
//
// The count matters to the caller. A directory that exists but holds no
// credential file must not stop the search — that is exactly how the CPA config
// directory shadowed the real auth directory and left four live accounts
// uncatalogued.
func ImportFromAuthDir(db *store.DB, dir string) (int, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return 0, nil
	}
	entries, errRead := os.ReadDir(dir)
	if errRead != nil {
		if os.IsNotExist(errRead) {
			return 0, nil
		}
		return 0, errRead
	}
	count := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		full := filepath.Join(dir, entry.Name())
		raw, errFile := os.ReadFile(full)
		if errFile != nil {
			log.Printf("[mkp] auth-dir read %s: %v", entry.Name(), errFile)
			continue
		}
		var meta authFileMeta
		if errParse := json.Unmarshal(raw, &meta); errParse != nil {
			// Not every .json in there is an auth file (state caches live there
			// too). A file that does not parse is simply not a credential.
			continue
		}
		provider := strings.ToLower(strings.TrimSpace(meta.Type))
		if provider == "" {
			continue
		}
		// CPA renames the bare "gemini" type to gemini-cli when synthesizing, so
		// the catalog has to agree or the provider filter will never match.
		if provider == "gemini" {
			provider = "gemini-cli"
		}
		// Status mirrors what scheduler-harvested rows carry, so the admin picker
		// labels both kinds the same way.
		status := "active"
		switch {
		case meta.Disabled:
			status = "disabled"
		case meta.expiredFlag():
			status = "expired"
		}
		if errUpsert := db.UpstreamAccounts().Upsert(store.UpstreamAccount{
			ID:       entry.Name(),
			Provider: provider,
			Status:   status,
			Source:   store.AccountSourceConfig,
		}); errUpsert != nil {
			log.Printf("[mkp] auth-dir import %s/%s: %v", provider, entry.Name(), errUpsert)
			continue
		}
		count++
	}
	if count > 0 {
		log.Printf("[mkp] catalog import: %d credential files from %s", count, dir)
	}
	return count, nil
}
