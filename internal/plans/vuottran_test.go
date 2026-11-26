package plans

import "testing"

// Dòng vượt trần phải nói ra phần vượt. Cổng nhận cho chạy khi dòng còn chỗ và
// lượt cuối được tính trọn, nên phần đã dùng có thể lớn hơn trần.
func TestDongVuotTranNoiRaPhanVuot(t *testing.T) {
	total := int64(1_000)
	vượt := toLineView(KeyPackage{Dimension: DimensionCredit, QuotaMode: ModeLifetime,
		TotalAmount: &total, UsedRaw: 1_250, Status: StatusActive}, 1)
	if vượt.Over != 250 || vượt.UsedPercent != 100 || *vượt.Remaining != 0 {
		t.Fatalf("dòng vượt: over %d, phần trăm %d, còn %d; muốn 250 / 100 / 0",
			vượt.Over, vượt.UsedPercent, *vượt.Remaining)
	}
	chưa := toLineView(KeyPackage{Dimension: DimensionCredit, QuotaMode: ModeLifetime,
		TotalAmount: &total, UsedRaw: 1_000, Status: StatusActive}, 1)
	if chưa.Over != 0 {
		t.Fatalf("dòng chạm đúng trần mà báo vượt %d", chưa.Over)
	}
}
