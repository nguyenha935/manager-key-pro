package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// GẮN GÓI CÓ SẴN TỪ TRANG QUẢN TRỊ PHẢI RA ĐÚNG GRANT NHƯ KHI USER MUA.
//
// Bản trước trang quản trị tự chép các dòng trong trình duyệt và API không có
// trường cho model hay rpm, nên gói admin gắn vào mất cả hai. Bộ kiểm này gửi
// thêm một dòng RÁC cùng package_id để chắc máy chủ bỏ qua phần client tự khai
// và chỉ tin gói trong danh mục.

const thânGóiĐủ = `{"name":"Gói đủ","visible":true,"price_credit":0,"duration_days":2,` +
	`"rpm":30,"allowed_models":["claude-*"],` +
	`"windows":[{"dimension":"credit","total_amount":50000000,"window_hours":24},` +
	`{"dimension":"token","total_amount":7000000,"window_hours":168}]}`

const dòngRác = `"quota_mode":"lifetime","valid_until":0,` +
	`"lines":[{"dimension":"request","total_amount":1,"window_hours":0}]`

type dòngGrant struct {
	PackageID, QuotaMode, Dimension, Models, CreatedBy string
	Total, Window, ValidUntil                          int64
	RPM                                                int
}

func đọcGrant(t *testing.T, app *App, keyID string) []dòngGrant {
	t.Helper()
	rows, err := app.DB.SQL().Query(`
		SELECT COALESCE(package_id,''), quota_mode, dimension, pkg_models, created_by,
		       COALESCE(total_amount,-1), window_hours, valid_until, pkg_rpm
		  FROM key_packages WHERE key_id = ? ORDER BY dimension`, keyID)
	if err != nil {
		t.Fatalf("đọc grant: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var out []dòngGrant
	for rows.Next() {
		var d dòngGrant
		if err := rows.Scan(&d.PackageID, &d.QuotaMode, &d.Dimension, &d.Models, &d.CreatedBy,
			&d.Total, &d.Window, &d.ValidUntil, &d.RPM); err != nil {
			t.Fatalf("quét grant: %v", err)
		}
		out = append(out, d)
	}
	return out
}

// sosánhVớiDanhMục đối chiếu grant với chính gói trong danh mục, cột theo cột.
func sosánhVớiDanhMục(t *testing.T, app *App, got []dòngGrant, pkgID, by string, before, after int64) {
	t.Helper()
	pkg, err := plans.GetPackage(app.DB, pkgID)
	if err != nil {
		t.Fatalf("đọc gói: %v", err)
	}
	windows, err := plans.ListWindows(app.DB, pkgID)
	if err != nil {
		t.Fatalf("đọc dòng gói: %v", err)
	}
	if len(got) != len(windows) {
		t.Fatalf("grant có %d dòng, gói có %d: %+v", len(got), len(windows), got)
	}
	models, _ := json.Marshal(pkg.AllowedModels)
	byDim := map[string]plans.Window{}
	for _, w := range windows {
		byDim[w.Dimension] = w
	}
	for _, d := range got {
		w, ok := byDim[d.Dimension]
		if !ok {
			t.Fatalf("grant có dòng %s mà gói không có (dòng rác của client lọt vào?)", d.Dimension)
		}
		if d.PackageID != pkgID || d.QuotaMode != plans.ModeRolling || d.CreatedBy != by {
			t.Fatalf("dòng %s: package_id=%q mode=%q by=%q", d.Dimension, d.PackageID, d.QuotaMode, d.CreatedBy)
		}
		if d.Total != *w.TotalAmount || d.Window != w.WindowHours {
			t.Fatalf("dòng %s: trần %d chu kỳ %d, gói ghi %d / %d",
				d.Dimension, d.Total, d.Window, *w.TotalAmount, w.WindowHours)
		}
		if d.Models != string(models) {
			t.Fatalf("dòng %s mất danh sách model: %q, gói ghi %s", d.Dimension, d.Models, models)
		}
		if d.RPM != pkg.RPM {
			t.Fatalf("dòng %s mất rpm: %d, gói ghi %d", d.Dimension, d.RPM, pkg.RPM)
		}
		hạn := pkg.DurationDays * 24 * 3600 * 1000
		if d.ValidUntil < before+hạn || d.ValidUntil > after+hạn {
			t.Fatalf("dòng %s: hạn dùng %d không nằm trong [%d, %d]",
				d.Dimension, d.ValidUntil, before+hạn, after+hạn)
		}
	}
}

func tạoGóiĐủ(t *testing.T, app *App) string {
	t.Helper()
	status, tạo, body := gọiGói(t, app, "/packages", thânGóiĐủ)
	if status != http.StatusOK {
		t.Fatalf("tạo gói trả %d: %s", status, body)
	}
	return tạo.Package.ID
}

func TestAdminGanGoiCoSanGiongDuongMua(t *testing.T) {
	app := newTestApp(t)
	pkgID := tạoGóiĐủ(t, app)
	gieoKey(t, app, "k1")

	before := store.Now()
	status, body := call(t, app, "POST", "/keys/packages",
		[]byte(`{"key_id":"k1","package_id":"`+pkgID+`",`+dòngRác+`}`))
	after := store.Now()
	if status != http.StatusOK {
		t.Fatalf("gắn gói trả %d: %s", status, body)
	}
	sosánhVớiDanhMục(t, app, đọcGrant(t, app, "k1"), pkgID, "management", before, after)
}

func TestAdminTaoKeyKemGoiCoSanGiongDuongMua(t *testing.T) {
	app := newTestApp(t)
	app.Secret = make([]byte, 32)
	pkgID := tạoGóiĐủ(t, app)
	if _, err := app.DB.SQL().Exec(
		`INSERT INTO users (id, username, referral_code, created_at) VALUES ('u9','chu','REF9',?)`,
		store.Now()); err != nil {
		t.Fatalf("gieo người dùng: %v", err)
	}

	before := store.Now()
	status, body := call(t, app, "POST", "/keys", []byte(`{"user_id":"u9","name":"k",`+
		`"attach":{"package_id":"`+pkgID+`",`+dòngRác+`}}`))
	after := store.Now()
	if status != http.StatusOK {
		t.Fatalf("tạo key kèm gói trả %d: %s", status, body)
	}
	var out struct {
		Key struct {
			ID string `json:"id"`
		} `json:"key"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("đọc câu trả lời: %v", err)
	}
	sosánhVớiDanhMục(t, app, đọcGrant(t, app, out.Key.ID), pkgID, "management", before, after)
}

// Hạn mức admin tự đặt vẫn đi đường cũ: không gói, phải có dòng.
func TestAdminTuDatHanMucVanPhaiCoDong(t *testing.T) {
	app := newTestApp(t)
	gieoKey(t, app, "k2")
	if status, body := call(t, app, "POST", "/keys/packages",
		[]byte(`{"key_id":"k2","quota_mode":"lifetime","lines":[]}`)); status != http.StatusBadRequest {
		t.Fatalf("không gói không dòng trả %d, mong 400: %s", status, body)
	}
	status, body := call(t, app, "POST", "/keys/packages",
		[]byte(`{"key_id":"k2","quota_mode":"lifetime","lines":[{"dimension":"token","total_amount":5}]}`))
	if status != http.StatusOK {
		t.Fatalf("tự đặt hạn mức trả %d: %s", status, body)
	}
	got := đọcGrant(t, app, "k2")
	if len(got) != 1 || got[0].PackageID != "" || got[0].Total != 5 {
		t.Fatalf("grant tự đặt sai: %+v", got)
	}
}

// Gói không có dòng hạn mức nào thì không gắn được, kể cả khi client tự khai dòng.
func TestAdminGanGoiKhongDongBiTuChoi(t *testing.T) {
	app := newTestApp(t)
	gieoKey(t, app, "k3")
	now := store.Now()
	if _, err := app.DB.SQL().Exec(`INSERT INTO packages (id, name, created_at) VALUES ('p-rong','rỗng',?)`, now); err != nil {
		t.Fatalf("gieo gói: %v", err)
	}
	if status, body := call(t, app, "POST", "/keys/packages",
		[]byte(`{"key_id":"k3","package_id":"p-rong",`+dòngRác+`}`)); status != http.StatusBadRequest {
		t.Fatalf("gói rỗng trả %d, mong 400: %s", status, body)
	}
}
