package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// dấuVết là thứ một lần mở KHÔNG được đổi trên tệp nó từ chối: bậc, và định
// nghĩa của mọi bảng, chỉ mục, khung nhìn.
func dấuVết(t *testing.T, path string) (bậc int, lượcĐồ string) {
	t.Helper()
	h, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	if err = h.QueryRow(`SELECT (SELECT version FROM schema_meta),
		(SELECT group_concat(sql, char(10)) FROM (SELECT sql FROM sqlite_master ORDER BY name))`).Scan(&bậc, &lượcĐồ); err != nil {
		t.Fatalf("đọc %s: %v", path, err)
	}
	return bậc, lượcĐồ
}

// tệpBậc dựng một tệp dữ liệu mang bậc cho trước và một khung nhìn mà lược đồ
// của mã này không có: khung nhìn ấy đổi là lược đồ đã bị áp.
func tệpBậc(t *testing.T, bậc int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mkp.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, câu := range []string{
		`DROP VIEW request_view`,
		`CREATE VIEW request_view AS SELECT request_id FROM requests`,
	} {
		if _, err = db.SQL().Exec(câu); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.SQL().Exec(`UPDATE schema_meta SET version = ?`, bậc); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// Một công cụ dựng từ bản cũ chạy trên tệp của bản mới phải dừng TRƯỚC khi ghi:
// bản trước áp lược đồ của nó rồi mới so bậc, nên plugin đang chạy còn lại với
// khung nhìn của bản cũ.
func TestTepBacCaoHonBiTuChoiMaKhongBiDung(t *testing.T) {
	path := tệpBậc(t, SchemaVersion+1)
	bậc, lượcĐồ := dấuVết(t, path)
	if _, err := Open(path); !errors.Is(err, ErrSchemaMismatch) {
		t.Fatalf("Open = %v, muốn ErrSchemaMismatch", err)
	}
	if b, l := dấuVết(t, path); b != bậc || l != lượcĐồ {
		t.Errorf("tệp bị từ chối mà vẫn đổi: bậc %d -> %d, lược đồ đổi = %v", bậc, b, l != lượcĐồ)
	}
}

// OpenExisting dành cho công cụ dòng lệnh: chỉ nhận đúng bậc, và không áp lược
// đồ của nó lên tệp plugin đang dùng, kể cả khi trùng bậc.
func TestMoTepDangDungKhongApLuocDo(t *testing.T) {
	for _, bậc := range []int{SchemaVersion - 1, SchemaVersion, SchemaVersion + 1} {
		path := tệpBậc(t, bậc)
		_, lượcĐồ := dấuVết(t, path)
		db, err := OpenExisting(path)
		if bậc == SchemaVersion {
			if err != nil {
				t.Fatalf("đúng bậc mà bị từ chối: %v", err)
			}
			if err = db.Close(); err != nil {
				t.Fatal(err)
			}
		} else if !errors.Is(err, ErrSchemaMismatch) {
			t.Fatalf("bậc %d: %v, muốn ErrSchemaMismatch", bậc, err)
		}
		if b, l := dấuVết(t, path); b != bậc || l != lượcĐồ {
			t.Errorf("bậc %d: tệp bị đổi (nay bậc %d, lược đồ đổi = %v)", bậc, b, l != lượcĐồ)
		}
		if có, _ := filepath.Glob(path + ".truoc-*"); len(có) != 0 {
			t.Errorf("bậc %d: để lại bản chụp %v", bậc, có)
		}
	}
	vắng := filepath.Join(t.TempDir(), "khong-co.db")
	if _, err := OpenExisting(vắng); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("tệp không có: %v, muốn os.ErrNotExist", err)
	}
	if _, err := os.Stat(vắng); err == nil {
		t.Error("OpenExisting tự tạo tệp")
	}
	rỗng := filepath.Join(t.TempDir(), "rong.db")
	if err := os.WriteFile(rỗng, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenExisting(rỗng); err == nil {
		t.Error("tệp không phải của Manager Key Pro mà vẫn mở")
	}
}

// Mở thêm một tay cầm không được làm lượt đọc đang chạy mất khung nhìn. Bản
// trước xoá rồi dựng lại khung nhìn ở hai lệnh rời, và lượt đọc rơi vào giữa
// nhận "no such table: request_view".
func TestMoLaiKhongLamMatKhungNhin(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mkp.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	xong := make(chan error, 1)
	go func() {
		for range 40 {
			d, errMở := Open(path)
			if errMở != nil {
				xong <- errMở
				return
			}
			_ = d.Close()
		}
		xong <- nil
	}()
	lượt, hỏng := 0, 0
	var cuối error
	for {
		select {
		case errMở := <-xong:
			if errMở != nil {
				t.Fatalf("mở lại: %v", errMở)
			}
			if hỏng > 0 {
				t.Errorf("%d trên %d lượt đọc hỏng: %v", hỏng, lượt, cuối)
			}
			return
		default:
			var n int
			lượt++
			if errĐọc := db.SQL().QueryRow(`SELECT COUNT(*) FROM request_view`).Scan(&n); errĐọc != nil {
				hỏng++
				cuối = errĐọc
			}
		}
	}
}
