package portal

import (
	"net/http"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// datGioiHan ghi thẳng các điều khoản của key bằng SQL: phép kiểm này nói về
// cái màn hình được thấy, không về đường người vận hành sửa key.
func datGioiHan(t *testing.T, db *store.DB, keyID string) {
	t.Helper()
	if _, err := db.SQL().Exec(`UPDATE keys SET allowed_models = ?, allowed_providers = ?,
			ip_allowlist = ?, rpm = 60 WHERE id = ?`,
		`["claude-*","gpt-5.6-sol"]`,
		`["antigravity","codex:codex-chu.thu@example.com.json","codex:codex-khac@example.com.json"]`,
		`["203.0.113.7","10.0.0.0/8"]`, keyID); err != nil {
		t.Fatalf("đặt giới hạn cho key: %v", err)
	}
	if _, err := db.SQL().Exec(`INSERT INTO key_account_bindings (key_id, account_ref, created_at) VALUES (?, ?, ?), (?, ?, ?)`,
		keyID, "codex:codex-chu.thu@example.com.json", store.Now(), keyID, "codex:codex-khac@example.com.json", store.Now()); err != nil {
		t.Fatalf("gán credential cho key: %v", err)
	}
	// Một dòng gói ghim đúng một tài khoản: phạm vi nguồn của nó là mã credential.
	k, err := keys.ByID(db, keyID)
	if err != nil {
		t.Fatal(err)
	}
	trần := int64(1000)
	if _, err := plans.Attach(db, plans.AttachInput{KeyID: keyID, UserID: k.UserID, QuotaMode: plans.ModeRolling, CreatedBy: "thu",
		Lines: []plans.Line{{Dimension: plans.DimensionToken, TotalAmount: &trần, WindowHours: 24,
			ScopeRefs: []string{"codex:codex-chu.thu@example.com.json"}}}}); err != nil {
		t.Fatalf("gắn gói ghim nguồn: %v", err)
	}
}

// TestKiemKeyCongKhaiCoThongTinKhongLoBiMat: người cầm chuỗi key thấy điều
// khoản của key (model, RPM, nhà cung cấp, số credential gán), nhưng không đọc
// được dải IP của chủ key và KHÔNG BAO GIỜ thấy mã credential, vì mã của
// credential OAuth là tên tệp có email của tài khoản bên thứ ba.
func TestKiemKeyCongKhaiCoThongTinKhongLoBiMat(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	chu := h.register("chukey", "matkhaurat-dai")
	k := h.makeKey(h.userID(chu), "key co gioi han")
	datGioiHan(t, h.db, k.ID)
	chuoi, err := keys.Reveal(h.db, testSecret, k.ID)
	if err != nil {
		t.Fatalf("đọc chuỗi key: %v", err)
	}
	bearer := map[string]string{"Authorization": "Bearer " + chuoi}

	status, raw := h.callRaw(h.client(), "GET", "/v1/key/check", nil, bearer)
	if status != http.StatusOK {
		t.Fatalf("kiểm key trả %d: %s", status, raw)
	}
	for _, bíMật := range []string{"example.com", "203.0.113.7", "10.0.0.0/8"} {
		if strings.Contains(raw, bíMật) {
			t.Errorf("kiểm key công khai lộ %q", bíMật)
		}
	}
	// Chủ key thấy dải IP của mình, nhưng mã credential thì không ai ngoài người
	// vận hành được thấy.
	for _, đường := range []string{"/me/keys", "/me/keys/detail?id=" + k.ID, "/v1/key/check"} {
		_, thô := h.callRaw(chu, "GET", đường, nil, bearer)
		if strings.Contains(thô, "example.com") || strings.Contains(thô, "codex-chu") {
			t.Errorf("%s lộ mã credential: %s", đường, thô)
		}
		if !strings.Contains(thô, "codex (một tài khoản)") {
			t.Errorf("%s không nói dòng gói áp cho một tài khoản codex: %s", đường, thô)
		}
	}
	_, out := h.call(h.client(), "GET", "/v1/key/check", nil, bearer)
	info, _ := out["info"].(map[string]any)
	if info == nil {
		t.Fatalf("thiếu thẻ thông tin: %v", out)
	}
	if n, _ := info["ip_count"].(float64); n != 2 {
		t.Errorf("ip_count = %v, mong 2", info["ip_count"])
	}
	if _, có := info["ips"]; có {
		t.Errorf("khách thấy danh sách IP: %v", info["ips"])
	}
	if rpm, _ := info["rpm"].(float64); rpm != 60 {
		t.Errorf("rpm = %v, mong 60", info["rpm"])
	}
	if models, _ := info["models"].([]any); len(models) != 2 {
		t.Errorf("models = %v, mong 2 mục", info["models"])
	}
	if gắn, _ := info["bound_credentials"].(float64); gắn != 2 {
		t.Errorf("bound_credentials = %v, mong 2", info["bound_credentials"])
	}
	nhà, _ := info["providers"].([]any)
	if len(nhà) != 2 {
		t.Fatalf("providers = %v, mong 2 nhà cung cấp", nhà)
	}
	ag, _ := nhà[0].(map[string]any)
	cx, _ := nhà[1].(map[string]any)
	if ag["provider"] != "antigravity" || ag["whole_provider"] != true ||
		cx["provider"] != "codex" || cx["whole_provider"] != false || cx["count"] != float64(2) {
		t.Errorf("providers tóm sai: %v", nhà)
	}
	// Khách không đăng nhập thì không có mã key để mở trang quản lý.
	if _, có := out["own_key_id"]; có {
		t.Errorf("khách nhận own_key_id")
	}

	// Chủ key đăng nhập dán đúng key của mình thì được mời mở trang quản lý.
	_, cuaChu := h.call(chu, "GET", "/v1/key/check", nil, bearer)
	if cuaChu["own_key_id"] != k.ID {
		t.Errorf("own_key_id của chủ = %v, mong %s", cuaChu["own_key_id"], k.ID)
	}
	// Người khác đăng nhập thì như khách.
	la := h.register("nguoila", "matkhaurat-dai")
	_, cuaLa := h.call(la, "GET", "/v1/key/check", nil, bearer)
	if _, có := cuaLa["own_key_id"]; có {
		t.Errorf("người lạ nhận own_key_id")
	}
}

// TestKeyCuaChuCoDuIPKhongCoMaCredential: chủ key thấy đủ danh sách IP (chính
// họ đặt nó) nhưng hai tuyến /me/keys vẫn không gửi mã credential. Bản trước
// gửi nguyên allowed_providers của keys.Key.
func TestKeyCuaChuCoDuIPKhongCoMaCredential(t *testing.T) {
	h := newHarness(t)
	h.set(settingRegistrationOpen, "1")
	chu := h.register("chukey2", "matkhaurat-dai")
	k := h.makeKey(h.userID(chu), "key co gioi han")
	datGioiHan(t, h.db, k.ID)

	for _, path := range []string{"/me/keys", "/me/keys/detail?id=" + k.ID} {
		status, raw := h.callRaw(chu, "GET", path, nil, nil)
		if status != http.StatusOK {
			t.Fatalf("%s trả %d: %s", path, status, raw)
		}
		if strings.Contains(raw, "example.com") {
			t.Errorf("%s lộ mã credential", path)
		}
		if !strings.Contains(raw, "203.0.113.7") {
			t.Errorf("%s không có danh sách IP cho chủ key", path)
		}
	}
	_, list := h.call(chu, "GET", "/me/keys", nil, nil)
	items, _ := list["keys"].([]any)
	if len(items) != 1 {
		t.Fatalf("mong 1 key, có %d", len(items))
	}
	item, _ := items[0].(map[string]any)
	if _, có := item["plans"].([]any); !có {
		t.Errorf("danh sách key thiếu plans: %v", item)
	}
	info, _ := item["info"].(map[string]any)
	if ips, _ := info["ips"].([]any); len(ips) != 2 {
		t.Errorf("chủ key thấy %v IP, mong 2", info["ips"])
	}
}
