package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
)

// Nguồn được dùng và phạm vi nguồn đi trọn đường gói → key, và mục nguồn không
// có trong danh mục bị từ chối trước khi ghi.
func TestNguonDiTuGoiSangKey(t *testing.T) {
	app := newTestApp(t)
	gieoCredential(t, app, "kiro-a.json", "kiro")
	status, tạo, body := gọiGói(t, app, "/packages", `{"name":"Kiro riêng","visible":true,"price_credit":0,`+
		`"allowed_refs":["kiro"],`+
		`"windows":[{"dimension":"token","total_amount":1000,"window_hours":24},`+
		`{"dimension":"token","total_amount":100,"window_hours":24,"scope_refs":["kiro:kiro-a.json"]}]}`)
	if status != http.StatusOK {
		t.Fatalf("tạo gói trả %d: %s", status, body)
	}
	gieoKey(t, app, "k1")
	if st, bd := call(t, app, "POST", "/keys/packages",
		[]byte(`{"key_id":"k1","package_id":"`+tạo.Package.ID+`"}`)); st != http.StatusOK {
		t.Fatalf("gắn gói trả %d: %s", st, bd)
	}
	var n int
	if err := app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM key_packages WHERE key_id = 'k1' AND pkg_refs = '["kiro"]'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("grant mang nguồn được dùng ở %d dòng (%v), muốn 2", n, err)
	}
	if err := app.DB.SQL().QueryRow(`SELECT COUNT(*) FROM key_packages WHERE key_id = 'k1' AND scope_refs = '["kiro:kiro-a.json"]'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("grant có %d dòng theo nguồn (%v), muốn 1", n, err)
	}

	if st, bd := call(t, app, "POST", "/packages", []byte(`{"name":"Lạ","price_credit":0,"allowed_refs":["kiro:khong-co.json"],`+
		`"windows":[{"dimension":"token","total_amount":1}]}`)); st == http.StatusOK {
		t.Fatalf("nguồn không có trong danh mục mà tạo được gói: %s", bd)
	}
}

// Trần trên nguồn: đặt, đọc kèm phần đã dùng, bỏ; mục không có thật bị từ chối.
func TestTranTrenNguonQuaAPI(t *testing.T) {
	app := newTestApp(t)
	gieoCredential(t, app, "kiro-a.json", "kiro")
	if st, bd := call(t, app, "POST", "/source-caps", []byte(`{"ref":"kiro","dimension":"credit","amount":5000000,"window_hours":24}`)); st != http.StatusOK {
		t.Fatalf("đặt trần trả %d: %s", st, bd)
	}
	st, bd := call(t, app, "GET", "/source-caps", nil)
	var out struct {
		Caps []struct {
			Ref    string `json:"ref"`
			Amount int64  `json:"amount"`
			Used   int64  `json:"used"`
		} `json:"caps"`
	}
	if st != http.StatusOK || json.Unmarshal(bd, &out) != nil || len(out.Caps) != 1 || out.Caps[0].Ref != "kiro" || out.Caps[0].Amount != 5000000 {
		t.Fatalf("đọc trần trả %d: %s", st, bd)
	}
	if st, bd := call(t, app, "POST", "/source-caps", []byte(`{"ref":"lạ","dimension":"credit","amount":1,"window_hours":24}`)); st == http.StatusOK {
		t.Fatalf("trần trên nguồn không có thật mà đặt được: %s", bd)
	}
	if st, bd := call(t, app, "POST", "/source-caps/delete", []byte(`{"ref":"kiro"}`)); st != http.StatusOK {
		t.Fatalf("bỏ trần trả %d: %s", st, bd)
	}
}

// Thêm trần cho một nguồn đã có trần bị từ chối: mỗi nguồn một trần, và bản trước
// lặng lẽ thay trần tiền đang canh tài khoản bằng trần vừa thêm. Sửa thì phải nói
// là sửa.
func TestThemTranChoNguonDaCoTranBiTuChoi(t *testing.T) {
	app := newTestApp(t)
	gieoCredential(t, app, "kiro-a.json", "kiro")
	đọc := func() plans.SourceCap {
		t.Helper()
		caps, err := plans.ListSourceCaps(app.DB)
		if err != nil || len(caps) != 1 {
			t.Fatalf("có %d trần (%v), muốn 1", len(caps), err)
		}
		return caps[0]
	}
	if st, bd := call(t, app, "POST", "/source-caps", []byte(`{"ref":"kiro","dimension":"credit","amount":5000000,"window_hours":24}`)); st != http.StatusOK {
		t.Fatalf("đặt trần đầu trả %d: %s", st, bd)
	}
	st, bd := call(t, app, "POST", "/source-caps", []byte(`{"ref":" kiro ","dimension":"request","amount":1000,"window_hours":1}`))
	if st != http.StatusConflict || !strings.Contains(string(bd), "đã có trần") {
		t.Errorf("thêm trần thứ hai trả %d: %s; muốn 409 nói nguồn đã có trần", st, bd)
	}
	if c := đọc(); c.Dimension != "credit" || c.Amount != 5000000 || c.WindowHours != 24 {
		t.Errorf("trần đang canh bị thay: %+v", c)
	}
	if st, bd := call(t, app, "POST", "/source-caps", []byte(`{"ref":"kiro","dimension":"request","amount":1000,"window_hours":1,"replace":true}`)); st != http.StatusOK {
		t.Fatalf("sửa trần trả %d: %s", st, bd)
	}
	if c := đọc(); c.Dimension != "request" || c.Amount != 1000 || c.WindowHours != 1 {
		t.Errorf("sửa rồi mà trần là %+v", c)
	}
}
