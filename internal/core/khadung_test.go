package core

import (
	"encoding/json"
	"sort"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// DANH SÁCH MODEL CHỈ GỒM MODEL KHẢ DỤNG: model mà key chạy được trên ít nhất
// một credential, theo đúng các cổng của lượt gọi thật. Thứ tạm thời (hạn mức
// đang hết, credential cooldown) KHÔNG làm model biến mất.

const (
	credKiro  = "kiro-thu.json"
	credCodex = "codex-thu.json"
)

// Bốn model: một chỉ chạy trên kiro, một chỉ trên codex, một trên cả hai, và
// một chưa có bằng chứng nguồn nào.
const thânBốnModel = `{"object":"list","data":[{"id":"m-kiro"},{"id":"m-codex"},{"id":"m-ca-hai"},{"id":"m-chua-biet"}]}`

// dựngKhảDụng dựng key k1 (không giới hạn model), hai credential và bản đồ
// nguồn. ví = key bật trừ ví.
func dựngKhảDụng(t *testing.T, ví bool) *App {
	t.Helper()
	app := dựngApp(t, nil)
	now := store.Now()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := app.DB.SQL().Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if !ví {
		exec(`UPDATE keys SET overflow_to_wallet = 0 WHERE id = 'k1'`)
	}
	for _, c := range [][2]string{{credKiro, "kiro"}, {credCodex, "codex"}} {
		exec(`INSERT INTO upstream_accounts (id, provider, status, first_seen, last_seen) VALUES (?,?,'active',?,?)`,
			c[0], c[1], now, now)
	}
	for _, r := range [][3]string{
		{"m-kiro", credKiro, "kiro"}, {"m-codex", credCodex, "codex"},
		{"m-ca-hai", credKiro, "kiro"}, {"m-ca-hai", credCodex, "codex"},
	} {
		exec(`INSERT INTO model_sources (model, auth_id, provider, last_seen) VALUES (?,?,?,?)`, r[0], r[1], r[2], now)
	}
	return app
}

// gắnGóiThử gắn một gói tự đặt vào k1 với một dòng credit không giới hạn, kèm
// các tuỳ chọn.
func gắnGóiThử(t *testing.T, app *App, in plans.AttachInput) plans.Group {
	t.Helper()
	in.KeyID, in.UserID, in.CreatedBy = "k1", "u1", "thu"
	if in.QuotaMode == "" {
		in.QuotaMode = plans.ModeLifetime
	}
	if len(in.Lines) == 0 {
		in.Lines = []plans.Line{{Dimension: plans.DimensionCredit}}
	}
	g, err := plans.Attach(app.DB, in)
	if err != nil {
		t.Fatalf("gắn gói: %v", err)
	}
	return g
}

// modelHiện chạy bộ lọc thật trên thân bốn model và trả các model còn lại.
func modelHiện(t *testing.T, app *App) []string {
	t.Helper()
	ra, đãXử := app.lọcDanhSáchModel(thân(t, "", bearer(), thânBốnModel))
	if !đãXử {
		return []string{"m-ca-hai", "m-chua-biet", "m-codex", "m-kiro"}
	}
	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(đọcThân(t, ra)), &out); err != nil {
		t.Fatalf("giải thân: %v", err)
	}
	ds := []string{}
	for _, d := range out.Data {
		ds = append(ds, d.ID)
	}
	sort.Strings(ds)
	return ds
}

func muốnHiện(t *testing.T, app *App, muốn ...string) {
	t.Helper()
	sort.Strings(muốn)
	if muốn == nil {
		muốn = []string{}
	}
	got := modelHiện(t, app)
	gb, _ := json.Marshal(got)
	mb, _ := json.Marshal(muốn)
	if string(gb) != string(mb) {
		t.Fatalf("danh sách model là %s, muốn %s", gb, mb)
	}
}

func TestNguonDuocDungCuaGoiAnModelKhongChayDuoc(t *testing.T) {
	app := dựngKhảDụng(t, false)
	gắnGóiThử(t, app, plans.AttachInput{PkgRefs: []string{"kiro"}})
	muốnHiện(t, app, "m-kiro", "m-ca-hai", "m-chua-biet")
}

// Hạn mức đang hết, credential đang cooldown: đều là tạm, model vẫn hiện.
func TestTamThoiKhongLamModelBienMat(t *testing.T) {
	app := dựngKhảDụng(t, false)
	một := int64(1)
	gắnGóiThử(t, app, plans.AttachInput{PkgRefs: []string{"kiro"},
		Lines: []plans.Line{{Dimension: plans.DimensionRequest, TotalAmount: &một}}})
	if _, err := app.DB.SQL().Exec(`UPDATE key_packages SET used_amount = 5 WHERE key_id = 'k1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := app.DB.SQL().Exec(`UPDATE upstream_accounts SET unavailable = 1, retry_after = ?, status_message = '503'
		WHERE id = ?`, store.Now()+3600_000, credKiro); err != nil {
		t.Fatal(err)
	}
	muốnHiện(t, app, "m-kiro", "m-ca-hai", "m-chua-biet")
}

// Credential bị TẮT là quyết định, không phải chuyện tạm: model chỉ chạy trên
// nó thì ẩn, model còn nguồn khác vẫn hiện.
func TestCredentialBiTatThiAnModelChiChayTrenNo(t *testing.T) {
	app := dựngKhảDụng(t, false)
	gắnGóiThử(t, app, plans.AttachInput{})
	if _, err := app.DB.SQL().Exec(`UPDATE upstream_accounts SET disabled = 1 WHERE id = ?`, credKiro); err != nil {
		t.Fatal(err)
	}
	muốnHiện(t, app, "m-codex", "m-ca-hai", "m-chua-biet")
}

func TestKhongGoiKhongViThiKhongModelNao(t *testing.T) {
	muốnHiện(t, dựngKhảDụng(t, false))
}

func TestKhongGoiNhungTruViThiChayMoiNguon(t *testing.T) {
	muốnHiện(t, dựngKhảDụng(t, true), "m-kiro", "m-codex", "m-ca-hai", "m-chua-biet")
}

func TestNhaCungCapChoPhepCuaKeyAnModel(t *testing.T) {
	app := dựngKhảDụng(t, true)
	if _, err := app.DB.SQL().Exec(`UPDATE keys SET allowed_providers = '["codex"]' WHERE id = 'k1'`); err != nil {
		t.Fatal(err)
	}
	muốnHiện(t, app, "m-codex", "m-ca-hai", "m-chua-biet")
}

func TestDanhSachModelCuaGoiAnModel(t *testing.T) {
	app := dựngKhảDụng(t, false)
	gắnGóiThử(t, app, plans.AttachInput{PkgModels: []string{"m-codex", "m-ca-*"}})
	muốnHiện(t, app, "m-codex", "m-ca-hai")
}

func TestCredentialGanChoKeyAnModel(t *testing.T) {
	app := dựngKhảDụng(t, true)
	if _, err := app.DB.SQL().Exec(`INSERT INTO key_account_bindings (key_id, account_ref, created_at)
		VALUES ('k1', ?, ?)`, credKiro, store.Now()); err != nil {
		t.Fatal(err)
	}
	muốnHiện(t, app, "m-kiro", "m-ca-hai", "m-chua-biet")
}

// Gói chỉ có dòng theo nguồn kiro: lượt của nó chỉ chạy trên kiro.
func TestGoiChiCoDongNguonChiHienModelCuaNguonDo(t *testing.T) {
	app := dựngKhảDụng(t, false)
	gắnGóiThử(t, app, plans.AttachInput{Lines: []plans.Line{{Dimension: plans.DimensionCredit, ScopeRefs: []string{"kiro"}}}})
	muốnHiện(t, app, "m-kiro", "m-ca-hai", "m-chua-biet")
}

func TestGoiHetHanDungThiKhongPhucVu(t *testing.T) {
	app := dựngKhảDụng(t, false)
	gắnGóiThử(t, app, plans.AttachInput{ValidUntil: store.Now() - 1000})
	muốnHiện(t, app)
}

func TestCredentialGanChoGoiAnModel(t *testing.T) {
	app := dựngKhảDụng(t, false)
	pkg, err := plans.CreatePackage(app.DB, plans.Package{ID: "pkg_ghim", Name: "ghim", Visible: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := plans.ReplaceCredentials(app.DB, pkg.ID, []plans.Credential{{PackageID: pkg.ID,
		AccountRef: "codex:" + credCodex, CapDimension: plans.DimensionToken, CapAmount: 1}}); err != nil {
		t.Fatal(err)
	}
	// Trần 1 token đã dùng quá: vẫn là chuyện tạm, không ẩn.
	gắnGóiThử(t, app, plans.AttachInput{PackageID: pkg.ID})
	muốnHiện(t, app, "m-codex", "m-ca-hai", "m-chua-biet")
}

func TestKeyHetHanThiKhongModelNao(t *testing.T) {
	app := dựngKhảDụng(t, true)
	if _, err := app.DB.SQL().Exec(`UPDATE keys SET expires_at = ? WHERE id = 'k1'`, store.Now()-1000); err != nil {
		t.Fatal(err)
	}
	muốnHiện(t, app)
}

// Lượt chọn credential thật (App.Pick) ghi tập ứng viên làm nguồn của model.
func TestLuotChonCredentialGhiNguonModel(t *testing.T) {
	h := newHarness(t)
	h.gieoCredential(credA, "codex")
	h.gieoCredential(credB, "codex")
	tổng := int64(1_000_000_000)
	h.attachScoped(plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &tổng})
	raw := h.admit("r-nguon", false, `{"messages":[]}`)
	h.pickVớiVé(raw, "codex", ứngViên(credA, "codex"), ứngViên(credB, "codex"))
	if err := catalog.FlushModelSources(h.db, store.Now()); err != nil {
		t.Fatal(err)
	}
	dùng, _, err := catalog.ModelSources(h.db, store.Now())
	if err != nil {
		t.Fatal(err)
	}
	// Bộ nhớ chờ xả là của cả gói catalog, nên phép kiểm khác trong cùng lượt
	// chạy có thể để lại ứng viên khác: chỉ đòi có đủ hai credential của lượt này.
	có := map[string]bool{}
	for _, c := range dùng[testModel] {
		có[c.ID] = true
	}
	if !có[credA] || !có[credB] {
		t.Fatalf("nguồn của %s sau một lượt chọn credential: %+v", testModel, dùng[testModel])
	}
}
