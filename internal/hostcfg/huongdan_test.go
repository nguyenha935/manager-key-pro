package hostcfg

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestHuongDanCaiDatDungKhuonCPA: người cài mới sửa tệp mẫu của CPA 8 theo mục 1 của
// docs/CAI-DAT.md hoặc docs/INSTALL.md. Tệp mẫu ấy đã có sẵn khoá quản trị trống và ba khoá client công khai ở khuôn
// mới, và khuôn mới THẮNG khuôn cũ: hướng dẫn viết khuôn cũ thì trang quản trị tắt, còn ai cũng
// gọi được bằng khoá mẫu.
func TestHuongDanCaiDatDungKhuonCPA(t *testing.T) {
	for _, tệp := range []string{"CAI-DAT.md", "INSTALL.md"} {
		t.Run(tệp, func(t *testing.T) { thửHướngDẫn(t, tệp) })
	}
}

func thửHướngDẫn(t *testing.T, tệp string) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "docs", tệp))
	if err != nil {
		t.Fatal(err)
	}
	// Windows lấy mã về với xuống dòng \r\n.
	khối := regexp.MustCompile("(?s)```yaml\r?\n(.*?)```").FindSubmatch(raw)
	if khối == nil {
		t.Fatal(tệp + " không còn khối YAML nào")
	}
	mẫu := map[string]any{
		"config-version": 8,
		"server":         map[string]any{"port": 8317},
		"management":     map[string]any{"secret-key": "", "allow-remote": false},
		"access":         map[string]any{"api-keys": []string{"your-api-key-1", "your-api-key-2"}},
	}
	var sửa map[string]any
	if err := yaml.Unmarshal(khối[1], &sửa); err != nil {
		t.Fatal(err)
	}
	for k, v := range sửa {
		mẫu[k] = v
	}
	out, err := yaml.Marshal(mẫu)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	var đọc struct {
		APIKeys    []string `yaml:"api-keys"`
		Management struct {
			SecretKey string `yaml:"secret-key"`
		} `yaml:"management"`
	}
	if err := Read(path, &đọc); err != nil {
		t.Fatal(err)
	}
	if len(đọc.APIKeys) != 1 || strings.HasPrefix(đọc.APIKeys[0], "your-api-key") {
		t.Errorf("khoá client sau khi làm theo hướng dẫn = %v", đọc.APIKeys)
	}
	if đọc.Management.SecretKey == "" {
		t.Error("làm theo hướng dẫn mà khoá quản trị vẫn trống")
	}
}
