package store

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// TestTepDuLieuMoiChiChuDocDuoc: tệp mang băm mật khẩu, phiên đăng nhập và bản
// mã của mọi key, nên user khác trên máy không được đọc, kể cả tệp -wal.
func TestTepDuLieuMoiChiChuDocDuoc(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows không dùng bit quyền kiểu Unix")
	}
	path := filepath.Join(t.TempDir(), "mkp.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("mở tệp mới: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.SQL().Exec(`INSERT INTO settings (key, value) VALUES ('thu', '1')`); err != nil {
		t.Fatalf("ghi thử: %v", err)
	}
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		info, errStat := os.Stat(p)
		if errStat != nil {
			t.Fatalf("xem %s: %v", filepath.Base(p), errStat)
		}
		if quyen := info.Mode().Perm(); quyen != 0o600 {
			t.Errorf("%s mang quyền %o, muốn 600", filepath.Base(p), quyen)
		}
	}
}

// TestTepDuLieuDaCoGiuNguyenQuyen: người vận hành có thể đã mở tệp cho một công
// cụ khác, plugin không tự đổi quyết định ấy.
func TestTepDuLieuDaCoGiuNguyenQuyen(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows không dùng bit quyền kiểu Unix")
	}
	path := filepath.Join(t.TempDir(), "mkp.db")
	if err := os.WriteFile(path, nil, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	db, err := Open(path)
	if err != nil {
		t.Fatalf("mở tệp có sẵn: %v", err)
	}
	defer func() { _ = db.Close() }()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if quyen := info.Mode().Perm(); quyen != 0o640 {
		t.Errorf("quyền đổi thành %o, muốn giữ 640", quyen)
	}
}
