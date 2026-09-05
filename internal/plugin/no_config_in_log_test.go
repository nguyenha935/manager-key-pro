package plugin

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// KHÔNG BAO GIỜ IN CẤU HÌNH CỦA PLUGIN RA LOG.
//
// Khối cấu hình CPA gửi cho plugin mang `encryption_key` — khoá dùng để giải mã MỌI
// key khách hàng trong DB. Một dòng gỡ lỗi ("dump the raw YAML once for debugging")
// in nguyên khối đó, và nó đi thẳng vào journal của systemd: lưu trên đĩa, giữ theo
// chính sách rotate của hệ, ai đọc được journal thì đọc được khoá. Phát hiện
// 2026-09-05 khi đọc journal ngay sau một lần khởi động lại thật.
//
// Test quét MÃ NGUỒN vì đây là lớp lỗi "một dòng log vô hại nhìn từ chỗ viết nó":
// không có hành vi nào để kiểm ở runtime, chỉ có một dòng không được phép tồn tại.
// Cùng khuôn với internal/catalog/no_live_secrets_test.go.
func TestConfigBlobIsNeverLogged(t *testing.T) {
	// Bắt mọi lời gọi log in ra một BIẾN cấu hình, không chỉ đúng dòng đã xoá:
	// tên biến có thể đổi, nhưng hình dạng "log ... ConfigYAML" thì không.
	forbidden := regexp.MustCompile(`(?i)log\.[A-Za-z]+\([^)]*\b(ConfigYAML|EncryptionKey|SecretKey|KeyCipher)\b`)
	// In ĐỘ DÀI thì được phép: len(x) không tiết lộ nội dung nào.
	allowed := regexp.MustCompile(`len\((req\.)?(ConfigYAML|EncryptionKey|SecretKey)\)`)

	root := repoRootForConfigGate(t)
	errWalk := filepath.WalkDir(root, func(path string, entry os.DirEntry, errEntry error) error {
		if errEntry != nil {
			return errEntry
		}
		if entry.IsDir() {
			if entry.Name() == ".git" || entry.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, errRead := os.ReadFile(path)
		if errRead != nil {
			return errRead
		}
		for i, line := range strings.Split(string(raw), "\n") {
			if !forbidden.MatchString(line) {
				continue
			}
			// Bỏ phần len(...) rồi hỏi lại: còn khớp nghĩa là đang in chính giá trị.
			stripped := allowed.ReplaceAllString(line, "LEN")
			if forbidden.MatchString(stripped) {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s:%d in cấu hình/khoá ra log — encryption_key giải mã được"+
					" MỌI key khách hàng, và log đi vào journal trên đĩa:\n\t%s",
					rel, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if errWalk != nil {
		t.Fatalf("quét mã nguồn: %v", errWalk)
	}
}

// repoRootForConfigGate leo lên tới thư mục có go.mod.
func repoRootForConfigGate(t *testing.T) string {
	t.Helper()
	dir, errWd := os.Getwd()
	if errWd != nil {
		t.Fatalf("cwd: %v", errWd)
	}
	for i := 0; i < 8; i++ {
		if _, errStat := os.Stat(filepath.Join(dir, "go.mod")); errStat == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("không tìm thấy go.mod")
	return ""
}
