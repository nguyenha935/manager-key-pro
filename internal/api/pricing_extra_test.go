package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestMain cắt đường ra mạng của cả gói.
//
// Phép kiểm bảng tuyến gọi THẬT mọi tuyến đã khai, và trong số đó có tuyến
// đồng bộ giá. Không cắt ở đây thì mỗi lần chạy phép kiểm là một lần tải ba
// danh mục công khai về thật, tức kết quả phụ thuộc vào mạng và vào việc ba
// máy chủ ngoài kia có sống hay không.
func TestMain(m *testing.M) {
	syncPricing = func(context.Context, *store.DB) (pricing.SyncReport, error) {
		return pricing.SyncReport{
			At: store.Now(),
			Sources: []pricing.SourceReport{
				{Source: "models.dev", OK: true, State: "ok", Models: 2},
			},
			Errors: []string{"litellm: nguồn không trả lời"},
		}, nil
	}
	os.Exit(m.Run())
}

func seedBase(t *testing.T, db *store.DB, source, model string, in, out float64, publisher int) {
	t.Helper()
	if _, errExec := db.SQL().Exec(`
		INSERT INTO pricing_base (source, model, input_per_mtok, output_per_mtok,
			cached_per_mtok, cache_creation_per_mtok, is_publisher, synced_at)
		VALUES (?,?,?,?,NULL,NULL,?,?)`,
		source, model, in, out, publisher, store.Now()); errExec != nil {
		t.Fatalf("dựng hàng giá đã đồng bộ: %v", errExec)
	}
}

// TestGiaHieuLucTraCaTenDaTra canh vế giải thích được của màn hình giá: không
// chỉ con số, mà cả tên đã khớp và danh sách tên đã tra.
func TestGiaHieuLucTraCaTenDaTra(t *testing.T) {
	app := newTestApp(t)
	seedBase(t, app.DB, "models.dev", "claude-opus-4", 15, 75, 1)

	status, body := call(t, app, "GET", "/pricing/effective?model=claude-opus-4-high", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /pricing/effective trả %d: %s", status, body)
	}
	var out struct {
		Model       string           `json:"model"`
		Resolved    pricing.Resolved `json:"resolved"`
		LookupNames []string         `json:"lookup_names"`
	}
	if errBody := json.Unmarshal(body, &out); errBody != nil {
		t.Fatalf("đọc trả lời: %v", errBody)
	}
	if out.Resolved.Matched != "claude-opus-4" {
		t.Errorf("tên đã khớp = %q, muốn claude-opus-4", out.Resolved.Matched)
	}
	if out.Resolved.Origin != "base:models.dev" {
		t.Errorf("xuất xứ = %q, muốn base:models.dev", out.Resolved.Origin)
	}
	if out.Resolved.InputPerMtok != 15_000_000 {
		t.Errorf("giá vào = %v, muốn 15000000 micro", out.Resolved.InputPerMtok)
	}
	if len(out.LookupNames) < 2 || out.LookupNames[0] != "claude-opus-4-high" {
		t.Errorf("danh sách tên đã tra = %v, muốn tên chính xác đứng đầu", out.LookupNames)
	}

}

// TestModelChuaCoGiaVanTraHangAdmin: chưa có giá là một câu trả lời, không phải
// lỗi. Hộp sửa giá phải phân biệt được nó với "không đọc được", và phải thấy hàng
// admin chỉ mang hệ số hold.
func TestModelChuaCoGiaVanTraHangAdmin(t *testing.T) {
	app := newTestApp(t)
	if _, err := app.DB.SQL().Exec(`INSERT INTO pricing (model, hold_multiplier, origin, updated_at)
		VALUES ('chi-co-hold', 2.5, 'admin', ?)`, store.Now()); err != nil {
		t.Fatal(err)
	}
	for model, muonHold := range map[string]float64{"chua-ai-niem-yet": 0, "chi-co-hold": 2.5} {
		status, body := call(t, app, "GET", "/pricing/effective?model="+model, nil)
		if status != http.StatusOK {
			t.Errorf("%s: trả %d (%s), muốn 200", model, status, body)
			continue
		}
		var out struct {
			Resolved    *pricing.Resolved `json:"resolved"`
			LookupNames []string          `json:"lookup_names"`
			Admin       *priceRow         `json:"admin"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		if out.Resolved != nil || len(out.LookupNames) == 0 {
			t.Errorf("%s: giá %+v, tên đã tra %v; muốn không có giá và có tên đã tra", model, out.Resolved, out.LookupNames)
		}
		if muonHold == 0 && out.Admin != nil {
			t.Errorf("%s: hàng admin %+v, muốn không có", model, out.Admin)
		}
		if muonHold != 0 && (out.Admin == nil || out.Admin.HoldMultiplier == nil || *out.Admin.HoldMultiplier != muonHold) {
			t.Errorf("%s: hàng admin %+v, muốn hệ số hold %v", model, out.Admin, muonHold)
		}
	}
}

// TestGiaDaDongBoLocDuocCanh hai bộ lọc của màn hình bảng giá nguồn.
func TestGiaDaDongBoLocDuocCanh(t *testing.T) {
	app := newTestApp(t)
	seedBase(t, app.DB, "models.dev", "claude-opus-4", 15, 75, 1)
	seedBase(t, app.DB, "litellm", "claude-opus-4", 15, 75, 1)
	seedBase(t, app.DB, "litellm", "gpt-5", 1.25, 10, 1)

	read := func(path string) []baseRow {
		t.Helper()
		status, body := call(t, app, "GET", path, nil)
		if status != http.StatusOK {
			t.Fatalf("GET %s trả %d: %s", path, status, body)
		}
		var out struct {
			Base []baseRow `json:"base"`
		}
		if errBody := json.Unmarshal(body, &out); errBody != nil {
			t.Fatalf("đọc trả lời: %v", errBody)
		}
		return out.Base
	}

	if got := read("/pricing/base"); len(got) != 3 {
		t.Errorf("không lọc = %d hàng, muốn 3", len(got))
	}
	if got := read("/pricing/base?model=claude-opus-4"); len(got) != 2 {
		t.Errorf("lọc theo model = %d hàng, muốn 2", len(got))
	}
	if got := read("/pricing/base?source=litellm"); len(got) != 2 {
		t.Errorf("lọc theo nguồn = %d hàng, muốn 2", len(got))
	}
	if got := read("/pricing/base?limit=1"); len(got) != 1 {
		t.Errorf("phân trang = %d hàng, muốn 1", len(got))
	}
	// Cột nguồn không nêu phải ra rỗng chứ không ra số không: một giá đệm bằng
	// không là một lời hứa miễn phí không nguồn nào từng nói.
	if got := read("/pricing/base?model=gpt-5"); len(got) != 1 || got[0].CachedPerMtok != nil {
		t.Errorf("cột nguồn không nêu phải rỗng, nhận %+v", got)
	}
}

// TestDongBoGiaTraBaoCaoKemLoi canh hợp đồng của tuyến đồng bộ: lỗi của một
// nguồn nằm TRONG báo cáo chứ không làm hỏng lời gọi.
func TestDongBoGiaTraBaoCaoKemLoi(t *testing.T) {
	app := newTestApp(t)
	status, body := call(t, app, "POST", "/pricing/sync", []byte(`{}`))
	if status != http.StatusOK {
		t.Fatalf("POST /pricing/sync trả %d: %s", status, body)
	}
	var out struct {
		Report pricing.SyncReport `json:"report"`
	}
	if errBody := json.Unmarshal(body, &out); errBody != nil {
		t.Fatalf("đọc báo cáo: %v", errBody)
	}
	if len(out.Report.Sources) != 1 || out.Report.Sources[0].Models != 2 {
		t.Errorf("báo cáo nguồn = %+v", out.Report.Sources)
	}
	if len(out.Report.Errors) != 1 {
		t.Errorf("lỗi của nguồn chết phải đi ra tới giao diện, nhận %v", out.Report.Errors)
	}
}

func TestXoaHeSoGia(t *testing.T) {
	app := newTestApp(t)
	if errSet := pricing.SetMultiplier(app.DB, pricing.ScopeKey, "k1", 0.5, ""); errSet != nil {
		t.Fatalf("đặt hệ số: %v", errSet)
	}
	status, body := call(t, app, "DELETE", "/pricing/multipliers?scope=key&scope_id=k1", nil)
	if status != http.StatusOK {
		t.Fatalf("xoá hệ số trả %d: %s", status, body)
	}
	if got := pricing.EffectiveMultiplier(app.DB, "", "", "k1"); got != 1 {
		t.Errorf("hệ số sau khi xoá = %v, muốn 1", got)
	}
	status, _ = call(t, app, "DELETE", "/pricing/multipliers?scope=key&scope_id=k1", nil)
	if status != http.StatusNotFound {
		t.Errorf("xoá hàng không có trả %d, muốn 404", status)
	}
}

func TestTyGiaDocVaDat(t *testing.T) {
	app := newTestApp(t)
	status, body := call(t, app, "GET", "/fx", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /fx trả %d: %s", status, body)
	}
	var out struct {
		Rate float64 `json:"rate"`
	}
	if errBody := json.Unmarshal(body, &out); errBody != nil {
		t.Fatalf("đọc tỷ giá: %v", errBody)
	}
	if out.Rate != 0 {
		t.Errorf("chưa đặt tỷ giá phải trả 0, nhận %v", out.Rate)
	}

	if status, body = call(t, app, "POST", "/fx", []byte(`{"rate":26300}`)); status != http.StatusOK {
		t.Fatalf("POST /fx trả %d: %s", status, body)
	}
	if got := pricing.FXRate(app.DB); got != 26_300 {
		t.Errorf("tỷ giá đã lưu = %v, muốn 26300", got)
	}
	// Số sai đơn vị là lỗi của người gọi, nên nó phải ra 400 chứ không ra 500.
	if status, _ = call(t, app, "POST", "/fx", []byte(`{"rate":26.3}`)); status != http.StatusBadRequest {
		t.Errorf("tỷ giá sai đơn vị trả %d, muốn 400", status)
	}
}

// TestTyGiaDatTayKhongMangLoiCuaLanTuLay: đặt tay thường là vì tự lấy vừa hỏng. Lỗi,
// nguồn và mốc của lần tự lấy ấy không mô tả con số đặt tay, nên lưu xong mà còn trả
// chúng là trang báo hỏng cho một lần lưu đã thành công.
func TestTyGiaDatTayKhongMangLoiCuaLanTuLay(t *testing.T) {
	app := newTestApp(t)
	gieoCàiĐặt(t, app, map[string]string{pricing.SettingFXState: `{"rate":25000,"source":"nguon-web","ok":false,"error":"timeout","as_of":1789344151000,"fetched_at":1789344160000,"next_at":1789432221000}`})
	type trạngThái struct {
		Rate      float64 `json:"rate"`
		Source    string  `json:"source"`
		AsOf      int64   `json:"as_of"`
		FetchedAt int64   `json:"fetched_at"`
		NextAt    int64   `json:"next_at"`
		LastError string  `json:"last_error"`
	}
	hỏi := func(method, thân string) (out trạngThái) {
		t.Helper()
		status, body := call(t, app, method, "/fx", []byte(thân))
		if status != http.StatusOK {
			t.Fatalf("%s /fx %s trả %d: %s", method, thân, status, body)
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := hỏi("GET", ""); got.LastError != "timeout" || got.Source != "nguon-web" {
		t.Fatalf("chế độ tự động phải còn nói lỗi lần cuối, nhận %+v", got)
	}
	for _, got := range []trạngThái{hỏi("POST", `{"mode":"manual","rate":25400}`), hỏi("GET", "")} {
		if want := (trạngThái{Rate: 25400, FetchedAt: 1789344160000}); got != want {
			t.Errorf("sau khi đặt tay nhận %+v, muốn %+v", got, want)
		}
	}
	// Bấm Lấy ngay lúc đang đặt tay thì vẫn phải nói vì sao không lấy.
	if got := hỏi("POST", `{"mode":"manual","sync_now":true}`); got.LastError == "" || got.Rate != 25400 {
		t.Errorf("Lấy ngay ở chế độ đặt tay nhận %+v, muốn có lý do và giữ 25400", got)
	}
}
