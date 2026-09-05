package pricing

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// livePricingCopy là bản copy DB thật DÀNH RIÊNG cho test này.
//
// KHÔNG dùng /tmp/mkp-migrate-test/mkp.db: thư mục đó là fixture của
// TestMigrateLiveDatabaseCopy (một snapshot schema v2 để chạy migration lên).
// Ghi DB hiện hành vào đó là phá fixture của test khác — đã xảy ra một lần.
const livePricingCopy = "/tmp/mkp-pricing-test/mkp.db"

// seedBase nạp đúng những tên model mà nguồn giá THẬT có, để test không phụ
// thuộc file DB nào.
func seedBase(t *testing.T, db *store.DB) {
	t.Helper()
	rows := []store.PricingBase{
		// Tên gốc: host phục vụ chúng dưới dạng có tầng phục vụ.
		{Model: "gemini-3-flash", InputPerMtok: floatPtr(0.5), OutputPerMtok: floatPtr(3)},
		{Model: "gemini-3.1-pro", InputPerMtok: floatPtr(2), OutputPerMtok: floatPtr(12)},
		{Model: "gemini-3.5-flash", InputPerMtok: floatPtr(1.5), OutputPerMtok: floatPtr(9)},
		{Model: "gemini-3.6-flash", InputPerMtok: floatPtr(1.5), OutputPerMtok: floatPtr(9)},
		{Model: "gemini-3.7-flash", InputPerMtok: floatPtr(1.5), OutputPerMtok: floatPtr(9)},
		{Model: "gemini-3.1-flash-lite", InputPerMtok: floatPtr(0.25), OutputPerMtok: floatPtr(1)},
		{Model: "gemini-3.1-flash-image", InputPerMtok: floatPtr(0.5), OutputPerMtok: floatPtr(3)},
		{Model: "gpt-oss-120b", InputPerMtok: floatPtr(0.15), OutputPerMtok: floatPtr(0.6)},
		{Model: "claude-fable-5", InputPerMtok: floatPtr(10), OutputPerMtok: floatPtr(50)},
		// Nguồn ghi bằng dấu gạch, host gọi bằng dấu chấm.
		{Model: "claude-opus-4-8", InputPerMtok: floatPtr(5), OutputPerMtok: floatPtr(25)},
		{Model: "claude-sonnet-4-6", InputPerMtok: floatPtr(3), OutputPerMtok: floatPtr(15)},
	}
	if errReplace := db.PricingBase().ReplaceSource("models.dev", rows); errReplace != nil {
		t.Fatalf("seed pricing_base: %v", errReplace)
	}
}

// Cậu báo: "Các mã gemini chưa so khớp để nhận giá được." Đúng — host phục vụ
// tên có TẦNG PHỤC VỤ ("gemini-3.5-flash-low", "gpt-oss-120b-medium") còn nguồn
// giá niêm yết dưới tên gốc ("gemini-3.5-flash"), nên mọi model gemini của host
// rơi vào "chưa có giá" và bị tính 0.
//
// Đây là danh sách host trả về ở /v1/models lúc kiểm chứng — mỗi cái phải ra giá.
func TestServedModelsAllResolveWithSeededSources(t *testing.T) {
	db := pricingTestDB(t)
	seedBase(t, db)

	served := []string{
		"gemini-3-flash", "gemini-3-flash-agent", "gemini-3.1-flash-image",
		"gemini-3.1-flash-lite", "gemini-3.1-pro-low", "gemini-3.5-flash-extra-low",
		"gemini-3.5-flash-low", "gemini-3.6-flash-high", "gemini-3.7-flash-high",
		"gpt-oss-120b-medium",
		"claude-fable-5", "claude-opus-4.8", "claude-opus-4-8",
		"claude-opus-4-8-thinking", "claude-sonnet-4-6",
	}
	// gemini-pro-agent không có tên gốc nào trong nguồn.
	//
	// ĐỔI KỲ VỌNG, có chủ đích: trước đây nó phải báo unpriced. Nay bảng đáy đỡ
	// builtin.go có glob theo HỌ ("gemini-*"), nên nó ra giá sàn với origin
	// "default". Đó đúng là điều 9Router làm — PATTERN_PRICING của nó cũng có
	// "gemini-*" — và đối với một hệ đang thu tiền thật thì tính giá sàn của đúng
	// họ model tốt hơn tính 0: hàng unpriced là mất tiền, còn sàn thì nhìn thấy
	// được ở cột nguồn và sửa được bằng giá admin.
	//
	// Điều bất biến KHÔNG đổi: tên không thuộc họ nào cả thì vẫn phải unpriced —
	// đáy đỡ là bảng có thật, không phải chỗ bịa giá. Xem unknownFamily dưới.
	unpricedExpected := map[string]bool{}
	served = append(served, "gemini-pro-agent")

	for _, model := range served {
		resolved, errResolve := Resolve(db, model)
		if unpricedExpected[model] {
			if errResolve == nil {
				t.Errorf("%s: khong co gia trong nguon ma lai ra %v — vo gia model khac",
					model, resolved.Origin)
			}
			continue
		}
		if errResolve != nil {
			t.Errorf("%s: unpriced — trang bang gia se hien 0", model)
			continue
		}
		if resolved.InputPerMtok <= 0 || resolved.OutputPerMtok <= 0 {
			t.Errorf("%s: gia 0 (origin %s)", model, resolved.Origin)
		}
	}

	// Tên không thuộc họ model nào: đáy đỡ KHÔNG được bịa giá cho nó.
	for _, unknownFamily := range []string{"aurora-vx-1", "tenkhonghieu-9"} {
		if resolved, errResolve := Resolve(db, unknownFamily); errResolve == nil {
			t.Errorf("%s: ra gia %v (origin %q) — day do chi duoc phu cac ho model co that",
				unknownFamily, resolved.InputPerMtok, resolved.Origin)
		}
	}
}

// Giá phải là giá của ĐÚNG tên gốc, không phải của model gần giống.
func TestServedTierResolvesToItsOwnBaseName(t *testing.T) {
	db := pricingTestDB(t)
	seedBase(t, db)

	// gemini-3.5-flash-low → gemini-3.5-flash (1.5/9), KHÔNG phải gemini-3-flash (0.5/3).
	resolved, errResolve := Resolve(db, "gemini-3.5-flash-low")
	if errResolve != nil {
		t.Fatalf("gemini-3.5-flash-low: %v", errResolve)
	}
	if resolved.InputPerMtok != 1_500_000 {
		t.Errorf("gemini-3.5-flash-low input = %v, muon 1.500.000 micro (1,5 USD)", resolved.InputPerMtok)
	}
	// Giá admin cho ĐÚNG tầng đó phải thắng giá nguồn của tên gốc.
	if _, errExec := db.SQL().Exec(`INSERT INTO pricing
		(model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
		 cache_read_per_mtok, cache_write_per_mtok, hold_multiplier, updated_at)
		VALUES ('gemini-3.5-flash-low', 9000000, 9000000, 9000000, 0, 0, 1.5, 1)`); errExec != nil {
		t.Fatalf("seed admin price: %v", errExec)
	}
	again, errAgain := Resolve(db, "gemini-3.5-flash-low")
	if errAgain != nil {
		t.Fatalf("sau khi dat gia admin: %v", errAgain)
	}
	if again.Origin != "admin" || again.InputPerMtok != 9_000_000 {
		t.Errorf("gia admin cho tang cu the phai thang: origin=%s input=%v",
			again.Origin, again.InputPerMtok)
	}
}

// Kiểm lại trên DB thật khi có bản copy — bỏ qua khi không có.
func TestServedModelsResolveOnLiveCopy(t *testing.T) {
	if _, errStat := os.Stat(livePricingCopy); errStat != nil {
		t.Skipf("khong co ban copy DB tai %s", livePricingCopy)
	}
	work := filepath.Join(t.TempDir(), "mkp.db")
	raw, errRead := os.ReadFile(livePricingCopy)
	if errRead != nil {
		t.Fatalf("doc DB: %v", errRead)
	}
	if errWrite := os.WriteFile(work, raw, 0o600); errWrite != nil {
		t.Fatalf("ghi DB: %v", errWrite)
	}
	db, errOpen := store.Open(work)
	if errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	for _, model := range []string{
		"claude-fable-5", "claude-opus-5", "claude-sonnet-5",
		"gemini-3-flash", "gemini-3.1-pro-low", "gemini-3.5-flash-low",
		"gemini-3.6-flash-high", "gpt-oss-120b-medium",
	} {
		resolved, errResolve := Resolve(db, model)
		if errResolve != nil {
			t.Errorf("%s: unpriced tren DB that", model)
			continue
		}
		if resolved.InputPerMtok <= 0 {
			t.Errorf("%s: gia 0 tren DB that (origin %s)", model, resolved.Origin)
		}
	}
}
