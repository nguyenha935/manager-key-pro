package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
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
