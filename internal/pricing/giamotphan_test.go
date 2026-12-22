package pricing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Bộ kiểm này canh một luật: ô người vận hành đã gõ thì thắng, ô để trống thì
// theo đúng nơi vốn cấp giá cho model ấy, dù nơi đó là hàng đã đồng bộ, tên đã
// cắt hậu tố hay đích của một tên gọi khác.

// oAdmin ghi một hàng admin chỉ mang các ô có trong map; ô khác để NULL.
func oAdmin(t *testing.T, db *store.DB, model string, cells map[string]float64) {
	t.Helper()
	if _, err := db.SQL().Exec(
		`INSERT INTO pricing (model, origin, updated_at) VALUES (?, 'admin', ?)
		 ON CONFLICT(model) DO NOTHING`, model, store.Now()); err != nil {
		t.Fatalf("ghi hàng admin %s: %v", model, err)
	}
	for col, v := range cells {
		if _, err := db.SQL().Exec(`UPDATE pricing SET `+col+` = ? WHERE model = ?`, v, model); err != nil {
			t.Fatalf("ghi ô %s của %s: %v", col, model, err)
		}
	}
}

func giaiGia(t *testing.T, db *store.DB, model string) Resolved {
	t.Helper()
	got, err := Resolve(db, model)
	if err != nil {
		t.Fatalf("giải giá %s: %v", model, err)
	}
	return got
}

// TestGoMotChieuThiChieuAyDuocThu: gõ riêng giá vào hay giá ra trên model đã có
// giá nguồn. Bản trước nhận hàng ấy rồi vẫn thu giá nguồn.
func TestGoMotChieuThiChieuAyDuocThu(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "models.dev", "m-vao", 5, 25, nil, usdPtr(6.25), true)
	putBaseCache(t, db, "models.dev", "m-ra", 5, 25, usdPtr(0.5), nil, true)
	oAdmin(t, db, "m-vao", map[string]float64{"input_per_mtok": 8_000_000})
	oAdmin(t, db, "m-ra", map[string]float64{"output_per_mtok": 40_000_000})

	vao := giaiGia(t, db, "m-vao")
	if vao.InputPerMtok != 8_000_000 || vao.OutputPerMtok != 25_000_000 {
		t.Fatalf("gõ giá vào 8: thu vào %v ra %v, muốn 8000000 và 25000000", vao.InputPerMtok, vao.OutputPerMtok)
	}
	// Ô đọc cache nguồn không nêu nên hệ suy từ giá vào: giá vào đổi thì nó đổi
	// theo. Ô ghi cache nguồn có nêu thì giữ nguyên số của nguồn.
	if vao.CacheReadPerMtok != 1_000_000 || vao.CacheReadFrom != cacheFromRatio {
		t.Fatalf("đọc cache = %v (%q), muốn 1000000 suy từ giá vào vừa gõ", vao.CacheReadPerMtok, vao.CacheReadFrom)
	}
	if vao.CacheWritePerMtok != 6_250_000 {
		t.Fatalf("ghi cache = %v, muốn 6250000 của nguồn", vao.CacheWritePerMtok)
	}
	if vao.Origin != "admin+base:models.dev" {
		t.Fatalf("xuất xứ = %q, phải nói rõ hai nơi góp giá", vao.Origin)
	}

	ra := giaiGia(t, db, "m-ra")
	if ra.InputPerMtok != 5_000_000 || ra.OutputPerMtok != 40_000_000 || ra.ReasoningPerMtok != 40_000_000 {
		t.Fatalf("gõ giá ra 40: vào %v ra %v suy luận %v", ra.InputPerMtok, ra.OutputPerMtok, ra.ReasoningPerMtok)
	}
}

// TestOTrenTenCoHauToGopVoiGiaCuaTenDaCat: hàng admin nằm ở tên đầy đủ, giá nằm
// ở tên đã cắt hậu tố. Bản trước bỏ rơi hàng admin.
func TestOTrenTenCoHauToGopVoiGiaCuaTenDaCat(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "models.dev", "claude-opus-5", 5, 25, usdPtr(0.5), usdPtr(6.25), true)
	oAdmin(t, db, "claude-opus-5-thinking", map[string]float64{
		"hold_multiplier": 3, "cache_read_per_mtok": 100_000})

	got := giaiGia(t, db, "claude-opus-5-thinking")
	if got.HoldMultiplier != 3 || got.CacheReadPerMtok != 100_000 {
		t.Fatalf("hold %v, đọc cache %v, muốn 3 và 100000 người vận hành đã gõ", got.HoldMultiplier, got.CacheReadPerMtok)
	}
	if got.InputPerMtok != 5_000_000 || got.CacheWritePerMtok != 6_250_000 || got.Matched != "claude-opus-5" {
		t.Fatalf("ô để trống không theo tên đã cắt: %+v", got)
	}
	// Tên gốc không mang gì của hàng admin ấy.
	if goc := giaiGia(t, db, "claude-opus-5"); goc.HoldMultiplier != DefaultHoldMultiplier || goc.CacheReadPerMtok != 500_000 {
		t.Fatalf("ô của tên có hậu tố lan sang tên gốc: %+v", goc)
	}
}

// TestHaiHangMotPhanTenGanHonThang: cả tên đầy đủ lẫn tên đã cắt đều có hàng
// admin một phần. Mỗi ô lấy của tên gần nhất có gõ ô ấy.
func TestHaiHangMotPhanTenGanHonThang(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "models.dev", "m", 5, 25, usdPtr(0.5), nil, true)
	oAdmin(t, db, "m", map[string]float64{"cache_read_per_mtok": 200_000, "hold_multiplier": 2})
	oAdmin(t, db, "m-high", map[string]float64{"hold_multiplier": 4})

	got := giaiGia(t, db, "m-high")
	if got.HoldMultiplier != 4 || got.CacheReadPerMtok != 200_000 {
		t.Fatalf("hold %v đọc cache %v, muốn 4 của m-high và 200000 của m", got.HoldMultiplier, got.CacheReadPerMtok)
	}
}

// TestGiaDuCuaTenCoHauToMuonOCacheCuaTenDaCat: giá đủ hai chiều cũng theo luật
// ấy cho hai ô cache để trống.
func TestGiaDuCuaTenCoHauToMuonOCacheCuaTenDaCat(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "models.dev", "m", 5, 25, usdPtr(0.3), usdPtr(0), true)
	oAdmin(t, db, "m-high", map[string]float64{"input_per_mtok": 8_000_000, "output_per_mtok": 40_000_000})

	got := giaiGia(t, db, "m-high")
	if got.InputPerMtok != 8_000_000 || got.CacheReadPerMtok != 300_000 || got.CacheWritePerMtok != 8_000_000 {
		t.Fatalf("vào %v đọc %v ghi %v, muốn 8000000, 300000 và 8000000 (không phí riêng thì theo giá vào vừa đặt)",
			got.InputPerMtok, got.CacheReadPerMtok, got.CacheWritePerMtok)
	}
	if got.Origin != "admin" {
		t.Fatalf("xuất xứ = %q, muốn admin", got.Origin)
	}
}

// TestOTrenTenGoiKhacGopVoiGiaDich: hàng admin một phần của một tên đi qua tên
// gọi khác. Bản trước hỏi tên gọi khác trước nên hàng admin không bao giờ được đọc.
func TestOTrenTenGoiKhacGopVoiGiaDich(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "models.dev", "dich", 5, 30, nil, nil, true)
	if err := SetAlias(db, "combo/nhanh", "dich", ""); err != nil {
		t.Fatal(err)
	}
	oAdmin(t, db, "combo/nhanh", map[string]float64{"hold_multiplier": 7, "input_per_mtok": 8_000_000})

	got := giaiGia(t, db, "combo/nhanh")
	if got.HoldMultiplier != 7 || got.InputPerMtok != 8_000_000 || got.OutputPerMtok != 30_000_000 {
		t.Fatalf("hold %v vào %v ra %v, muốn 7, 8000000 và 30000000", got.HoldMultiplier, got.InputPerMtok, got.OutputPerMtok)
	}
	if got.CacheReadPerMtok != 1_000_000 {
		t.Fatalf("đọc cache = %v, muốn 1000000 suy từ giá vào vừa gõ", got.CacheReadPerMtok)
	}
	if got.Origin != "admin+alias:dich" {
		t.Fatalf("xuất xứ = %q, muốn admin+alias:dich", got.Origin)
	}
	if goc := giaiGia(t, db, "dich"); goc.HoldMultiplier != DefaultHoldMultiplier || goc.InputPerMtok != 5_000_000 {
		t.Fatalf("ô của tên gọi khác lan sang model đích: %+v", goc)
	}
}

// TestDongBoKeTiepGiuHangMotPhan đi qua ba lượt quét: tự map giữ nguyên khi có
// hàng admin một phần; nguồn niêm yết chính tên ấy thì hàng admin gộp với giá
// mới; nguồn thôi niêm yết thì tự map lại và các ô đã gõ vẫn còn.
func TestDongBoKeTiepGiuHangMotPhan(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "qwen-image", 1, 2)
	putHostModel(t, db, "qwen-image-3.0-pro")
	if _, err := SweepAutoAlias(db); err != nil {
		t.Fatal(err)
	}
	oAdmin(t, db, "qwen-image-3.0-pro", map[string]float64{"hold_multiplier": 7, "input_per_mtok": 3_000_000})

	soi := func(buoc, origin string, out float64) {
		t.Helper()
		if _, err := SweepAutoAlias(db); err != nil {
			t.Fatalf("%s: quét: %v", buoc, err)
		}
		got := giaiGia(t, db, "qwen-image-3.0-pro")
		if got.HoldMultiplier != 7 || got.InputPerMtok != 3_000_000 || got.OutputPerMtok != out || got.Origin != origin {
			t.Fatalf("%s: hold %v vào %v ra %v xuất xứ %q, muốn 7, 3000000, %v và %q",
				buoc, got.HoldMultiplier, got.InputPerMtok, got.OutputPerMtok, got.Origin, out, origin)
		}
	}
	soi("còn tự map", "admin+alias:qwen-image", 2_000_000)
	putBase(t, db, "models.dev", "qwen-image-3.0-pro", 9, 36)
	soi("nguồn niêm yết", "admin+base:models.dev", 36_000_000)
	if _, err := db.SQL().Exec(`DELETE FROM pricing_base WHERE model = 'qwen-image-3.0-pro'`); err != nil {
		t.Fatal(err)
	}
	soi("nguồn thôi niêm yết", "admin+alias:qwen-image", 2_000_000)
}

// TestHangMotPhanKhongLamUngVien: hàng admin chưa thành giá không được làm đích
// tự map. Bản trước nhận nó, nên lượt quét trỏ model về một đích không có giá.
func TestHangMotPhanKhongLamUngVien(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "qwen-image", 1, 2)
	oAdmin(t, db, "qwen-image-3.0", map[string]float64{"hold_multiplier": 2})
	putHostModel(t, db, "qwen-image-3.0-pro")

	if _, err := SweepAutoAlias(db); err != nil {
		t.Fatal(err)
	}
	if target, _, _ := aliasOf(t, db, "qwen-image-3.0-pro"); target != "qwen-image" {
		t.Fatalf("đích tự map = %q, muốn qwen-image là model có giá thật", target)
	}
}

// TestNuaGiaKhongNoiCapVanLaChuaCoGia: gõ một chiều mà không nơi nào cấp chiều
// kia thì chưa thành giá. Model một chiều thì đủ.
func TestNuaGiaKhongNoiCapVanLaChuaCoGia(t *testing.T) {
	db := newDB(t)
	oAdmin(t, db, "chat-moi", map[string]float64{"input_per_mtok": 1_000_000})
	oAdmin(t, db, "nha-embed-moi", map[string]float64{"input_per_mtok": 60_000})
	if got, err := Resolve(db, "chat-moi"); err == nil {
		t.Fatalf("nửa giá thành giá: %+v", got)
	}
	if got := giaiGia(t, db, "nha-embed-moi"); got.InputPerMtok != 60_000 || got.OutputPerMtok != 0 {
		t.Fatalf("model embedding một chiều: %+v", got)
	}
}
