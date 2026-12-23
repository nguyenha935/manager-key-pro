package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

type trangSổ struct {
	Audit   []auditRow `json:"audit"`
	Total   int64      `json:"total"`
	Actions []string   `json:"actions"`
}

func đọcSổ(t *testing.T, app *App, hỏi string) (out trangSổ) {
	t.Helper()
	status, body := call(t, app, "GET", "/audit?"+hỏi, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /audit?%s trả %d: %s", hỏi, status, body)
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestSoThaoTacTimTrenCaSo: trang chỉ tải một trang của sổ, nên tìm chữ, tổng số dòng
// và danh sách thao tác phải do máy chủ trả trên CẢ sổ. Tìm trong phần đã tải thì một
// việc cũ hơn 300 dòng ra "Sổ thao tác trống", đọc như chưa từng xảy ra.
func TestSoThaoTacTimTrenCaSo(t *testing.T) {
	app := newTestApp(t)
	ghi := func(user, key, actor, action, detail, ip string, lúc int) {
		t.Helper()
		if _, err := app.DB.SQL().Exec(`INSERT INTO audit_log (user_id, key_id, actor, action, detail, ip, created_at)
			VALUES (?,?,?,?,?,?,?)`, user, key, actor, action, detail, ip, lúc); err != nil {
			t.Fatal(err)
		}
	}
	ghi("u_cu", "k_cu", "portal", "portal.login", "chi tiết xưa", "203.0.113.9", 1)
	for i := range 350 {
		ghi("u_moi", "", "management", "settings.set", fmt.Sprintf("dòng %d", i), "", 10+i)
	}

	for _, chữ := range []string{"u_cu", "k_cu", "portal", "portal.login", "tiết xưa", "203.0.113", "K_CU"} {
		got := đọcSổ(t, app, "limit=100&q="+url.QueryEscape(chữ))
		if got.Total != 1 || len(got.Audit) != 1 || got.Audit[0].Action != "portal.login" {
			t.Errorf("tìm %q ra %d dòng, tổng %d; muốn đúng dòng cũ nhất", chữ, len(got.Audit), got.Total)
		}
	}
	trang := đọcSổ(t, app, "limit=100&offset=300")
	if trang.Total != 351 || len(trang.Audit) != 51 {
		t.Errorf("trang 4 có %d dòng, tổng %d; muốn 51 và 351", len(trang.Audit), trang.Total)
	}
	lọc := đọcSổ(t, app, "limit=100&action=settings.set&q=d%C3%B2ng+34")
	if lọc.Total != 11 {
		t.Errorf("lọc thao tác cùng chữ tìm ra tổng %d, muốn 11 (dòng 34 và 340 tới 349)", lọc.Total)
	}
	// Danh sách thao tác không co lại theo bộ lọc, nếu không thì chọn một mục xong là hết
	// đường chọn mục khác.
	if !slices.Equal(lọc.Actions, []string{"portal.login", "settings.set"}) {
		t.Errorf("danh sách thao tác = %v", lọc.Actions)
	}
}

// TestSoThaoTacTimChuNguyenVan: chữ trong sổ có cả % ("tầng 10%, 3%") lẫn _ (tên model),
// nên ô tìm phải khớp đúng chữ đã gõ, và gõ dài mấy cũng là một lượt tìm chứ không phải lỗi.
func TestSoThaoTacTimChuNguyenVan(t *testing.T) {
	app := newTestApp(t)
	for i, chi := range []string{"tầng 10%, 3%", "nạp $10", "nạp $100, số dư $110", "GPT_4x: vào $1 → $2", "gpt-4x: vào $1 → $2"} {
		if _, err := app.DB.SQL().Exec(`INSERT INTO audit_log (actor, action, detail, created_at)
			VALUES ('management', 'pricing.set', ?, ?)`, chi, i+1); err != nil {
			t.Fatal(err)
		}
	}
	for chữ, muốn := range map[string]int64{
		"10%": 1, "%": 1, "_": 1, "gpt_4x": 1, "gpt-4x": 1, "GPT-4X": 1, "$10": 2,
		strings.Repeat("x", 60_000): 0,
	} {
		if got := đọcSổ(t, app, "q="+url.QueryEscape(chữ)).Total; got != muốn {
			t.Errorf("tìm %.20q ra %d dòng, muốn %d", chữ, got, muốn)
		}
	}
}
