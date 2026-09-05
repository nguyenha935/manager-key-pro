package pricing_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/billing"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Hai vế của cùng một quyết định về bảng `pricing`, giữ cạnh nhau vì sửa vế này
// bằng cách phá vế kia là đúng cái đã xảy ra:
//
//  1. KHÔNG AI đặt giá thay admin. Bảng rỗng thì giá phải rơi về pricing_base
//     (giá sync từ nhà cung cấp) — đó là ý muốn đã nói rõ: "giá model phải là giá
//     được sync".
//  2. NHƯNG khi admin THẬT SỰ đặt một giá, giá đó phải thắng, kể cả khi nguồn sync
//     đang niêm yết con số khác. Đó là điểm khác duy nhất giữa "sổ tay của admin"
//     và một cache.
func TestSyncedPriceServesUntilAdminStatesOne(t *testing.T) {
	db, errOpen := store.Open(filepath.Join(t.TempDir(), "tier.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	defer db.Close()

	in, out := 5.0, 25.0
	if errBase := db.PricingBase().ReplaceSource("litellm", []store.PricingBase{{
		Source: "litellm", Model: "claude-opus-5",
		InputPerMtok: &in, OutputPerMtok: &out,
		IsPublisher: true, SyncedAt: store.Now(),
	}}); errBase != nil {
		t.Fatalf("seed pricing_base: %v", errBase)
	}

	// Vế 1: chưa ai đặt gì → dùng giá sync, và nhãn nói rõ nó đến từ đâu.
	resolved, errResolve := pricing.Resolve(db, "claude-opus-5")
	if errResolve != nil {
		t.Fatalf("Resolve khi bang pricing rong: %v", errResolve)
	}
	if resolved.Origin != "base:litellm" {
		t.Errorf("origin = %q, muon base:litellm — bang pricing rong phai roi ve gia sync", resolved.Origin)
	}
	if resolved.InputPerMtok != 5_000_000 || resolved.OutputPerMtok != 25_000_000 {
		t.Errorf("gia sync = %v/%v, muon 5000000/25000000", resolved.InputPerMtok, resolved.OutputPerMtok)
	}

	// Vế 2: admin đặt tay → giá admin thắng giá sync.
	if errSet := billing.UpdatePrice(db, billing.Price{
		Model: "claude-opus-5", InputPerMtok: 9_000_000, OutputPerMtok: 40_000_000,
		ReasoningPerMtok: 40_000_000, HoldMultiplier: 1.5,
	}); errSet != nil {
		t.Fatalf("UpdatePrice: %v", errSet)
	}
	resolved, errResolve = pricing.Resolve(db, "claude-opus-5")
	if errResolve != nil {
		t.Fatalf("Resolve sau khi admin dat gia: %v", errResolve)
	}
	if resolved.Origin != "admin" {
		t.Errorf("origin = %q, muon admin — gia admin dat phai thang gia sync", resolved.Origin)
	}
	if resolved.InputPerMtok != 9_000_000 || resolved.OutputPerMtok != 40_000_000 {
		t.Errorf("gia admin = %v/%v, muon 9000000/40000000", resolved.InputPerMtok, resolved.OutputPerMtok)
	}

	// Và xoá đi thì quay lại giá sync, không mắc kẹt ở con số đã đặt.
	if errDel := billing.DeletePrice(db, "claude-opus-5"); errDel != nil {
		t.Fatalf("DeletePrice: %v", errDel)
	}
	resolved, errResolve = pricing.Resolve(db, "claude-opus-5")
	if errResolve != nil && !errors.Is(errResolve, pricing.ErrUnpriced) {
		t.Fatalf("Resolve sau khi xoa gia admin: %v", errResolve)
	}
	if resolved.Origin != "base:litellm" {
		t.Errorf("origin sau khi xoa = %q, muon base:litellm", resolved.Origin)
	}
}
