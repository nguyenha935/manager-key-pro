package catalog

import (
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
	"gopkg.in/yaml.v3"
)

// hostConfig mirrors the credential blocks of CPA's config.yaml.
//
// api-key IS read here, and only here, because CPA derives a credential's runtime
// ID by hashing the credential itself — there is no other way to name the ID the
// host will use. The value lives in this function's locals, goes into a sha256,
// and is never assigned to a struct field that outlives the call, never logged,
// and never returned. See cpa_authid.go.
type hostConfig struct {
	GeminiKey       []hostKeyBlock `yaml:"gemini-api-key"`
	InteractionsKey []hostKeyBlock `yaml:"interactions-api-key"`
	CodexKey        []hostKeyBlock `yaml:"codex-api-key"`
	XAIKey          []hostKeyBlock `yaml:"xai-api-key"`
	ClaudeKey       []hostKeyBlock `yaml:"claude-api-key"`
	VertexKey       []hostKeyBlock `yaml:"vertex-api-key"`
	OpenAICompat    []hostCompat   `yaml:"openai-compatibility"`
}

// hostKeyBlock is one *-api-key entry.
type hostKeyBlock struct {
	APIKey   string          `yaml:"api-key"`
	BaseURL  string          `yaml:"base-url"`
	ProxyURL string          `yaml:"proxy-url"`
	Models   []hostModelSpec `yaml:"models"`
}

// hostModelSpec names one routable model plus its client-facing alias.
type hostModelSpec struct {
	Name  string `yaml:"name"`
	Alias string `yaml:"alias"`
}

// hostCompat is one openai-compatibility provider block.
type hostCompat struct {
	Name          string          `yaml:"name"`
	Disabled      bool            `yaml:"disabled"`
	BaseURL       string          `yaml:"base-url"`
	APIKeyEntries []hostCompatKey `yaml:"api-key-entries"`
	Models        []hostModelSpec `yaml:"models"`
}

// hostCompatKey is one api-key-entries item of an openai-compatibility provider.
type hostCompatKey struct {
	APIKey   string `yaml:"api-key"`
	ProxyURL string `yaml:"proxy-url"`
}

// ImportFromCPAConfig upserts one catalog row per credential declared in the
// host's config.yaml, under the ID the host itself will use.
//
// The IDs used to be invented ("config-claude-0"), which matched nothing the host
// ever reported, so binding a key to a config-declared account had no effect —
// candidateMatches never found the row. Computing the real ID is what makes those
// bindings work, and it costs reading the api-key long enough to hash it.
//
// Order is not cosmetic: CPA's collision counter appends -1, -2 to credentials
// that hash alike, and it walks the blocks in the order below (Synthesize in
// internal/watcher/synthesizer/config.go). Walking them differently would produce
// the same IDs in the wrong sequence, so the suffixes would land on the wrong rows.
func ImportFromCPAConfig(db *store.DB, path string) error {
	raw, errRead := os.ReadFile(path)
	if errRead != nil {
		return fmt.Errorf("read cpa config: %w", errRead)
	}
	var cfg hostConfig
	if errParse := yaml.Unmarshal(raw, &cfg); errParse != nil {
		return fmt.Errorf("parse cpa config: %w", errParse)
	}

	idGen := newAuthIDGenerator()
	count := 0
	seen := make(map[string]bool)

	// saveTail ghi 2 ký tự CUỐI của api-key vào settings để log hiển thị đúng
	// dạng "sk******14" mà admin so khớp được key nào đang phục vụ. Giống
	// keys.last4 của key hệ thống: đủ nhận ra, không đủ tái tạo — bản thân
	// api-key vẫn không bao giờ được lưu hay log.
	saveTail := func(id, apiKey string) {
		tail := ""
		if len(apiKey) >= 2 {
			tail = apiKey[len(apiKey)-2:]
		}
		if tail == "" {
			return
		}
		key := "upstream_tail." + id
		if db.Settings().Get(key) != tail {
			_ = db.Settings().Set(key, tail)
		}
	}

	upsert := func(id, provider, baseURL, status string, models []hostModelSpec) {
		flat := make([]string, 0, 2*len(models))
		for _, m := range models {
			if m.Name != "" {
				flat = append(flat, m.Name)
			}
			if m.Alias != "" {
				flat = append(flat, m.Alias)
			}
		}
		if errUpsert := db.UpstreamAccounts().Upsert(store.UpstreamAccount{
			ID:       id,
			Provider: provider, BaseURL: baseURL, Status: status,
			Models: dedupeStrings(flat), Source: store.AccountSourceConfig,
		}); errUpsert != nil {
			log.Printf("[mkp] catalog import %s/%s: %v", provider, id, errUpsert)
			return
		}
		seen[id] = true
		count++
	}

	// The walk order below IS CPA's Synthesize order. Do not reorder.
	simple := []struct {
		kind     string
		provider string
		blocks   []hostKeyBlock
	}{
		{"gemini:apikey", "gemini", cfg.GeminiKey},
		{"gemini-interactions:apikey", "interactions", cfg.InteractionsKey},
		{"claude:apikey", "claude", cfg.ClaudeKey},
		{"codex:apikey", "codex", cfg.CodexKey},
		{"xai:apikey", "xai", cfg.XAIKey},
	}
	for _, group := range simple {
		for _, block := range group.blocks {
			key := strings.TrimSpace(block.APIKey)
			if key == "" {
				// CPA skips a block with no key, and skipping it here keeps the
				// collision counter in step with the host's.
				continue
			}
			id := idGen.next(group.kind, key, block.BaseURL)
			upsert(id, group.provider, block.BaseURL, "", block.Models)
			saveTail(id, key)
		}
	}

	for _, compat := range cfg.OpenAICompat {
		// Provider bị TẮT vẫn được nhập, đánh dấu "disabled".
		//
		// Bản trước `continue` ở đây vì "CPA bỏ qua provider disabled" — đúng về
		// định tuyến, sai về SỔ SÁCH. Id của credential là băm (kind, api-key,
		// base-url) nên nó KHÔNG đổi khi admin tắt provider: hàng log cũ vẫn trỏ
		// đúng cái id đó. Bỏ qua ở đây khiến id vắng mặt trong `seen`, và
		// DeleteSynthesizedNotIn xoá cả hàng catalog LẪN settings
		// upstream_tail.<id> — tức tắt một provider là xoá sạch nhận diện của mọi
		// lượt gọi đã đi qua nó.
		//
		// Đo trên bản copy DB thật (VACUUM INTO, 2026-09-03): chạy import này đưa
		// số đuôi key từ 7 lên 16 — phủ đủ 16/16 credential đang khai trong
		// config — và kéo số lượt "không đọc được nhận diện" từ 31.122/43.015
		// (72,4%) xuống 25.883/43.015 (60,2%): 5.239 lượt đọc lại được chủ.
		//
		// Riêng phần do provider TẮT: 6 credential của bddevlab/hermesgate/ttmapi/
		// xpiki đang gánh 6.160 hàng usage. Trước bản này, mỗi vòng import lại xoá
		// đuôi key của chúng, nên 6.160 hàng đó mù vĩnh viễn dù key vẫn nằm trong
		// config.
		//
		// Phần còn mù (25.883 hàng, 76 id) là credential ĐÃ BỊ GỠ khỏi config —
		// không suy lại được từ config nữa; muốn cứu phải giữ đuôi key ngay lúc
		// ghi log, và đó là việc của bản sửa retention trong store.
		//
		// Nhập kèm status để UI nói đúng "provider đang tắt" thay vì để credential
		// biến mất không dấu vết.
		status := ""
		if compat.Disabled {
			status = "disabled"
		}
		providerName := strings.ToLower(strings.TrimSpace(compat.Name))
		if providerName == "" {
			providerName = "openai-compatibility"
		}
		kind := "openai-compatibility:" + providerName
		provider := compatProviderKey(providerName)
		if len(compat.APIKeyEntries) > 0 {
			for _, entry := range compat.APIKeyEntries {
				id := idGen.next(kind, entry.APIKey, compat.BaseURL, entry.ProxyURL)
				upsert(id, provider, compat.BaseURL, status, compat.Models)
				saveTail(id, entry.APIKey)
			}
			continue
		}
		// No keys declared: CPA still synthesizes one auth, hashing the base URL
		// alone.
		upsert(idGen.next(kind, compat.BaseURL), provider, compat.BaseURL, status, compat.Models)
	}

	for _, block := range cfg.VertexKey {
		// Vertex does NOT skip an empty key — CPA synthesizes the auth either way,
		// so an empty key must still be hashed.
		id := idGen.next("vertex:apikey", block.APIKey, block.BaseURL, block.ProxyURL)
		upsert(id, "vertex", block.BaseURL, "", block.Models)
	}

	remapped := remapLegacyBindings(db, seen)
	// Credential SUY RA TỪ CONFIG mà lần import này không còn thấy = admin đã bỏ
	// key khỏi config.yaml. Id của nó là băm (kind, api-key, base-url) nên nó
	// không bao giờ phục vụ được nữa; giữ lại chỉ làm mọi chỗ đếm credential sai
	// (đo được: kiro hiện 3 credential trong khi config chỉ còn 2).
	if removed, stale, errPrune := db.UpstreamAccounts().DeleteSynthesizedNotIn(seen); errPrune != nil {
		log.Printf("[mkp] catalog import: don credential da bo khoi config that bai: %v", errPrune)
	} else if removed > 0 {
		log.Printf("[mkp] catalog import: xoa %d credential khong con trong config (%s)",
			removed, strings.Join(stale, ", "))
	}
	log.Printf("[mkp] catalog import: %d accounts from %s (%d legacy bindings remapped)",
		count, path, remapped)
	return nil
}

// HasUnknownSynthesizedID cho biết trong danh sách id host báo có credential
// dạng api-key mà catalog CHƯA biết — dấu hiệu admin vừa thêm key vào
// config.yaml. Dùng để quyết định có cần đọc lại file hay không, thay vì đọc
// mỗi lần đồng bộ.
func HasUnknownSynthesizedID(db *store.DB, hostIDs []string) bool {
	if len(hostIDs) == 0 {
		return false
	}
	known := map[string]bool{}
	if accounts, errList := db.UpstreamAccounts().List(); errList == nil {
		for _, acc := range accounts {
			known[acc.ID] = true
		}
	}
	for _, id := range hostIDs {
		if id == "" || !strings.Contains(id, ":") {
			continue // OAuth: id là tên file, không sinh từ config
		}
		if !known[id] {
			return true
		}
	}
	return false
}

// MissingTailIDs trả các credential dạng api-key trong catalog mà chưa có đuôi
// key trong settings — panel không hiện được key cho chúng ("không đọc được
// key"). Đây là dấu hiệu thứ hai cần đọc lại config.yaml.
func MissingTailIDs(db *store.DB) []string {
	accounts, errList := db.UpstreamAccounts().List()
	if errList != nil {
		return nil
	}
	out := make([]string, 0, 2)
	for _, acc := range accounts {
		if !strings.Contains(acc.ID, ":") {
			continue
		}
		if db.Settings().Get("upstream_tail."+acc.ID) == "" {
			out = append(out, acc.ID)
		}
	}
	return out
}

// compatProviderKey mirrors util.OpenAICompatibleProviderKey: CPA namespaces an
// openai-compatible provider as "openai-compatible-<name>" unless the name is
// already that, or is the generic one.
func compatProviderKey(name string) string {
	const prefix = "openai-compatible-"
	if name == "" || name == "openai-compatibility" || strings.HasPrefix(name, prefix) {
		if name == "" {
			return "openai-compatibility"
		}
		return name
	}
	return prefix + name
}

// remapLegacyBindings moves key→account bindings off the invented "config-*" IDs
// and onto the real ones.
//
// A binding is only moved when exactly ONE freshly imported account shares its
// provider — with two credentials for the same provider there is no way to tell
// which one the admin meant, and guessing would silently point a key at the wrong
// upstream. Those are left in place and reported, so the admin can rebind.
func remapLegacyBindings(db *store.DB, imported map[string]bool) int {
	rows, errQuery := db.SQL().Query(
		`SELECT id, account_ref FROM key_account_bindings WHERE account_ref LIKE 'config-%'`)
	if errQuery != nil {
		return 0
	}
	type legacy struct {
		id  int64
		ref string
	}
	var stale []legacy
	for rows.Next() {
		var row legacy
		if errScan := rows.Scan(&row.id, &row.ref); errScan == nil {
			stale = append(stale, row)
		}
	}
	if errClose := rows.Close(); errClose != nil {
		log.Printf("[mkp] remap legacy bindings close: %v", errClose)
	}
	if len(stale) == 0 {
		return 0
	}

	// One imported ID per provider, or nothing for that provider.
	byProvider := make(map[string]string)
	ambiguous := make(map[string]bool)
	for id := range imported {
		provider, _, found := strings.Cut(id, ":")
		if !found {
			continue
		}
		if _, exists := byProvider[provider]; exists {
			ambiguous[provider] = true
			continue
		}
		byProvider[provider] = id
	}

	moved := 0
	for _, row := range stale {
		// "config-claude-0" → provider "claude"; the trailing index is dropped.
		trimmed := strings.TrimPrefix(row.ref, "config-")
		provider := trimmed
		if idx := strings.LastIndex(trimmed, "-"); idx > 0 {
			provider = trimmed[:idx]
		}
		target, ok := byProvider[provider]
		if !ok || ambiguous[provider] {
			log.Printf("[mkp] binding %d still points at %q: %s has %s, rebind it by hand",
				row.id, row.ref, provider, remapReason(ok, ambiguous[provider]))
			continue
		}
		if _, errExec := db.SQL().Exec(
			`UPDATE key_account_bindings SET account_ref = ? WHERE id = ?`, target, row.id); errExec != nil {
			log.Printf("[mkp] remap binding %d: %v", row.id, errExec)
			continue
		}
		moved++
	}
	return moved
}

func remapReason(found, ambiguous bool) string {
	if ambiguous {
		return "several credentials, so which one was meant is unknowable"
	}
	if !found {
		return "no credential in the current config"
	}
	return "no match"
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
