package pricing

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestNguonGiaNhaCungCapDocHaiKhuon: endpoint để hỏi giá phải ra như nhau dù
// config.yaml ở khuôn cũ hay khuôn CPA 8. Đọc hụt thì mọi hàng giá provider:*
// ngừng làm tươi mà không báo gì.
func TestNguonGiaNhaCungCapDocHaiKhuon(t *testing.T) {
	dir := t.TempDir()
	viet := func(name string, dong ...string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(strings.Join(dong, "\n")), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	cu := viet("cu.yaml",
		"claude-api-key:",
		"  - api-key: khoa-a",
		"    base-url: https://a.example",
		"openai-compatibility:",
		"  - name: h",
		"    base-url: https://h.example/v1",
		"    api-key-entries:",
		"      - api-key: khoa-h",
	)
	moi := viet("moi.yaml",
		"config-version: 8",
		"api-keys:",
		"  claude:",
		"    - name: claude-1",
		"      base-url: https://a.example",
		"      keys:",
		"        - api-key: khoa-a",
		"  openai-compatibility:",
		"    - name: h",
		"      base-url: https://h.example/v1",
		"      keys:",
		"        - api-key: khoa-h",
	)
	theoCu, err := providerEndpoints(cu)
	if err != nil {
		t.Fatal(err)
	}
	theoMoi, err := providerEndpoints(moi)
	if err != nil {
		t.Fatal(err)
	}
	if len(theoCu) != 2 || !reflect.DeepEqual(theoCu, theoMoi) {
		t.Fatalf("endpoint khác nhau hoặc thiếu:\n cũ  %+v\n mới %+v", theoCu, theoMoi)
	}
}
