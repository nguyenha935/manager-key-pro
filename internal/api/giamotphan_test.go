package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

func demHang(t *testing.T, app *App, cau string, args ...any) int {
	t.Helper()
	var n int
	if err := app.DB.SQL().QueryRow(cau, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestDatMotPhanGiaKhongBoTenGoiKhac là lỗi làm model thành miễn phí: lưu riêng
// hệ số hold hay một ô giá cho model đi qua tên gọi khác thì bản trước xoá luôn
// tên gọi khác, tức xoá nơi cấp giá, rồi trả 404 sau khi đã ghi.
func TestDatMotPhanGiaKhongBoTenGoiKhac(t *testing.T) {
	for _, origin := range []string{pricing.AliasAdmin, pricing.AliasAuto} {
		for ten, o := range map[string]struct {
			than string
			thu  func(pricing.Resolved) bool
		}{
			"hold":      {`"hold_multiplier":2`, func(r pricing.Resolved) bool { return r.HoldMultiplier == 2 && r.InputPerMtok == 5_000_000 }},
			"giá vào":   {`"input_per_mtok":8000000`, func(r pricing.Resolved) bool { return r.InputPerMtok == 8_000_000 && r.OutputPerMtok == 30_000_000 }},
			"giá ra":    {`"output_per_mtok":8000000`, func(r pricing.Resolved) bool { return r.InputPerMtok == 5_000_000 && r.OutputPerMtok == 8_000_000 }},
			"đọc cache": {`"cache_read_per_mtok":8000000`, func(r pricing.Resolved) bool { return r.CacheReadPerMtok == 8_000_000 && r.InputPerMtok == 5_000_000 }},
		} {
			t.Run(origin+"/"+ten, func(t *testing.T) {
				app := newTestApp(t)
				seedBase(t, app.DB, "models.dev", "model-dich", 5, 30, 1)
				if _, err := app.DB.SQL().Exec(`
					INSERT INTO pricing_alias (alias, target, note, origin, updated_at)
					VALUES ('combo/nhanh', 'model-dich', '', ?, ?)`, origin, store.Now()); err != nil {
					t.Fatal(err)
				}
				status, body := call(t, app, "POST", "/pricing", []byte(`{"model":"combo/nhanh",`+o.than+`}`))
				if status != http.StatusOK {
					t.Fatalf("lưu trả %d: %s", status, body)
				}
				if strings.Contains(string(body), "alias_removed") {
					t.Fatalf("báo đã bỏ tên gọi khác: %s", body)
				}
				got, err := pricing.ResolveForBilling(app.DB, "combo/nhanh")
				if err != nil || got.Free {
					t.Fatalf("model thành miễn phí: %+v (%v)", got, err)
				}
				if got.Origin != "admin+alias:model-dich" {
					t.Fatalf("xuất xứ = %q, muốn admin+alias:model-dich", got.Origin)
				}
				if !o.thu(got) {
					t.Fatalf("ô vừa gõ không có hiệu lực: %+v", got)
				}
			})
		}
	}
}

// TestLuuGiaKhongThanhGiaThiKhongGhiGi: lần lưu nào không ra được giá sẽ thu
// thì trả 400 kèm lý do và để dữ liệu y như trước.
func TestLuuGiaKhongThanhGiaThiKhongGhiGi(t *testing.T) {
	for _, c := range []struct{ ten, than, lyDo string }{
		{"một chiều, không nơi nào cấp chiều kia", `{"model":"moi","input_per_mtok":9000000}`, "cả giá vào lẫn giá ra"},
		{"chỉ hold, không có giá", `{"model":"moi","hold_multiplier":2}`, "cả giá vào lẫn giá ra"},
		{"hai chiều cùng 0 trên model có giá nguồn", `{"model":"co-gia","input_per_mtok":0,"output_per_mtok":0}`, "cùng bằng 0"},
		{"một chiều trên model tính theo lượt", `{"model":"theo-luot","input_per_mtok":9000000}`, "theo lượt"},
		{"ô âm", `{"model":"co-gia","cache_read_per_mtok":-1}`, "đơn giá không dùng được"},
		{"hold quá trần", `{"model":"co-gia","hold_multiplier":1001}`, "đơn giá không dùng được"},
	} {
		t.Run(c.ten, func(t *testing.T) {
			app := newTestApp(t)
			seedBase(t, app.DB, "models.dev", "co-gia", 5, 30, 1)
			if _, err := app.DB.SQL().Exec(`
				INSERT INTO pricing_base (source, model, per_call_credit, is_publisher, synced_at)
				VALUES ('litellm', 'theo-luot', 0.005, 0, ?)`, store.Now()); err != nil {
				t.Fatal(err)
			}
			status, body := call(t, app, "POST", "/pricing", []byte(c.than))
			if status != http.StatusBadRequest || !strings.Contains(string(body), c.lyDo) {
				t.Errorf("trả %d %s, muốn 400 có chữ %q", status, body, c.lyDo)
			}
			if n := demHang(t, app, `SELECT COUNT(*) FROM pricing`); n != 0 {
				t.Errorf("lần lưu bị từ chối vẫn để lại %d hàng giá", n)
			}
		})
	}
}

// TestLuuHongGiuNguyenHangCuVaTenGoiKhac: từ chối giữa chừng thì hàng admin đang
// có và tên gọi khác đều còn nguyên.
func TestLuuHongGiuNguyenHangCuVaTenGoiKhac(t *testing.T) {
	app := newTestApp(t)
	seedBase(t, app.DB, "models.dev", "model-dich", 5, 30, 1)
	if err := pricing.SetAlias(app.DB, "combo/nhanh", "model-dich", ""); err != nil {
		t.Fatal(err)
	}
	if status, body := call(t, app, "POST", "/pricing", []byte(`{"model":"combo/nhanh","hold_multiplier":3}`)); status != http.StatusOK {
		t.Fatalf("lưu hold trả %d: %s", status, body)
	}
	if status, body := call(t, app, "POST", "/pricing",
		[]byte(`{"model":"combo/nhanh","input_per_mtok":0,"output_per_mtok":0}`)); status != http.StatusBadRequest {
		t.Fatalf("lưu 0 và 0 trả %d: %s", status, body)
	}
	got, err := pricing.Resolve(app.DB, "combo/nhanh")
	if err != nil || got.HoldMultiplier != 3 || got.InputPerMtok != 5_000_000 {
		t.Fatalf("sau lần lưu hỏng: %+v (%v), muốn hold 3 và giá của đích", got, err)
	}
}

// TestBangGiaNoiDungHoldTuDau: cột Hold phải nói đúng nơi con số đến từ đó, kể
// cả khi nó là của tên đã cắt hậu tố hay của đích tên gọi khác.
func TestBangGiaNoiDungHoldTuDau(t *testing.T) {
	app := newTestApp(t)
	seedBase(t, app.DB, "models.dev", "m", 5, 30, 1)
	if err := pricing.SetAlias(app.DB, "ten-khac", "m", ""); err != nil {
		t.Fatal(err)
	}
	if status, body := call(t, app, "POST", "/pricing", []byte(`{"model":"m","hold_multiplier":3}`)); status != http.StatusOK {
		t.Fatalf("lưu hold trả %d: %s", status, body)
	}
	for _, model := range []string{"m", "m-high", "ten-khac"} {
		if _, err := app.DB.SQL().Exec(
			`INSERT INTO host_models (model, seen_at) VALUES (?, ?)`, model, store.Now()); err != nil {
			t.Fatal(err)
		}
	}
	_, body := call(t, app, "GET", "/pricing/effective", nil)
	var out struct {
		Rows []effectivePriceRow `json:"rows"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	for _, r := range out.Rows {
		if r.HoldMult != 3 {
			t.Errorf("%s: hold %v, muốn 3", r.Model, r.HoldMult)
		}
		if own := r.HoldOwn != nil; own != (r.Model == "m") {
			t.Errorf("%s: đặt riêng = %v", r.Model, own)
		}
		if from := r.HoldFrom; (from == "m") != (r.Model != "m") {
			t.Errorf("%s: hold theo model %q", r.Model, from)
		}
	}
	if len(out.Rows) != 3 {
		t.Fatalf("số hàng = %d, muốn 3", len(out.Rows))
	}
}

// TestBangGiaBayGiaRequestDai: giá của request dài có trên bảng giá, và mất khi
// người vận hành đặt giá vào hay giá ra.
func TestBangGiaBayGiaRequestDai(t *testing.T) {
	app := newTestApp(t)
	seedBase(t, app.DB, "models.dev", "m", 2, 10, 1)
	for _, cau := range []string{
		`INSERT INTO pricing_base_tiers (source, model, above_tokens, input_per_mtok, output_per_mtok)
		 VALUES ('models.dev', 'm', 272000, 4, 15)`,
		`INSERT INTO host_models (model, seen_at) VALUES ('m', 1)`,
	} {
		if _, err := app.DB.SQL().Exec(cau); err != nil {
			t.Fatal(err)
		}
	}
	soBac := func() int {
		_, body := call(t, app, "GET", "/pricing/effective", nil)
		var out struct {
			Rows []effectivePriceRow `json:"rows"`
		}
		if err := json.Unmarshal(body, &out); err != nil || len(out.Rows) != 1 {
			t.Fatalf("đọc bảng giá: %v %s", err, body)
		}
		return len(out.Rows[0].Tiers)
	}
	if n := soBac(); n != 1 {
		t.Fatalf("bảng giá bày %d bậc, muốn 1", n)
	}
	if status, body := call(t, app, "POST", "/pricing", []byte(`{"model":"m","output_per_mtok":9000000}`)); status != http.StatusOK {
		t.Fatalf("đặt giá ra trả %d: %s", status, body)
	}
	if n := soBac(); n != 0 {
		t.Fatalf("đã đặt giá phẳng mà bảng giá còn bày %d bậc", n)
	}
}

// TestChiTietLogNoiBacGia: dòng chốt của request dài nói được bậc giá đã áp, đọc
// từ ảnh chụp chứ không tra lại bảng giá hôm nay.
func TestChiTietLogNoiBacGia(t *testing.T) {
	app := newTestApp(t)
	seedBase(t, app.DB, "models.dev", "m", 2, 10, 1)
	now := store.Now()
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO pricing_base_tiers (source, model, above_tokens, input_per_mtok, output_per_mtok)
		VALUES ('models.dev', 'm', 272000, 4, 15)`); err != nil {
		t.Fatal(err)
	}
	gieoKey(t, app, "k1")
	price, err := pricing.Resolve(app.DB, "m")
	if err != nil {
		t.Fatal(err)
	}
	for id, vao := range map[string]int64{"r-ngan": 272_000, "r-dai": 272_001} {
		p := price
		p.Rate = p.Rate.For(tokens.Shape{UncachedInput: vao})
		if _, err := app.DB.SQL().Exec(`
			INSERT INTO requests (request_id, key_id, user_id, model_requested, model_resolved, started_at, finalized_at, outcome)
			VALUES (?, 'k1', 'u-k1', 'm', 'm', ?, ?, 'ok')`, id, now, now); err != nil {
			t.Fatal(err)
		}
		if _, err := app.DB.SQL().Exec(`
			INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id, model, uncached_input, rate_json, settled_at)
			VALUES (?, 'served', 'served', 'k1', 'u-k1', 'm', ?, ?, ?)`,
			id, vao, pricing.Snapshot(p, 1, pricing.TokenRatio{}), now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := app.DB.SQL().Exec(`DELETE FROM pricing_base`); err != nil {
		t.Fatal(err)
	}
	for id, bac := range map[string]int64{"r-ngan": 0, "r-dai": 272_000} {
		_, body := call(t, app, "GET", "/logs/attempts?request_id="+id, nil)
		var out struct {
			Settlements []settlementRow `json:"settlements"`
		}
		if err := json.Unmarshal(body, &out); err != nil || len(out.Settlements) != 1 {
			t.Fatalf("%s: %v %s", id, err, body)
		}
		tier := out.Settlements[0].PriceTier
		if (tier != nil) != (bac > 0) || (tier != nil && (tier.Above != bac || tier.InputPerMtok != 4_000_000)) {
			t.Errorf("%s: bậc giá = %+v, muốn ngưỡng %d", id, tier, bac)
		}
	}
}
