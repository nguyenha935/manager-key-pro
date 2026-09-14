package pricing

import (
	"os"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestHeSoTrenDuLieuThat đọc bảng hệ số của một BẢN SAO dữ liệu thật và canh
// phép nhân chồng ra đúng con số mà đường chốt tiền sẽ dùng.
//
// Nó bù cho chỗ phép kiểm e2e không với tới được: e2e chứng minh finalize gọi
// EffectiveMultiplier với đủ ba tham số, còn phép kiểm này chứng minh chính
// bảng dữ liệu thật cho ra con số người vận hành mong đợi.
//
// Đặt MKP_PRICING_DB trỏ tới bản sao để chạy.
func TestHeSoTrenDuLieuThat(t *testing.T) {
	path := os.Getenv("MKP_PRICING_DB")
	if path == "" {
		t.Skip("đặt MKP_PRICING_DB=<bản sao mkp.db> để chạy")
	}
	db, errOpen := store.Open(path)
	if errOpen != nil {
		t.Fatalf("mở bản sao: %v", errOpen)
	}
	defer func() { _ = db.Close() }()

	rows, errQuery := db.SQL().Query(
		`SELECT scope, scope_id, multiplier FROM price_multipliers ORDER BY scope, scope_id`)
	if errQuery != nil {
		t.Fatalf("đọc bảng hệ số: %v", errQuery)
	}
	defer func() { _ = rows.Close() }()

	found := 0
	for rows.Next() {
		var scope, scopeID string
		var want float64
		if err := rows.Scan(&scope, &scopeID, &want); err != nil {
			t.Fatal(err)
		}
		found++
		var got float64
		switch scope {
		case ScopeProvider:
			got = EffectiveMultiplier(db, scopeID, "", "")
		case ScopeUpstream:
			got = EffectiveMultiplier(db, "", scopeID, "")
		case ScopeKey:
			got = EffectiveMultiplier(db, "", "", scopeID)
		default:
			t.Errorf("phạm vi lạ trong bảng: %q", scope)
			continue
		}
		if got != want {
			t.Errorf("hệ số %s/%s: phép giải ra %v, bảng ghi %v", scope, scopeID, got, want)
			continue
		}
		t.Logf("  %-10s %-34s hệ số %v", scope, scopeID, got)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if found == 0 {
		t.Skip("bản sao chưa đặt hệ số nào")
	}
	t.Logf("%d hệ số trong bảng, tất cả giải ra đúng con số đã đặt", found)
}
