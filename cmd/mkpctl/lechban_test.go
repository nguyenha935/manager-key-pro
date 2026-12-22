package main

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// đọcBậc đọc thẳng tệp, không qua store: chính store là thứ đang được kiểm.
func đọcBậc(t *testing.T, path string) (bậc, người int) {
	t.Helper()
	h, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	if err = h.QueryRow(`SELECT (SELECT version FROM schema_meta), (SELECT COUNT(*) FROM users)`).Scan(&bậc, &người); err != nil {
		t.Fatalf("đọc %s: %v", path, err)
	}
	return bậc, người
}

// mkpctl lệch bản với tệp dữ liệu thì dừng, nói rõ, và không đổi gì. Bản trước
// nâng bậc của tệp đang chạy, kể cả với --dry-run, và plugin không mở lại được.
func TestLechBanThiTuChoiVaKhongDungTep(t *testing.T) {
	t.Setenv("MKP_TEST_CU", strings.Repeat("11", 32))
	t.Setenv("MKP_TEST_MOI", strings.Repeat("22", 32))
	for _, bậc := range []int{store.SchemaVersion - 1, store.SchemaVersion + 1} {
		path := filepath.Join(t.TempDir(), "mkp.db")
		db, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.SQL().Exec(`UPDATE schema_meta SET version = ?`, bậc); err != nil {
			t.Fatal(err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
		for tên, chạy := range map[string]func() error{
			"rotate-secret --dry-run": func() error {
				return rotateSecret([]string{"--db", path, "--old-secret-env", "MKP_TEST_CU", "--new-secret-env", "MKP_TEST_MOI", "--dry-run"})
			},
			"create-user": func() error {
				return createUser([]string{"--db", path, "--username", "thu", "--password", "mat-khau-thu"})
			},
			"create-key": func() error {
				return createKey([]string{"--db", path, "--secret-env", "MKP_TEST_CU", "--user", "u1"})
			},
			"init-admin": func() error {
				return initAdmin([]string{"--db", path, "--username", "thu", "--password", "mat-khau-thu"})
			},
		} {
			errLệnh := chạy()
			if errLệnh == nil || !strings.Contains(errLệnh.Error(), fmt.Sprintf("phiên bản %d", bậc)) ||
				!strings.Contains(errLệnh.Error(), "Dựng lại mkpctl") {
				t.Errorf("bậc %d, %s: %v; muốn từ chối, nêu bậc của tệp và việc phải làm", bậc, tên, errLệnh)
			}
			if b, n := đọcBậc(t, path); b != bậc || n != 0 {
				t.Fatalf("bậc %d, %s: tệp bị đổi, nay bậc %d với %d tài khoản", bậc, tên, b, n)
			}
		}
	}
}

// Gõ sai đường dẫn thì không được dựng ra một tệp trống rồi báo tạo xong; chỉ
// init-admin dựng tệp mới.
func TestChiInitAdminTaoTepMoi(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mkp.db")
	err := createUser([]string{"--db", path, "--username", "thu", "--password", "mat-khau-thu"})
	if err == nil || !strings.Contains(err.Error(), "không có tệp dữ liệu") {
		t.Errorf("create-user trên tệp không có: %v", err)
	}
	if _, errStat := os.Stat(path); errStat == nil {
		t.Fatal("create-user tự dựng tệp mới")
	}
	if err = initAdmin([]string{"--db", path, "--username", "quan-tri", "--password", "mat-khau-thu"}); err != nil {
		t.Fatalf("init-admin trên tệp mới: %v", err)
	}
	if err = createUser([]string{"--db", path, "--username", "thu", "--password", "mat-khau-thu"}); err != nil {
		t.Fatalf("create-user sau init-admin: %v", err)
	}
	if b, n := đọcBậc(t, path); b != store.SchemaVersion || n != 2 {
		t.Errorf("bậc %d, %d tài khoản; muốn bậc %d với 2", b, n, store.SchemaVersion)
	}
}
