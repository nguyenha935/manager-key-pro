package api

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// dòngCuối đọc dòng sổ mới nhất.
func dòngCuối(t *testing.T, app *App) (r auditRow) {
	t.Helper()
	if err := app.DB.SQL().QueryRow(`SELECT user_id, key_id, action, detail FROM audit_log ORDER BY id DESC LIMIT 1`).
		Scan(&r.UserID, &r.KeyID, &r.Action, &r.Detail); err != nil {
		t.Fatalf("đọc dòng sổ: %v", err)
	}
	return r
}

// TestSoThaoTacNoiDaDoiGi gọi từng tuyến ghi rồi đọc dòng sổ nó để lại: sổ là nơi duy
// nhất trả lời "ai đổi giá này, từ bao nhiêu", nên dòng chỉ có phương thức và đường dẫn
// là không trả lời gì. Mã key và mã người dùng phải là của đối tượng thật, vì trang của
// key đọc sổ theo đúng cột ấy.
func TestSoThaoTacNoiDaDoiGi(t *testing.T) {
	app := newTestApp(t)
	app.Secret = make([]byte, 32)
	seedRequest(t, app.DB)
	gieoCredential(t, app, "kiro-1", "kiro")
	gieoCredential(t, app, "kiro-2", "kiro")
	seedBase(t, app.DB, "models.dev", "gia-nen", 1, 2, 1)
	cổng, err := portal.StartWith(app.DB, portal.Config{Listen: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cổng.Close() })

	gọi := func(method, path, thân string) []byte {
		t.Helper()
		status, body := call(t, app, method, path, []byte(thân))
		if status != http.StatusOK {
			t.Fatalf("%s %s %s trả %d: %s", method, path, thân, status, body)
		}
		return body
	}
	canh := func(method, path, thân, muốn, user, key string) []byte {
		t.Helper()
		body := gọi(method, path, thân)
		r := dòngCuối(t, app)
		đường, _, _ := strings.Cut(path, "?")
		if want := method + " " + đường + ": " + muốn; r.Detail != want {
			t.Errorf("dòng sổ\n  được %q\n  muốn %q", r.Detail, want)
		}
		if r.UserID != user || r.KeyID != key {
			t.Errorf("%s %s: sổ trỏ user %q key %q, muốn %q và %q", method, path, r.UserID, r.KeyID, user, key)
		}
		return body
	}
	mã := func(body []byte, đường ...string) string {
		t.Helper()
		var v any
		if err := json.Unmarshal(body, &v); err != nil {
			t.Fatal(err)
		}
		for _, k := range đường {
			switch x := v.(type) {
			case map[string]any:
				v = x[k]
			case []any:
				v = x[0].(map[string]any)[k]
			}
		}
		s, _ := v.(string)
		if s == "" {
			t.Fatalf("không thấy %v trong %s", đường, body)
		}
		return s
	}

	// Giá: chỉ ô đã đổi, tính bằng đô. "Trống" khác $0: trống là theo nguồn, 0 là miễn phí.
	canh("POST", "/pricing", `{"model":"Model-X","input_per_mtok":5000000,"output_per_mtok":25000000}`,
		"model-x: vào (trống) → $5; ra (trống) → $25", "", "")
	canh("POST", "/pricing", `{"model":"model-x","input_per_mtok":6000000,"output_per_mtok":25000000,"cache_read_per_mtok":0,"hold_multiplier":1.5}`,
		"model-x: vào $5 → $6; đọc cache (trống) → $0; hệ số hold (trống) → 1,5", "", "")
	canh("POST", "/pricing", `{"model":"model-x","input_per_mtok":6000000,"output_per_mtok":25000000,"cache_read_per_mtok":0,"hold_multiplier":1.5}`,
		"model-x: không đổi gì", "", "")
	gọi("POST", "/pricing/alias", `{"alias":"ten-goi","target":"model-x"}`)
	canh("POST", "/pricing", `{"model":"ten-goi","input_per_mtok":150000,"output_per_mtok":1234567500000}`,
		"ten-goi: vào (trống) → $0,15; ra (trống) → $1.234.567,5; bỏ tên gọi khác trỏ về model-x", "", "")
	canh("DELETE", "/pricing?model=ten-goi", "",
		"ten-goi: vào $0,15 → (trống); ra $1.234.567,5 → (trống)", "", "")
	canh("POST", "/pricing/alias", `{"alias":"Ten-Goi","target":"model-x"}`, "ten-goi: đích (trống) → model-x", "", "")
	canh("POST", "/pricing/alias", `{"alias":"ten-goi","target":"gia-nen","note":"rẻ hơn"}`,
		"ten-goi: đích model-x → gia-nen; ghi chú (trống) → rẻ hơn", "", "")
	canh("DELETE", "/pricing/alias?alias=ten-goi", "", "ten-goi: đích gia-nen → (trống)", "", "")

	// Hệ số giá. Hệ số của một key nằm trong sổ của chính key ấy.
	canh("POST", "/pricing/multipliers", `{"scope":"provider","scope_id":"kiro","multiplier":1.2}`,
		"nhà cung cấp kiro: hệ số (trống) → 1,2", "", "")
	canh("POST", "/pricing/multipliers", `{"scope":"provider","scope_id":"kiro","multiplier":14,"note":"relay"}`,
		"nhà cung cấp kiro: hệ số 1,2 → 14; ghi chú (trống) → relay", "", "")
	canh("DELETE", "/pricing/multipliers?scope=provider&scope_id=kiro", "", "nhà cung cấp kiro: hệ số 14 → (trống)", "", "")
	canh("POST", "/pricing/multipliers", `{"scope":"key","scope_id":"k1","multiplier":0.5}`,
		"key k1: hệ số (trống) → 0,5", "", "k1")
	canh("DELETE", "/pricing/multipliers?scope=key&scope_id=k1", "", "key k1: hệ số 0,5 → (trống)", "", "k1")

	canh("POST", "/source-caps", `{"ref":"kiro","dimension":"credit","amount":5000000,"window_hours":24}`,
		"kiro: trần (trống) → $5 mỗi 24 giờ", "", "")
	canh("POST", "/source-caps", `{"ref":"kiro","dimension":"token","amount":2000000,"window_hours":5,"replace":true}`,
		"kiro: trần $5 mỗi 24 giờ → 2.000.000 token mỗi 5 giờ", "", "")
	canh("POST", "/source-caps/delete", `{"ref":"kiro"}`, "kiro: trần 2.000.000 token mỗi 5 giờ → (trống)", "", "")

	// Cài đặt có tuyến riêng: chỉ những khoá chính tuyến ấy ghi.
	gieoCàiĐặt(t, app, map[string]string{pricing.SettingFXRate: "25000"})
	canh("POST", "/fx", `{"mode":"manual","rate":25400.5}`, "chế độ tỷ giá tự động → đặt tay; tỷ giá 25.000 đ → 25.400,5 đ", "", "")
	canh("POST", "/referral/config", `{"referral_mode":"percent","referral_tiers":[10,3],"referral_fixed_credit":0,"referral_qualify_recharge":5000000}`,
		"chế độ thưởng tắt → % theo tầng; tầng (trống) → 10%, 3%; ngưỡng nạp $0 → $5", "", "")
	canh("POST", "/logs/config", `{"global":"full"}`, "chế độ log toàn cục bình thường → đầy đủ", "", "")
	canh("POST", "/logs/config", `{"key_id":"k1","log_mode":"error_only"}`, "chế độ log của key theo toàn cục → chỉ khi lỗi", "", "k1")
	canh("POST", "/logs/config", `{"key_id":"k1","log_mode":""}`, "chế độ log của key chỉ khi lỗi → theo toàn cục", "", "k1")
	canh("POST", "/portal/tunnel", `{"mode":"named"}`, "cách công bố cổng nội bộ → tên miền tuỳ chỉnh", "", "")

	// Gói: tên, mã và giá; sửa nội dung thì nói gói nào thay gói nào.
	const dòngGói = `"windows":[{"dimension":"token","total_amount":1000,"window_hours":0}]`
	body := gọi("POST", "/packages", `{"name":"Gói Thử","price_credit":5000000,"duration_days":30,"visible":true,`+dòngGói+`}`)
	gói := mã(body, "package", "id")
	if r := dòngCuối(t, app); r.Detail != "POST /packages: Gói Thử ("+gói+"), giá $5" {
		t.Errorf("tạo gói: %q", r.Detail)
	}
	canh("POST", "/packages/update", `{"id":"`+gói+`","name":"Gói Thử","price_credit":5000000,"duration_days":30,"visible":false,"stock_total":3,`+dòngGói+`}`,
		"Gói Thử ("+gói+"): hiện trên trang user có → không; số suất bán không giới hạn → 3", "", "")
	gọi("POST", "/packages/update", `{"id":"`+gói+`","name":"Gói Thử","price_credit":6000000,"duration_days":0,"visible":true,"stock_total":3,`+dòngGói+`}`)
	gói2 := ""
	if err := app.DB.SQL().QueryRow(`SELECT id FROM packages WHERE replaces_id = ?`, gói).Scan(&gói2); err != nil {
		t.Fatal(err)
	}
	if r, want := dòngCuối(t, app), "POST /packages/update: Gói Thử ("+gói+"): thay bằng "+gói2+"; giá $5 → $6; thời hạn 30 ngày → không hạn; hiện trên trang user không → có"; r.Detail != want {
		t.Errorf("sửa nội dung gói\n  được %q\n  muốn %q", r.Detail, want)
	}
	canh("POST", "/packages/retire", `{"id":"`+gói2+`"}`, "Gói Thử ("+gói2+"), giá $6", "", "")
	canh("POST", "/packages/delete", `{"id":"`+gói2+`"}`, "Gói Thử ("+gói2+"), giá $6", "", "")

	// Người dùng.
	body = gọi("POST", "/users", `{"username":"nguoimoi","password":"mat-khau-thu"}`)
	người := mã(body, "user", "id")
	if r := dòngCuối(t, app); r.UserID != người || r.Detail != "POST /users: nguoimoi, vai trò người dùng, chế độ ví trả trước" {
		t.Errorf("tạo người dùng để lại dòng sổ %+v", r)
	}
	body = gọi("POST", "/users", `{"username":"quantri2","password":"mat-khau-thu","role":"admin","wallet_mode":"postpaid","credit_limit":1000000000}`)
	if r := dòngCuối(t, app); r.UserID != mã(body, "user", "id") || r.Detail != "POST /users: quantri2, vai trò quản trị, chế độ ví trả sau, hạn mức nợ $1.000" {
		t.Errorf("tạo quản trị trả sau để lại dòng sổ %+v", r)
	}
	canh("POST", "/users/update", `{"id":"`+người+`","wallet_mode":"postpaid","credit_limit":20000000,"role":"user"}`,
		"chế độ ví trả trước → trả sau; hạn mức nợ $0 → $20", người, "")
	canh("POST", "/users/recharge", `{"user_id":"`+người+`","amount":5000000}`, "nạp $5, số dư $5", người, "")
	canh("POST", "/users/recharge", `{"user_id":"`+người+`","amount":-1500000}`, "trừ $1,5, số dư $3,5", người, "")
	canh("POST", "/users/recharge", `{"user_id":"`+người+`","amount":-500000,"reason":"adjust"}`, "điều chỉnh, trừ $0,5, số dư $3", người, "")
	canh("POST", "/users/recharge", `{"user_id":"`+người+`","amount":500000,"reason":"adjust"}`, "điều chỉnh, cộng $0,5, số dư $3,5", người, "")
	// Trạng thái: đúng chữ của trang User và trang Key, hai trang gọi "disabled" bằng hai tên.
	canh("POST", "/users/status", `{"id":"`+người+`","status":"banned"}`, "trạng thái hoạt động → bị chặn", người, "")
	canh("POST", "/users/status", `{"id":"`+người+`","status":"disabled"}`, "trạng thái bị chặn → đã lưu trữ", người, "")
	canh("POST", "/users/status", `{"id":"`+người+`","status":"pending"}`, "trạng thái đã lưu trữ → chờ duyệt", người, "")
	canh("POST", "/users/status", `{"id":"`+người+`","status":"active"}`, "trạng thái chờ duyệt → hoạt động", người, "")
	canh("POST", "/users/status", `{"id":"`+người+`","status":"active"}`, "không đổi gì", người, "")

	// Key: tạo key chưa có mã trong yêu cầu, sổ vẫn phải trỏ đúng key vừa sinh.
	body = gọi("POST", "/keys", `{"user_id":"`+người+`","name":"key thử","attach":{"lines":[{"dimension":"credit","total_amount":10000000}]}}`)
	key, dòng, nhóm := mã(body, "key", "id"), mã(body, "group", "Members", "ID"), mã(body, "group", "ID")
	if r := dòngCuối(t, app); r.KeyID != key || r.UserID != người || r.Detail != "POST /keys: key thử, hạn mức tự đặt" {
		t.Errorf("tạo key để lại dòng sổ %+v", r)
	}
	canh("POST", "/keys/update", `{"id":"`+key+`","name":"key thử","expires_at":-1,"rpm":60,"overflow_to_wallet":true,"allowed_models":["claude-*","gpt-*"]}`,
		"hết gói thì trừ ví không → có; model cho phép mọi model → claude-*, gpt-*; rate limit không giới hạn → 60", "", key)
	canh("POST", "/keys/status", `{"id":"`+key+`","status":"banned"}`, "trạng thái đang dùng → đã thu hồi", "", key)
	canh("POST", "/keys/status", `{"id":"`+key+`","status":"expired"}`, "trạng thái đã thu hồi → hết hạn", "", key)
	canh("POST", "/keys/status", `{"id":"`+key+`","status":"disabled"}`, "trạng thái hết hạn → tạm ngưng", "", key)
	canh("POST", "/keys/status", `{"id":"`+key+`","status":"disabled"}`, "không đổi gì", "", key)

	// Dòng hạn mức: yêu cầu chỉ mang mã DÒNG, sổ trỏ về key và ghi mã dòng vào chi tiết.
	canh("POST", "/keys/packages/update", `{"id":"`+dòng+`","action":"replenish","amount":5000000}`, "nạp $5 (dòng "+dòng+")", "", key)
	canh("POST", "/keys/packages/update", `{"id":"`+dòng+`","action":"replenish","amount":-1000000}`, "trừ $1 (dòng "+dòng+")", "", key)
	canh("POST", "/keys/packages/update", `{"id":"`+dòng+`","action":"reset"}`, "đặt phần đã dùng về 0 (dòng "+dòng+")", "", key)
	canh("POST", "/keys/packages/update", `{"id":"`+dòng+`","action":"status","status":"disabled"}`, "chuyển sang đã tắt (dòng "+dòng+")", "", key)
	canh("POST", "/keys/packages", `{"key_id":"`+key+`","package_id":"`+gói+`"}`, "gói "+gói, "", key)
	canh("POST", "/keys/packages/lines", `{"key_id":"`+key+`","group_id":"`+nhóm+`","lines":[{"dimension":"token","total_amount":5}]}`,
		"thêm 1 giới hạn vào gói "+nhóm, "", key)
	canh("POST", "/keys/packages/group-priority", `{"key_id":"`+key+`","group_id":"`+nhóm+`","priority":20}`, "gói "+nhóm+" xếp thứ tự 20", "", key)
	hạn := store.Now() + 30*dayMs
	canh("POST", "/keys/packages/deadline", `{"key_id":"`+key+`","group_id":"`+nhóm+`","valid_until":`+strconv.FormatInt(hạn, 10)+`}`,
		"đặt hạn gói "+nhóm+": "+hạnSổ(hạn), "", key)
	canh("POST", "/keys/renew", `{"key_id":"`+key+`","expires_at":`+strconv.FormatInt(hạn, 10)+`,"replenish":[{"id":"`+dòng+`","amount":2000000}],"extend_plans":[{"group_id":"`+nhóm+`","days":7}]}`,
		"hạn key không hạn → "+hạnSổ(hạn)+"; gói "+nhóm+" dời 7 ngày; nạp $2 (dòng "+dòng+")", "", key)
	canh("DELETE", "/keys/packages?key_id="+key+"&group_id="+nhóm, "", "bỏ gói "+nhóm, "", key)
	canh("POST", "/keys/bindings", `{"key_id":"`+key+`","bindings":[{"account_ref":"kiro-1","enabled":true}]}`, "gán 1 credential, 1 đang bật: kiro-1", "", key)
	canh("POST", "/keys/bindings", `{"key_id":"`+key+`","bindings":[{"account_ref":"kiro-2","enabled":true},{"account_ref":"kiro-1","enabled":false}]}`,
		"gán 2 credential, 1 đang bật: kiro-2", "", key)
	canh("POST", "/keys/bindings", `{"key_id":"`+key+`","bindings":[{"account_ref":"kiro-1","enabled":true,"priority":1},{"account_ref":"kiro-2","enabled":true}]}`,
		"gán 2 credential, 2 đang bật: kiro-2, kiro-1", "", key)
	canh("POST", "/keys/bindings", `{"key_id":"`+key+`","bindings":[]}`, "gán 0 credential, 0 đang bật", "", key)

	// Trang của key đọc được cả lần nạp hạn mức lẫn lần tạo.
	var trang struct {
		Audit []keyAuditRow `json:"audit"`
	}
	if err := json.Unmarshal(gọi("GET", "/keys/state?id="+key, ""), &trang); err != nil {
		t.Fatal(err)
	}
	for _, việc := range []string{"key.create", "key.package.update"} {
		if !slices.ContainsFunc(trang.Audit, func(r keyAuditRow) bool { return r.Action == việc }) {
			t.Errorf("sổ của key không có %s: %+v", việc, trang.Audit)
		}
	}

	// Không dòng nào mang mật khẩu hay chuỗi key.
	var bíMật int
	if err := app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM audit_log WHERE detail LIKE '%mat-khau-thu%' OR detail LIKE ?`,
		"%"+mã(body, "plaintext")+"%").Scan(&bíMật); err != nil || bíMật != 0 {
		t.Errorf("sổ có %d dòng mang bí mật (%v)", bíMật, err)
	}
}

// TestSoThaoTacGiaCuaTenNhieuNhan: một tên hiển thị mang hai nhãn liền nhau vẫn là một
// model, nên lần lưu phải trả lời được và để lại đúng một dòng giá, một dòng sổ.
func TestSoThaoTacGiaCuaTenNhieuNhan(t *testing.T) {
	app := newTestApp(t)
	seedBase(t, app.DB, "models.dev", "mimo-v2.5", 1, 2, 1)
	status, body := call(t, app, "POST", "/pricing", []byte(`{"model":"MiMo V2.5 (Preview) (Free)","hold_multiplier":0}`))
	if status != http.StatusOK {
		t.Fatalf("POST /pricing trả %d: %s", status, body)
	}
	var giá, sổ int
	if err := app.DB.SQL().QueryRow(`SELECT (SELECT COUNT(*) FROM pricing WHERE model = 'mimo-v2.5'),
		(SELECT COUNT(*) FROM audit_log)`).Scan(&giá, &sổ); err != nil || giá != 1 || sổ != 1 {
		t.Errorf("còn %d hàng giá và %d dòng sổ (%v), muốn 1 và 1", giá, sổ, err)
	}
	if r, muốn := dòngCuối(t, app), "POST /pricing: mimo-v2.5: hệ số hold (trống) → 0"; r.Detail != muốn {
		t.Errorf("dòng sổ %q, muốn %q", r.Detail, muốn)
	}
}

// TestSoThaoTacKhongGhiViecTrenThuDaMat: key hay gói đã xoá ở một thẻ khác thì lần bấm
// ở thẻ này phải nói là không còn, và sổ không được kể một việc không xảy ra.
func TestSoThaoTacKhongGhiViecTrenThuDaMat(t *testing.T) {
	app := newTestApp(t)
	for _, c := range []struct{ path, thân string }{
		{"/keys/status", `{"id":"khong-co","status":"disabled"}`},
		{"/users/status", `{"id":"khong-co","status":"disabled"}`},
		{"/packages/retire", `{"id":"khong-co"}`},
		{"/packages/delete", `{"id":"khong-co"}`},
	} {
		if status, body := call(t, app, "POST", c.path, []byte(c.thân)); status != http.StatusNotFound {
			t.Errorf("POST %s %s trả %d: %s; muốn 404", c.path, c.thân, status, body)
		}
	}
	var n int
	if err := app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&n); err != nil || n != 0 {
		t.Errorf("sổ có %d dòng (%v), muốn 0", n, err)
	}
}

// TestSoThaoTacDanhSachCuaKey: danh sách model, nhà cung cấp và IP là phép cho hay cấm của
// key, nên sổ phải nói đúng mục nào vừa vào, mục nào vừa ra, danh sách dài mấy cũng vậy.
// So như tập hợp: trang gửi lại danh sách theo thứ tự nó vẽ.
func TestSoThaoTacDanhSachCuaKey(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	dài := func(khuôn string) (out []string) {
		for i := range 9 {
			out = append(out, fmt.Sprintf(khuôn, i))
		}
		return out
	}
	model, ip, ncc := dài("claude-model-rat-dai-%d"), dài("203.0.113.10%d"), dài("nha-cung-cap-rat-dai-%d")
	đảo := slices.Clone(model)
	slices.Reverse(đảo)
	thêm := func(ds []string, mục ...string) []string { return append(slices.Clone(ds), mục...) }

	for _, c := range []struct {
		tên             string
		model, ncc, ips []string
		muốn            string
	}{
		{"từ mọi thứ sang danh sách", model, nil, []string{"203.0.113.7"},
			"model cho phép mọi model → " + strings.Join(model, ", ") + "; IP cho phép mọi IP → 203.0.113.7"},
		{"đổi thứ tự, lặp mục", thêm(đảo, model[0], " "+model[1]), nil, []string{"203.0.113.7"}, "không đổi gì"},
		{"thêm và bỏ trong một lần lưu", thêm(model[1:], "grok-5"), ncc, ip,
			"model cho phép thêm grok-5 và bỏ " + model[0] +
				"; nhà cung cấp cho phép mọi nhà cung cấp → " + strings.Join(ncc, ", ") +
				"; IP cho phép 203.0.113.7 → " + strings.Join(ip, ", ")},
		{"mở cho cả thế giới ở cuối danh sách dài", thêm(model[1:], "grok-5"), thêm(ncc, "kiro"), thêm(ip, "0.0.0.0/0"),
			"nhà cung cấp cho phép thêm kiro; IP cho phép thêm 0.0.0.0/0"},
		{"bỏ hết danh sách", nil, ncc[:8], nil,
			"model cho phép claude-model-rat-dai-1, claude-model-rat-dai-2, claude-model-rat-dai-3, claude-model-rat-dai-4, " +
				"claude-model-rat-dai-5, claude-model-rat-dai-6, claude-model-rat-dai-7, claude-model-rat-dai-8, grok-5 → mọi model" +
				"; nhà cung cấp cho phép bỏ kiro, " + ncc[8] +
				"; IP cho phép 0.0.0.0/0, " + strings.Join(ip, ", ") + " → mọi IP"},
		// Danh sách có một mục trống không phải danh sách rỗng: cổng chặn mọi lượt.
		{"mục trống", []string{""}, ncc[:8], nil, "model cho phép mọi model → (trống)"},
	} {
		thân, err := json.Marshal(map[string]any{"id": "k1", "expires_at": -1,
			"allowed_models": c.model, "allowed_providers": c.ncc, "ip_allowlist": c.ips})
		if err != nil {
			t.Fatal(err)
		}
		if status, body := call(t, app, "POST", "/keys/update", thân); status != http.StatusOK {
			t.Fatalf("%s: trả %d: %s", c.tên, status, body)
		}
		if r, muốn := dòngCuối(t, app), "POST /keys/update: "+c.muốn; r.Detail != muốn {
			t.Errorf("%s\n  được %q\n  muốn %q", c.tên, r.Detail, muốn)
		}
	}
}

// TestSoThaoTacChuDaiKhacOCuoi: hai chữ dài chỉ khác nhau ở đoạn cuối thì sổ phải cho
// thấy đoạn khác ấy, không phải hai vế cắt ra giống hệt.
func TestSoThaoTacChuDaiKhacOCuoi(t *testing.T) {
	đầu := strings.Repeat("Gói dành cho nhóm nhỏ. ", 10)
	for _, c := range []struct{ cũ, mới, muốn string }{
		{đầu + "Hỗ trợ 24/7", đầu + "KHÔNG hỗ trợ, không hoàn tiền", "mô tả …Hỗ trợ 24/7 → …KHÔNG hỗ trợ, không hoàn tiền"},
		{đầu, đầu + "Không hoàn tiền", "mô tả … → …Không hoàn tiền"},
		{đầu + strings.Repeat("a", 300), đầu + strings.Repeat("b", 300),
			"mô tả …" + strings.Repeat("a", 119) + "… → …" + strings.Repeat("b", 119) + "…"},
		{"ngắn", đầu, "mô tả ngắn → " + auditText(đầu)},
		// Chỗ khác nằm ngay ở chỗ cắt.
		{strings.Repeat("a", 120), strings.Repeat("a", 120) + "KHÔNG", "mô tả … → …KHÔNG"},
		{strings.Repeat("a", 119), strings.Repeat("a", 119) + "KHÔNG", "mô tả … → …KHÔNG"},
		{đầu, đầu, "không đổi gì"},
	} {
		var đổi sổĐổi
		đổi.ô("mô tả", c.cũ, c.mới)
		if got := đổi.String(); got != c.muốn {
			t.Errorf("được %q\nmuốn %q", got, c.muốn)
		}
	}
}

// TestSoThaoTacCaiDatDai: khoá cài đặt dài cũng vậy.
func TestSoThaoTacCaiDatDai(t *testing.T) {
	cột := strings.Repeat("cot_dai,", 16)
	if got, muốn := settingChange("user_log_columns", sql.NullString{String: cột + "rid", Valid: true}, cột+"stream"),
		"user_log_columns …rid → …stream"; got != muốn {
		t.Errorf("được %q\nmuốn %q", got, muốn)
	}
}

// TestSoThaoTacNoiDungGoi: hạn mức, model, nguồn, credential và phần đặt sẵn cho key là thứ
// người mua nhận được, nên sửa cái nào thì dòng sổ phải nêu cái ấy, ngoài mã gói thay nó.
func TestSoThaoTacNoiDungGoi(t *testing.T) {
	app := newTestApp(t)
	gieoCredential(t, app, "kiro-1", "kiro")
	gieoCredential(t, app, "kiro-2", "kiro")

	thân := map[string]any{"name": "Gói Thử", "price_credit": 5000000, "duration_days": 30, "rpm": 60, "visible": true,
		"windows": []lineInput{{Dimension: "token", TotalAmount: new(int64(1000))}}}
	gửi := func(path string) {
		t.Helper()
		b, err := json.Marshal(thân)
		if err != nil {
			t.Fatal(err)
		}
		if status, body := call(t, app, "POST", path, b); status != http.StatusOK {
			t.Fatalf("POST %s %s trả %d: %s", path, b, status, body)
		}
	}
	đangBán := func() (mã string) {
		t.Helper()
		if err := app.DB.SQL().QueryRow(`SELECT id FROM packages WHERE retired_at = 0`).Scan(&mã); err != nil {
			t.Fatal(err)
		}
		return mã
	}
	gửi("/packages")

	haiDòng := []lineInput{
		{Dimension: "token", TotalAmount: new(int64(2000))},
		{Dimension: "credit", TotalAmount: new(int64(20000000)), WindowHours: 24, ScopeModels: []string{"claude-opus-*"}, ScopeRefs: []string{"kiro"}},
	}
	trần := func(ref string, giờ int64, phạmVi string) credInput {
		return credInput{AccountRef: ref, CapDimension: "token", CapAmount: 5000, CapWindowHours: giờ, CapScope: phạmVi}
	}
	for _, c := range []struct {
		đổi  map[string]any
		muốn string
	}{
		{map[string]any{"windows": []lineInput{{Dimension: "token", TotalAmount: new(int64(2000))}}}, "hạn mức 1.000 token → 2.000 token"},
		{map[string]any{"overflow_to_wallet": true}, "hết gói thì trừ ví không → có"},
		{map[string]any{"log_mode": "full"}, "chế độ log mặc định của hệ → đầy đủ"},
		{map[string]any{"binding_mode": "plugin", "binding_strategy": "round-robin"},
			"cách gán credential mặc định của hệ → plugin chọn; chiến lược chọn mặc định của hệ → chia lượt"},
		{map[string]any{"binding_mode": "cpa", "binding_strategy": "priority"},
			"cách gán credential plugin chọn → để CPA chọn; chiến lược chọn chia lượt → theo ưu tiên"},
		{map[string]any{"allowed_models": []string{"gpt-5", "claude-*"}}, "model cho phép mọi model → claude-*, gpt-5"},
		{map[string]any{"allowed_models": []string{"claude-*", "gpt-5", "grok-5"}}, "model cho phép thêm grok-5"},
		{map[string]any{"allowed_refs": []string{"kiro"}}, "nguồn được dùng mọi nguồn → kiro"},
		{map[string]any{"ip_allowlist": []string{"203.0.113.7"}}, "IP cho phép mọi IP → 203.0.113.7"},
		{map[string]any{"windows": haiDòng}, "hạn mức thêm $20 mỗi 24 giờ (chỉ claude-opus-* · nguồn kiro)"},
		{map[string]any{"windows": []lineInput{haiDòng[1], haiDòng[0]}, "price_credit": 6000000}, "giá $5 → $6"},
		{map[string]any{"windows": []lineInput{{Dimension: "request"}}},
			"hạn mức $20 mỗi 24 giờ (chỉ claude-opus-* · nguồn kiro), 2.000 token → không giới hạn request"},
		{map[string]any{"credentials": []credInput{trần("kiro:kiro-1", 24, "")}},
			"credential mọi credential của key → kiro:kiro-1 (trần 5.000 token mỗi 24 giờ, riêng từng người mua)"},
		{map[string]any{"credentials": []credInput{trần("kiro:kiro-1", 24, "per_buyer"), trần("kiro:kiro-2", 0, "shared")}},
			"credential thêm kiro:kiro-2 (trần 5.000 token trọn đời, chung cả đợt bán)"},
	} {
		cũ := đangBán()
		thân["id"] = cũ
		maps.Copy(thân, c.đổi)
		gửi("/packages/update")
		mới := đangBán()
		if r, muốn := dòngCuối(t, app), "POST /packages/update: Gói Thử ("+cũ+"): thay bằng "+mới+"; "+c.muốn; mới == cũ || r.Detail != muốn {
			t.Errorf("đổi %v\n  được %q\n  muốn %q", c.đổi, r.Detail, muốn)
		}
	}

	// Lưu tại chỗ không ghi nguồn, nên cách viết khác của cùng một danh sách không phải là đổi.
	thân["id"], thân["allowed_refs"], thân["stock_total"] = đangBán(), []string{"kiro", "kiro", ""}, 3
	gửi("/packages/update")
	if r, muốn := dòngCuối(t, app), "POST /packages/update: Gói Thử ("+đangBán()+"): số suất bán không giới hạn → 3"; r.Detail != muốn {
		t.Errorf("lưu tại chỗ\n  được %q\n  muốn %q", r.Detail, muốn)
	}
}

// TestSoThaoTacGhiMoiTruongCuaGoi: trường mới của gói mà quên ghi vào sổ thì đỏ ở đây.
func TestSoThaoTacGhiMoiTruongCuaGoi(t *testing.T) {
	// Mã và vòng đời do hệ đặt, không phải người vận hành.
	hệĐặt := []string{"ID", "RetiredAt", "PurgeAt", "ReplacesID", "CreatedAt"}
	kiểu := reflect.TypeFor[plans.Package]()
	for i := range kiểu.NumField() {
		tên := kiểu.Field(i).Name
		if slices.Contains(hệĐặt, tên) {
			continue
		}
		var mới plans.Package
		switch v := reflect.ValueOf(&mới).Elem().Field(i); v.Interface().(type) {
		case string:
			v.SetString("x")
		case int, int64:
			v.SetInt(1)
		case bool:
			v.SetBool(true)
		case []string:
			v.Set(reflect.ValueOf([]string{"x"}))
		case *int64:
			v.Set(reflect.ValueOf(new(int64(1))))
		default:
			t.Fatalf("trường %s có kiểu %s, thêm nó vào phép thử", tên, v.Type())
		}
		var đổi sổĐổi
		if đổi.gói(plans.Package{}, mới); len(đổi) != 1 {
			t.Errorf("đổi %s để lại %q, muốn đúng một ô", tên, đổi)
		}
	}
}
