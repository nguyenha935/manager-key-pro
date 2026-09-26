package portal

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
)

// PHẠM VI TRẦN PHẢI NẰM TRONG KHOÁ GỘP CỦA QUẦY BÁN.
//
// credViewsOf gộp những trần trùng nhau để người mua không đọc năm dòng giống
// hệt. Khoá gộp cũ là (nhà cung cấp, đại lượng, con số, cửa sổ) — KHÔNG có phạm
// vi. Nên một gói ghim hai credential cùng đại lượng, cùng con số, cùng cửa sổ,
// một dòng riêng và một dòng chung, sẽ hiện ra MỘT dòng, và lời hứa của dòng bị
// bỏ không bao giờ tới mắt người mua.
//
// Đó là lỗi lặng đắt nhất trong nhóm này: hai món hàng khác nhau hiện lên giống
// nhau tới từng chữ số.
func TestPhamViNamTrongKhoaGopCuaQuay(t *testing.T) {
	views := credViewsOf([]plans.Credential{
		{AccountRef: "claude:claude:apikey:a1", CapDimension: plans.DimensionToken,
			CapAmount: 1_000_000, CapWindowHours: 0, CapScope: plans.ScopePerBuyer},
		{AccountRef: "claude:claude:apikey:a2", CapDimension: plans.DimensionToken,
			CapAmount: 1_000_000, CapWindowHours: 0, CapScope: plans.ScopeShared},
	})
	if len(views) != 1 {
		t.Fatalf("gom được %d nhà cung cấp, muốn 1", len(views))
	}
	if len(views[0].Caps) != 2 {
		t.Fatalf("hiện %d dòng trần, muốn 2: hai phạm vi khác nhau bị gộp thành một",
			len(views[0].Caps))
	}
	// Và mỗi dòng phải nói đúng phạm vi của chính nó.
	sốChung := 0
	for _, k := range views[0].Caps {
		if k.Shared {
			sốChung++
		}
	}
	if sốChung != 1 {
		t.Fatalf("có %d dòng khai dùng chung, muốn 1", sốChung)
	}
}

// TestTranTrungHoanToanVanGop: phép gộp vẫn phải làm việc của nó. Thêm phạm vi
// vào khoá mà làm mọi dòng thành riêng biệt thì người mua lại đọc năm dòng
// giống hệt, tức sửa một lỗi bằng cách mở lại lỗi cũ.
func TestTranTrungHoanToanVanGop(t *testing.T) {
	views := credViewsOf([]plans.Credential{
		{AccountRef: "claude:claude:apikey:a1", CapDimension: plans.DimensionToken,
			CapAmount: 1_000_000, CapScope: plans.ScopeShared},
		{AccountRef: "claude:claude:apikey:a2", CapDimension: plans.DimensionToken,
			CapAmount: 1_000_000, CapScope: plans.ScopeShared},
	})
	if len(views) != 1 || len(views[0].Caps) != 1 {
		t.Fatalf("hai trần trùng hoàn toàn phải gộp thành một dòng, nhận %d nhà cung cấp / %d dòng trần",
			len(views), len(views[0].Caps))
	}
	if views[0].Count != 2 {
		t.Fatalf("đếm được %d credential, muốn 2", views[0].Count)
	}
}

// TestPhamViRongVaRiengLaMotDong: rỗng phải chuẩn hoá về riêng TRƯỚC khi vào
// khoá, nếu không hai chuỗi khác nhau cùng nghĩa sẽ thành hai dòng.
func TestPhamViRongVaRiengLaMotDong(t *testing.T) {
	views := credViewsOf([]plans.Credential{
		{AccountRef: "codex:c1", CapDimension: plans.DimensionRequest,
			CapAmount: 500, CapScope: ""},
		{AccountRef: "codex:c2", CapDimension: plans.DimensionRequest,
			CapAmount: 500, CapScope: plans.ScopePerBuyer},
	})
	if len(views) != 1 || len(views[0].Caps) != 1 {
		t.Fatalf("phạm vi rỗng và per_buyer là một nghĩa nên phải gộp, nhận %d / %d",
			len(views), len(views[0].Caps))
	}
	if views[0].Caps[0].Shared {
		t.Fatalf("dòng phạm vi riêng bị khai là dùng chung")
	}
}
