package api

import (
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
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
