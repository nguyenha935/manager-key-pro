package pricing

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

func newDB(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("đóng cơ sở dữ liệu: %v", err)
		}
	})
	return db
}

func putAdmin(t *testing.T, db *store.DB, model string, in, out float64) {
	t.Helper()
	if _, err := db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
			cache_read_per_mtok, cache_write_per_mtok, per_call_credit, hold_multiplier,
			origin, updated_at)
		VALUES (?,?,?,?,0,0,NULL,1.5,'admin',?)`,
		model, in, out, out, store.Now()); err != nil {
		t.Fatalf("đặt giá %s: %v", model, err)
	}
}

// TestTenChinhXacLuonThangTenDaCat canh điều quan trọng nhất của phép tra giá.
//
// Một tầng phục vụ có giá riêng phải lấy giá của chính nó. Để tên đã cắt hậu tố
// thắng là thu thiếu đúng bằng bội số giữa hai tầng, và bản trước đã làm chính
// việc đó với gpt-5.1-codex-high, tầng đắt gấp 6,4 lần bản gốc.
func TestTenChinhXacLuonThangTenDaCat(t *testing.T) {
	db := newDB(t)
	putAdmin(t, db, "gpt-5.1-codex", 1_250_000, 10_000_000)
	putAdmin(t, db, "gpt-5.1-codex-high", 8_000_000, 32_000_000)

	got, err := Resolve(db, "gpt-5.1-codex-high")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	if got.InputPerMtok != 8_000_000 {
		t.Fatalf("giá vào = %v, muốn 8000000 (giá của chính tầng đó)", got.InputPerMtok)
	}
}

func TestCatHauToTangKhiKhongCoTenChinhXac(t *testing.T) {
	db := newDB(t)
	putAdmin(t, db, "claude-opus-5", 5_000_000, 25_000_000)

	got, err := Resolve(db, "claude-opus-5-thinking")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	if got.Matched != "claude-opus-5" {
		t.Fatalf("khớp với %q, muốn claude-opus-5", got.Matched)
	}
}

func TestCatTienToNhaBanLai(t *testing.T) {
	db := newDB(t)
	putAdmin(t, db, "gemini-3.5-flash", 300_000, 2_500_000)

	got, err := Resolve(db, "deepinfra/google/gemini-3.5-flash")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	if got.Matched != "gemini-3.5-flash" {
		t.Fatalf("khớp với %q, muốn gemini-3.5-flash", got.Matched)
	}
}

// TestChuanHoaTenLuyDang: giá lưu dưới tên đã chuẩn hoá rồi được tra bằng chính tên ấy
// chuẩn hoá thêm lần nữa, nên hai lần chuẩn hoá phải ra cùng một tên.
func TestChuanHoaTenLuyDang(t *testing.T) {
	for tên, muốn := range map[string]string{
		"MiMo V2.5 (Free)":                 "mimo-v2.5",
		"MiMo V2.5 (Preview) (Free)":       "mimo-v2.5",
		"MiMo V2.5 (Beta)(Preview)-(free)": "mimo-v2.5",
		"MiMo V2.5 (Preview)\u00a0(Free)":  "mimo-v2.5",
		"MiMo V2.5 (Free) (high)":          "mimo-v2.5-(free)-(high)",
		"(free) (free)":                    "",
		"Model (Free) Plus":                "model-(free)-plus",
	} {
		một := Canonical(tên)
		if một != muốn {
			t.Errorf("Canonical(%q) = %q, muốn %q", tên, một, muốn)
		}
		if hai := Canonical(một); hai != một {
			t.Errorf("chuẩn hoá %q lần hai ra %q, lần đầu ra %q", tên, hai, một)
		}
	}
}

func TestDoiDauChamVaDauGachGiuaHaiChuSo(t *testing.T) {
	db := newDB(t)
	putAdmin(t, db, "claude-opus-4-8", 5_000_000, 25_000_000)

	if _, err := Resolve(db, "claude-opus-4.8"); err != nil {
		t.Fatalf("tên viết bằng dấu chấm không tra được: %v", err)
	}
}

// TestTenGoiKhacThangMoiPhepSuy canh điều người vận hành khai được.
//
// Đây là chỗ thay cho phép đoán theo họ model đã bỏ: thay vì để hệ tự suy một
// model lạ thuộc họ nào, người vận hành nói thẳng nó là model nào.
func TestTenGoiKhacThangMoiPhepSuy(t *testing.T) {
	db := newDB(t)
	putAdmin(t, db, "claude-opus-5", 5_000_000, 25_000_000)
	putAdmin(t, db, "noi-bo-model", 1, 2)
	if err := SetAlias(db, "noi-bo-model", "claude-opus-5", "thử"); err != nil {
		t.Fatalf("đặt tên gọi khác: %v", err)
	}

	got, err := Resolve(db, "noi-bo-model")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	if got.InputPerMtok != 5_000_000 {
		t.Fatalf("giá vào = %v, muốn 5000000 theo tên đích", got.InputPerMtok)
	}
	if got.Origin != "alias:claude-opus-5" {
		t.Fatalf("xuất xứ = %q, muốn alias:claude-opus-5", got.Origin)
	}
}

// TestKhongDoanTheoHoModel canh việc đã bỏ hẳn phép đoán theo họ.
//
// Một model chưa ai niêm yết giá phải bị TỪ CHỐI, kể cả khi có model cùng họ đã
// có giá. Đoán ở đây là lặng lẽ tính một model mới theo giá của model cũ.
func TestKhongDoanTheoHoModel(t *testing.T) {
	db := newDB(t)
	putAdmin(t, db, "claude-opus-5", 5_000_000, 25_000_000)

	if _, err := Resolve(db, "claude-opus-9"); !errors.Is(err, ErrUnpriced) {
		t.Fatalf("model cùng họ nhưng chưa có giá lại tra ra giá, lỗi = %v", err)
	}
}

func TestNhaPhatHanhThangNhaBanLai(t *testing.T) {
	db := newDB(t)
	for _, row := range []struct {
		source      string
		in, out     float64
		isPublisher int
	}{
		{"openrouter", 2.0, 10.0, 0},
		{"models.dev", 5.0, 25.0, 1},
	} {
		if _, err := db.SQL().Exec(`
			INSERT INTO pricing_base (source, model, input_per_mtok, output_per_mtok,
				cached_per_mtok, cache_creation_per_mtok, is_publisher, synced_at)
			VALUES (?,?,?,?,NULL,NULL,?,?)`,
			row.source, "model-thu", row.in, row.out, row.isPublisher, store.Now()); err != nil {
			t.Fatalf("nạp giá đã đồng bộ: %v", err)
		}
	}

	got, err := Resolve(db, "model-thu")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	if got.Origin != "base:models.dev" {
		t.Fatalf("xuất xứ = %q, muốn base:models.dev", got.Origin)
	}
	if got.InputPerMtok != 5_000_000 {
		t.Fatalf("giá vào = %v, muốn 5000000", got.InputPerMtok)
	}
	// Không nguồn nào nêu giá cache, nên ô đọc được SUY theo tỷ lệ đo được, và
	// tuyệt đối không lấy giá token vào.
	//
	// Bản trước lấy giá vào cho ô ấy và gọi đó là "mức trung tính". Trên dữ
	// liệu thật, giá đọc cache chỉ khoảng 0,125 lần giá vào, nên "trung tính"
	// ấy là thu thừa khoảng tám lần.
	if got.CacheReadPerMtok != 625_000 {
		t.Fatalf("giá đọc cache = %v, muốn 625000 (0,125 lần giá vào)", got.CacheReadPerMtok)
	}
	// Model này không thuộc nhà cung cấp thu phí ghi đệm riêng: phần ghi là token vào.
	if got.CacheWritePerMtok != got.InputPerMtok {
		t.Fatalf("giá ghi cache = %v, muốn bằng giá vào", got.CacheWritePerMtok)
	}
	if got.CacheReadFrom != cacheFromRatio || got.CacheWriteFrom != cacheWriteFree {
		t.Fatalf("xuất xứ hai ô cache = %q và %q, phải nói rõ lý do",
			got.CacheReadFrom, got.CacheWriteFrom)
	}
}

func TestNguoiVanHanhThangGiaDaDongBo(t *testing.T) {
	db := newDB(t)
	if _, err := db.SQL().Exec(`
		INSERT INTO pricing_base (source, model, input_per_mtok, output_per_mtok,
			cached_per_mtok, cache_creation_per_mtok, is_publisher, synced_at)
		VALUES ('models.dev','model-thu',9.0,9.0,NULL,NULL,1,?)`, store.Now()); err != nil {
		t.Fatalf("nạp giá đã đồng bộ: %v", err)
	}
	putAdmin(t, db, "model-thu", 1_000_000, 2_000_000)

	got, err := Resolve(db, "model-thu")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	if got.Origin != "admin" {
		t.Fatalf("xuất xứ = %q, muốn admin", got.Origin)
	}
}

// TestHeSoNhanChongChuKhongThayNhau canh luật cộng giá vốn rồi giảm cho khách.
//
// Chọn một hệ số thắng sẽ lặng lẽ vứt quyết định kia: khách được giảm giá đồng
// thời thoát luôn phần cộng giá vốn, tức bán dưới giá vốn mà không ai biết.
func TestHeSoNhanChongChuKhongThayNhau(t *testing.T) {
	db := newDB(t)
	if err := SetMultiplier(db, ScopeProvider, "claude", 1.5, ""); err != nil {
		t.Fatalf("đặt hệ số nhà cung cấp: %v", err)
	}
	if err := SetMultiplier(db, ScopeKey, "k1", 0.5, ""); err != nil {
		t.Fatalf("đặt hệ số key: %v", err)
	}

	if got := EffectiveMultiplier(db, "claude", "", "k1"); got != 0.75 {
		t.Fatalf("hệ số = %v, muốn 0.75 (1,5 nhân 0,5)", got)
	}
	if got := EffectiveMultiplier(db, "", "", ""); got != 1 {
		t.Fatalf("không có hệ số nào mà ra %v, muốn 1", got)
	}
}

// TestModelBiChanDuocGhiNgayVaTuBienMatKhiCoGia canh màn hình chưa có giá.
func TestModelBiChanDuocGhiNgayVaTuBienMatKhiCoGia(t *testing.T) {
	db := newDB(t)
	if err := NoteUnpriced(db, "model-la"); err != nil {
		t.Fatalf("ghi model chưa có giá: %v", err)
	}
	rows, err := Unpriced(db)
	if err != nil {
		t.Fatalf("đọc bảng chưa có giá: %v", err)
	}
	if len(rows) != 1 || rows[0].Model != "model-la" {
		t.Fatalf("bảng chưa có giá = %+v, muốn đúng một hàng model-la", rows)
	}

	putAdmin(t, db, "model-la", 1_000_000, 2_000_000)
	rows, err = Unpriced(db)
	if err != nil {
		t.Fatalf("đọc lại bảng chưa có giá: %v", err)
	}
	if len(rows) != 0 {
		t.Fatalf("đặt giá xong mà hàng vẫn còn: %+v", rows)
	}
}

// TestTienLaPhepNhanThang canh rằng tầng tính giá không còn nhánh rẽ nào về bộ
// nhớ đệm: năm khoản đã tách sẵn, mỗi khoản nhân đơn giá của nó.
func TestTienLaPhepNhanThang(t *testing.T) {
	rate := Rate{
		InputPerMtok: 1_000_000, OutputPerMtok: 10_000_000,
		ReasoningPerMtok: 10_000_000, CacheReadPerMtok: 100_000,
		CacheWritePerMtok: 1_250_000, HoldMultiplier: 1.5,
	}
	shape := tokens.Shape{
		UncachedInput: 1000, CacheRead: 2000, CacheWrite: 500,
		Output: 300, Reasoning: 100,
		// Phần không phân loại được KHÔNG bao giờ tính tiền.
		Unclassified: 99999,
	}
	// 1000×1 + 2000×0,1 + 500×1,25 + 300×10 + 100×10 = 1000+200+625+3000+1000 = 5825
	if got := Cost(shape, rate, 1); got != 5825 {
		t.Fatalf("tiền = %d micro, muốn 5825", got)
	}
	if got := Cost(shape, rate, 2); got != 11650 {
		t.Fatalf("nhân hệ số 2 ra %d micro, muốn 11650", got)
	}
}

// TestLuotDaPhucVuKhongBaoGioMienPhi canh phép làm tròn lên.
//
// Một lượt có tính tiền mà ra 0 micro là một lượt miễn phí, và hàng nghìn lượt
// như vậy cộng lại vẫn là 0.
func TestLuotDaPhucVuKhongBaoGioMienPhi(t *testing.T) {
	rate := Rate{InputPerMtok: 1, OutputPerMtok: 1, HoldMultiplier: 1.5}
	if got := Cost(tokens.Shape{UncachedInput: 1}, rate, 1); got < 1 {
		t.Fatalf("một lượt đã phục vụ tính ra %d micro", got)
	}
}

func TestAnhChupDonGiaDungLaiDuocPhepTinh(t *testing.T) {
	resolved := Resolved{
		Rate:  Rate{InputPerMtok: 3_000_000, OutputPerMtok: 15_000_000, HoldMultiplier: 1.5},
		Model: "m", Matched: "m", Origin: "admin",
	}
	snapshot := Snapshot(resolved, 1.25, TokenRatio{Input: 3.2, Output: 1.4, Source: "kiểm thử"})
	back, ok := ParseSnapshot(snapshot)
	if !ok {
		t.Fatal("không đọc lại được ảnh chụp đơn giá")
	}
	if back.InputPerMtok != resolved.InputPerMtok || back.OutputPerMtok != resolved.OutputPerMtok {
		t.Fatalf("ảnh chụp đọc lại = %+v, muốn %+v", back, resolved.Rate)
	}
}

// TestValidVanTuChoiDonGiaToanKhong ghim chốt chặn: một hàng LƯU TRONG BẢNG
// không cách nào trở thành miễn phí, kể cả khi ai đó bật cờ Free trên nó.
//
// Cờ Free chỉ có nghĩa với đơn giá dựng trong mã, và Valid là thứ canh ranh
// giới ấy. Nới Valid ra là mở đường cho một hàng giá hỏng đi thẳng vào cửa
// tính tiền mà không ai biết.
func TestValidVanTuChoiDonGiaToanKhong(t *testing.T) {
	for _, tc := range []struct {
		ten  string
		rate Rate
	}{
		{"toàn không", Rate{HoldMultiplier: 1}},
		{"toàn không nhưng bật cờ miễn phí", FreeRate()},
	} {
		if Valid(tc.rate) {
			t.Errorf("%s: Valid trả true, muốn false", tc.ten)
		}
	}
}

// TestResolveForBillingTraMienPhiKhiChuaCoGia canh hai cửa vào phải nói hai
// câu khác nhau về cùng một model.
func TestResolveForBillingTraMienPhiKhiChuaCoGia(t *testing.T) {
	db := newDB(t)
	const model = "model-chua-ai-niem-yet"

	if _, err := Resolve(db, model); !errors.Is(err, ErrUnpriced) {
		t.Fatalf("Resolve trả %v, muốn ErrUnpriced", err)
	}

	got, err := ResolveForBilling(db, model)
	if err != nil {
		t.Fatalf("ResolveForBilling: %v", err)
	}
	if !got.IsFree() {
		t.Fatal("đường tính tiền không nhận ra đây là lượt miễn phí")
	}
	if got.Origin != OriginUnpricedFree {
		t.Fatalf("xuất xứ = %q, muốn %q", got.Origin, OriginUnpricedFree)
	}
	if got.HoldMultiplier != 1 {
		t.Fatalf("hệ số giữ chỗ = %v, muốn 1", got.HoldMultiplier)
	}
	shape := tokens.Shape{UncachedInput: 1_000_000, Output: 1_000_000, Total: 2_000_000}
	if cost := Cost(shape, got.Rate, 1); cost != 0 {
		t.Fatalf("một triệu token vào và một triệu token ra tính %d micro, muốn 0", cost)
	}

	// Model đã có giá thì hai cửa phải trả cùng một con số.
	putAdmin(t, db, "co-gia", 1_000_000, 2_000_000)
	a, errA := Resolve(db, "co-gia")
	b, errB := ResolveForBilling(db, "co-gia")
	if errA != nil || errB != nil {
		t.Fatalf("giải giá model đã có giá: %v / %v", errA, errB)
	}
	if a.Origin != b.Origin || a.OutputPerMtok != b.OutputPerMtok || b.IsFree() {
		t.Fatalf("hai cửa lệch nhau: %+v so với %+v", a, b)
	}
}

// TestHoldAmountBangKhongKhiMienPhi canh chỗ dễ quên nhất của đường miễn phí.
//
// Không có vế này thì một model miễn phí vẫn giữ nửa credit của ví, và người
// số dư 0 — đúng nhóm hay chạm vào model miễn phí nhất — vẫn bị chặn ngay cửa.
func TestHoldAmountBangKhongKhiMienPhi(t *testing.T) {
	if got := HoldAmount(FreeRate()); got != 0 {
		t.Fatalf("hold cho lượt miễn phí = %d micro, muốn 0", got)
	}
	if got := HoldAmount(Rate{HoldMultiplier: DefaultHoldMultiplier}); got <= 0 {
		t.Fatalf("hold cho lượt thường = %d micro, phải lớn hơn 0", got)
	}
}

// TestHeSoHoldCuaNguoiVanHanh canh cái núm mà người vận hành cầm.
//
// Ba điều: 0 là TẮT chứ không phải một giá trị hỏng, hệ số nhân đúng tỷ lệ, và
// hệ số mặc định giữ nguyên hành vi cũ để một bản nâng cấp không lặng lẽ đổi số
// tiền thu trước của một hệ đang chạy.
//
// ĐÚNG MỘT HỆ SỐ đi vào đây. Bản trước nhận thêm một hệ số thứ hai của người
// vận hành rồi nhân chồng, nên con số cuối cùng không đọc được từ chỗ nào.
func TestHeSoHoldCuaNguoiVanHanh(t *testing.T) {
	nen := HoldAmount(Rate{HoldMultiplier: DefaultHoldMultiplier})
	if nen <= 0 {
		t.Fatalf("mốc nền hold = %d, phép kiểm cần một con số dương", nen)
	}

	if got := HoldAmount(Rate{HoldMultiplier: 0}); got != 0 {
		t.Fatalf("hệ số 0 mà vẫn hold %d micro", got)
	}
	if got := HoldAmount(Rate{HoldMultiplier: -1}); got != 0 {
		t.Fatalf("hệ số âm phải coi như tắt, đang hold %d micro", got)
	}
	if got := HoldAmount(Rate{HoldMultiplier: 2 * DefaultHoldMultiplier}); got != nen*2 {
		t.Fatalf("hệ số gấp đôi hold %d micro, muốn %d", got, nen*2)
	}
	if got := HoldAmount(Rate{HoldMultiplier: DefaultHoldMultiplier / 2}); got != nen/2 {
		t.Fatalf("hệ số một nửa hold %d micro, muốn %d", got, nen/2)
	}
	// Lượt tính theo lần gọi cũng phải theo cùng cái núm ấy (đơn vị micro-credit).
	if got := HoldAmount(Rate{PerCallCredit: 2_000_000, HoldMultiplier: 0}); got != 0 {
		t.Fatalf("lượt tính theo lần gọi không nghe hệ số 0: %d micro", got)
	}
	perCall := HoldAmount(Rate{PerCallCredit: 2_000_000, HoldMultiplier: 1})
	if perCall != 2_000_000 {
		t.Fatalf("lượt tính theo lần gọi hold %d micro, muốn 2000000", perCall)
	}
	if got := HoldAmount(Rate{PerCallCredit: 2_000_000, HoldMultiplier: 3}); got != perCall*3 {
		t.Fatalf("lượt tính theo lần gọi không nhân đúng tỷ lệ: %d micro", got)
	}
}

// TestManHinhChuaCoGiaVanConSauKhiPhucVuMienPhi canh lý do hai cửa phải tách
// nhau: danh sách việc phải làm của người vận hành không được tự dọn sạch chỉ
// vì hệ đã chịu phục vụ model đó.
func TestManHinhChuaCoGiaVanConSauKhiPhucVuMienPhi(t *testing.T) {
	db := newDB(t)
	const model = "model-chua-ai-niem-yet"
	if err := NoteUnpriced(db, model); err != nil {
		t.Fatalf("ghi model chưa có giá: %v", err)
	}
	if _, err := ResolveForBilling(db, model); err != nil {
		t.Fatalf("ResolveForBilling: %v", err)
	}
	rows, err := Unpriced(db)
	if err != nil {
		t.Fatalf("đọc danh sách chưa có giá: %v", err)
	}
	if len(rows) != 1 || rows[0].Model != model {
		t.Fatalf("danh sách chưa có giá = %+v, muốn đúng một hàng %q", rows, model)
	}
}

// TestMucSuyLuanKhongDoiCachTimGia: mọi tên tra được cho một model cũng tra được khi khách
// thêm mức suy luận, theo cùng thứ tự. Sót một dạng là khách gọi miễn phí chỉ bằng cách
// thêm ngoặc.
func TestMucSuyLuanKhongDoiCachTimGia(t *testing.T) {
	for tên, gốc := range map[string]string{
		"claude-opus-5": "claude-opus-5", "teama/claude-opus-5": "claude-opus-5", "a/b/claude-opus-4.8": "claude-opus-4-8",
		"MiMo V2.5 (Free)": "mimo-v2.5", "teama/MiMo V2.5 (Free)": "mimo-v2.5", "DeepSeek V3 (Reasoning)": "deepseek-v3",
		"X-1 (Reasoning) (Free)": "x-1", "g/gemini-3-pro-thinking": "gemini-3-pro",
	} {
		trần := Candidates(tên)
		if !slices.Contains(trần, gốc) {
			t.Errorf("%s không tìm được tới %s: %v", tên, gốc, trần)
		}
		for _, mức := range []string{"(high)", "(8192)", "(high)(low)"} {
			có := Candidates(tên + mức)
			if có[0] != Canonical(tên+mức) {
				t.Errorf("%s%s: tên chính xác không đứng đầu: %v", tên, mức, có)
			}
			j := 0
			for _, c := range có {
				if j < len(trần) && c == strings.Trim(trần[j], "-") {
					j++
				}
			}
			if j != len(trần) {
				t.Errorf("%s%s: thiếu hay sai thứ tự từ %q\n có   %v\n trần %v", tên, mức, trần[j], có, trần)
			}
		}
	}
}

// TestGiaRiengCuaMotMucDungTruocGiaGoc: người vận hành đặt giá cho "model(high)" theo lối
// gạch, khách gọi theo lối chấm. Giá riêng ấy vẫn phải thắng giá của model gốc.
func TestGiaRiengCuaMotMucDungTruocGiaGoc(t *testing.T) {
	c := Candidates("claude-opus-4.8(high)")
	if i, j := slices.Index(c, "claude-opus-4-8(high)"), slices.Index(c, "claude-opus-4-8"); i < 0 || j < 0 || i > j {
		t.Errorf("thứ tự tra: %v", c)
	}
}

func TestConvoluted(t *testing.T) {
	for tên, muốn := range map[string]bool{
		strings.Repeat("a/", 60) + strings.Repeat("()", 40):             true,
		strings.Repeat("a/", 45) + "1-1.1" + strings.Repeat("-low", 25): true,
		"hãng/teama/Claude-Opus-4.8-thinking-high (Preview)(8192)":      false,
		"claude-opus-5": false, "": false,
	} {
		if got := Convoluted(tên); got != muốn {
			t.Errorf("%q (%d dạng): %v", tên, len(Candidates(tên)), got)
		}
	}
}
