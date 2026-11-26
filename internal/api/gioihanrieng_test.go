package api

import (
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// GIỚI HẠN RIÊNG CHO KEY khi gắn gói có sẵn: "gói 100M token, riêng opus tối
// đa 20M". Dòng riêng vào CÙNG grant với các dòng của gói, gói trong danh mục
// không đổi.

type dòngPhạmVi struct {
	Group, Dimension, Scope string
	Total, Window           int64
}

func đọcDòngPhạmVi(t *testing.T, app *App, keyID string) []dòngPhạmVi {
	t.Helper()
	rows, err := app.DB.SQL().Query(`SELECT group_id, dimension, scope_models,
		COALESCE(total_amount,-1), window_hours FROM key_packages WHERE key_id = ?
		ORDER BY dimension, scope_models`, keyID)
	if err != nil {
		t.Fatalf("đọc dòng: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var out []dòngPhạmVi
	for rows.Next() {
		var d dòngPhạmVi
		if err := rows.Scan(&d.Group, &d.Dimension, &d.Scope, &d.Total, &d.Window); err != nil {
			t.Fatalf("quét dòng: %v", err)
		}
		out = append(out, d)
	}
	return out
}

func TestGanGoiCoSanKemGioiHanRiengChoKey(t *testing.T) {
	app := newTestApp(t)
	pkgID := tạoGóiĐủ(t, app)
	gieoKey(t, app, "k1")
	status, body := call(t, app, "POST", "/keys/packages", []byte(`{"key_id":"k1","package_id":"`+pkgID+`",`+
		`"extra_lines":[{"dimension":"token","total_amount":2000000,"window_hours":168,"scope_models":["claude-opus-*"]}]}`))
	if status != http.StatusOK {
		t.Fatalf("gắn gói kèm giới hạn riêng trả %d: %s", status, body)
	}
	dòng := đọcDòngPhạmVi(t, app, "k1")
	if len(dòng) != 3 {
		t.Fatalf("muốn 2 dòng của gói + 1 dòng riêng, có %d: %+v", len(dòng), dòng)
	}
	for _, d := range dòng {
		if d.Group != dòng[0].Group {
			t.Fatalf("dòng riêng phải cùng grant với dòng của gói: %+v", dòng)
		}
	}
	riêng := dòng[2]
	if riêng.Dimension != "token" || riêng.Scope != `["claude-opus-*"]` || riêng.Total != 2000000 || riêng.Window != 168 {
		t.Fatalf("dòng riêng sai: %+v", riêng)
	}
	windows, err := plans.ListWindows(app.DB, pkgID)
	if err != nil || len(windows) != 2 {
		t.Fatalf("gói trong danh mục bị đổi: %d dòng, lỗi %v", len(windows), err)
	}
}

func TestGioiHanRiengKhongHopLeBiChan(t *testing.T) {
	app := newTestApp(t)
	pkgID := tạoGóiĐủ(t, app)
	gieoKey(t, app, "k1")
	cases := map[string]string{
		"trùng đúng một dòng của gói": `{"key_id":"k1","package_id":"` + pkgID + `",` +
			`"extra_lines":[{"dimension":"credit","total_amount":1,"window_hours":24}]}`,
		"gói theo chu kỳ mà dòng riêng không chu kỳ": `{"key_id":"k1","package_id":"` + pkgID + `",` +
			`"extra_lines":[{"dimension":"token","total_amount":1,"window_hours":0,"scope_models":["x"]}]}`,
		"giới hạn riêng mà không có gói": `{"key_id":"k1","quota_mode":"lifetime",` +
			`"lines":[{"dimension":"token","total_amount":5}],` +
			`"extra_lines":[{"dimension":"token","total_amount":1,"scope_models":["x"]}]}`,
		"nguồn không có trong danh mục": `{"key_id":"k1","package_id":"` + pkgID + `",` +
			`"extra_lines":[{"dimension":"token","total_amount":1,"window_hours":24,"scope_refs":["codex:khong-co.json"]}]}`,
	}
	for tên, thân := range cases {
		status, body := call(t, app, "POST", "/keys/packages", []byte(thân))
		if status != http.StatusBadRequest {
			t.Errorf("%s: trả %d, muốn 400: %s", tên, status, body)
		}
	}
	if n := len(đọcDòngPhạmVi(t, app, "k1")); n != 0 {
		t.Fatalf("lời gắn bị từ chối vẫn ghi %d dòng", n)
	}
}

// Thêm giới hạn riêng vào gói ĐÃ gắn trên key: dòng mới mang đúng nền của
// grant (gói, nhóm, ưu tiên, hạn dùng, gate model và rpm).
func TestThemGioiHanRiengVaoGoiDaGan(t *testing.T) {
	app := newTestApp(t)
	pkgID := tạoGóiĐủ(t, app)
	gieoKey(t, app, "k1")
	if status, body := call(t, app, "POST", "/keys/packages",
		[]byte(`{"key_id":"k1","package_id":"`+pkgID+`"}`)); status != http.StatusOK {
		t.Fatalf("gắn gói trả %d: %s", status, body)
	}
	trước := đọcGrant(t, app, "k1")
	nhóm := đọcDòngPhạmVi(t, app, "k1")[0].Group

	status, body := call(t, app, "POST", "/keys/packages/lines", []byte(`{"key_id":"k1","group_id":"`+nhóm+`",`+
		`"lines":[{"dimension":"request","total_amount":50,"window_hours":24,"scope_models":["claude-opus-*"]}]}`))
	if status != http.StatusOK {
		t.Fatalf("thêm giới hạn riêng trả %d: %s", status, body)
	}
	sau := đọcGrant(t, app, "k1")
	if len(sau) != len(trước)+1 {
		t.Fatalf("muốn thêm đúng một dòng: trước %d, sau %d", len(trước), len(sau))
	}
	var mới dòngGrant
	for _, d := range sau {
		if d.Dimension == "request" {
			mới = d
		}
	}
	mẫu := trước[0]
	if mới.PackageID != mẫu.PackageID || mới.QuotaMode != mẫu.QuotaMode || mới.ValidUntil != mẫu.ValidUntil ||
		mới.Models != mẫu.Models || mới.RPM != mẫu.RPM || mới.Total != 50 || mới.Window != 24 {
		t.Fatalf("dòng thêm không mang nền của grant: mới %+v, mẫu %+v", mới, mẫu)
	}
	for _, d := range đọcDòngPhạmVi(t, app, "k1") {
		if d.Group != nhóm {
			t.Fatalf("dòng thêm rơi sang nhóm khác: %+v", d)
		}
	}

	// Trùng dòng vừa thêm, và nhóm không có trên key: đều bị từ chối, không ghi gì.
	for _, ca := range []struct {
		tên, thân string
		muốn      int
	}{
		{"trùng dòng", `{"key_id":"k1","group_id":"` + nhóm + `","lines":[{"dimension":"request","total_amount":9,"window_hours":24,"scope_models":["claude-opus-*"]}]}`, http.StatusBadRequest},
		{"gói theo chu kỳ mà dòng không chu kỳ", `{"key_id":"k1","group_id":"` + nhóm + `","lines":[{"dimension":"token","total_amount":9,"window_hours":0,"scope_models":["claude-sonnet-*"]}]}`, http.StatusBadRequest},
		{"nhóm lạ", `{"key_id":"k1","group_id":"grp_khong_co","lines":[{"dimension":"request","total_amount":9,"window_hours":24}]}`, http.StatusNotFound},
	} {
		if status, body := call(t, app, "POST", "/keys/packages/lines", []byte(ca.thân)); status != ca.muốn {
			t.Errorf("%s: trả %d, muốn %d: %s", ca.tên, status, ca.muốn, body)
		}
	}
	if n := len(đọcGrant(t, app, "k1")); n != len(sau) {
		t.Fatalf("lời thêm bị từ chối vẫn ghi: %d dòng, muốn %d", n, len(sau))
	}
}

// Dòng riêng theo model chạy đúng phép VÀ: opus hết dòng riêng thì nhóm không
// phục vụ opus nữa, còn sonnet vẫn chạy bằng dòng của gói.
func TestGioiHanRiengTheoModelChiChanModelDo(t *testing.T) {
	app := newTestApp(t)
	pkgID := tạoGóiĐủ(t, app)
	gieoKey(t, app, "k1")
	if status, body := call(t, app, "POST", "/keys/packages", []byte(`{"key_id":"k1","package_id":"`+pkgID+`",`+
		`"extra_lines":[{"dimension":"request","total_amount":1,"window_hours":24,"scope_models":["claude-opus-*"]}]}`)); status != http.StatusOK {
		t.Fatalf("gắn gói trả %d: %s", status, body)
	}
	if _, err := app.DB.SQL().Exec(`UPDATE key_packages SET used_amount = 1, used_cycle = cycle_start
		WHERE key_id = 'k1' AND dimension = 'request'`); err != nil {
		t.Fatal(err)
	}
	now := store.Now()
	opus, err := plans.EligibleChainFor(app.DB, "k1", now, "claude-opus-4", "claude-opus-4")
	if err != nil {
		t.Fatal(err)
	}
	sonnet, err := plans.EligibleChainFor(app.DB, "k1", now, "claude-sonnet-4", "claude-sonnet-4")
	if err != nil {
		t.Fatal(err)
	}
	if len(opus) != 0 {
		t.Fatalf("opus đã hết dòng riêng mà nhóm vẫn phục vụ: %d nhóm", len(opus))
	}
	if len(sonnet) != 1 {
		t.Fatalf("sonnet không dính dòng riêng của opus mà bị chặn: %d nhóm", len(sonnet))
	}
}
