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

	status, _ = call(t, app, "GET", "/pricing/effective?model=model-chua-ai-niem-yet", nil)
	if status != http.StatusNotFound {
		t.Errorf("model chưa có giá trả %d, muốn 404", status)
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

// TestDanhSachCredentialGiaiNghiaCoBit canh vế đọc được của màn hình
// credential: cờ bit thành tên nguồn, và số model của nhà cung cấp đi kèm.
func TestDanhSachCredentialGiaiNghiaCoBit(t *testing.T) {
	app := newTestApp(t)
	now := store.Now()
	if _, errExec := app.DB.SQL().Exec(`
		INSERT INTO upstream_accounts (id, provider, status, sources, first_seen, last_seen)
		VALUES ('claude:apikey:abc','claude','active',?,?,?)`,
		1|2|8, now, now); errExec != nil {
		t.Fatalf("dựng credential: %v", errExec)
	}
	if _, errExec := app.DB.SQL().Exec(`
		INSERT INTO host_models (model, owned_by, provider_hint, seen_at)
		VALUES ('claude-opus-4','anthropic','claude',?)`, now); errExec != nil {
		t.Fatalf("dựng model: %v", errExec)
	}

	status, body := call(t, app, "GET", "/upstream/keys", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /upstream/keys trả %d: %s", status, body)
	}
	var out struct {
		Keys []upstreamKeyRow `json:"keys"`
	}
	if errBody := json.Unmarshal(body, &out); errBody != nil {
		t.Fatalf("đọc danh sách credential: %v", errBody)
	}
	if len(out.Keys) != 1 {
		t.Fatalf("số credential = %d, muốn 1", len(out.Keys))
	}
	got := out.Keys[0]
	if len(got.SourceNames) != 3 ||
		got.SourceNames[0] != "host" || got.SourceNames[1] != "config" || got.SourceNames[2] != "pick" {
		t.Errorf("tên nguồn = %v, muốn [host config pick]", got.SourceNames)
	}
	if got.ModelCount != 1 {
		t.Errorf("số model của nhà cung cấp = %d, muốn 1", got.ModelCount)
	}
}
