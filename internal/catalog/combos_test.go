package catalog

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// Khối của một plugin KHÁC mang trường routes khác hình dạng: đọc cả bảng vào
// một kiểu chung sẽ hỏng vì nó.
const cấuHìnhCombo = `
port: 8317
plugins:
  configs:
    other-plugin:
      routes:
        foo: bar
    model-router:
      enabled: true
      routes:
        - alias: Bao-An
          strategy: priority
          targets:
            - model: gpt-6-astra
              weight: 1
            - model: claude-opus-5
              weight: 1
        - alias: khanh-developer
          targets:
            - model: qwen3.8-max
`

func ghiCấuHình(t *testing.T, path, nộiDung string, mốc time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(nộiDung), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mốc, mốc); err != nil {
		t.Fatal(err)
	}
}

func TestDocComboModelRouter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	ghiCấuHình(t, path, cấuHìnhCombo, time.Unix(1_700_000_000, 0))
	src := NewComboSource(path)

	if got := src.Targets("bao-an"); !reflect.DeepEqual(got, []string{"gpt-6-astra", "claude-opus-5"}) {
		t.Fatalf("đích của bao-an %v", got)
	}
	if got := src.Targets("claude-opus-5"); len(got) != 0 {
		t.Fatalf("model thường bị coi là combo: %v", got)
	}

	// Người vận hành sửa combo trên panel: tệp đổi thì đọc lại.
	ghiCấuHình(t, path, cấuHìnhCombo+"        - alias: moi\n          targets:\n            - model: glm-5.3\n",
		time.Unix(1_700_000_100, 0))
	if got := src.Targets("moi"); !reflect.DeepEqual(got, []string{"glm-5.3"}) {
		t.Fatalf("combo mới thêm không được đọc lại: %v", got)
	}
}

func TestComboCuaPluginTatKhongTinh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	ghiCấuHình(t, path, `
plugins:
  configs:
    model-router:
      enabled: false
      routes:
        - alias: bao-an
          targets:
            - model: gpt-6-astra
`, time.Unix(1_700_000_000, 0))
	if got := NewComboSource(path).Targets("bao-an"); len(got) != 0 {
		t.Fatalf("plugin tắt mà vẫn trả đích %v", got)
	}
}
