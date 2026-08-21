package catalog

import (
	"fmt"
	"log"
	"os"

	"github.com/nguyenha935/manager-key-pro/internal/store"
	"gopkg.in/yaml.v3"
)

// hostConfig mirrors the credential blocks of CPA's config.yaml — and only
// their metadata fields. api-key fields are deliberately absent from every
// struct below: a field that does not exist cannot be read, logged or stored.
type hostConfig struct {
	GeminiKey       []hostKeyBlock `yaml:"gemini-api-key"`
	InteractionsKey []hostKeyBlock `yaml:"interactions-api-key"`
	CodexKey        []hostKeyBlock `yaml:"codex-api-key"`
	XAIKey          []hostKeyBlock `yaml:"xai-api-key"`
	ClaudeKey       []hostKeyBlock `yaml:"claude-api-key"`
	VertexKey       []hostKeyBlock `yaml:"vertex-api-key"`
	OpenAICompat    []hostCompat   `yaml:"openai-compatibility"`
}

// hostKeyBlock is one *-api-key entry: base URL and models only.
type hostKeyBlock struct {
	BaseURL string          `yaml:"base-url"`
	Models  []hostModelSpec `yaml:"models"`
}

// hostModelSpec names one routable model plus its client-facing alias.
type hostModelSpec struct {
	Name  string `yaml:"name"`
	Alias string `yaml:"alias"`
}

// hostCompat is one openai-compatibility provider block.
type hostCompat struct {
	Name    string          `yaml:"name"`
	BaseURL string          `yaml:"base-url"`
	Models  []hostModelSpec `yaml:"models"`
}

// ImportFromCPAConfig upserts config-sourced catalog rows. Row IDs are
// synthetic ("config-<provider>-<index>") because config.yaml alone cannot
// know the host's runtime auth IDs — the scheduler feed supplies the real
// identities once traffic flows, so config rows are advisory metadata for the
// selectors, never binding targets.
func ImportFromCPAConfig(db *store.DB, path string) error {
	raw, errRead := os.ReadFile(path)
	if errRead != nil {
		return fmt.Errorf("read cpa config: %w", errRead)
	}
	var cfg hostConfig
	if errParse := yaml.Unmarshal(raw, &cfg); errParse != nil {
		return fmt.Errorf("parse cpa config: %w", errParse)
	}
	count := 0
	importBlock := func(provider, id string, block hostKeyBlock) {
		models := make([]string, 0, 2*len(block.Models))
		for _, m := range block.Models {
			if m.Name != "" {
				models = append(models, m.Name)
			}
			if m.Alias != "" {
				models = append(models, m.Alias)
			}
		}
		if errUpsert := db.UpstreamAccounts().Upsert(store.UpstreamAccount{
			ID:       id,
			Provider: provider, BaseURL: block.BaseURL,
			Models: dedupeStrings(models), Source: store.AccountSourceConfig,
		}); errUpsert != nil {
			log.Printf("[mkp] catalog import %s/%s: %v", provider, id, errUpsert)
			return
		}
		count++
	}
	named := map[string][]hostKeyBlock{
		"gemini":       cfg.GeminiKey,
		"interactions": cfg.InteractionsKey,
		"codex":        cfg.CodexKey,
		"xai":          cfg.XAIKey,
		"claude":       cfg.ClaudeKey,
		"vertex":       cfg.VertexKey,
	}
	for provider, blocks := range named {
		for i, block := range blocks {
			importBlock(provider, fmt.Sprintf("config-%s-%d", provider, i), block)
		}
	}
	for i, compat := range cfg.OpenAICompat {
		name := compat.Name
		if name == "" {
			name = fmt.Sprintf("compat-%d", i)
		}
		importBlock(name, fmt.Sprintf("config-%s-%d", name, i),
			hostKeyBlock{BaseURL: compat.BaseURL, Models: compat.Models})
	}
	log.Printf("[mkp] catalog import: %d accounts from %s", count, path)
	return nil
}

func dedupeStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
