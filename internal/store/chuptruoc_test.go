package store

import (
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func bậcCủa(t *testing.T, path string) (bậc, khách int) {
	t.Helper()
	h, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = h.Close() }()
	if err = h.QueryRow(`SELECT (SELECT version FROM schema_meta), (SELECT COUNT(*) FROM settings WHERE key = 'thu')`).Scan(&bậc, &khách); err != nil {
		t.Fatalf("đọc %s: %v", path, err)
	}
	return bậc, khách
}

// TestChupDuLieuTruocKhiNangBac: nâng lược đồ là một chiều, nên phải có một bản
// chụp để người vận hành lùi về bản plugin cũ được.
func TestChupDuLieuTruocKhiNangBac(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mkp.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	const cũ = SchemaVersion - 1
	if _, err = db.SQL().Exec(`INSERT INTO settings (key, value) VALUES ('thu', '1')`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	chụp := path + ".truoc-v" + strconv.Itoa(cũ)

	// Mở lại ở đúng bậc thì không chụp gì.
	if db, err = Open(path); err != nil {
		t.Fatal(err)
	}
	if có, _ := filepath.Glob(path + ".truoc-*"); len(có) != 0 {
		t.Errorf("không nâng bậc mà vẫn chụp: %v", có)
	}
	if _, err = db.SQL().Exec(`UPDATE schema_meta SET version = ?`, cũ); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	if db, err = Open(path); err != nil {
		t.Fatalf("nâng bậc: %v", err)
	}
	_ = db.Close()
	if bậc, khách := bậcCủa(t, chụp); bậc != cũ || khách != 1 {
		t.Errorf("bản chụp ở bậc %d, %d hàng thử; muốn bậc %d với dữ liệu nguyên vẹn", bậc, khách, cũ)
	}
	if bậc, _ := bậcCủa(t, path); bậc != SchemaVersion {
		t.Errorf("tệp đang dùng ở bậc %d sau khi nâng", bậc)
	}
	if có, _ := filepath.Glob(path + ".truoc-*"); len(có) != 1 {
		t.Errorf("muốn đúng một bản chụp, có %v", có)
	}

	// Lùi về bản cũ bằng cách CHÉP bản chụp, chạy tiếp một thời gian rồi nâng lại.
	// Bản chụp mới phải mang dữ liệu mới, và bản đầu vẫn còn.
	h, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, câu := range []string{`UPDATE schema_meta SET version = ` + strconv.Itoa(cũ), `DELETE FROM settings WHERE key = 'thu'`} {
		if _, err = h.Exec(câu); err != nil {
			t.Fatal(err)
		}
	}
	_ = h.Close()
	// Mảnh của một lần chụp đứt không được chặn lần chụp này.
	if err = os.WriteFile(chụp+".tmp", []byte("dở"), 0o600); err != nil {
		t.Fatal(err)
	}
	if db, err = Open(path); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	if bậc, khách := bậcCủa(t, chụp); bậc != cũ || khách != 0 {
		t.Errorf("bản chụp mới ở bậc %d, %d hàng thử; muốn dữ liệu của lần nâng này", bậc, khách)
	}
	if bậc, khách := bậcCủa(t, chụp+".cu"); bậc != cũ || khách != 1 {
		t.Errorf("bản chụp trước ở bậc %d, %d hàng thử; muốn còn nguyên", bậc, khách)
	}
	if có, _ := filepath.Glob(path + ".truoc-*"); len(có) != 2 {
		t.Errorf("muốn đúng hai bản chụp, có %v", có)
	}
}

// TestChupDonManhCuTruocKhiHoiCho: mảnh của lần chụp đứt cỡ bằng cả cơ sở dữ liệu, nên
// chính nó có thể là thứ làm ổ hết chỗ. Hỏi chỗ trống trước khi dọn thì mọi lần nâng sau
// đều không có bản chụp.
func TestChupDonManhCuTruocKhiHoiCho(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	// Tệp thưa 15 TiB: không chiếm chỗ, nhưng ổ nào cũng báo không đủ cho nó.
	lớn := filepath.Join(t.TempDir(), "lon.db")
	if err = os.WriteFile(lớn, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err = os.Truncate(lớn, 15<<40); err != nil {
		t.Skipf("ổ này không giữ được tệp thưa: %v", err)
	}
	đích := lớn + ".truoc-v1"
	if err = os.WriteFile(đích+".tmp", []byte("dở"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = db.chụp(lớn, đích); err == nil {
		t.Fatal("ổ không đủ chỗ mà vẫn chụp")
	}
	if có, _ := filepath.Glob(đích + "*"); len(có) != 0 {
		t.Errorf("mảnh cũ còn chiếm chỗ: %v", có)
	}
}
