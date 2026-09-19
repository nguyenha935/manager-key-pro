package pricing

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestTenChinhXacThangAliasTenDaCat là phép kiểm của luật mà ARCHITECTURE.md
// tuyên bố và mã không thực thi.
//
// Vòng alias của bản trước lặp qua TOÀN BỘ danh sách tên trước khi bảng giá
// được hỏi lần nào, nên một alias đặt ở tên ĐÃ CẮT HẬU TỐ thắng giá admin của
// tên ĐẦY ĐỦ. "Lời người vận hành nói thẳng về model A" biến thành "lời nói
// thẳng về model B mà họ không hề nhắc".
func TestTenChinhXacThangAliasTenDaCat(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	defer func() {
		if errClose := db.Close(); errClose != nil {
			t.Errorf("đóng cơ sở dữ liệu: %v", errClose)
		}
	}()

	// Giá admin đặt ở TÊN ĐẦY ĐỦ.
	if _, err = db.SQL().Exec(
		`INSERT INTO pricing (model, input_per_mtok, output_per_mtok, updated_at)
		 VALUES ('model-x-high', 9, 27, 1)`); err != nil {
		t.Fatalf("đặt giá admin: %v", err)
	}
	// Giá của model rẻ, và alias đặt ở TÊN ĐÃ CẮT.
	if _, err = db.SQL().Exec(
		`INSERT INTO pricing (model, input_per_mtok, output_per_mtok, updated_at)
		 VALUES ('cheap-model', 1, 2, 1)`); err != nil {
		t.Fatalf("đặt giá model rẻ: %v", err)
	}
	if _, err = db.SQL().Exec(
		`INSERT INTO pricing_alias (alias, target, updated_at) VALUES ('model-x', 'cheap-model', 1)`); err != nil {
		t.Fatalf("đặt alias: %v", err)
	}

	ra, errResolve := Resolve(db, "model-x-high")
	if errResolve != nil {
		t.Fatalf("giải giá: %v", errResolve)
	}
	if ra.Rate.InputPerMtok != 9 {
		t.Errorf("giá vào = %v, muốn 9: alias ở tên đã cắt đã thắng giá admin của tên đầy đủ (origin %q)",
			ra.Rate.InputPerMtok, ra.Origin)
	}

	// Và alias đặt ở CHÍNH tên đầy đủ thì vẫn phải thắng - đó là ý định thật
	// của người vận hành.
	if _, err = db.SQL().Exec(
		`INSERT INTO pricing_alias (alias, target, updated_at) VALUES ('model-x-high', 'cheap-model', 1)`); err != nil {
		t.Fatalf("đặt alias tên đầy đủ: %v", err)
	}
	ra2, errResolve2 := Resolve(db, "model-x-high")
	if errResolve2 != nil {
		t.Fatalf("giải giá lần hai: %v", errResolve2)
	}
	if ra2.Rate.InputPerMtok != 1 {
		t.Errorf("giá vào = %v, muốn 1: alias ở tên chính xác phải thắng (origin %q)",
			ra2.Rate.InputPerMtok, ra2.Origin)
	}
}
