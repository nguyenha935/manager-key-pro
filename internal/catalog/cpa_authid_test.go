package catalog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestCPAAuthIDMatchesHostVectors pins the plugin's hash against CPA's own
// StableIDGenerator. The expected values were produced by running the host's
// generator directly (internal/watcher/synthesizer.NewStableIDGenerator) against
// these exact inputs — not by running the code under test, which would only prove
// it agrees with itself.
//
// If this fails after a CPA upgrade, the host changed how it derives auth IDs and
// every binding in the database needs remapping; do not "fix" the expectations.
func TestCPAAuthIDMatchesHostVectors(t *testing.T) {
	cases := []struct {
		name  string
		kind  string
		parts []string
		want  string
	}{
		{
			name: "claude api key with base url",
			kind: "claude:apikey",
			parts: []string{
				"sk-vector-key-1", "https://kiro.pix4k.com",
			},
			want: "claude:apikey:503334d0ba06",
		},
		{
			name:  "gemini api key, default base url",
			kind:  "gemini:apikey",
			parts: []string{"AIza-vector", ""},
			want:  "gemini:apikey:c22057b45a73",
		},
		{
			name:  "codex api key",
			kind:  "codex:apikey",
			parts: []string{"sk-codex-vector", "https://codex.example.com"},
			want:  "codex:apikey:9a8f6bd7b61b",
		},
		{
			name:  "openai compatibility entry, kind carries the provider name",
			kind:  "openai-compatibility:my-relay",
			parts: []string{"sk-relay", "https://relay.example.com/v1", ""},
			want:  "openai-compatibility:my-relay:5508eef77460",
		},
		{
			name:  "vertex with no key still hashes",
			kind:  "vertex:apikey",
			parts: []string{"", "https://vertex.example.com", ""},
			want:  "vertex:apikey:5d597ded806e",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := cpaAuthID(tc.kind, tc.parts...)
			if got != tc.want {
				t.Fatalf("cpaAuthID = %q, want %q (CPA's own generator produced the want value)", got, tc.want)
			}
		})
	}
}

// TestCPAAuthIDCollisionSuffixes: CPA appends -1, -2 to the second and third
// credential that hash alike, and a plugin that skipped the counter would name the
// wrong credential for every duplicate after the first.
func TestCPAAuthIDCollisionSuffixes(t *testing.T) {
	gen := newAuthIDGenerator()
	want := []string{
		"claude:apikey:589aff81519f",
		"claude:apikey:589aff81519f-1",
		"claude:apikey:589aff81519f-2",
	}
	for i, expected := range want {
		got := gen.next("claude:apikey", "dup", "https://dup.example.com")
		if got != expected {
			t.Fatalf("collision %d = %q, want %q", i, got, expected)
		}
	}
}

// TestCPAAuthIDTrimsParts: the host trims each part before hashing, so a stray
// space in config.yaml must not produce a different ID than the trimmed value.
func TestCPAAuthIDTrimsParts(t *testing.T) {
	tight := cpaAuthID("claude:apikey", "sk-x", "https://a.example")
	loose := cpaAuthID("claude:apikey", "  sk-x  ", "\thttps://a.example\n")
	if tight != loose {
		t.Fatalf("untrimmed parts changed the ID: %q vs %q", tight, loose)
	}
}

// TestImportUsesRealAuthIDs: the imported rows must carry IDs of the host's shape
// (kind:hash), never the invented config-* form that matched nothing.
func TestImportUsesRealAuthIDs(t *testing.T) {
	path := writeConfig(t, `claude-api-key:
  - api-key: "sk-vector-key-1"
    base-url: https://kiro.pix4k.com
    models:
      - name: claude-fable-5
gemini-api-key:
  - api-key: "AIza-vector"
    models:
      - name: gemini-3-pro
        alias: g3p
`)
	db := catalogTestDB(t)
	if errImport := ImportFromCPAConfig(db, path); errImport != nil {
		t.Fatalf("import: %v", errImport)
	}
	accounts, errList := db.UpstreamAccounts().List()
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	if len(accounts) != 2 {
		t.Fatalf("accounts = %d, want 2", len(accounts))
	}
	ids := map[string]bool{}
	for _, acc := range accounts {
		if strings.HasPrefix(acc.ID, "config-") {
			t.Fatalf("account %+v still uses an invented ID", acc)
		}
		ids[acc.ID] = true
	}
	if !ids["claude:apikey:503334d0ba06"] {
		t.Fatalf("claude account not under its real ID: %v", ids)
	}
	if !ids["gemini:apikey:c22057b45a73"] {
		t.Fatalf("gemini account not under its real ID: %v", ids)
	}
}

// TestImportNeverLeaksKeyValues: the api-key is read to compute the ID, and that
// is the only thing it may be used for. Nothing stored may contain it.
func TestImportNeverLeaksKeyValues(t *testing.T) {
	const secret = "sk-DO-NOT-STORE-THIS-VALUE"
	path := writeConfig(t, `claude-api-key:
  - api-key: "`+secret+`"
    base-url: https://kiro.pix4k.com
    models:
      - name: claude-fable-5
`)
	db := catalogTestDB(t)
	if errImport := ImportFromCPAConfig(db, path); errImport != nil {
		t.Fatalf("import: %v", errImport)
	}

	// Sweep every text column of every table rather than only the account row:
	// the point is that the value went nowhere, not that one table is clean.
	tables, errTables := db.SQL().Query(
		`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'`)
	if errTables != nil {
		t.Fatalf("list tables: %v", errTables)
	}
	var names []string
	for tables.Next() {
		var name string
		if errScan := tables.Scan(&name); errScan == nil {
			names = append(names, name)
		}
	}
	if errClose := tables.Close(); errClose != nil {
		t.Fatalf("close tables: %v", errClose)
	}

	for _, table := range names {
		rows, errRows := db.SQL().Query(`SELECT * FROM "` + table + `"`)
		if errRows != nil {
			t.Fatalf("scan %s: %v", table, errRows)
		}
		columns, errCols := rows.Columns()
		if errCols != nil {
			t.Fatalf("columns %s: %v", table, errCols)
		}
		for rows.Next() {
			cells := make([]any, len(columns))
			holders := make([]any, len(columns))
			for i := range cells {
				holders[i] = &cells[i]
			}
			if errScan := rows.Scan(holders...); errScan != nil {
				t.Fatalf("scan row of %s: %v", table, errScan)
			}
			for i, cell := range cells {
				text := ""
				switch value := cell.(type) {
				case string:
					text = value
				case []byte:
					text = string(value)
				default:
					continue
				}
				if strings.Contains(text, secret) {
					t.Fatalf("api-key value landed in %s.%s", table, columns[i])
				}
			}
		}
		if errClose := rows.Close(); errClose != nil {
			t.Fatalf("close %s: %v", table, errClose)
		}
	}
}

// TestImportSkipsEmptyKeysLikeHost: CPA skips a *-api-key block with no key, and
// skipping it keeps the collision counter aligned with the host's. Vertex is the
// exception — it synthesizes an auth even with no key.
func TestImportSkipsEmptyKeysLikeHost(t *testing.T) {
	path := writeConfig(t, `claude-api-key:
  - api-key: ""
    base-url: https://skipped.example.com
  - api-key: "sk-real"
    base-url: https://kept.example.com
vertex-api-key:
  - base-url: https://vertex.example.com
`)
	db := catalogTestDB(t)
	if errImport := ImportFromCPAConfig(db, path); errImport != nil {
		t.Fatalf("import: %v", errImport)
	}
	accounts, errList := db.UpstreamAccounts().List()
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	if len(accounts) != 2 {
		t.Fatalf("accounts = %d, want 2 (empty claude skipped, vertex kept): %+v", len(accounts), accounts)
	}
	for _, acc := range accounts {
		if acc.BaseURL == "https://skipped.example.com" {
			t.Fatal("a keyless claude block was imported; CPA skips it")
		}
	}
}

// TestRemapLegacyBindingsSingleCredential: a binding on the old invented ID is
// moved onto the real one when the provider has exactly one credential.
func TestRemapLegacyBindingsSingleCredential(t *testing.T) {
	db := catalogTestDB(t)
	keyID := seedBindingKey(t, db, "remap-one")
	insertBinding(t, db, keyID, "config-claude-0")

	path := writeConfig(t, `claude-api-key:
  - api-key: "sk-vector-key-1"
    base-url: https://kiro.pix4k.com
`)
	if errImport := ImportFromCPAConfig(db, path); errImport != nil {
		t.Fatalf("import: %v", errImport)
	}
	if got := bindingRef(t, db, keyID); got != "claude:apikey:503334d0ba06" {
		t.Fatalf("binding = %q, want the real claude auth ID", got)
	}
}

// TestRemapLeavesAmbiguousBindings: with two credentials for one provider there is
// no way to know which was meant, so the binding is left alone rather than pointed
// at a guess.
func TestRemapLeavesAmbiguousBindings(t *testing.T) {
	db := catalogTestDB(t)
	keyID := seedBindingKey(t, db, "remap-many")
	insertBinding(t, db, keyID, "config-claude-0")

	path := writeConfig(t, `claude-api-key:
  - api-key: "sk-one"
    base-url: https://one.example.com
  - api-key: "sk-two"
    base-url: https://two.example.com
`)
	if errImport := ImportFromCPAConfig(db, path); errImport != nil {
		t.Fatalf("import: %v", errImport)
	}
	if got := bindingRef(t, db, keyID); got != "config-claude-0" {
		t.Fatalf("binding = %q, want it left untouched", got)
	}
}

func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if errWrite := os.WriteFile(path, []byte(body), 0o600); errWrite != nil {
		t.Fatalf("write fixture: %v", errWrite)
	}
	return path
}

func seedBindingKey(t *testing.T, db *store.DB, suffix string) string {
	t.Helper()
	user, errUser := db.Users().Create("u-"+suffix, "hash", "", "user")
	if errUser != nil {
		t.Fatalf("create user: %v", errUser)
	}
	key, errKey := db.Keys().Create(store.CreateKeyInput{
		UserID: user.ID, KeyHash: "hash-" + suffix,
		KeyCipher: []byte("cipher"), KeyNonce: []byte("nonce12bytes"),
		Prefix: "sk-test", Name: "binding key", ExpiresAt: -1,
	})
	if errKey != nil {
		t.Fatalf("create key: %v", errKey)
	}
	return key.ID
}

func insertBinding(t *testing.T, db *store.DB, keyID, ref string) {
	t.Helper()
	if _, errExec := db.SQL().Exec(`INSERT INTO key_account_bindings
		(key_id, account_ref, account_type, share_percent, priority, enabled, created_at)
		VALUES (?, ?, '', 100, 0, 1, ?)`, keyID, ref, store.Now()); errExec != nil {
		t.Fatalf("insert binding: %v", errExec)
	}
}

func bindingRef(t *testing.T, db *store.DB, keyID string) string {
	t.Helper()
	var ref string
	if errRow := db.SQL().QueryRow(
		`SELECT account_ref FROM key_account_bindings WHERE key_id = ?`, keyID).Scan(&ref); errRow != nil {
		t.Fatalf("read binding: %v", errRow)
	}
	return ref
}
