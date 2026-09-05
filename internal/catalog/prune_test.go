package catalog

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Bỏ một api-key khỏi config.yaml thì credential suy ra từ nó phải BIẾN MẤT
// khỏi catalog: id là băm (kind, key, base-url) nên nó không bao giờ phục vụ
// được nữa, và giữ lại làm mọi chỗ đếm credential sai (đo được trên máy thật:
// kiro hiện 3 credential trong khi config chỉ còn 2).
func TestImportRemovesCredentialsDroppedFromConfig(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "prune.db"))
	if errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })

	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	twoKeys := `claude-api-key:
  - api-key: sk-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa14
    base-url: https://kiro.example.com
  - api-key: sk-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbb3f
    base-url: https://kiro.example.com
`
	if errWrite := os.WriteFile(path, []byte(twoKeys), 0o600); errWrite != nil {
		t.Fatalf("write config: %v", errWrite)
	}
	if errImport := ImportFromCPAConfig(db, path); errImport != nil {
		t.Fatalf("import 1: %v", errImport)
	}
	accs, _ := db.UpstreamAccounts().List()
	if len(accs) != 2 {
		t.Fatalf("sau import 1: %d credential, muốn 2", len(accs))
	}
	firstID := ""
	for _, a := range accs {
		if db.Settings().Get("upstream_tail."+a.ID) == "14" {
			firstID = a.ID
		}
	}
	if firstID == "" {
		t.Fatal("không tìm được credential đuôi 14")
	}

	// Admin xoá key đuôi 14, giữ key đuôi 3f.
	oneKey := `claude-api-key:
  - api-key: sk-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbb3f
    base-url: https://kiro.example.com
`
	if errWrite := os.WriteFile(path, []byte(oneKey), 0o600); errWrite != nil {
		t.Fatalf("rewrite config: %v", errWrite)
	}
	if errImport := ImportFromCPAConfig(db, path); errImport != nil {
		t.Fatalf("import 2: %v", errImport)
	}

	accs2, _ := db.UpstreamAccounts().List()
	if len(accs2) != 1 {
		ids := make([]string, 0, len(accs2))
		for _, a := range accs2 {
			ids = append(ids, a.ID)
		}
		t.Fatalf("sau import 2: %d credential (%v), muốn 1", len(accs2), ids)
	}
	if accs2[0].ID == firstID {
		t.Fatalf("credential đã bỏ khỏi config vẫn còn: %s", firstID)
	}
	// Đuôi key của credential đã biến mất cũng phải đi theo.
	if tail := db.Settings().Get("upstream_tail." + firstID); tail != "" {
		t.Errorf("đuôi key của credential đã xoá vẫn còn: %q", tail)
	}
	// Credential còn lại giữ nguyên đuôi của nó.
	if tail := db.Settings().Get("upstream_tail." + accs2[0].ID); tail != "3f" {
		t.Errorf("đuôi key còn lại = %q, muốn \"3f\"", tail)
	}
}

// Import thất bại / config trống KHÔNG được coi là bằng chứng để dọn: mất
// config một lần không thể xoá sạch catalog.
func TestImportKeepsCatalogWhenConfigHasNoKeys(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "keep.db"))
	if errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })

	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	withKey := `claude-api-key:
  - api-key: sk-cccccccccccccccccccccccccccccc99
    base-url: https://kiro.example.com
`
	if errWrite := os.WriteFile(path, []byte(withKey), 0o600); errWrite != nil {
		t.Fatalf("write config: %v", errWrite)
	}
	if errImport := ImportFromCPAConfig(db, path); errImport != nil {
		t.Fatalf("import 1: %v", errImport)
	}

	if errWrite := os.WriteFile(path, []byte("request-log: true\n"), 0o600); errWrite != nil {
		t.Fatalf("rewrite empty: %v", errWrite)
	}
	if errImport := ImportFromCPAConfig(db, path); errImport != nil {
		t.Fatalf("import 2: %v", errImport)
	}
	accs, _ := db.UpstreamAccounts().List()
	if len(accs) != 1 {
		t.Fatalf("config trống KHÔNG được xoá catalog: còn %d credential", len(accs))
	}
}
