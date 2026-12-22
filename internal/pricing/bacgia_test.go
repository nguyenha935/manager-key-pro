package pricing

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// Bậc giá của request dài: nhà cung cấp niêm yết một bộ giá khác cho request có
// tổng token vào vượt một ngưỡng, và tính CẢ request theo bộ giá ấy.

// giaBac là khối cost đúng khuôn models.dev, đọc ngày 2026-12-22.
const giaBac = `{"input":2,"output":10,"cache_read":0.1,"cache_write":2.5,
	"tiers":[{"input":4,"output":15,"cache_read":0.2,"cache_write":5,"tier":{"type":"context","size":272000}}],
	"context_over_200k":{"input":4,"output":15,"cache_read":0.2,"cache_write":5}}`

func khoiModelsDev(cost string) string {
	return `{"openai":{"models":{"gpt-dai":{"cost":` + cost + `}}}}`
}

// dongBo chạy một lượt đồng bộ với nội dung cho sẵn; nguồn không nêu trả danh
// mục có một model không liên quan.
func dongBo(t *testing.T, db *store.DB, bodies map[string]string) {
	t.Helper()
	answers := map[string]string{
		sourceURL(t, "models.dev"): `{"openai":{"models":{"khac":{"cost":{"input":1,"output":1}}}}}`,
		sourceURL(t, "litellm"):    `{"khac":{"input_cost_per_token":0.000001,"output_cost_per_token":0.000001}}`,
		sourceURL(t, "openrouter"): `{"data":[{"id":"khac","pricing":{"prompt":"0.000001","completion":"0.000001"}}]}`,
	}
	for id, body := range bodies {
		answers[sourceURL(t, id)] = body
	}
	stubFetch(t, answers)
	report, err := SyncAll(context.Background(), db)
	if err != nil || len(report.Errors) != 0 {
		t.Fatalf("đồng bộ: %v %v", err, report.Errors)
	}
}

// TestBacGiaTheoTongTokenVao: dưới ngưỡng và đúng ngưỡng tính giá thường, vượt
// ngưỡng tính cả request theo bậc. Tổng gồm cả phần đọc và ghi cache.
func TestBacGiaTheoTongTokenVao(t *testing.T) {
	db := newDB(t)
	dongBo(t, db, map[string]string{"models.dev": khoiModelsDev(giaBac)})
	rate := giaiGia(t, db, "gpt-dai").Rate

	for _, c := range []struct {
		ten           string
		vao, doc, ghi int64
		bac           bool
	}{
		{ten: "dưới ngưỡng", vao: 100_000, doc: 100_000, ghi: 71_999},
		{ten: "đúng ngưỡng", vao: 100_000, doc: 100_000, ghi: 72_000},
		{ten: "vượt ngưỡng một token, nhờ phần cache", vao: 100_000, doc: 100_000, ghi: 72_001, bac: true},
		{ten: "vượt ngưỡng, chỉ có token vào", vao: 300_000, bac: true},
	} {
		in, out, doc, ghi := 2.0, 10.0, 0.1, 2.5
		if c.bac {
			in, out, doc, ghi = 4, 15, 0.2, 5
		}
		muon := roundMicro((float64(c.vao)*in + float64(c.doc)*doc + float64(c.ghi)*ghi + 1500*out) * 1.5)
		shape := tokens.Shape{UncachedInput: c.vao, CacheRead: c.doc, CacheWrite: c.ghi, Output: 1000, Reasoning: 500}
		if got := Cost(shape, rate, 1.5); got < muon-1 || got > muon+1 {
			t.Errorf("%s: tính %d micro, muốn %d", c.ten, got, muon)
		}
		chot, ok := ParseSnapshot(Snapshot(Resolved{Rate: rate.For(shape)}, 1.5, TokenRatio{}))
		if !ok || (chot.Applied != nil) != c.bac {
			t.Errorf("%s: ảnh chụp ghi bậc %+v", c.ten, chot.Applied)
		}
		if c.bac && (chot.Applied.Above != 272_000 || chot.Applied.InputPerMtok != 4_000_000) {
			t.Errorf("%s: bậc trong ảnh chụp = %+v", c.ten, chot.Applied)
		}
		// Dòng chốt cũ dựng lại được phép tính từ chính ảnh chụp của nó.
		if lai := Cost(shape, chot, 1.5); lai != Cost(shape, rate, 1.5) {
			t.Errorf("%s: dựng lại từ ảnh chụp ra %d", c.ten, lai)
		}
	}
}

// TestDocBacGiaTuNguon đọc hai khuôn khai bậc và mọi kiểu khai hỏng. Bậc hỏng chỉ
// mất chính nó: model vẫn có giá thường và cả danh mục vẫn đọc được.
func TestDocBacGiaTuNguon(t *testing.T) {
	const bac = `"input":4,"output":15`
	for _, c := range []struct{ ten, cost, muon string }{
		{"tiers thắng context_over_200k", giaBac, "272000:4/15"},
		{"chỉ có context_over_200k", `{"input":2,"output":10,"context_over_200k":{` + bac + `}}`, "200000:4/15"},
		{"hai bậc, xếp lại theo ngưỡng", `{"input":2,"output":10,"tiers":[{"input":8,"output":30,"tier":{"type":"context","size":500000}},{` + bac + `,"tier":{"type":"context","size":128000}}]}`, "128000:4/15 500000:8/30"},
		{"bậc chỉ nêu giá vào thì giá ra giữ của hàng", `{"input":2,"output":10,"tiers":[{"input":4,"tier":{"type":"context","size":200000}}]}`, "200000:4/10"},
		{"tiers không phải mảng", `{"input":2,"output":10,"tiers":{"a":1}}`, ""},
		{"ngưỡng là chữ", `{"input":2,"output":10,"tiers":[{` + bac + `,"tier":{"type":"context","size":"lớn"}}]}`, ""},
		{"ngưỡng 0", `{"input":2,"output":10,"tiers":[{` + bac + `,"tier":{"type":"context","size":0}}]}`, ""},
		{"giá âm", `{"input":2,"output":10,"tiers":[{"input":-4,"output":15,"tier":{"type":"context","size":200000}}]}`, ""},
		{"giá 0 cả hai chiều", `{"input":2,"output":10,"tiers":[{"input":0,"output":0,"tier":{"type":"context","size":200000}}]}`, ""},
		{"bậc loại khác", `{"input":2,"output":10,"tiers":[{` + bac + `,"tier":{"type":"time","size":200000}}]}`, ""},
		{"tiers hỏng thì lùi về context_over_200k", `{"input":2,"output":10,"tiers":[7],"context_over_200k":{` + bac + `}}`, "200000:4/15"},
		{"context_over_200k là chữ", `{"input":2,"output":10,"context_over_200k":"có"}`, ""},
	} {
		row := hangTheoTen(t, parseModelsDev, khoiModelsDev(c.cost))["gpt-dai"]
		canGia(t, c.ten, row, 2, 10)
		if got := chuBac(row); got != c.muon {
			t.Errorf("%s: bậc = %q, muốn %q", c.ten, got, c.muon)
		}
	}

	rows := hangTheoTen(t, parseLiteLLM, `{
	"gemini-dai":{"input_cost_per_token":2e-6,"output_cost_per_token":1.2e-5,"cache_read_input_token_cost":2e-7,
		"input_cost_per_token_above_200k_tokens":4e-6,"output_cost_per_token_above_200k_tokens":1.8e-5,
		"cache_read_input_token_cost_above_200k_tokens":4e-7,"cache_creation_input_token_cost_above_200k_tokens":5e-6,
		"input_cost_per_token_above_200k_tokens_priority":9e-6,"cache_creation_input_token_cost_above_1hr":8e-6},
	"hong":{"input_cost_per_token":1e-6,"output_cost_per_token":2e-6,"input_cost_per_token_above_128k_tokens":"đắt"}}`)
	g := rows["gemini-dai"]
	if chuBac(g) != "200000:4/18" {
		t.Fatalf("litellm: bậc = %q, muốn 200000:4/18", chuBac(g))
	}
	if b := g.Tiers[0]; b.CachedPerMtok == nil || b.CacheCreationPerMtok == nil ||
		fmt.Sprintf("%.3g %.3g", *b.CachedPerMtok, *b.CacheCreationPerMtok) != "0.4 5" {
		t.Fatalf("litellm: ô cache của bậc sai: %+v", b)
	}
	if chuBac(rows["hong"]) != "" {
		t.Fatalf("litellm: bậc hỏng vẫn được nhận: %q", chuBac(rows["hong"]))
	}
	canGia(t, "litellm bậc hỏng giữ giá thường", rows["hong"], 1, 2)
}

func chuBac(r BaseRow) string {
	var out []string
	for _, b := range r.Tiers {
		out = append(out, fmt.Sprintf("%d:%.4g/%.4g", b.Above, *b.InputPerMtok, *b.OutputPerMtok))
	}
	return strings.Join(out, " ")
}

// TestBacDiCungHangCuaNo: ba luật chọn giá (nhà phát hành trước, trung vị, mức
// cao nhất) hỏi "hàng này tính bao nhiêu cho một request dài như thế", nên bậc
// không bao giờ tách khỏi hàng đã khai nó.
func TestBacDiCungHangCuaNo(t *testing.T) {
	bac := func(r BaseRow, above int64, in, out float64) BaseRow {
		return r.withTiers([]BaseTier{{Above: above, InputPerMtok: &in, OutputPerMtok: &out}})
	}
	if got := mergeRows([]BaseRow{bac(giaHang(1, 1, false), 200_000, 9, 9), giaHang(2, 10, true)}); chuBac(got) != "" {
		t.Errorf("nhà phát hành không có bậc mà mang bậc của nhà bán lại: %q", chuBac(got))
	}
	// Ba nhà, hai nhà có bậc ở hai ngưỡng: ở mỗi ngưỡng lấy trung vị của giá mỗi
	// nhà tính cho request dài như thế.
	got := mergeRows([]BaseRow{
		giaHang(2, 10, false), bac(giaHang(2, 10, false), 200_000, 4, 15), bac(giaHang(3, 12, false), 272_000, 6, 18)})
	if chuBac(got) != "200000:3/12 272000:4/15" {
		t.Errorf("trung vị theo bậc = %q", chuBac(got))
	}

	// Giữa các danh mục: giá thường của litellm cao hơn bậc của models.dev ở ô
	// vào thì vẫn thắng ô ấy khi request dài.
	db := newDB(t)
	dongBo(t, db, map[string]string{
		"models.dev": khoiModelsDev(giaBac),
		"litellm":    `{"gpt-dai":{"input_cost_per_token":0.000005,"output_cost_per_token":0.00001}}`,
	})
	rate := giaiGia(t, db, "gpt-dai").Rate
	if len(rate.Tiers) != 1 || rate.Tiers[0].InputPerMtok != 5_000_000 || rate.Tiers[0].OutputPerMtok != 15_000_000 {
		t.Errorf("mức cao nhất theo bậc = %+v", rate.Tiers)
	}
}

// TestBacBienMatOLanDongBoSau: nguồn thôi niêm yết bậc thì request dài về giá
// thường. Bản plugin trước không biết bảng này: nó thay bảng giá thì bậc của các
// hàng nó xoá cũng phải mất theo.
func TestBacBienMatOLanDongBoSau(t *testing.T) {
	db := newDB(t)
	dongBo(t, db, map[string]string{"models.dev": khoiModelsDev(giaBac)})
	if got := giaiGia(t, db, "gpt-dai"); len(got.Tiers) != 1 {
		t.Fatalf("lượt đầu: %d bậc, muốn 1", len(got.Tiers))
	}
	dongBo(t, db, map[string]string{"models.dev": khoiModelsDev(`{"input":2,"output":10}`)})
	if got := giaiGia(t, db, "gpt-dai"); len(got.Tiers) != 0 {
		t.Fatalf("nguồn đã thôi niêm yết mà bậc còn: %+v", got.Tiers)
	}

	dongBo(t, db, map[string]string{"models.dev": khoiModelsDev(giaBac)})
	if _, err := db.SQL().Exec(`DELETE FROM pricing_base WHERE source = 'models.dev'`); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.SQL().QueryRow(`SELECT COUNT(*) FROM pricing_base_tiers`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("còn %d bậc mồ côi (%v)", n, err)
	}
}

// TestGiaAdminThayBac: giá vào hay giá ra người vận hành đặt là một giá phẳng.
// Đặt riêng một ô cache thì bậc còn, và ô ấy thắng ở mọi độ dài.
func TestGiaAdminThayBac(t *testing.T) {
	for ten, c := range map[string]struct {
		o   map[string]float64
		bac int
	}{
		"giá vào":   {map[string]float64{"input_per_mtok": 3_000_000}, 0},
		"giá ra":    {map[string]float64{"output_per_mtok": 3_000_000}, 0},
		"đủ giá":    {map[string]float64{"input_per_mtok": 3_000_000, "output_per_mtok": 3_000_000}, 0},
		"mỗi lượt":  {map[string]float64{"per_call_credit": 5000}, 0},
		"hold":      {map[string]float64{"hold_multiplier": 2}, 1},
		"đọc cache": {map[string]float64{"cache_read_per_mtok": 70_000}, 1},
	} {
		db := newDB(t)
		dongBo(t, db, map[string]string{"models.dev": khoiModelsDev(giaBac)})
		oAdmin(t, db, "gpt-dai", c.o)
		got := giaiGia(t, db, "gpt-dai")
		if len(got.Tiers) != c.bac {
			t.Errorf("%s: %d bậc, muốn %d", ten, len(got.Tiers), c.bac)
		}
		if ten == "đọc cache" && got.Tiers[0].CacheReadPerMtok != 70_000 {
			t.Errorf("ô đọc cache đã gõ không thắng ở bậc: %+v", got.Tiers[0])
		}
	}
}

// TestBacSuyOCacheTheoGiaVaoCuaBac: nguồn không nêu giá đọc cache thì ô ấy suy từ
// giá vào, và ở bậc thì suy từ giá vào của bậc.
func TestBacSuyOCacheTheoGiaVaoCuaBac(t *testing.T) {
	db := newDB(t)
	dongBo(t, db, map[string]string{"models.dev": khoiModelsDev(
		`{"input":2,"output":10,"context_over_200k":{"input":4,"output":15}}`)})
	got := giaiGia(t, db, "gpt-dai")
	if got.CacheReadPerMtok != 250_000 || got.Tiers[0].CacheReadPerMtok != 500_000 {
		t.Fatalf("đọc cache %v, ở bậc %v, muốn 250000 và 500000", got.CacheReadPerMtok, got.Tiers[0].CacheReadPerMtok)
	}
}
