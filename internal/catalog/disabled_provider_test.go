package catalog

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// configWithDisabled dựng đúng hình dạng config.yaml thật trên tiny-server:
// một provider openai-compatibility đang bật và một provider đã TẮT, mỗi cái
// một api-key.
const configWithDisabled = `openai-compatibility:
  - name: livegate
    base-url: https://live.example.com
    api-key-entries:
      - api-key: sk-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa11
  - name: bddevlab
    disabled: true
    base-url: https://bdd.example.com
    api-key-entries:
      - api-key: sk-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbb22
`

// Provider bị TẮT trong config vẫn phải vào catalog, đánh dấu "disabled".
//
// Bản trước `continue` ngay khi thấy compat.Disabled, nên credential của provider
// đó không có hàng catalog, không có đuôi key, và bảng giá in "không đọc được
// nhận diện" cho mọi lượt gọi đã đi qua nó. Id là băm (kind, api-key, base-url)
// nên nó KHÔNG đổi khi provider bị tắt — lịch sử vẫn trỏ đúng vào đó.
func TestImportKeepsDisabledProvider(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "disabled.db"))
	if errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })

	path := filepath.Join(t.TempDir(), "config.yaml")
	if errWrite := os.WriteFile(path, []byte(configWithDisabled), 0o600); errWrite != nil {
		t.Fatalf("write config: %v", errWrite)
	}
	if errImport := ImportFromCPAConfig(db, path); errImport != nil {
		t.Fatalf("import: %v", errImport)
	}

	accs, errList := db.UpstreamAccounts().List()
	if errList != nil {
		t.Fatalf("list: %v", errList)
	}
	if len(accs) != 2 {
		ids := make([]string, 0, len(accs))
		for _, a := range accs {
			ids = append(ids, a.ID+"("+a.Provider+")")
		}
		t.Fatalf("%d credential %v, muốn 2 — provider tắt cũng phải được nhập", len(accs), ids)
	}

	var disabled, live store.UpstreamAccount
	for _, a := range accs {
		switch a.Provider {
		case "openai-compatible-bddevlab":
			disabled = a
		case "openai-compatible-livegate":
			live = a
		}
	}
	if disabled.ID == "" {
		t.Fatal("không có hàng catalog nào cho provider đã tắt")
	}
	if disabled.Status != "disabled" {
		t.Errorf("provider tắt có status %q, muốn \"disabled\"", disabled.Status)
	}
	if live.Status != "" {
		t.Errorf("provider đang bật có status %q, muốn rỗng (host tự quyết)", live.Status)
	}
	// Nhận diện: đuôi api-key phải có cho CẢ HAI.
	if tail := db.Settings().Get("upstream_tail." + disabled.ID); tail != "22" {
		t.Errorf("đuôi key của provider tắt = %q, muốn \"22\"", tail)
	}
	if tail := db.Settings().Get("upstream_tail." + live.ID); tail != "11" {
		t.Errorf("đuôi key của provider bật = %q, muốn \"11\"", tail)
	}
}

// Tắt provider giữa hai lần import KHÔNG được xoá nhận diện của nó.
//
// Đây là đúng đường đi đã làm mù 71% lượt gọi trên DB thật: bật → có đuôi;
// admin tắt → import bỏ qua → DeleteSynthesizedNotIn xoá hàng LẪN đuôi.
func TestDisablingProviderKeepsIdentity(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "flip.db"))
	if errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })

	// PHẢI có một provider thứ hai còn bật: DeleteSynthesizedNotIn không dọn gì
	// khi `seen` rỗng ("import thất bại không phải bằng chứng để dọn"), nên một
	// config chỉ có đúng provider bị tắt sẽ KHÔNG chạm vào đường xoá và bài test
	// đi qua vì lý do sai. Config thật trên tiny-server có 8 block, 3 cái tắt.
	path := filepath.Join(t.TempDir(), "config.yaml")
	enabled := `openai-compatibility:
  - name: livegate
    base-url: https://live.example.com
    api-key-entries:
      - api-key: sk-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa11
  - name: bddevlab
    base-url: https://bdd.example.com
    api-key-entries:
      - api-key: sk-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbb22
`
	if errWrite := os.WriteFile(path, []byte(enabled), 0o600); errWrite != nil {
		t.Fatalf("write config: %v", errWrite)
	}
	if errImport := ImportFromCPAConfig(db, path); errImport != nil {
		t.Fatalf("import 1: %v", errImport)
	}
	accs, _ := db.UpstreamAccounts().List()
	if len(accs) != 2 {
		t.Fatalf("sau import 1: %d credential, muốn 2", len(accs))
	}
	id := ""
	for _, a := range accs {
		if a.Provider == "openai-compatible-bddevlab" {
			id = a.ID
		}
	}
	if id == "" {
		t.Fatal("không tìm được credential bddevlab sau import 1")
	}

	// Provider bị tắt — cùng api-key, cùng base-url, nên CÙNG id.
	turnedOff := `openai-compatibility:
  - name: livegate
    base-url: https://live.example.com
    api-key-entries:
      - api-key: sk-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa11
  - name: bddevlab
    disabled: true
    base-url: https://bdd.example.com
    api-key-entries:
      - api-key: sk-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbb22
`
	if errWrite := os.WriteFile(path, []byte(turnedOff), 0o600); errWrite != nil {
		t.Fatalf("rewrite config: %v", errWrite)
	}
	if errImport := ImportFromCPAConfig(db, path); errImport != nil {
		t.Fatalf("import 2: %v", errImport)
	}

	accs2, _ := db.UpstreamAccounts().List()
	var still store.UpstreamAccount
	for _, a := range accs2 {
		if a.ID == id {
			still = a
		}
	}
	if still.ID == "" {
		t.Fatalf("credential biến mất khi tắt provider: còn %d hàng", len(accs2))
	}
	if still.Status != "disabled" {
		t.Errorf("status = %q sau khi tắt, muốn \"disabled\"", still.Status)
	}
	if tail := db.Settings().Get("upstream_tail." + id); tail != "22" {
		t.Errorf("đuôi key bị xoá khi tắt provider: %q, muốn \"22\"", tail)
	}
}
