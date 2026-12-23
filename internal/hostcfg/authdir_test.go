package hostcfg

import (
	"os"
	"path/filepath"
	"testing"
)

// TestAuthDirTheoDungQuyTacCuaCPA: đọc đúng thư mục máy chủ dùng, ở cả hai khuôn tệp và ba
// chế độ lưu trữ, và không bao giờ đoán sang thư mục của một CPA khác nằm cạnh.
func TestAuthDirTheoDungQuyTacCuaCPA(t *testing.T) {
	nhà := t.TempDir()
	t.Setenv("HOME", nhà)
	t.Setenv("USERPROFILE", nhà)
	gốc := t.TempDir()
	khác := filepath.Join(gốc, "noi", "khac")
	ghi := func(tên, nội string) string {
		t.Helper()
		đường := filepath.Join(gốc, filepath.FromSlash(tên))
		if err := os.MkdirAll(filepath.Dir(đường), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(đường, []byte(nội), 0o600); err != nil {
			t.Fatal(err)
		}
		return đường
	}
	for tên, ca := range map[string]struct{ tệp, nội, muốn string }{
		"khuôn mới":             {"a/config.yaml", "oauth:\n  auth-dir: '" + khác + "'\n", khác},
		"khuôn cũ":              {"b/config.yaml", "auth-dir: '" + khác + "'\n", khác},
		"khuôn mới thắng":       {"c/config.yaml", "auth-dir: /cu\noauth:\n  auth-dir: '" + khác + "'\n", khác},
		"dấu ngã":               {"d/config.yaml", "oauth:\n  auth-dir: '~/tai-khoan'\n", filepath.Join(nhà, "tai-khoan")},
		"không khai":            {"e/config.yaml", "port: 1\n", filepath.Join(nhà, ".cli-proxy-api")},
		"khai rỗng":             {"f/config.yaml", "oauth:\n  auth-dir: ''\n", filepath.Join(nhà, ".cli-proxy-api")},
		"kho Postgres":          {"pgstore/config/config.yaml", "auth-dir: /bo-qua\n", filepath.Join(gốc, "pgstore", "auths")},
		"thư mục config thường": {"g/config/config.yaml", "auth-dir: '" + khác + "'\n", khác},
	} {
		ra, err := AuthDir(ghi(ca.tệp, ca.nội))
		if err != nil || ra != ca.muốn {
			t.Errorf("%s: %q, muốn %q, lỗi %v", tên, ra, ca.muốn, err)
		}
	}
	if _, err := AuthDir(filepath.Join(gốc, "khong-co.yaml")); err == nil {
		t.Error("tệp không có mà không báo lỗi: phép dọn danh mục sẽ chạy trên một tập thiếu")
	}
}
