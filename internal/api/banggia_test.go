package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Trang Bảng giá: hệ số chỉ đặt được lên đối tượng đang có, danh sách chọn chỉ
// có credential đang có trên CPA, và bảng giá của model giữ giá gốc. Bản trước
// ô chọn có 136 credential đã gỡ và POST nhận đối tượng rỗng hay đã gỡ.

// gỡCredential đặt một credential về đúng trạng thái lượt quét danh mục để lại
// khi không nguồn nào còn thấy nó: hàng còn, status='gone', sources=0.
func gỡCredential(t *testing.T, app *App, id string) {
	t.Helper()
	if _, err := app.DB.SQL().Exec(
		`UPDATE upstream_accounts SET status = 'gone', sources = 0 WHERE id = ?`, id); err != nil {
		t.Fatalf("gỡ credential %s: %v", id, err)
	}
}

func gieoKey(t *testing.T, app *App, id string) {
	t.Helper()
	now := store.Now()
	if _, err := app.DB.SQL().Exec(
		`INSERT INTO users (id, username, referral_code, created_at) VALUES ('u-'||?, ?, 'REF-'||?, ?)`,
		id, id, id, now); err != nil {
		t.Fatalf("gieo người dùng: %v", err)
	}
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce, name, created_at, updated_at)
		VALUES (?, 'u-'||?, 'hash-'||?, X'00', X'00', 'key thử', ?, ?)`, id, id, id, now, now); err != nil {
		t.Fatalf("gieo key: %v", err)
	}
}

func TestDatHeSoChiChoDoiTuongDangCo(t *testing.T) {
	app := newTestApp(t)
	gieoCredential(t, app, "codex-song.json", "codex")
	gieoCredential(t, app, "codex-da-go.json", "codex")
	gỡCredential(t, app, "codex-da-go.json")
	gieoCredential(t, app, "claude:apikey:cu", "claude")
	gỡCredential(t, app, "claude:apikey:cu")
	gieoKey(t, app, "k1")

	for _, c := range []struct{ tên, thân string }{
		{"đối tượng rỗng", `{"scope":"upstream","scope_id":"  ","multiplier":2}`},
		{"credential đã gỡ", `{"scope":"upstream","scope_id":"codex-da-go.json","multiplier":2}`},
		{"credential không có", `{"scope":"upstream","scope_id":"khong-co.json","multiplier":2}`},
		{"nhà cung cấp chỉ còn credential đã gỡ", `{"scope":"provider","scope_id":"claude","multiplier":2}`},
		{"nhà cung cấp không có", `{"scope":"provider","scope_id":"openai-compatible-khong-co","multiplier":2}`},
		{"key không có", `{"scope":"key","scope_id":"k-khong-co","multiplier":2}`},
		{"phạm vi lạ", `{"scope":"model","scope_id":"codex","multiplier":2}`},
		{"hệ số 0", `{"scope":"provider","scope_id":"codex","multiplier":0}`},
		{"hệ số quá trần", `{"scope":"provider","scope_id":"codex","multiplier":1001}`},
	} {
		if status, body := call(t, app, "POST", "/pricing/multipliers", []byte(c.thân)); status != http.StatusBadRequest {
			t.Errorf("%s: trả %d (%s), muốn 400", c.tên, status, body)
		}
	}
	var n int
	if err := app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM price_multipliers`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("lời gọi bị từ chối vẫn để lại %d hệ số (%v)", n, err)
	}

	for _, thân := range []string{
		`{"scope":"upstream","scope_id":"codex-song.json","multiplier":2}`,
		`{"scope":"provider","scope_id":"codex","multiplier":3}`,
		`{"scope":"key","scope_id":"k1","multiplier":0.5}`,
	} {
		if status, body := call(t, app, "POST", "/pricing/multipliers", []byte(thân)); status != http.StatusOK {
			t.Errorf("%s: trả %d (%s), muốn 200", thân, status, body)
		}
	}
}

func TestDanhSachHeSoNoiRoDoiTuongDaGo(t *testing.T) {
	app := newTestApp(t)
	gieoCredential(t, app, "codex-a.json", "codex")
	gieoKey(t, app, "k1")
	// Đặt thẳng qua gói pricing: hệ số có từ lúc credential còn sống.
	for _, m := range [][2]string{
		{pricing.ScopeUpstream, "codex-a.json"},
		{pricing.ScopeUpstream, "mat-tich.json"},
		{pricing.ScopeProvider, "codex"},
		{pricing.ScopeKey, "k1"},
	} {
		if err := pricing.SetMultiplier(app.DB, m[0], m[1], 2, ""); err != nil {
			t.Fatal(err)
		}
	}
	gỡCredential(t, app, "codex-a.json")

	status, body := call(t, app, "GET", "/pricing/multipliers", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /pricing/multipliers trả %d: %s", status, body)
	}
	var out struct {
		Multipliers []multiplierRow `json:"multipliers"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	got := map[string]multiplierRow{}
	for _, m := range out.Multipliers {
		got[m.Scope+"/"+m.ScopeID] = m
	}
	for k, want := range map[string]string{
		"upstream/codex-a.json":  "gone",
		"upstream/mat-tich.json": "missing",
		// Nhà cung cấp chỉ còn credential đã gỡ cũng là đã gỡ.
		"provider/codex": "gone",
		"key/k1":         "live",
	} {
		if got[k].TargetState != want {
			t.Errorf("%s: trạng thái %q, muốn %q", k, got[k].TargetState, want)
		}
	}
	if got["upstream/codex-a.json"].TargetProvider != "codex" {
		t.Errorf("credential đã gỡ mất tên nhà cung cấp: %+v", got["upstream/codex-a.json"])
	}
	if got["key/k1"].TargetLabel != "key thử" {
		t.Errorf("hệ số key không mang tên key: %+v", got["key/k1"])
	}
}

func TestDanhSachCredentialChiCoCredentialDangCo(t *testing.T) {
	app := newTestApp(t)
	gieoCredential(t, app, "codex-song.json", "codex")
	gieoCredential(t, app, "codex-da-go.json", "codex")
	gỡCredential(t, app, "codex-da-go.json")

	đọc := func(path string) (ids []string, gone int64) {
		t.Helper()
		status, body := call(t, app, "GET", path, nil)
		if status != http.StatusOK {
			t.Fatalf("GET %s trả %d: %s", path, status, body)
		}
		var out struct {
			Auths []authRow `json:"auths"`
			Gone  int64     `json:"gone"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		for _, a := range out.Auths {
			ids = append(ids, a.ID)
		}
		return ids, out.Gone
	}
	if ids, gone := đọc("/cpa/auths"); len(ids) != 1 || ids[0] != "codex-song.json" || gone != 1 {
		t.Fatalf("danh sách thường = %v (đã gỡ %d), muốn đúng codex-song.json và đếm 1 đã gỡ", ids, gone)
	}
	// Hỏi kiểu cũ không còn đường lẫn hàng đã gỡ vào.
	if ids, _ := đọc("/cpa/auths?all=1"); len(ids) != 1 {
		t.Fatalf("all=1 vẫn trả %v", ids)
	}
	if ids, _ := đọc("/cpa/auths?status=gone"); len(ids) != 1 || ids[0] != "codex-da-go.json" {
		t.Fatalf("status=gone = %v, muốn đúng codex-da-go.json", ids)
	}
}

// TestBangGiaGiuGiaGocCuaModel canh luật Cậu chốt: một model đi qua nhiều
// credential, nên bảng giá của model KHÔNG nhân hệ số của nhà cung cấp hay
// credential nào. Hệ số chỉ nhân vào lượt đi qua đúng đối tượng mang nó.
// Cột nhà cung cấp vẫn phải dùng cùng tên với hệ số và dòng chốt.
func TestBangGiaGiuGiaGocCuaModel(t *testing.T) {
	app := newTestApp(t)
	const hermes = "openai-compatible-hermesggate"
	gieoCredential(t, app, "openai-compatibility:hermesggate:abc", hermes)
	seedBase(t, app.DB, "models.dev", "deepseek-v4", 2, 8, 1)
	// Gợi ý cũ còn lưu từ trước: bảng giá phải tự đưa về đúng tên.
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO host_models (model, owned_by, provider_hint, seen_at) VALUES (?,?,?,?)`,
		"deepseek-v4", "HermesgGate", "hermesggate", store.Now()); err != nil {
		t.Fatal(err)
	}
	if err := pricing.SetMultiplier(app.DB, pricing.ScopeProvider, hermes, 14, ""); err != nil {
		t.Fatal(err)
	}
	goc, err := pricing.Resolve(app.DB, "deepseek-v4")
	if err != nil {
		t.Fatal(err)
	}

	status, body := call(t, app, "GET", "/pricing/effective", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /pricing/effective trả %d: %s", status, body)
	}
	var out struct {
		Rows []map[string]any `json:"rows"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Rows) != 1 {
		t.Fatalf("số hàng = %d, muốn 1", len(out.Rows))
	}
	r := out.Rows[0]
	if r["provider"] != hermes {
		t.Fatalf("nhà cung cấp của hàng = %v, muốn %q (cùng tên với hệ số)", r["provider"], hermes)
	}
	if r["input_per_mtok"] != goc.InputPerMtok || r["output_per_mtok"] != goc.OutputPerMtok {
		t.Fatalf("giá trên bảng vào %v ra %v, giá gốc vào %v ra %v: bảng giá model bị nhân hệ số",
			r["input_per_mtok"], r["output_per_mtok"], goc.InputPerMtok, goc.OutputPerMtok)
	}
	for _, k := range []string{"applied", "provider_multiplier"} {
		if _, có := r[k]; có {
			t.Fatalf("hàng giá model còn trường %q của hệ số", k)
		}
	}
}

// TestHopSuaGiaNhanGiaAdminTheoTenDaChuanHoa canh hộp sửa giá: giá admin lưu
// dưới tên đã chuẩn hoá, còn bảng giá có thể hiện tên máy chủ khai. Bản trước
// hộp tự tìm bằng tên thô nên mở ra trống dù giá vẫn đang áp.
func TestHopSuaGiaNhanGiaAdminTheoTenDaChuanHoa(t *testing.T) {
	app := newTestApp(t)
	if status, body := call(t, app, "POST", "/pricing",
		[]byte(`{"model":"MiMo V2.5 (Free)","input_per_mtok":1000000,"output_per_mtok":2000000,"per_call_credit":50000}`)); status != http.StatusOK {
		t.Fatalf("đặt giá admin trả %d: %s", status, body)
	}
	status, body := call(t, app, "GET", "/pricing/effective?model=MiMo%20V2.5%20(Free)", nil)
	if status != http.StatusOK {
		t.Fatalf("tra một model trả %d: %s", status, body)
	}
	var out struct {
		Admin *priceRow `json:"admin"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.Admin == nil || out.Admin.Model != "mimo-v2.5" {
		t.Fatalf("giá admin = %+v, muốn hàng mimo-v2.5", out.Admin)
	}
	if out.Admin.PerCallCredit == nil || *out.Admin.PerCallCredit != 50000 {
		t.Fatalf("giá mỗi lượt đã lưu = %v, muốn 50000", out.Admin.PerCallCredit)
	}
}

func TestTenGoiKhacSaiTra400(t *testing.T) {
	app := newTestApp(t)
	for _, thân := range []string{
		`{"alias":"mo-hinh","target":"mo-hinh"}`,
		`{"alias":"","target":"mo-hinh"}`,
		`{"alias":"mo-hinh-a","target":"khong-co-gia"}`,
	} {
		if status, body := call(t, app, "POST", "/pricing/alias", []byte(thân)); status != http.StatusBadRequest {
			t.Errorf("%s: trả %d (%s), muốn 400", thân, status, body)
		}
	}
}

// TestDanhSachTenGoiKhacKhongHienBiaMo: người vận hành bấm Bỏ là muốn hàng ấy
// biến mất. Bản trước trả cả bia mộ, và màn hình vẽ lại nó thành hàng "đã bỏ".
func TestDanhSachTenGoiKhacKhongHienBiaMo(t *testing.T) {
	app := newTestApp(t)
	now := store.Now()
	for _, h := range [][3]string{
		{"ten-tu-map", "model-dich", pricing.AliasAuto},
		{"ten-da-bo", "", pricing.AliasBlocked},
	} {
		if _, err := app.DB.SQL().Exec(
			`INSERT INTO pricing_alias (alias, target, note, origin, updated_at) VALUES (?,?,'',?,?)`,
			h[0], h[1], h[2], now); err != nil {
			t.Fatalf("gieo tên gọi khác %s: %v", h[0], err)
		}
	}

	status, body := call(t, app, "GET", "/pricing/alias", nil)
	if status != http.StatusOK {
		t.Fatalf("liệt kê trả %d (%s)", status, body)
	}
	var out struct {
		Alias []aliasRow `json:"alias"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("đọc danh sách: %v", err)
	}
	if len(out.Alias) != 1 || out.Alias[0].Alias != "ten-tu-map" {
		t.Fatalf("danh sách = %+v, muốn đúng một hàng ten-tu-map", out.Alias)
	}

	// Bia mộ không hiện thì bỏ nó là không thấy, và nó phải nằm nguyên.
	if status, body := call(t, app, "DELETE", "/pricing/alias?alias=ten-da-bo", nil); status != http.StatusNotFound {
		t.Fatalf("bỏ bia mộ trả %d (%s), muốn 404", status, body)
	}
	var origin string
	if err := app.DB.SQL().QueryRow(
		`SELECT origin FROM pricing_alias WHERE alias = 'ten-da-bo'`).Scan(&origin); err != nil || origin != pricing.AliasBlocked {
		t.Fatalf("bia mộ sau lệnh bỏ: origin=%q err=%v", origin, err)
	}
}

func TestCPAAuthsTraProviderLabelsChoNguonSongVaDaGo(t *testing.T) {
	app := newTestApp(t)
	now := store.Now()
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO extra_sources (id, kind, provider, name, base_url, created_at, updated_at)
		VALUES ('mkp-systemone:05ae424ea6c8', 'systemone', 'mkp-systemone-05ae424ea6c8', 'Jev', 'https://jev.example', ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO upstream_accounts (id, auth_index, provider, kind, label, base_url, status, disabled, status_message, unavailable, retry_after, sources, first_seen, last_seen, host_seen_at, config_seen_at)
		VALUES ('mkp-systemone:02061ef2b2ad', '', 'mkp-systemone-02061ef2b2ad', 'mkp-systemone', 'OpenCode', '', 'gone', 0, '', 0, 0, 0, ?, ?, 0, 0)`, now, now); err != nil {
		t.Fatal(err)
	}
	status, body := call(t, app, "GET", "/cpa/auths", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /cpa/auths = %d: %s", status, body)
	}
	var out struct {
		ProviderLabels map[string]string `json:"provider_labels"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.ProviderLabels["mkp-systemone-05ae424ea6c8"] != "Jev" {
		t.Fatalf("provider_labels[Jev] = %q, muốn Jev", out.ProviderLabels["mkp-systemone-05ae424ea6c8"])
	}
	if out.ProviderLabels["mkp-systemone-02061ef2b2ad"] != "OpenCode · đã gỡ" {
		t.Fatalf("provider_labels[OpenCode gone] = %q, muốn OpenCode · đã gỡ", out.ProviderLabels["mkp-systemone-02061ef2b2ad"])
	}
}
