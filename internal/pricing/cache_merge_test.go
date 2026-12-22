package pricing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Bộ kiểm này canh đúng một luật: giá cache được gộp theo TỪNG Ô, và không ô
// nào được lấy giá token vào làm giá của mình.
//
// Bản trước chọn nguyên một HÀNG thắng. Đo trên dữ liệu thật: 653 dòng chốt
// tiền mang đơn giá ghi cache bằng đúng giá vào, trong khi bảng giá vẫn giữ sẵn
// giá ghi cache thật ở một nguồn khác. Lỗi đã lên nòng, chưa nổ, vì chỉ họ
// Anthropic sinh token ghi cache và nó may mắn giải được qua hàng có giá thật.

// putBase khai một hàng giá đã đồng bộ. Con trỏ nil là "nguồn không nêu ô này".
func putBaseCache(t *testing.T, db *store.DB, source, model string, in, out float64,
	cRead, cWrite *float64, publisher bool) {
	t.Helper()
	pub := 0
	if publisher {
		pub = 1
	}
	var r, w any
	if cRead != nil {
		r = *cRead
	}
	if cWrite != nil {
		w = *cWrite
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO pricing_base (source, model, input_per_mtok, output_per_mtok,
			cached_per_mtok, cache_creation_per_mtok, is_publisher, synced_at)
		VALUES (?,?,?,?,?,?,?,?)`,
		source, model, in, out, r, w, pub, store.Now()); err != nil {
		t.Fatalf("nạp giá nguồn %s: %v", source, err)
	}
}

func usdPtr(v float64) *float64 { return &v }

// TestRouterBanLaiKhongGhiDeGiaChinhHang dựng đúng hình dạng đã đo trên bản
// chạy thật, và khẳng định luật ĐÃ ĐẢO của đợt này.
//
// Trước đợt này nguồn endpoint thắng mọi danh mục công khai, nên hệ thu 1,0 đô
// vào theo api.relay-x.example trong khi models.dev và litellm đều khai 2,0.
func TestRouterBanLaiKhongGhiDeGiaChinhHang(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "provider:api.relay-x.example", "gpt-thu", 1.0, 4.0, usdPtr(0.125), nil, false)
	putBaseCache(t, db, "models.dev", "gpt-thu", 2.0, 8.0, usdPtr(0.2), usdPtr(2.5), true)

	got, err := Resolve(db, "gpt-thu")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	if got.Origin != "base:models.dev" {
		t.Fatalf("xuất xứ = %q, danh mục công khai phải thắng router bán lại", got.Origin)
	}
	if got.InputPerMtok != 2_000_000 {
		t.Fatalf("giá vào = %v, muốn 2000000 của models.dev", got.InputPerMtok)
	}
	if got.CacheReadPerMtok != 200_000 {
		t.Fatalf("giá đọc cache = %v, muốn 200000 của models.dev", got.CacheReadPerMtok)
	}
	if got.CacheWritePerMtok != 2_500_000 {
		t.Fatalf("giá ghi cache = %v, muốn 2500000 của models.dev", got.CacheWritePerMtok)
	}
	// Không còn mượn ô của nguồn khác: cả bốn ô đến từ cùng một bậc.
	if got.CacheWriteFrom != "" {
		t.Fatalf("xuất xứ ô ghi cache = %q, phải nói rõ là mượn của models.dev", got.CacheWriteFrom)
	}
	if got.CacheReadFrom != "" {
		t.Fatalf("ô đọc cache đến từ chính nguồn thắng mà vẫn ghi xuất xứ %q", got.CacheReadFrom)
	}
}

// TestKhongONaoLayGiaTokenVaoLamGiaCache canh vế cấm.
func TestKhongONaoLayGiaTokenVaoLamGiaCache(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "models.dev", "model-tran", 4.0, 12.0, nil, nil, true)

	got, err := Resolve(db, "model-tran")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	if got.CacheReadPerMtok == got.InputPerMtok {
		t.Fatalf("giá đọc cache lại bằng giá vào %v, đúng cái lỗi vừa sửa", got.InputPerMtok)
	}
	if got.CacheWritePerMtok == got.InputPerMtok {
		t.Fatalf("giá ghi cache lại bằng giá vào %v", got.InputPerMtok)
	}
	if got.CacheReadPerMtok != 500_000 {
		t.Fatalf("giá đọc cache = %v, muốn 500000", got.CacheReadPerMtok)
	}
	// Model không thuộc nhà cung cấp thu phí ghi đệm thì ô ấy bằng 0: không
	// thu một khoản nhà cung cấp không thu. Xem chargesCacheWrite.
	if got.CacheWritePerMtok != 0 {
		t.Fatalf("giá ghi cache = %v, muốn 0", got.CacheWritePerMtok)
	}
	if got.CacheWriteFrom != cacheWriteFree {
		t.Fatalf("xuất xứ ô ghi cache = %q, phải nói rõ nhà cung cấp không thu",
			got.CacheWriteFrom)
	}
}

// TestHoAnthropicVanSuyGiaGhiCache là vế ngược: Anthropic CÓ thu phí ghi đệm,
// đúng 1,25 lần giá vào, nên mặc định không thu không được làm mất khoản đó.
func TestHoAnthropicVanSuyGiaGhiCache(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "models.dev", "claude-opus-5", 5.0, 25.0, nil, nil, true)

	got, err := Resolve(db, "claude-opus-5")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	if got.CacheWritePerMtok != 6_250_000 {
		t.Fatalf("giá ghi cache = %v, muốn 6250000 tức 1,25 lần giá vào",
			got.CacheWritePerMtok)
	}
	if got.CacheWriteFrom != cacheFromRatio {
		t.Fatalf("xuất xứ = %q, phải nói rõ là suy ra", got.CacheWriteFrom)
	}
}

// TestNhanHoAnthropicKeCaKhiCoTienToNhaBanLai: nhà bán lại niêm yết model dưới
// tên có tiền tố đường dẫn, và phép nhận họ không được vì thế mà trượt.
func TestNhanHoAnthropicKeCaKhiCoTienToNhaBanLai(t *testing.T) {
	for _, m := range []string{
		"claude-opus-5", "claude-fable-5-1", "anthropic/claude-opus-5",
		"us.anthropic.claude-opus-5", "aws-bedrock/claude-opus-5",
	} {
		if !chargesCacheWrite(m) {
			t.Errorf("model %q không được nhận là họ Anthropic", m)
		}
	}
	for _, m := range []string{
		"deepseek-v4.1-flash", "gpt-5.6-terra", "gemini-3-pro", "qwen3.8-max",
	} {
		if chargesCacheWrite(m) {
			t.Errorf("model %q bị nhận nhầm là họ Anthropic", m)
		}
	}
}

// TestNguonNeuSoKhongThiGiuSoKhong: "nêu số 0" khác "không nêu".
func TestNguonNeuSoKhongThiGiuSoKhong(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "models.dev", "model-khong", 4.0, 12.0, usdPtr(0), usdPtr(0), true)

	got, err := Resolve(db, "model-khong")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	if got.CacheReadPerMtok != 0 || got.CacheWritePerMtok != 0 {
		t.Fatalf("nguồn nêu 0 mà hệ suy ra %v và %v",
			got.CacheReadPerMtok, got.CacheWritePerMtok)
	}
	if got.CacheReadFrom != "" || got.CacheWriteFrom != "" {
		t.Fatalf("số 0 do nguồn nêu mà bị đánh dấu là suy ra: %q %q",
			got.CacheReadFrom, got.CacheWriteFrom)
	}
}

// TestGiaAdminBoTrongOCacheThiRoiXuongNguon canh cái bẫy chờ người vận hành.
//
// Lược đồ cũ khai hai ô cache NOT NULL DEFAULT 0, nên quên điền là toàn bộ
// token cache được phục vụ KHÔNG CÔNG, vì phép nhân bỏ qua đơn giá bằng 0.
func TestGiaAdminBoTrongOCacheThiRoiXuongNguon(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "models.dev", "model-admin", 2.0, 8.0, usdPtr(0.2), usdPtr(2.5), true)
	if _, err := db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
			cache_read_per_mtok, cache_write_per_mtok, hold_multiplier, origin, updated_at)
		VALUES ('model-admin', 3000000, 9000000, 9000000, NULL, NULL, 1.5, 'admin', ?)`,
		store.Now()); err != nil {
		t.Fatalf("đặt giá admin bỏ trống ô cache: %v", err)
	}

	got, err := Resolve(db, "model-admin")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	if got.Origin != "admin" {
		t.Fatalf("xuất xứ = %q, muốn admin", got.Origin)
	}
	if got.InputPerMtok != 3_000_000 {
		t.Fatalf("giá vào = %v, muốn giá admin", got.InputPerMtok)
	}
	if got.CacheReadPerMtok == 0 || got.CacheWritePerMtok == 0 {
		t.Fatal("ô cache admin bỏ trống biến thành miễn phí, đúng cái bẫy vừa gỡ")
	}
	if got.CacheReadPerMtok != 200_000 || got.CacheWritePerMtok != 2_500_000 {
		t.Fatalf("hai ô cache = %v và %v, muốn mượn của models.dev",
			got.CacheReadPerMtok, got.CacheWritePerMtok)
	}
	if got.CacheReadFrom == "" || got.CacheWriteFrom == "" {
		t.Fatal("mượn của nguồn khác mà không ghi xuất xứ")
	}
}

// TestGiaAdminDatSoKhongThiMienPhiThat: vế ngược của phép kiểm trên.
func TestGiaAdminDatSoKhongThiMienPhiThat(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "models.dev", "model-admin-0", 2.0, 8.0, usdPtr(0.2), usdPtr(2.5), true)
	if _, err := db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
			cache_read_per_mtok, cache_write_per_mtok, hold_multiplier, origin, updated_at)
		VALUES ('model-admin-0', 3000000, 9000000, 9000000, 0, 0, 1.5, 'admin', ?)`,
		store.Now()); err != nil {
		t.Fatalf("đặt giá admin miễn phí phần cache: %v", err)
	}

	got, err := Resolve(db, "model-admin-0")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	if got.CacheReadPerMtok != 0 || got.CacheWritePerMtok != 0 {
		t.Fatalf("admin cố ý đặt 0 mà hệ đổi thành %v và %v",
			got.CacheReadPerMtok, got.CacheWritePerMtok)
	}
}

// TestGopTheoOKhongDoiKetQuaCuaHangDayDu là vế không gây hại: một model mà nguồn
// thắng đã nêu đủ bốn ô thì phải ra y hệt bản trước, không mượn ô nào.
//
// Nguồn kia thấp hơn ở MỌI ô. Bản trước dựng nó cao gấp gần mười lần và dựa vào
// luật loại ngoại lai để bỏ nó; luật ấy nay không áp giữa các danh mục công khai
// nữa (xem TestDanhMucCongKhaiKhongBiLoaiLaNgoaiLai), nên một danh mục cao hơn
// thì thắng ô đó.
func TestGopTheoOKhongDoiKetQuaCuaHangDayDu(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "models.dev", "model-du", 10.0, 40.0, usdPtr(0.25), usdPtr(12.5), true)
	putBaseCache(t, db, "litellm", "model-du", 9.0, 39.0, usdPtr(0.2), usdPtr(12), false)

	got, err := Resolve(db, "model-du")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	for _, c := range []struct {
		ten  string
		got  float64
		muon float64
	}{
		{"vào", got.InputPerMtok, 10_000_000},
		{"ra", got.OutputPerMtok, 40_000_000},
		{"đọc cache", got.CacheReadPerMtok, 250_000},
		{"ghi cache", got.CacheWritePerMtok, 12_500_000},
	} {
		if c.got != c.muon {
			t.Fatalf("giá %s = %v, muốn %v", c.ten, c.got, c.muon)
		}
	}
	if got.CacheReadFrom != "" || got.CacheWriteFrom != "" {
		t.Fatalf("hàng đầy đủ mà vẫn ghi xuất xứ mượn: %q %q", got.CacheReadFrom, got.CacheWriteFrom)
	}
}

// TestHaiLanChayRaCungMotDapAn: hai nguồn cùng hạng thì thứ tự phải chốt được.
func TestHaiLanChayRaCungMotDapAn(t *testing.T) {
	db := newDB(t)
	putBaseCache(t, db, "provider:b.example", "model-hoa", 2.0, 8.0, usdPtr(0.2), nil, false)
	putBaseCache(t, db, "provider:a.example", "model-hoa", 3.0, 9.0, nil, usdPtr(3.75), false)

	first, err := Resolve(db, "model-hoa")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	for i := 0; i < 20; i++ {
		got, errAgain := Resolve(db, "model-hoa")
		if errAgain != nil {
			t.Fatalf("giải giá lần %d: %v", i, errAgain)
		}
		if got.Origin != first.Origin || got.InputPerMtok != first.InputPerMtok ||
			got.CacheReadPerMtok != first.CacheReadPerMtok ||
			got.CacheWritePerMtok != first.CacheWritePerMtok {
			t.Fatalf("lần %d ra khác lần đầu: %+v so với %+v", i, got, first)
		}
	}
	// Và hai ô cache phải được gộp từ HAI nguồn khác nhau, không ô nào suy ra.
	if first.CacheReadFrom == cacheFromRatio || first.CacheWriteFrom == cacheFromRatio {
		t.Fatalf("có ô phải suy ra trong khi hai nguồn cộng lại đã đủ: %q %q",
			first.CacheReadFrom, first.CacheWriteFrom)
	}
}
