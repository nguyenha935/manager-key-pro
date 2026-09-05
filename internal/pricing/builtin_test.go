package pricing

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func newBuiltinDB(t *testing.T) *store.DB {
	t.Helper()
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "builtin.db"))
	if errOpen != nil {
		t.Fatalf("open: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// DB TRẮNG — chưa sync nguồn nào. Đây là hình dạng của một máy vừa cài, và cũng
// là hình dạng khi cả ba nguồn giá lỗi.
//
// Trước bản này chỉ 3 tên có giá, nên đo trên DB thật: 12.689/33.512 lượt trong
// 7 ngày (38%) sẽ tính 0. 9Router không có lỗ này vì nó ship 101 tên + 51
// pattern; bảng builtin.go là chỗ mkp học đúng cái đó.
func TestBuiltinPricesRealTrafficWithoutAnySync(t *testing.T) {
	db := newBuiltinDB(t)

	// Đúng 14 model đo được trên DB thật trong 7 ngày.
	served := []string{
		"claude-opus-5", "claude-opus-5-thinking", "gpt-5.6-sol", "glm-5.3",
		"claude-fable-5", "glm-5.3-flash", "claude-opus-4-8-thinking",
		"ZHIPU/GLM-5.3", "gpt-5.6-terra", "claude-opus-4-8", "gpt-5.5",
		"gpt-5.6-luna", "claude-sonnet-4.5", "gemini-3.7-flash-high",
	}
	for _, model := range served {
		resolved, errResolve := Resolve(db, model)
		if errResolve != nil {
			t.Errorf("%s: chưa có giá dù DB trắng phải có đáy đỡ (origin %q)", model, resolved.Origin)
			continue
		}
		if resolved.InputPerMtok <= 0 || resolved.OutputPerMtok <= 0 {
			t.Errorf("%s: giá %v/%v — đáy đỡ phải nêu cả hai chiều",
				model, resolved.InputPerMtok, resolved.OutputPerMtok)
		}
	}
}

// Tầng phục vụ có giá RIÊNG phải thắng, kể cả khi nguồn ngoài chỉ niêm yết model
// gốc. gpt-5.1-codex-high là 8,00/32,00 còn gpt-5.1-codex là 1,25/10,00: để tên
// đã cắt hậu tố lấy giá gốc là thu thiếu 6,4 lần. 9Router ghi rõ điều này trong
// VARIANT_SUFFIXES; bản mkp trước cắt -high nên làm đúng cái nó cấm.
func TestTierNameOutranksBaseRowOfStrippedName(t *testing.T) {
	db := newBuiltinDB(t)

	// Nguồn ngoài CHỈ niêm yết model gốc — đúng như pricing_base thật.
	in, out := 1.25, 10.0
	if errUpsert := db.PricingBase().ReplaceSource("models.dev", []store.PricingBase{{
		Source: "models.dev", Model: "gpt-5.1-codex",
		InputPerMtok: &in, OutputPerMtok: &out, SyncedAt: store.Now(),
	}}); errUpsert != nil {
		t.Fatalf("seed base: %v", errUpsert)
	}

	resolved, errResolve := Resolve(db, "gpt-5.1-codex-high")
	if errResolve != nil {
		t.Fatalf("gpt-5.1-codex-high chưa có giá: %v", errResolve)
	}
	if resolved.Origin != "default:tier" {
		t.Errorf("origin = %q, muốn \"default:tier\" — tầng phải thắng hàng base của tên đã cắt", resolved.Origin)
	}
	if got := resolved.InputPerMtok; got != usdPerMtokToMicro(8.00) {
		t.Errorf("giá vào = %v, muốn %v (8,00 USD) — đang tính theo giá model gốc là thu thiếu 6,4 lần",
			got, usdPerMtokToMicro(8.00))
	}

	// Model gốc vẫn phải lấy giá nguồn ngoài, không bị pattern tầng chiếm.
	base, errBase := Resolve(db, "gpt-5.1-codex")
	if errBase != nil {
		t.Fatalf("gpt-5.1-codex: %v", errBase)
	}
	if base.Origin != "base:models.dev" {
		t.Errorf("model gốc có origin %q, muốn \"base:models.dev\"", base.Origin)
	}
}

// Ngược lại: pattern chỉ nêu HỌ model là SÀN, không được chiếm chỗ giá thật của
// tên đã cắt hậu tố. gemini-3.7-flash niêm yết 0,75/3,75 còn glob "gemini-*" là
// 0,50/3,00 — lấy sàn là thu thiếu 1,5 lần dù đã có số thật.
func TestFamilyPatternIsFloorNotOverride(t *testing.T) {
	db := newBuiltinDB(t)

	in, out := 0.75, 3.75
	if errUpsert := db.PricingBase().ReplaceSource("models.dev", []store.PricingBase{{
		Source: "models.dev", Model: "gemini-3.7-flash",
		InputPerMtok: &in, OutputPerMtok: &out, SyncedAt: store.Now(),
	}}); errUpsert != nil {
		t.Fatalf("seed base: %v", errUpsert)
	}

	resolved, errResolve := Resolve(db, "gemini-3.7-flash-high")
	if errResolve != nil {
		t.Fatalf("gemini-3.7-flash-high: %v", errResolve)
	}
	if resolved.Origin != "base:models.dev" {
		t.Errorf("origin = %q, muốn \"base:models.dev\" — giá thật phải thắng glob họ", resolved.Origin)
	}
	if got := resolved.InputPerMtok; got != usdPerMtokToMicro(0.75) {
		t.Errorf("giá vào = %v, muốn %v (0,75 USD)", got, usdPerMtokToMicro(0.75))
	}
}

// Neo hai đầu: pattern không được khớp tên dài hơn ở giữa.
func TestBuiltinPatternAnchorsBothEnds(t *testing.T) {
	cases := []struct {
		pattern, model string
		want           bool
	}{
		{"gemini-*-flash", "gemini-3.7-flash", true},
		{"gemini-*-flash", "gemini-3.7-flash-high", false},
		{"claude-opus-*", "claude-opus-5", true},
		{"claude-opus-*", "my-claude-opus-5", false},
		{"*-codex", "gpt-5.1-codex", true},
		{"*-codex", "gpt-5.1-codex-high", false},
		{"gpt-4o", "gpt-4o", true},
		{"gpt-4o", "gpt-4o-mini", false},
		{"*-codex-mini-*", "gpt-5.1-codex-mini-2025", true},
	}
	for _, tc := range cases {
		if got := matchBuiltinPattern(tc.pattern, tc.model); got != tc.want {
			t.Errorf("match(%q, %q) = %v, muốn %v", tc.pattern, tc.model, got, tc.want)
		}
	}
}
