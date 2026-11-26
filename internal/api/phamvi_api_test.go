package api

import (
	"net/http"
	"testing"
)

const thânGóiPhạmVi = `"visible":true,"price_credit":0,"duration_days":0,"rpm":0,` +
	`"windows":[{"dimension":"token","total_amount":100000000,"window_hours":168},` +
	`{"dimension":"token","total_amount":20000000,"window_hours":168,"scope_models":["claude-opus-*"]}]`

// Phạm vi model đi trọn đường: lưu trên dòng gói, chép sang grant khi gắn, và
// là NỘI DUNG của gói (đổi phạm vi thì sinh gói mới).
func TestPhamViModelDiTuGoiSangKey(t *testing.T) {
	app := newTestApp(t)
	status, tạo, body := gọiGói(t, app, "/packages", `{"name":"Tổng + opus",`+thânGóiPhạmVi+`}`)
	if status != http.StatusOK {
		t.Fatalf("tạo gói có phạm vi trả %d: %s", status, body)
	}
	gieoKey(t, app, "k1")
	if st, bd := call(t, app, "POST", "/keys/packages",
		[]byte(`{"key_id":"k1","package_id":"`+tạo.Package.ID+`"}`)); st != http.StatusOK {
		t.Fatalf("gắn gói trả %d: %s", st, bd)
	}
	rows, err := app.DB.SQL().Query(`SELECT total_amount, scope_models FROM key_packages WHERE key_id = 'k1' ORDER BY total_amount`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	got := map[int64]string{}
	for rows.Next() {
		var total int64
		var scope string
		if err := rows.Scan(&total, &scope); err != nil {
			t.Fatal(err)
		}
		got[total] = scope
	}
	if got[100000000] != "" || got[20000000] != `["claude-opus-*"]` || len(got) != 2 {
		t.Fatalf("grant mang phạm vi %v, muốn tổng rỗng và opus [\"claude-opus-*\"]", got)
	}

	// Đổi phạm vi là đổi nội dung: sinh gói mới, gói cũ ngừng bán.
	status, sửa, body := gọiGói(t, app, "/packages/update", `{"id":"`+tạo.Package.ID+`","name":"Tổng + opus",`+
		`"visible":true,"price_credit":0,"duration_days":0,"rpm":0,`+
		`"windows":[{"dimension":"token","total_amount":100000000,"window_hours":168},`+
		`{"dimension":"token","total_amount":20000000,"window_hours":168,"scope_models":["claude-sonnet-*"]}]}`)
	if status != http.StatusOK || !sửa.Replaced {
		t.Fatalf("đổi phạm vi trả %d replaced=%v, muốn sinh gói mới: %s", status, sửa.Replaced, body)
	}
}

// Hai dòng cùng đơn vị, cùng chu kỳ, cùng phạm vi vẫn là trùng.
func TestPhamViTrungVanBiTuChoi(t *testing.T) {
	app := newTestApp(t)
	status, _, body := gọiGói(t, app, "/packages", `{"name":"Trùng","visible":true,"price_credit":0,`+
		`"windows":[{"dimension":"token","total_amount":1,"window_hours":24,"scope_models":["a"]},`+
		`{"dimension":"token","total_amount":2,"window_hours":24,"scope_models":[" a "]}]}`)
	if status == http.StatusOK {
		t.Fatalf("hai dòng cùng phạm vi mà tạo được gói: %s", body)
	}
}
