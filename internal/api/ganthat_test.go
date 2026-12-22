package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Bộ kiểm này canh trạng thái TẮT của "Gán credential cố định cho key này".
//
// Tắt là giữ nguyên danh sách kèm trần, với enabled=false, chứ không xoá: bật
// lại phải dùng tiếp đúng danh sách cũ. Bộ chọn credential coi key không có
// ràng buộc nào đang bật là key không gán, nên tắt vẫn dừng ở hai lớp đầu.

func thânGán(enabled bool, refs ...string) []byte {
	var b strings.Builder
	b.WriteString(`{"key_id":"k1","bindings":[`)
	for i, ref := range refs {
		if i > 0 {
			b.WriteString(",")
		}
		on := "false"
		if enabled {
			on = "true"
		}
		b.WriteString(`{"account_ref":"` + ref + `","priority":` + string(rune('0'+i)) +
			`,"enabled":` + on + `,"cap_kind":"manual","cap_dimension":"token","cap_amount":500,"cap_window_hours":24}`)
	}
	b.WriteString(`]}`)
	return []byte(b.String())
}

func TestTatGanCoDinhGiuDanhSachVaTran(t *testing.T) {
	app := newTestApp(t)
	gieoKey(t, app, "k1")
	gieoCredential(t, app, mãOAuth, "codex")
	gieoCredential(t, app, mãAPIKey, "claude")

	if status, body := call(t, app, "POST", "/keys/bindings", thânGán(true, mãOAuth, mãAPIKey)); status != 200 {
		t.Fatalf("gán credential: %d %s", status, body)
	}
	if status, body := call(t, app, "POST", "/keys/bindings", thânGán(false, mãOAuth, mãAPIKey)); status != 200 {
		t.Fatalf("lưu trạng thái tắt: %d %s", status, body)
	}
	list, err := scheduler.ListBindings(app.DB, "k1")
	if err != nil {
		t.Fatalf("đọc ràng buộc: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("tắt mà danh sách còn %d hàng, muốn giữ 2", len(list))
	}
	for _, b := range list {
		if b.Enabled || b.CapAmount != 500 || b.CapKind != "manual" {
			t.Fatalf("hàng sau khi tắt = %+v, muốn enabled=false và giữ trần 500", b)
		}
	}
	// Tắt nghĩa là key không còn bị gán: credential nào danh sách cho phép
	// không cấm thì đi được, kể cả credential không có trong danh sách gán.
	if !scheduler.UsableByKey(nil, list, scheduler.Candidate{ID: "codex-khac.json", Provider: "codex"}) {
		t.Fatal("key đã tắt gán cố định mà vẫn bị khoá vào danh sách gán")
	}
}

func TestTatGanCoDinhKhongDoiCredentialConSong(t *testing.T) {
	app := newTestApp(t)
	gieoKey(t, app, "k1")
	// Credential đã rời CPA vẫn nằm trong danh sách: tắt phải lưu được.
	if status, body := call(t, app, "POST", "/keys/bindings", thânGán(false, "codex-da-roi-cpa.json")); status != 200 {
		t.Fatalf("lưu trạng thái tắt với credential đã rời CPA: %d %s", status, body)
	}
	// Còn bật thì vẫn phải từ chối, như trước.
	status, body := call(t, app, "POST", "/keys/bindings", thânGán(true, "codex-da-roi-cpa.json"))
	if status == 200 || !strings.Contains(string(body), "danh mục") {
		t.Fatalf("bật gán với credential không có trong danh mục mà không bị từ chối: %d %s", status, body)
	}
}

// Trần tay với chu kỳ 0 là trần TRỌN ĐỜI của key trên credential ấy. Bản trước
// lặng lẽ đổi 0 thành 24, nên một trần 5 đô cho cả đời key thành 5 đô mỗi ngày.
func TestTranTronDoiTrenCredentialDaGanGiuNguyen(t *testing.T) {
	app := newTestApp(t)
	gieoKey(t, app, "k1")
	gieoCredential(t, app, mãOAuth, "codex")
	// Đã dùng 300 token từ hai ngày trước: ngoài cửa sổ 24 giờ, trong trần trọn đời.
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO requests (request_id, key_id, user_id, started_at) VALUES ('r-cu', 'k1', 'u', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := app.DB.SQL().Exec(`
		INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id, settled_at, auth_id, billed_tokens)
		VALUES ('r-cu', 'served', 'served', 'k1', 'u', ?, ?, 300)`, store.Now()-48*3600*1000, mãOAuth); err != nil {
		t.Fatal(err)
	}
	thân := `{"key_id":"k1","bindings":[{"account_ref":"` + mãOAuth +
		`","enabled":true,"cap_kind":"manual","cap_dimension":"token","cap_amount":500,"cap_window_hours":0}]}`
	if status, body := call(t, app, "POST", "/keys/bindings", []byte(thân)); status != 200 {
		t.Fatalf("lưu trần trọn đời: %d %s", status, body)
	}
	status, body := call(t, app, "GET", "/keys/bindings?key_id=k1", nil)
	var out struct {
		Bindings []bindingView `json:"bindings"`
	}
	if status != 200 || json.Unmarshal(body, &out) != nil || len(out.Bindings) != 1 {
		t.Fatalf("đọc ràng buộc: %d %s", status, body)
	}
	if b := out.Bindings[0]; b.CapWindowHours != 0 || b.Used != 300 {
		t.Errorf("trần trọn đời lưu thành chu kỳ %d giờ, đã dùng %d; muốn 0 giờ và 300", b.CapWindowHours, b.Used)
	}
}
