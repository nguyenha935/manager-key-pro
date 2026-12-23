package pricing

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// putHostModel khai một model máy chủ đang phục vụ, tức một model lượt quét
// phải lo cho.
func putHostModel(t *testing.T, db *store.DB, model string) {
	t.Helper()
	if _, err := db.SQL().Exec(`
		INSERT INTO host_models (model, owned_by, provider_hint, seen_at)
		VALUES (?,'','',?)`, model, store.Now()); err != nil {
		t.Fatalf("khai model máy chủ phục vụ %s: %v", model, err)
	}
}

func aliasOf(t *testing.T, db *store.DB, alias string) (target, origin string, found bool) {
	t.Helper()
	err := db.SQL().QueryRow(
		`SELECT target, origin FROM pricing_alias WHERE alias = ?`, alias).Scan(&target, &origin)
	if err != nil {
		return "", "", false
	}
	return target, origin, true
}

// TestQuetGhiTenGoiKhacTuMap là đường đi thường: một model máy chủ phục vụ mà
// không nguồn nào niêm yết, và một ứng viên rõ ràng cùng họ cùng định dạng.
func TestQuetGhiTenGoiKhacTuMap(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "qwen-image", 500_000, 2_000_000)
	putHostModel(t, db, "qwen-image-3.0-pro")

	report, err := SweepAutoAlias(db)
	if err != nil {
		t.Fatalf("quét: %v", err)
	}
	if len(report.Added) != 1 || report.Added[0].Target != "qwen-image" {
		t.Fatalf("lượt quét ghi %+v, muốn đúng một phép map về qwen-image", report.Added)
	}

	target, origin, found := aliasOf(t, db, "qwen-image-3.0-pro")
	if !found || target != "qwen-image" || origin != AliasAuto {
		t.Fatalf("hàng ghi ra = %q/%q (thấy %v), muốn qwen-image và %q", target, origin, found, AliasAuto)
	}
	got, errResolve := Resolve(db, "qwen-image-3.0-pro")
	if errResolve != nil {
		t.Fatalf("sau khi map vẫn không giải được giá: %v", errResolve)
	}
	if got.Origin != "alias:qwen-image" {
		t.Fatalf("xuất xứ = %q, muốn alias:qwen-image", got.Origin)
	}
}

// TestQuetKhongDungVaoHangNguoiVanHanh canh luật admin thắng. Một mệnh đề WHERE
// trên nhánh xung đột là toàn bộ luật ấy, nên nó đáng một phép kiểm riêng.
func TestQuetKhongDungVaoHangNguoiVanHanh(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "qwen-image", 500_000, 2_000_000)
	putBase(t, db, "models.dev", "qwen-image-lite", 100_000, 400_000)
	putHostModel(t, db, "qwen-image-3.0-pro")

	if err := SetAlias(db, "qwen-image-3.0-pro", "qwen-image-lite", "người vận hành chọn"); err != nil {
		t.Fatalf("khai tên gọi khác: %v", err)
	}
	if _, err := SweepAutoAlias(db); err != nil {
		t.Fatalf("quét: %v", err)
	}
	target, origin, _ := aliasOf(t, db, "qwen-image-3.0-pro")
	if target != "qwen-image-lite" || origin != AliasAdmin {
		t.Fatalf("hàng người vận hành bị đổi thành %q/%q", target, origin)
	}
}

// TestQuetBoTenGoiKhacKhiCoGiaThat là luật dọn quan trọng nhất.
//
// Bảng tên gọi khác được hỏi TRƯỚC mọi bảng giá, nên một phép đoán còn nằm đó
// sẽ che vĩnh viễn một giá thật vừa được nguồn niêm yết.
func TestQuetBoTenGoiKhacKhiCoGiaThat(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "qwen-image", 500_000, 2_000_000)
	putHostModel(t, db, "qwen-image-3.0-pro")
	if _, err := SweepAutoAlias(db); err != nil {
		t.Fatalf("quét lần đầu: %v", err)
	}

	// Nguồn nay niêm yết đúng model đó.
	putBase(t, db, "models.dev", "qwen-image-3.0-pro", 900_000, 3_600_000)
	if _, err := SweepAutoAlias(db); err != nil {
		t.Fatalf("quét lần hai: %v", err)
	}

	if _, _, found := aliasOf(t, db, "qwen-image-3.0-pro"); found {
		t.Fatal("phép đoán vẫn nằm đó và đang che giá thật")
	}
	got, err := Resolve(db, "qwen-image-3.0-pro")
	if err != nil {
		t.Fatalf("giải giá: %v", err)
	}
	if want := usdToMicro(3_600_000); got.OutputPerMtok != want {
		t.Fatalf("giá ra = %v, muốn %v tức giá thật của chính model đó", got.OutputPerMtok, want)
	}
}

// TestQuetBoTenGoiKhacKhiDichBienMat canh phép dọn khi nguồn thôi niêm yết đích.
func TestQuetBoTenGoiKhacKhiDichBienMat(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "qwen-image", 500_000, 2_000_000)
	putHostModel(t, db, "qwen-image-3.0-pro")
	if _, err := SweepAutoAlias(db); err != nil {
		t.Fatalf("quét lần đầu: %v", err)
	}

	if _, err := db.SQL().Exec(`DELETE FROM pricing_base WHERE model = 'qwen-image'`); err != nil {
		t.Fatal(err)
	}
	report, err := SweepAutoAlias(db)
	if err != nil {
		t.Fatalf("quét lần hai: %v", err)
	}
	if len(report.Cleared) != 1 {
		t.Fatalf("dọn %v, muốn đúng một hàng", report.Cleared)
	}
	if _, _, found := aliasOf(t, db, "qwen-image-3.0-pro"); found {
		t.Fatal("hàng trỏ về một đích không còn giá vẫn nằm lại")
	}
}

// TestBiaMoKhongBiDungLai canh quyết định của người vận hành.
//
// Không có bia mộ thì lượt quét kế chạy trên cùng dữ liệu sẽ tính ra đúng phép
// map vừa bị bỏ và dựng lại nó, mãi mãi.
func TestBiaMoKhongBiDungLai(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "qwen-image", 500_000, 2_000_000)
	putHostModel(t, db, "qwen-image-3.0-pro")
	if _, err := SweepAutoAlias(db); err != nil {
		t.Fatalf("quét lần đầu: %v", err)
	}

	removed, err := BlockAlias(db, "qwen-image-3.0-pro")
	if err != nil || !removed {
		t.Fatalf("bỏ hàng tự map: removed=%v err=%v", removed, err)
	}
	_, origin, found := aliasOf(t, db, "qwen-image-3.0-pro")
	if !found || origin != AliasBlocked {
		t.Fatalf("sau khi bỏ, hàng có xuất xứ %q (thấy %v), muốn %q", origin, found, AliasBlocked)
	}

	if _, err := SweepAutoAlias(db); err != nil {
		t.Fatalf("quét lần hai: %v", err)
	}
	target, origin, _ := aliasOf(t, db, "qwen-image-3.0-pro")
	if origin != AliasBlocked || target != "" {
		t.Fatalf("lượt quét dựng lại hàng đã bị bỏ: %q/%q", target, origin)
	}
	// Và model đó quay về đường miễn phí chứ không mang giá của ai.
	if _, err := Resolve(db, "qwen-image-3.0-pro"); err == nil {
		t.Fatal("bia mộ không chặn được phép tra giá")
	}
}

// TestBiaMoChiDanhChoHangTuMap: hàng tự khai cho một tên lượt quét không map
// được thì xoá hẳn, vì không có gì dựng lại nó.
func TestBiaMoChiDanhChoHangTuMap(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "qwen-image", 500_000, 2_000_000)
	if err := SetAlias(db, "ten-nguoi-khai", "qwen-image", ""); err != nil {
		t.Fatalf("khai tên gọi khác: %v", err)
	}
	if removed, err := BlockAlias(db, "ten-nguoi-khai"); err != nil || !removed {
		t.Fatalf("bỏ hàng người khai: removed=%v err=%v", removed, err)
	}
	if _, _, found := aliasOf(t, db, "ten-nguoi-khai"); found {
		t.Fatal("hàng người vận hành tự khai phải xoá hẳn, không để bia mộ")
	}
}

// TestSuaHangTuMapRoiBoVanKhongBiDungLai canh lỗi nút Sửa làm lộ ra. Sửa một
// hàng tự map là nâng nó thành hàng người vận hành, và bản trước xoá hẳn mọi
// hàng người vận hành khi bỏ, nên lượt đồng bộ kế dựng lại đúng phép map vừa
// bỏ: người vận hành bấm Bỏ, sáu giờ sau hàng ấy hiện lại.
func TestSuaHangTuMapRoiBoVanKhongBiDungLai(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "qwen-image", 500_000, 2_000_000)
	putBase(t, db, "models.dev", "qwen-image-lite", 100_000, 400_000)
	putHostModel(t, db, "qwen-image-3.0-pro")
	if _, err := SweepAutoAlias(db); err != nil {
		t.Fatalf("quét lần đầu: %v", err)
	}
	if _, origin, _ := aliasOf(t, db, "qwen-image-3.0-pro"); origin != AliasAuto {
		t.Fatalf("lượt quét chưa tự map qwen-image-3.0-pro (xuất xứ %q)", origin)
	}

	if err := SetAlias(db, "qwen-image-3.0-pro", "qwen-image-lite", "người vận hành sửa"); err != nil {
		t.Fatalf("sửa hàng tự map: %v", err)
	}
	if _, origin, _ := aliasOf(t, db, "qwen-image-3.0-pro"); origin != AliasAdmin {
		t.Fatalf("sửa xong xuất xứ = %q, muốn %q", origin, AliasAdmin)
	}
	if removed, err := BlockAlias(db, "qwen-image-3.0-pro"); err != nil || !removed {
		t.Fatalf("bỏ hàng đã sửa: removed=%v err=%v", removed, err)
	}

	if _, err := SweepAutoAlias(db); err != nil {
		t.Fatalf("quét lần hai: %v", err)
	}
	target, origin, found := aliasOf(t, db, "qwen-image-3.0-pro")
	if !found || origin != AliasBlocked || target != "" {
		t.Fatalf("lượt đồng bộ dựng lại hàng vừa bỏ: %q/%q (thấy %v)", target, origin, found)
	}
}

// TestModelChiCoGiaOBienTheKhongMienPhi: nguồn chỉ niêm yết bản có hậu tố. Model gốc
// thu theo giá ấy qua một hàng tự map, và người vận hành bỏ hàng ấy thì nó ở yên, kể cả
// hàng họ tự khai. Biến thể mất giá thì hàng map cũng mất theo.
func TestModelChiCoGiaOBienTheKhongMienPhi(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "kimi-k9-thinking", 0.6, 2.5)
	putHostModel(t, db, "kimi-k9")
	quét := func() {
		t.Helper()
		if _, err := SweepAutoAlias(db); err != nil {
			t.Fatalf("quét: %v", err)
		}
	}
	giáRa := func() float64 {
		t.Helper()
		r, err := ResolveForBilling(db, "kimi-k9")
		if err != nil {
			t.Fatalf("giải giá: %v", err)
		}
		return r.OutputPerMtok
	}
	quét()
	if got := giáRa(); got != 2_500_000 {
		t.Errorf("giá ra %v, muốn 2500000 của bản thinking", got)
	}

	if _, err := db.SQL().Exec(`DELETE FROM pricing_base`); err != nil {
		t.Fatal(err)
	}
	quét()
	if _, _, found := aliasOf(t, db, "kimi-k9"); found || giáRa() != 0 {
		t.Error("biến thể đã mất giá mà hàng tự map còn đứng")
	}

	putBase(t, db, "models.dev", "kimi-k9-thinking", 0.6, 2.5)
	if err := SetAlias(db, "kimi-k9", "kimi-k9-thinking", ""); err != nil {
		t.Fatalf("khai tên gọi khác: %v", err)
	}
	if removed, err := BlockAlias(db, "kimi-k9"); err != nil || !removed {
		t.Fatalf("bỏ hàng: removed=%v err=%v", removed, err)
	}
	quét()
	if _, origin, _ := aliasOf(t, db, "kimi-k9"); origin != AliasBlocked || giáRa() != 0 {
		t.Errorf("lượt quét dựng lại hàng người vận hành đã bỏ: xuất xứ %q", origin)
	}
}

// TestBoBiaMoLaKhongThay: bia mộ không còn hiện trên màn hình nên bỏ nó là
// không thấy, và nó phải nằm nguyên. Xoá nó đi là mở đường cho lượt quét dựng
// lại đúng hàng người vận hành đã bỏ.
func TestBoBiaMoLaKhongThay(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "qwen-image", 500_000, 2_000_000)
	putHostModel(t, db, "qwen-image-3.0-pro")
	if _, err := SweepAutoAlias(db); err != nil {
		t.Fatalf("quét: %v", err)
	}
	if removed, err := BlockAlias(db, "qwen-image-3.0-pro"); err != nil || !removed {
		t.Fatalf("bỏ hàng tự map: removed=%v err=%v", removed, err)
	}

	removed, err := BlockAlias(db, "qwen-image-3.0-pro")
	if err != nil || removed {
		t.Fatalf("bỏ một bia mộ: removed=%v err=%v, muốn không thấy", removed, err)
	}
	if _, origin, found := aliasOf(t, db, "qwen-image-3.0-pro"); !found || origin != AliasBlocked {
		t.Fatalf("bia mộ bị đổi thành %q (thấy %v)", origin, found)
	}
}

// TestTenGoiKhacKhongTroVeModelChuaCoGia: phép tra không lùi về tên gốc khi đích
// hỏng, nên một tên gọi khác trỏ về model chưa có giá là phục vụ miễn phí trong
// khi màn hình báo đã lưu.
func TestTenGoiKhacKhongTroVeModelChuaCoGia(t *testing.T) {
	db := newDB(t)
	err := SetAlias(db, "ten-moi", "khong-co-gia", "")
	if !errors.Is(err, ErrInvalidValue) {
		t.Fatalf("đích chưa có giá: err=%v, muốn ErrInvalidValue", err)
	}
	if _, _, found := aliasOf(t, db, "ten-moi"); found {
		t.Fatal("tên gọi khác trỏ về model chưa có giá vẫn được ghi")
	}
}

// TestTuMapGhiDuoiTenDayDu canh luật cứng rút ra từ phép canh va chạm: ghi dưới
// tên đã cắt hậu tố thì mọi biến thể cùng gốc bị hút vào và mất giá riêng.
func TestTuMapGhiDuoiTenDayDu(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "gemini-pro-latest", 1_250_000, 10_000_000)
	putBase(t, db, "models.dev", "gemini-pro-reasoning", 5_000_000, 40_000_000)
	putHostModel(t, db, "gemini-pro-agent")

	if _, err := SweepAutoAlias(db); err != nil {
		t.Fatalf("quét: %v", err)
	}
	if _, _, found := aliasOf(t, db, "gemini-pro"); found {
		t.Fatal("hàng tự map ghi dưới tên đã cắt hậu tố, nó sẽ hút mọi biến thể cùng gốc")
	}
	if _, _, found := aliasOf(t, db, "gemini-pro-agent"); !found {
		t.Fatal("không có hàng nào dưới tên đầy đủ")
	}
	// Model có giá riêng phải giữ nguyên giá riêng.
	got, err := Resolve(db, "gemini-pro-reasoning")
	if err != nil {
		t.Fatalf("giải giá model có giá riêng: %v", err)
	}
	if want := usdToMicro(40_000_000); got.OutputPerMtok != want {
		t.Fatalf("model có giá riêng bị hút về %v, muốn %v", got.OutputPerMtok, want)
	}
}

// TestQuetKeModelPhaiPhucVuMienPhi canh cái danh sách người vận hành cần thấy.
func TestQuetKeModelPhaiPhucVuMienPhi(t *testing.T) {
	db := newDB(t)
	putHostModel(t, db, "bao-an")

	report, err := SweepAutoAlias(db)
	if err != nil {
		t.Fatalf("quét: %v", err)
	}
	if len(report.Skipped) != 1 || report.Skipped[0] != "bao-an" {
		t.Fatalf("danh sách phục vụ miễn phí = %v, muốn đúng bao-an", report.Skipped)
	}
	if len(report.Added) != 0 {
		t.Fatalf("map bừa %+v khi không có ứng viên nào", report.Added)
	}
	if got, err := ResolveForBilling(db, "bao-an"); err != nil || !got.IsFree() {
		t.Fatalf("model không map được phải đi đường miễn phí: %+v %v", got, err)
	}
}

// TestLyDoTuMapDocDuoc canh rằng một hàng tự map tự giải thích được.
func TestLyDoTuMapDocDuoc(t *testing.T) {
	db := newDB(t)
	putBase(t, db, "models.dev", "qwen-image", 500_000, 2_000_000)
	putHostModel(t, db, "qwen-image-3.0-pro")
	if _, err := SweepAutoAlias(db); err != nil {
		t.Fatalf("quét: %v", err)
	}
	var note, reason string
	if err := db.SQL().QueryRow(
		`SELECT note, auto_reason FROM pricing_alias WHERE alias = ?`,
		"qwen-image-3.0-pro").Scan(&note, &reason); err != nil {
		t.Fatalf("đọc lý do: %v", err)
	}
	if !strings.Contains(note, "họ qwen") || !strings.Contains(note, "image") {
		t.Fatalf("câu lý do không nói được họ và định dạng: %q", note)
	}
	if !strings.Contains(reason, `"pool_size"`) {
		t.Fatalf("lý do dạng máy đọc thiếu số liệu: %q", reason)
	}
}

// TestQuetTrenDuLieuThat chạy trọn lượt quét trên một BẢN SAO tệp dữ liệu thật
// và canh đúng cái phép đo đã dùng để duyệt thuật toán: model đang có giá không
// đổi một chữ, model chưa có giá thì hoặc có đích hoặc đi đường miễn phí.
//
// Đặt MKP_PRICING_DB trỏ tới bản sao để chạy.
func TestQuetTrenDuLieuThat(t *testing.T) {
	path := os.Getenv("MKP_PRICING_DB")
	if path == "" {
		t.Skip("đặt MKP_PRICING_DB=<bản sao mkp.db> để chạy")
	}
	db, errOpen := store.Open(path)
	if errOpen != nil {
		t.Fatalf("mở bản sao: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	served, errServed := servedModels(db)
	if errServed != nil {
		t.Fatal(errServed)
	}
	if len(served) == 0 {
		t.Skip("bản sao không có model nào máy chủ phục vụ")
	}

	before := map[string]string{}
	var unpriced []string
	for _, model := range served {
		if r, err := Resolve(db, model); err == nil {
			before[model] = r.Origin + "|" + r.Matched
		} else {
			unpriced = append(unpriced, model)
		}
	}

	report, errSweep := SweepAutoAlias(db)
	if errSweep != nil {
		t.Fatalf("quét: %v", errSweep)
	}
	for _, m := range report.Added {
		t.Logf("  map  %-28s → %-24s %s", m.Model, m.Target, m.Reason())
	}
	for _, m := range report.Skipped {
		t.Logf("  free %-28s không có ứng viên, phục vụ miễn phí", m)
	}

	changed := 0
	for model, was := range before {
		r, err := Resolve(db, model)
		if err != nil {
			t.Errorf("model %q đang có giá nay giải không được: %v", model, err)
			continue
		}
		if now := r.Origin + "|" + r.Matched; now != was {
			t.Errorf("model %q đổi giá vì lượt quét: %q thành %q", model, was, now)
			changed++
		}
	}
	nowPriced := 0
	for _, model := range unpriced {
		if _, err := Resolve(db, model); err == nil {
			nowPriced++
		} else if got, errFree := ResolveForBilling(db, model); errFree != nil || !got.IsFree() {
			t.Errorf("model %q không map được mà cũng không đi đường miễn phí", model)
		}
	}
	t.Logf("%d model phục vụ, %d đang có giá và %d giữ nguyên, %d chưa có giá và %d vừa có đích",
		len(served), len(before), len(before)-changed, len(unpriced), nowPriced)

	// Lượt quét thứ hai trên cùng dữ liệu không được ghi thêm gì.
	again, errAgain := SweepAutoAlias(db)
	if errAgain != nil {
		t.Fatalf("quét lần hai: %v", errAgain)
	}
	if len(again.Added) != 0 || len(again.Cleared) != 0 {
		t.Errorf("lượt quét không luỹ đẳng: thêm %+v, dọn %v", again.Added, again.Cleared)
	}
}
