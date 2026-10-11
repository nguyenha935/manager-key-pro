package catalog

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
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
	src := NewComboSource(func() string { return path })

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
	if got := NewComboSource(func() string { return path }).Targets("bao-an"); len(got) != 0 {
		t.Fatalf("plugin tắt mà vẫn trả đích %v", got)
	}
}

// TestComboĐọcLạiKhiĐổiĐườngDẫn: người vận hành sửa đường dẫn config.yaml
// trong trang quản trị thì combo phải theo tệp MỚI ngay, kể cả khi hai tệp
// tình cờ cùng mốc sửa và cùng kích thước - mốc và kích thước chỉ nói tệp CŨ
// có đổi không, không nói đây có còn là tệp cũ không.
func TestComboĐọcLạiKhiĐổiĐườngDẫn(t *testing.T) {
	dir := t.TempDir()
	cũ, mới := filepath.Join(dir, "a.yaml"), filepath.Join(dir, "b.yaml")
	mốc := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	ghiCấuHình(t, cũ, cấuHìnhCombo, mốc)
	// Cùng độ dài với cấuHìnhCombo: chỉ đổi đích của Bao-An.
	ghiCấuHình(t, mới, strings.Replace(cấuHìnhCombo, "gpt-6-astra", "gpt-6-ASTRA", 1), mốc)
	path := cũ
	src := NewComboSource(func() string { return path })
	if got := src.Targets("bao-an"); !reflect.DeepEqual(got, []string{"gpt-6-astra", "claude-opus-5"}) {
		t.Fatalf("tệp cũ: %v", got)
	}
	path = mới
	if got := src.Targets("bao-an"); !reflect.DeepEqual(got, []string{"gpt-6-ASTRA", "claude-opus-5"}) {
		t.Fatalf("đổi đường dẫn mà vẫn đọc tệp cũ: %v", got)
	}
	path = ""
	if got := src.Targets("bao-an"); len(got) != 0 {
		t.Fatalf("chưa tìm thấy config thì không có combo nào: %v", got)
	}
}
