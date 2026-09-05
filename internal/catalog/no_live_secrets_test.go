package catalog

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestNoLiveSecretsInSource quét mã nguồn tìm chuỗi CÓ HÌNH DẠNG api-key thật.
//
// Vì sao cần: `internal/catalog/tail_test.go` từng chứa đúng api-key thật của
// một credential đang chạy. Repo là public — đẩy lên một lần là key công khai
// vĩnh viễn, và phải thu hồi key ở phía nhà cung cấp. Không có test nào bắt được
// việc đó, nên nó nằm im qua 15 vòng sửa cho tới lúc rà trước khi phát hành.
//
// Test này KHÔNG so với danh sách key thật (làm vậy là lại nhúng key vào repo).
// Nó chặn theo HÌNH DẠNG: key thật của các nhà cung cấp là chuỗi hex/base62 dài
// và ngẫu nhiên, còn key giả trong test phải đọc ra là giả — lặp ký tự, có chữ
// "test"/"fake"/"example", hoặc toàn một ký tự.
func TestNoLiveSecretsInSource(t *testing.T) {
	root := repoRoot(t)

	// Dạng chuỗi đáng ngờ: sk-... dài ≥ 32, khoá Google AIza..., token GitHub.
	suspicious := []*regexp.Regexp{
		regexp.MustCompile(`sk-[A-Za-z0-9]{32,}`),
		regexp.MustCompile(`sk-ant-[A-Za-z0-9_\-]{20,}`),
		regexp.MustCompile(`AIza[0-9A-Za-z_\-]{35}`),
		regexp.MustCompile(`ghp_[A-Za-z0-9]{36}`),
		regexp.MustCompile(`github_pat_[A-Za-z0-9_]{50,}`),
	}

	// Dấu hiệu ĐÂY LÀ KEY GIẢ — có một trong các dấu hiệu này thì bỏ qua.
	fakeMarkers := []string{"test", "fake", "example", "dummy", "placeholder", "xxxx"}

	skipDirs := map[string]bool{
		".git": true, "node_modules": true, "vendor": true, "dist": true,
	}
	exts := map[string]bool{
		".go": true, ".yaml": true, ".yml": true, ".md": true,
		".js": true, ".html": true, ".sh": true, ".json": true,
	}

	var findings []string
	errWalk := filepath.Walk(root, func(path string, info os.FileInfo, errIn error) error {
		if errIn != nil {
			return nil // không đọc được thì bỏ qua, không làm test đỏ oan
		}
		if info.IsDir() {
			if skipDirs[info.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !exts[strings.ToLower(filepath.Ext(path))] {
			return nil
		}
		if info.Size() > 4<<20 {
			return nil
		}
		raw, errRead := os.ReadFile(path)
		if errRead != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		// Chính file test này chứa các mẫu regex nên bỏ qua bản thân nó.
		if strings.HasSuffix(rel, "no_live_secrets_test.go") {
			return nil
		}
		for _, re := range suspicious {
			for _, hit := range re.FindAllString(string(raw), -1) {
				if looksFake(hit, fakeMarkers) {
					continue
				}
				findings = append(findings,
					rel+": chuỗi dài "+itoaLen(hit)+" ký tự bắt đầu bằng "+hit[:min(7, len(hit))])
			}
		}
		return nil
	})
	if errWalk != nil {
		t.Fatalf("quét cây nguồn: %v", errWalk)
	}

	if len(findings) > 0 {
		t.Errorf("có %d chuỗi mang hình dạng secret thật trong mã nguồn — repo là "+
			"public, không được đẩy lên:\n  %s",
			len(findings), strings.Join(findings, "\n  "))
	}
}

// looksFake nhận ra một chuỗi được đặt để làm ví dụ, không phải secret thật.
func looksFake(s string, markers []string) bool {
	low := strings.ToLower(s)
	for _, m := range markers {
		if strings.Contains(low, m) {
			return true
		}
	}
	// Lặp một ký tự nhiều lần liên tiếp: 'aaaaaa…', '000000…'.
	run, prev := 1, rune(0)
	for _, r := range s {
		if r == prev {
			run++
			if run >= 6 {
				return true
			}
		} else {
			run, prev = 1, r
		}
	}
	return false
}

// repoRoot đi ngược lên tới thư mục có go.mod.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, errWd := os.Getwd()
	if errWd != nil {
		t.Fatalf("getwd: %v", errWd)
	}
	for i := 0; i < 8; i++ {
		if _, errStat := os.Stat(filepath.Join(dir, "go.mod")); errStat == nil {
			return dir
		}
		dir = filepath.Dir(dir)
	}
	t.Fatal("không tìm được gốc repo (go.mod)")
	return ""
}

func itoaLen(s string) string {
	n := len(s)
	if n == 0 {
		return "0"
	}
	out := ""
	for n > 0 {
		out = string(rune('0'+n%10)) + out
		n /= 10
	}
	return out
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
