package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/combo"
	"github.com/nguyenha935/manager-key-pro/internal/hostpath"
)

const cấuHìnhRouter = `
port: 8317
plugins:
  configs:
    model-router:
      routes:
        - alias: cu-mot
          targets: [{model: model-a}, {group: cu-hai}]
        - alias: cu-hai
          strategy: round-robin
          targets: [{model: model-b, weight: 3}]
`

func comboApp(t *testing.T) *App {
	t.Helper()
	app := newTestApp(t)
	seedRequest(t, app.DB)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(cấuHìnhRouter), 0o600); err != nil {
		t.Fatal(err)
	}
	hostpath.SetPluginPath(path)
	hostpath.Refresh(nil)
	t.Cleanup(func() { hostpath.SetPluginPath(""); hostpath.Refresh(nil) })
	kho, err := combo.Open(app.DB)
	if err != nil {
		t.Fatal(err)
	}
	app.Combo, app.Router = kho, combo.NewRouter(hostpath.Path)
	if _, err := app.DB.SQL().Exec(`INSERT INTO host_models (model, owned_by, seen_at) VALUES
		('model-a','x',1), ('model-b','x',1), ('cu-mot','model-router',1), ('cu-hai','model-router',1), ('combo-ma','manager-key-pro',1)`); err != nil {
		t.Fatal(err)
	}
	return app
}

type comboTrangKiểm struct {
	Combos []struct {
		ID, Alias, Strategy string
		Enabled, Shadowed   bool
		Targets             []struct {
			Kind, Model string
			Weight      int64
			Missing     bool
		}
		Parents []string
	}
	Error string
}

func (c comboTrangKiểm) id(t *testing.T, alias string) string {
	t.Helper()
	for _, x := range c.Combos {
		if x.Alias == alias {
			return x.ID
		}
	}
	t.Fatalf("không có combo %s trong %+v", alias, c)
	return ""
}

// TestLuatTrangCombo đi hết vòng đời một combo qua đúng các tuyến trang quản trị gọi.
func TestLuatTrangCombo(t *testing.T) {
	app := comboApp(t)
	gọi := func(muốn int, method, path, body string) (out comboTrangKiểm) {
		t.Helper()
		mã, raw := call(t, app, method, path, []byte(body))
		if mã != muốn {
			t.Fatalf("%s %s %s trả %d %s, muốn %d", method, path, body, mã, raw, muốn)
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	sổ := func() string {
		t.Helper()
		var d string
		if err := app.DB.SQL().QueryRow(`SELECT action || ' ' || detail FROM audit_log ORDER BY id DESC LIMIT 1`).Scan(&d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	lưu := func(id, alias string, models ...string) string {
		var đích []map[string]any
		for _, m := range models {
			đích = append(đích, map[string]any{"model": m, "weight": 1, "provider": "bị bỏ qua"})
		}
		raw, _ := json.Marshal(map[string]any{"id": id, "alias": alias, "strategy": "priority", "cooldown_seconds": 60, "enabled": true, "targets": đích})
		return string(raw)
	}

	for tên, body := range map[string]string{
		"trùng tên model thật":       lưu("", "Model-A", "model-b"),
		"đích là combo model-router": lưu("", "moi", "cu-hai"),
		"không model nào":            lưu("", "moi"),
		"thân hỏng":                  `{`,
	} {
		if out := gọi(http.StatusBadRequest, "POST", "/combos", body); out.Error == "" {
			t.Errorf("%s: không nói lý do", tên)
		}
	}

	trang := gọi(200, "POST", "/combos", lưu("", "moi", "model-a", "model-la", "model-b"))
	id := trang.id(t, "moi")
	if c := trang.Combos[0]; !c.Enabled || c.Shadowed || c.Targets[0].Missing || !c.Targets[1].Missing {
		t.Fatalf("%+v", c)
	}
	// Với combo, đổi thứ tự là đổi nghĩa: sổ phải nói ra trọn danh sách.
	gọi(200, "POST", "/combos", lưu(id, "", "model-b", "model-a", "model-la"))
	if d := sổ(); d != "combo.set POST /combos: moi: model đích model-a, model-la, model-b → model-b, model-a, model-la" {
		t.Fatalf("sổ ghi %q", d)
	}
	gọi(200, "POST", "/combos", lưu("", "cha", "moi", "model-b"))

	if _, err := app.DB.SQL().Exec(`UPDATE keys SET allowed_models = '["model-a","MOI"]'`); err != nil {
		t.Fatal(err)
	}
	_, raw := call(t, app, "GET", "/combos/usage?id="+id, nil)
	var dùng map[string]any
	if err := json.Unmarshal(raw, &dùng); err != nil || dùng["keys"] != 1.0 || !reflect.DeepEqual(dùng["parents"], []any{"cha"}) {
		t.Fatalf("nơi dùng: %s", raw)
	}
	if out := gọi(400, "POST", "/combos/delete", fmt.Sprintf(`{"id":%q}`, id)); !strings.Contains(out.Error, "cha") {
		t.Fatalf("xoá combo đang nằm trong combo khác: %q", out.Error)
	}
	gọi(200, "POST", "/combos/enabled", fmt.Sprintf(`{"id":%q,"enabled":false}`, id))
	if d := sổ(); !strings.HasSuffix(d, "moi: trạng thái đang bật → đang tắt") || app.Combo.Owns("moi") {
		t.Fatalf("tắt combo: %q", d)
	}
	gọi(400, "POST", "/combos/enabled", fmt.Sprintf(`{"id":%q}`, id))
	gọi(404, "POST", "/combos/enabled", `{"id":"khong-co","enabled":true}`)
	gọi(404, "GET", "/combos/usage?id=khong-co", "")

	// Nhập từ model-router: xem trước không ghi gì; nhập xong combo ở trạng thái tắt và trang nói
	// model-router còn khai cùng tên.
	_, raw = call(t, app, "GET", "/combos/import", nil)
	var xem combo.ImportPreview
	if err := json.Unmarshal(raw, &xem); err != nil || !xem.Active || len(xem.Combos) != 2 || len(app.Combo.Book().All()) != 2 {
		t.Fatalf("xem trước: %s", raw)
	}
	gọi(400, "POST", "/combos/import", `{}`)
	gọi(400, "POST", "/combos/import", `{"aliases":["cu-mot"]}`)
	trang = gọi(200, "POST", "/combos/import", `{"aliases":["cu-mot","cu-hai"]}`)
	for _, c := range trang.Combos {
		if cũ := strings.HasPrefix(c.Alias, "cu-"); cũ != c.Shadowed || cũ && c.Enabled {
			t.Fatalf("%+v", c)
		}
	}
	if d := sổ(); d != "combo.import POST /combos/import: cu-hai, cu-mot" {
		t.Fatalf("sổ ghi %q", d)
	}

	// Danh sách chọn model: mỗi tên một dòng, nói đúng loại; combo đã xoá mà CPA còn kể thì ẩn.
	_, raw = call(t, app, "GET", "/cpa/models", nil)
	var models struct {
		Models []struct{ Model, Kind string }
	}
	if err := json.Unmarshal(raw, &models); err != nil {
		t.Fatal(err)
	}
	loại := map[string]string{}
	for _, m := range models.Models {
		if _, trùng := loại[m.Model]; trùng {
			t.Errorf("%s có hai dòng", m.Model)
		}
		loại[m.Model] = m.Kind
	}
	if muốn := map[string]string{"model-a": "", "model-b": "", "cu-mot": "combo", "cu-hai": "combo", "moi": "combo", "cha": "combo"}; !reflect.DeepEqual(loại, muốn) {
		t.Fatalf("danh sách chọn %v", loại)
	}
	_, raw = call(t, app, "GET", "/pricing/effective", nil)
	var giá struct {
		Rows []struct{ Model, Origin string }
	}
	if err := json.Unmarshal(raw, &giá); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range giá.Rows {
		if (r.Origin == "combo") != (loại[r.Model] == "combo") {
			t.Errorf("%s có xuất xứ giá %q", r.Model, r.Origin)
		}
		if r.Origin == "combo" {
			n++
		}
	}
	if n != 4 {
		t.Fatalf("bảng giá có %d combo", n)
	}

	gọi(200, "POST", "/combos/delete", fmt.Sprintf(`{"id":%q}`, trang.id(t, "cha")))
	gọi(200, "POST", "/combos/delete", fmt.Sprintf(`{"id":%q}`, id))
	if d := sổ(); d != "combo.delete POST /combos/delete: moi: model-b, model-a, model-la" {
		t.Fatalf("sổ ghi %q", d)
	}
}
