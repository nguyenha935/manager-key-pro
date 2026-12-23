package core

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
)

// TestRequestDaiChotTheoBacGia đi trọn đường nhận, chạy, chốt: request có tổng
// token vào vượt ngưỡng tính cả request theo bậc, nhân hệ số như mọi request, và
// ảnh chụp đơn giá của dòng chốt nói được bậc nào đã áp.
func TestRequestDaiChotTheoBacGia(t *testing.T) {
	h := newHarness(t)
	for _, cau := range []string{
		`DELETE FROM pricing`,
		`INSERT INTO pricing_base (source, model, input_per_mtok, output_per_mtok, cached_per_mtok, is_publisher, synced_at)
		 VALUES ('models.dev', '` + testModel + `', 2, 10, 0.1, 1, 1)`,
		`INSERT INTO pricing_base_tiers (source, model, above_tokens, input_per_mtok, output_per_mtok, cached_per_mtok)
		 VALUES ('models.dev', '` + testModel + `', 272000, 4, 15, 0.2)`,
	} {
		if _, err := h.db.SQL().Exec(cau); err != nil {
			t.Fatal(err)
		}
	}
	h.setMult(pricing.ScopeKey, h.keyID, 0.5)
	credit := int64(10_000_000_000)
	h.attach(plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &credit})

	for _, c := range []struct {
		id       string
		vao, dem int64
		muon     int64
		bac      int64
	}{
		// 172.000 × 2 + 100.000 × 0,1 + 200 × 10 = 356.000, nửa giá.
		{"r-dung-nguong", 172_000, 100_000, 178_000, 0},
		// 172.001 × 4 + 100.000 × 0,2 + 200 × 15 = 711.004, nửa giá.
		{"r-vuot", 172_001, 100_000, 355_502, 272_000},
	} {
		h.admit(c.id, true, `{}`)
		h.picked(c.id, "claude:oauth:abc")
		h.chunk(c.id, 0, frameStart(c.vao, c.dem))
		h.chunk(c.id, 1, frameText("chào bạn"))
		h.chunk(c.id, 2, frameDelta(200))
		h.chunk(c.id, 3, frameStop)

		if got := h.settledCost(c.id); got != c.muon {
			t.Errorf("%s: chốt %d micro, muốn %d", c.id, got, c.muon)
		}
		var raw string
		if err := h.db.SQL().QueryRow(
			`SELECT rate_json FROM settlements WHERE request_id = ?`, c.id).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		rate, _ := pricing.ParseSnapshot(raw)
		var bac int64
		if rate.Applied != nil {
			bac = rate.Applied.Above
		}
		if bac != c.bac {
			t.Errorf("%s: ảnh chụp ghi bậc %d, muốn %d", c.id, bac, c.bac)
		}
	}
}
