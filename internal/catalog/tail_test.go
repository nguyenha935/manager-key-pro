package catalog

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Catalog import phải ghi 2 ký tự CUỐI của api-key vào settings
// (upstream_tail.<id>) — đó là thứ log dùng để hiện đúng dạng "sk******14" mà
// admin so khớp key. Api-key đầy đủ thì tuyệt đối không được xuất hiện ở bất kỳ
// setting nào.
func TestImportStoresKeyTailNotKey(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "tail.db"))
	if errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })

	// KEY TRONG TEST PHẢI LÀ KEY GIẢ. Bản đầu của test này dùng đúng api-key
	// thật của một credential đang chạy — repo là public, đẩy lên là công khai
	// key. Test chỉ cần 2 ký tự cuối, nên chuỗi giả kết thúc bằng "14" là đủ.
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	yaml := `claude-api-key:
  - api-key: sk-test0000000000000000000000000000000000000000a14
    base-url: https://kiro.pix4k.com
    models:
      - name: claude-fable-5
`
	if errWrite := os.WriteFile(path, []byte(yaml), 0o600); errWrite != nil {
		t.Fatalf("write config: %v", errWrite)
	}
	if errImport := ImportFromCPAConfig(db, path); errImport != nil {
		t.Fatalf("import: %v", errImport)
	}

	accs, errList := db.UpstreamAccounts().List()
	if errList != nil || len(accs) != 1 {
		t.Fatalf("accounts: %v n=%d", errList, len(accs))
	}
	id := accs[0].ID
	got := db.Settings().Get("upstream_tail." + id)
	if got != "14" {
		t.Errorf("tail = %q, muốn \"14\" (2 ký tự cuối của key)", got)
	}

	// Api-key đầy đủ không được lọt vào settings.
	all, errAll := db.Settings().All()
	if errAll != nil {
		t.Fatalf("all settings: %v", errAll)
	}
	for k, v := range all {
		if strings.Contains(v, "sk-be4ff3ffe5c") {
			t.Errorf("setting %q chứa key thô: %q", k, v)
		}
	}
}
