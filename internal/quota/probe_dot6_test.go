package quota

import (
	"context"
	"testing"
)

// Phép kiểm NẶNG NHẤT của probe claude: utilization là phần trăm ĐÃ DÙNG.
//
// Nó ngược với remainingFraction của antigravity, và đọc ngược làm một
// credential vừa cạn trông như vừa mới tinh. OmniRoute đã phải sửa đúng chỗ này
// sau một báo lỗi của người dùng.
func TestClaudeUtilizationLàPhầnTrămĐãDùng(t *testing.T) {
	than := `{
	  "tier": "max",
	  "five_hour": {"utilization": 87, "resets_at": "2026-09-16T04:00:00Z"},
	  "seven_day": {"utilization": 12, "resets_at": "2026-09-22T04:00:00Z"}
	}`
	h := &fakeHost{status: 200, body: than}
	obs, err := claudeProbe{}.Probe(context.Background(), h,
		Credential{AuthID: "cre-1", JSON: []byte(`{"access_token":"tok"}`)}, 1000)
	if err != nil {
		t.Fatalf("probe claude lỗi: %v", err)
	}
	if len(obs) != 2 {
		t.Fatalf("ra %d quan sát, muốn 2 bể", len(obs))
	}
	theo := map[string]Observation{}
	for _, o := range obs {
		theo[o.Scope] = o
	}
	got, ok := theo["five_hour"].PercentUsed()
	if !ok || got != 87 {
		t.Errorf("utilization 87 ra (%v, %v), muốn (87, true) — đó là phần trăm"+
			" ĐÃ DÙNG, không phải phần còn lại", got, ok)
	}
	if rp := theo["five_hour"].RemainingPercent; rp == nil || *rp != 13 {
		t.Errorf("phần còn lại = %v, muốn 13", rp)
	}
	if got, _ := theo["seven_day"].PercentUsed(); got != 12 {
		t.Errorf("bể bảy ngày ra %v, muốn 12", got)
	}
	if want := ParseResetTime("2026-09-16T04:00:00Z"); theo["five_hour"].ResetAt != want {
		t.Errorf("mốc reset = %d, muốn %d", theo["five_hour"].ResetAt, want)
	}
}

// Bể riêng theo model có khoá động seven_day_<tên>, và chúng phải thành scope
// riêng chứ không đè lên bể seven_day chung.
func TestClaudeBểTheoModelLàScopeRiêng(t *testing.T) {
	than := `{
	  "seven_day": {"utilization": 10, "resets_at": "2026-09-22T04:00:00Z"},
	  "seven_day_omelette": {"utilization": 55, "resets_at": "2026-09-22T04:00:00Z"},
	  "seven_day_opus": {"utilization": 99, "resets_at": "2026-09-22T04:00:00Z"}
	}`
	h := &fakeHost{status: 200, body: than}
	obs, err := claudeProbe{}.Probe(context.Background(), h,
		Credential{AuthID: "cre-1", JSON: []byte(`{"access_token":"tok"}`)}, 1000)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if len(obs) != 3 {
		t.Fatalf("ra %d quan sát, muốn 3 bể riêng", len(obs))
	}
	theo := map[string]float64{}
	for _, o := range obs {
		pct, _ := o.PercentUsed()
		theo[o.Scope] = pct
	}
	for scope, muốn := range map[string]float64{
		"seven_day": 10, "seven_day_omelette": 55, "seven_day_opus": 99,
	} {
		if theo[scope] != muốn {
			t.Errorf("bể %q ra %v phần trăm, muốn %v", scope, theo[scope], muốn)
		}
	}
}

// Thiếu utilization là KHÔNG KHAI, không phải đã dùng 0.
func TestClaudeThiếuUtilizationThìKhôngKhai(t *testing.T) {
	h := &fakeHost{status: 200, body: `{"five_hour": {"resets_at": "2026-09-16T04:00:00Z"}}`}
	obs, err := claudeProbe{}.Probe(context.Background(), h,
		Credential{AuthID: "cre-1", JSON: []byte(`{"access_token":"tok"}`)}, 1000)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if len(obs) != 1 {
		t.Fatalf("ra %d quan sát, muốn 1", len(obs))
	}
	if _, ok := obs[0].PercentUsed(); ok {
		t.Error("bể thiếu utilization mà vẫn ra một con số")
	}
}

// Credential api-key không có access token: đó KHÔNG phải lỗi, chỉ là không dò
// được bằng đường OAuth. Mười sáu hàng claude trên máy thật đều thuộc loại này.
func TestClaudeKhôngCóAccessTokenThìKhôngPhảiLỗi(t *testing.T) {
	h := &fakeHost{status: 200, body: `{}`}
	obs, err := claudeProbe{}.Probe(context.Background(), h,
		Credential{AuthID: "cre-1", JSON: []byte(`{"api-key":"sk-abc"}`)}, 1000)
	if err != nil {
		t.Fatalf("credential api-key mà probe báo lỗi: %v", err)
	}
	if len(obs) != 1 {
		t.Fatalf("ra %d quan sát, muốn 1", len(obs))
	}
	if _, ok := obs[0].PercentUsed(); ok {
		t.Error("không có token mà vẫn ra một con số")
	}
	if h.lastURL != "" {
		t.Errorf("không có token mà vẫn gọi ra ngoài: %q", h.lastURL)
	}
}

// Kimi cho số TUYỆT ĐỐI, nên nó quy ra phần trăm và trừ tại chỗ được.
func TestKimiĐọcSốTuyệtĐối(t *testing.T) {
	than := `{
	  "usage": {"limit": 1500, "used": 300, "resetTime": "2026-09-22T00:00:00Z"},
	  "limits": [
	    {"window": {"duration": 300, "timeUnit": "TIME_UNIT_MINUTE"},
	     "detail": {"limit": 100, "remaining": 40, "resetTime": "2026-09-16T04:00:00Z"}},
	    {"window": {"duration": 7, "timeUnit": "TIME_UNIT_DAY"},
	     "detail": {"limit": 2000, "used": 100, "resetTime": "2026-09-22T00:00:00Z"}}
	  ]
	}`
	h := &fakeHost{status: 200, body: than}
	obs, err := kimiProbe{}.Probe(context.Background(), h,
		Credential{AuthID: "cre-1", JSON: []byte(`{"api-key":"sk-kimi"}`)}, 1000)
	if err != nil {
		t.Fatalf("probe kimi lỗi: %v", err)
	}
	if len(obs) != 3 {
		t.Fatalf("ra %d quan sát, muốn 3 bể", len(obs))
	}
	theo := map[string]Observation{}
	for _, o := range obs {
		theo[o.Scope] = o
	}
	// 300 trên 1500 là 20 phần trăm.
	if got, ok := theo["code_7d"].PercentUsed(); !ok || got != 20 {
		t.Errorf("bể code_7d ra (%v, %v), muốn (20, true)", got, ok)
	}
	// 300 phút là 5 giờ, và trần 100 còn 40 nghĩa là đã dùng 60.
	if got, ok := theo["5h"].PercentUsed(); !ok || got != 60 {
		t.Errorf("bể 5h ra (%v, %v), muốn (60, true) — suy từ phần còn lại", got, ok)
	}
	if theo["5h"].Used != 60 || theo["5h"].Total != 100 {
		t.Errorf("bể 5h mức dùng %v trên %v, muốn 60 trên 100",
			theo["5h"].Used, theo["5h"].Total)
	}
	if got, ok := theo["7d"].PercentUsed(); !ok || got != 5 {
		t.Errorf("bể 7d ra (%v, %v), muốn (5, true)", got, ok)
	}
	// Đại lượng phải là lượt gọi, vì đó là điều kiện để trừ tại chỗ được.
	if theo["code_7d"].Dimension != DimRequest {
		t.Errorf("đại lượng = %q, muốn request", theo["code_7d"].Dimension)
	}
}

// Bể không có trần thì KHÔNG thành bể: không quy ra phần trăm được, và đoán
// trần là bịa.
func TestKimiKhôngCóTrầnThìKhôngThànhBể(t *testing.T) {
	h := &fakeHost{status: 200, body: `{"usage": {"used": 42}, "limits": []}`}
	obs, err := kimiProbe{}.Probe(context.Background(), h,
		Credential{AuthID: "cre-1", JSON: []byte(`{"api-key":"sk"}`)}, 1000)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if len(obs) != 1 {
		t.Fatalf("ra %d quan sát, muốn 1", len(obs))
	}
	if _, ok := obs[0].PercentUsed(); ok {
		t.Error("bể không có trần mà vẫn ra một con số phần trăm")
	}
}

// Tên scope theo ĐỘ DÀI cửa sổ, không theo thứ tự trong mảng: nhà cung cấp đổi
// thứ tự thì hai bể sẽ đè lên nhau.
func TestKimiTênBểTheoĐộDàiCửaSổ(t *testing.T) {
	for _, c := range []struct {
		duration float64
		unit     string
		muốn     string
	}{
		{300, "TIME_UNIT_MINUTE", "5h"},
		{90, "TIME_UNIT_MINUTE", "90m"},
		{5, "TIME_UNIT_HOUR", "5h"},
		{7, "TIME_UNIT_DAY", "7d"},
		{0, "TIME_UNIT_DAY", "window-3"},
	} {
		d := c.duration
		var p *float64
		if d > 0 {
			p = &d
		}
		if got := kimiWindowName(p, c.unit, 3); got != c.muốn {
			t.Errorf("cửa sổ %v %s ra %q, muốn %q", c.duration, c.unit, got, c.muốn)
		}
	}
}

// Khoá api đi trước access token, và phải gửi đúng tiêu đề x-api-key.
func TestKimiKhoáAPIDùngTiêuĐềRiêng(t *testing.T) {
	h := &fakeHostHeaders{status: 200, body: `{"usage":{"limit":10,"used":1}}`}
	if _, err := (kimiProbe{}).Probe(context.Background(), h,
		Credential{AuthID: "cre-1", JSON: []byte(`{"api-key":"sk-kimi"}`)}, 1000); err != nil {
		t.Fatalf("probe: %v", err)
	}
	if got := h.lastHeaders["x-api-key"]; len(got) != 1 || got[0] != "sk-kimi" {
		t.Errorf("tiêu đề x-api-key = %v, muốn khoá api", got)
	}
	if _, có := h.lastHeaders["Authorization"]; có {
		t.Error("có khoá api mà vẫn gửi thêm Authorization")
	}
}

func TestKimiKhôngCóKhoáNàoThìLàLỗi(t *testing.T) {
	h := &fakeHost{status: 200, body: `{}`}
	if _, err := (kimiProbe{}).Probe(context.Background(), h,
		Credential{AuthID: "cre-1", JSON: []byte(`{}`)}, 1000); err == nil {
		t.Error("không có khoá api lẫn access token mà probe báo thành công")
	}
}

// Hai probe mới phải khai đủ trong bảng đăng ký.
func TestHaiProbeMớiĐãKhai(t *testing.T) {
	for _, provider := range []string{"claude", "kimi"} {
		if _, ok := ProberFor(provider, ""); !ok {
			t.Errorf("nhà cung cấp %q chưa khai probe nào", provider)
		}
	}
}

// fakeHostHeaders giữ lại tiêu đề của lời gọi cuối, để canh phép xác thực.
type fakeHostHeaders struct {
	status      int
	body        string
	lastURL     string
	lastHeaders map[string][]string
}

func (f *fakeHostHeaders) AuthJSON(context.Context, string) ([]byte, error) { return nil, nil }
func (f *fakeHostHeaders) HTTPDo(_ context.Context, req HTTPRequest) (HTTPResponse, error) {
	f.lastURL = req.URL
	f.lastHeaders = req.Headers
	return HTTPResponse{StatusCode: f.status, Body: []byte(f.body)}, nil
}
