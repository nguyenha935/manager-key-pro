package pricing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// putAdminHoldOnly khai một hàng admin CHỈ mang hệ số hold, ba ô giá để trống.
func putAdminHoldOnly(t *testing.T, db *store.DB, model string, hold float64) {
	t.Helper()
	if _, err := db.SQL().Exec(`
		INSERT INTO pricing (model, hold_multiplier, origin, updated_at)
		VALUES (?, ?, 'admin', ?)`, model, hold, store.Now()); err != nil {
		t.Fatalf("khai hàng chỉ hệ số: %v", err)
	}
}

// TestHangAdminChiCoHeSoThiLayGiaNen là phép kiểm chính của đợt hệ số hold.
//
// Trước đợt này người vận hành muốn đổi riêng hệ số hold của một model thì buộc
// phải điền lại cả đơn giá, và để trống là lặng lẽ biến model thành miễn phí.
func TestHangAdminChiCoHeSoThiLayGiaNen(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "models.dev", "m-hold", 5.0, 25.0, usdPtr(0.5), usdPtr(6.25), true)
	putAdminHoldOnly(t, db, "m-hold", 3.0)

	got, err := Resolve(db, "m-hold")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	if got.InputPerMtok != usdToMicro(5.0) {
		t.Fatalf("giá vào = %v, muốn 5000000 của bảng giá nền", got.InputPerMtok)
	}
	if got.OutputPerMtok != usdToMicro(25.0) {
		t.Fatalf("giá ra = %v, muốn 25000000 của bảng giá nền", got.OutputPerMtok)
	}
	if got.HoldMultiplier != 3.0 {
		t.Fatalf("hệ số hold = %v, muốn 3.0 của người vận hành", got.HoldMultiplier)
	}
	if got.Origin != "admin+base:models.dev" {
		t.Fatalf("xuất xứ = %q, phải nói rõ là gộp hai tầng", got.Origin)
	}
}

// TestHangAdminChiCoHeSoKhongBienModelThanhMienPhi là vế nguy hiểm nhất: một
// hàng chỉ có hệ số KHÔNG được làm giá về 0.
func TestHangAdminChiCoHeSoKhongBienModelThanhMienPhi(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "models.dev", "m-khong-mien", 2.0, 8.0, nil, nil, true)
	putAdminHoldOnly(t, db, "m-khong-mien", 1.5)

	got, err := Resolve(db, "m-khong-mien")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	if got.InputPerMtok == 0 || got.OutputPerMtok == 0 {
		t.Fatalf("model thành miễn phí: vào %v, ra %v", got.InputPerMtok, got.OutputPerMtok)
	}
	if got.Rate.Free {
		t.Fatal("hàng chỉ có hệ số làm model thành miễn phí")
	}
}

// TestHangAdminDuGiaVanThangHoanToan: gộp hai tầng không được làm mất quyền
// quyết định của người vận hành khi họ đã đặt đủ giá.
func TestHangAdminDuGiaVanThangHoanToan(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "models.dev", "m-du", 5.0, 25.0, nil, nil, true)
	if _, err := db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
			hold_multiplier, origin, updated_at)
		VALUES ('m-du', 1000000, 2000000, 2000000, 2.0, 'admin', ?)`, store.Now()); err != nil {
		t.Fatalf("khai hàng admin đủ giá: %v", err)
	}

	got, err := Resolve(db, "m-du")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	// Bảng giá admin lưu micro-đô, khác pricing_base lưu đô.
	if got.InputPerMtok != 1_000_000 {
		t.Fatalf("giá vào = %v, muốn 1000000 của người vận hành", got.InputPerMtok)
	}
	if got.Origin != "admin" {
		t.Fatalf("xuất xứ = %q, muốn admin", got.Origin)
	}
}

// TestHangAdminChiCoOCacheThiChiODoDuocGhiDe: phép gộp theo Ô, không theo hàng.
func TestHangAdminChiCoOCacheThiChiODoDuocGhiDe(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "models.dev", "m-o", 5.0, 25.0, usdPtr(0.5), usdPtr(6.25), true)
	if _, err := db.SQL().Exec(`
		INSERT INTO pricing (model, cache_read_per_mtok, hold_multiplier, origin, updated_at)
		VALUES ('m-o', 0, 1.5, 'admin', ?)`, store.Now()); err != nil {
		t.Fatalf("khai hàng admin chỉ có ô đọc cache: %v", err)
	}

	got, err := Resolve(db, "m-o")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	// Số 0 người vận hành CỐ Ý đặt: đọc cache miễn phí.
	if got.CacheReadPerMtok != 0 {
		t.Fatalf("giá đọc cache = %v, muốn 0 theo ý người vận hành", got.CacheReadPerMtok)
	}
	// Ô họ không đặt vẫn của bảng giá nền.
	if got.CacheWritePerMtok != usdToMicro(6.25) {
		t.Fatalf("giá ghi cache = %v, muốn 6250000 của bảng giá nền", got.CacheWritePerMtok)
	}
	if got.InputPerMtok != usdToMicro(5.0) {
		t.Fatalf("giá vào = %v, muốn của bảng giá nền", got.InputPerMtok)
	}
}
