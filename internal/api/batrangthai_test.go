package api

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestThongKeDemBaTrangThai: ô đầu trang đếm thành công, stream canceled và
// thất bại riêng nhau. total_requests là số request có token, nên nó gồm cả
// stream canceled và không được đọc thành "số request thành công".
func TestThongKeDemBaTrangThai(t *testing.T) {
	app := newTestApp(t)
	now := store.Now()
	for i, o := range []string{"ok", "ok", "ok", "canceled", "failed"} {
		if _, err := app.DB.SQL().Exec(`
			INSERT INTO requests (request_id, key_id, user_id, started_at, finalized_at, outcome)
			VALUES (?, 'k1', 'u1', ?, ?, ?)`, fmt.Sprint("r", i), now, now, o); err != nil {
			t.Fatal(err)
		}
	}
	status, body := call(t, app, "GET", "/stats", nil)
	if status != 200 {
		t.Fatalf("GET /stats trả %d: %s", status, body)
	}
	var out struct {
		OK       int64 `json:"ok_requests"`
		Canceled int64 `json:"canceled_requests"`
		Failed   int64 `json:"failed_requests"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.OK != 3 || out.Canceled != 1 || out.Failed != 1 {
		t.Fatalf("thống kê %+v, muốn 3 thành công, 1 stream canceled, 1 thất bại", out)
	}
}

// TestThongKeUserNapTruPhanDaThuLai: gõ nhầm số tiền rồi trừ lại thì "User nạp"
// phải khớp với tiền thật đã vào ví, không giữ khoản đã thu về.
func TestThongKeUserNapTruPhanDaThuLai(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	for _, micro := range []int64{1000_000_000, -1000_000_000, 100_000_000} {
		if status, body := call(t, app, "POST", "/users/recharge",
			[]byte(fmt.Sprintf(`{"user_id":"u1","amount":%d}`, micro))); status != 200 {
			t.Fatalf("nạp %d trả %d: %s", micro, status, body)
		}
	}
	status, body := call(t, app, "GET", "/stats", nil)
	if status != 200 {
		t.Fatalf("GET /stats trả %d: %s", status, body)
	}
	var out struct {
		Revenue int64 `json:"revenue_micro"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatal(err)
	}
	if out.Revenue != 100_000_000 {
		t.Fatalf("user nạp = %d micro, muốn 100000000", out.Revenue)
	}
}

// TestDieuChinhViKhongDoiUserNap: thu thưởng giới thiệu về, hay cộng thêm cho khách mà
// không nhận tiền, đều ghi là điều chỉnh: ví đổi, "User nạp" đứng yên, không ai được thưởng.
func TestDieuChinhViKhongDoiUserNap(t *testing.T) {
	app := newTestApp(t)
	ghi := func(tuyến, thân string) {
		t.Helper()
		if status, body := call(t, app, "POST", tuyến, []byte(thân)); status != 200 {
			t.Fatalf("POST %s %s trả %d: %s", tuyến, thân, status, body)
		}
	}
	ghi("/referral/config", `{"referral_mode":"percent","referral_tiers":[10,3,1],"referral_fixed_credit":0,"referral_qualify_recharge":0}`)
	mời, err := account.Create(app.DB, account.CreateUserInput{Username: "nguoi-moi"})
	if err != nil {
		t.Fatal(err)
	}
	khách, err := account.Create(app.DB, account.CreateUserInput{Username: "khach", ReferredBy: mời.ID})
	if err != nil {
		t.Fatal(err)
	}
	const đô = 1_000_000
	for i, b := range []struct {
		ai                      string
		đô                      int64
		lýDo                    string
		userNạp, víKhách, víMời int64 // sau bước này
	}{
		{khách.ID, 1000, "recharge", 1000, 1000, 100},
		{khách.ID, -1000, "recharge", 0, 0, 100},
		{khách.ID, 100, "recharge", 100, 100, 110},
		{mời.ID, -100, "adjust", 100, 100, 10},
		{khách.ID, 5, "adjust", 100, 105, 10},
		// Trừ khoản chưa từng nạp mà quên chọn loại: không ăn vào tiền người khác đã nạp.
		{mời.ID, -10, "recharge", 100, 105, 0},
	} {
		ghi("/users/recharge", fmt.Sprintf(`{"user_id":%q,"amount":%d,"reason":%q}`, b.ai, b.đô*đô, b.lýDo))
		_, body := call(t, app, "GET", "/stats", nil)
		var out struct {
			Revenue int64 `json:"revenue_micro"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		ví := func(id string) int64 {
			u, err := account.ByID(app.DB, id)
			if err != nil {
				t.Fatal(err)
			}
			return u.Balance / đô
		}
		if got, muốn := [3]int64{out.Revenue / đô, ví(khách.ID), ví(mời.ID)}, [3]int64{b.userNạp, b.víKhách, b.víMời}; got != muốn {
			t.Fatalf("bước %d (%s %+d đô): user nạp, ví khách, ví người mời = %v, muốn %v", i+1, b.lýDo, b.đô, got, muốn)
		}
	}
}
