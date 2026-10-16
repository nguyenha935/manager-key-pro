package catalog

import (
	"database/sql"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestNguonRiengSongQuaLuotQuet canh luật mới của markGone: credential plugin
// tự giữ thì không nguồn nào của CPA thấy, và một lượt quét trót lọt không được
// đặt nó 'gone'. Gỡ bit riêng thì nó mới thành 'gone', và hàng vẫn ở lại.
func TestNguonRiengSongQuaLuotQuet(t *testing.T) {
	db := openTestDB(t)
	if err := UpsertOwn(db, OwnAccount{ID: "mkp-embed:x", Provider: "mkp-embed", Kind: "mkp-embed", Label: "Jina …ab12"}); err != nil {
		t.Fatal(err)
	}
	quét := func() {
		t.Helper()
		start := store.Now() + 1
		if err := db.Tx(func(tx *sql.Tx) error {
			_, err := markGone(tx, map[string]int64{"claude:apikey:khac": SourceConfig}, start)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	trạngThái := func() (string, int64) {
		var st string
		var src int64
		if err := db.SQL().QueryRow(`SELECT status, sources FROM upstream_accounts WHERE id = 'mkp-embed:x'`).
			Scan(&st, &src); err != nil {
			t.Fatal(err)
		}
		return st, src
	}
	quét()
	if st, src := trạngThái(); st != "active" || src != SourceOwn {
		t.Fatalf("sau lượt quét: %s %d, muốn active %d", st, src, SourceOwn)
	}
	if err := RemoveOwn(db, "mkp-embed:x"); err != nil {
		t.Fatal(err)
	}
	if st, src := trạngThái(); st != StatusGone || src != 0 {
		t.Errorf("sau khi gỡ: %s %d, muốn gone 0", st, src)
	}
	// Thêm lại thì sống lại.
	if err := UpsertOwn(db, OwnAccount{ID: "mkp-embed:x", Provider: "mkp-embed", Kind: "mkp-embed", Label: "Jina"}); err != nil {
		t.Fatal(err)
	}
	if st, _ := trạngThái(); st != "active" {
		t.Errorf("thêm lại: %s", st)
	}
}
