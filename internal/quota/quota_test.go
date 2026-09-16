package quota

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// Phép kiểm nặng nhất của cả gói: TRỐNG khác với SỐ KHÔNG.
//
// Nhà cung cấp không khai phần trăm còn lại thì PercentUsed phải nói "không có
// số", chứ không được trả 0. Nếu nó trả 0 thì một credential mà API im lặng sẽ
// hiện là chưa dùng gì; nếu nó trả 100 thì credential ấy bị chặn oan. Cả hai
// đều sai, và chỉ một câu trả lời thứ ba là đúng.
func TestKhôngKhaiThìKhôngCóSốChứKhôngPhảiSốKhông(t *testing.T) {
	o := NoReading(DimPercent)
	if _, ok := o.PercentUsed(); ok {
		t.Fatal("quan sát không có lời khai mà PercentUsed nói là có số")
	}

	// Khai đã cạn thì PHẢI khác với không khai.
	canh := FromRemainingPercent(0, DimPercent)
	got, ok := canh.PercentUsed()
	if !ok || got != 100 {
		t.Errorf("khai còn 0 phần trăm ra (%v, %v), muốn (100, true)", got, ok)
	}
}

func TestPhầnTrămTínhTrênTổngSố(t *testing.T) {
	// Đây là phép tính cho mọi nhà cung cấp chỉ cho số tuyệt đối.
	o := FromUsedTotal(250, 1000, DimRequest)
	got, ok := o.PercentUsed()
	if !ok || got != 25 {
		t.Errorf("250 trên 1000 ra (%v, %v), muốn (25, true)", got, ok)
	}
	if o.RemainingPercent == nil || *o.RemainingPercent != 75 {
		t.Errorf("phần trăm còn lại = %v, muốn 75", o.RemainingPercent)
	}
}

func TestKhôngCóMẫuSốThìKhôngBịaRaPhầnTrăm(t *testing.T) {
	// Nhà cung cấp khai mức dùng mà không khai trần: giữ con số thô, KHÔNG
	// được đoán mẫu số.
	o := FromUsedTotal(42, 0, DimRequest)
	if o.RemainingPercent != nil {
		t.Errorf("không có trần mà vẫn sinh ra phần trăm %v", *o.RemainingPercent)
	}
	if _, ok := o.PercentUsed(); ok {
		t.Error("không có trần mà PercentUsed nói là có số")
	}
	if o.Used != 42 {
		t.Errorf("mức dùng thô = %v, muốn giữ 42", o.Used)
	}
}

func TestMứcDùngVượtTrầnThìChặnLạiỞTrần(t *testing.T) {
	o := FromUsedTotal(1500, 1000, DimRequest)
	got, _ := o.PercentUsed()
	if got != 100 {
		t.Errorf("vượt trần ra %v phần trăm, muốn chặn ở 100", got)
	}
}

// Bản chụp qua mốc làm mới thì KHÔNG được dùng để chặn: hạn mức đã về đầy, nên
// một con số 100 phần trăm của kỳ trước mà vẫn chặn là chặn oan trọn một kỳ.
func TestQuaMốcLàmMớiThìBảnChụpHếtHạn(t *testing.T) {
	now := time.Now().UnixMilli()
	con := Observation{ObservedAt: now - 1000, ResetAt: now + 60_000}
	if con.Stale(now) {
		t.Error("bản chụp chưa tới mốc làm mới mà đã bị coi là hết hạn")
	}
	het := Observation{ObservedAt: now - 60_000, ResetAt: now - 1000}
	if !het.Stale(now) {
		t.Error("bản chụp đã qua mốc làm mới mà vẫn được coi là còn hạn")
	}
}

// Không có mốc làm mới thì phải có một hạn trần, nếu không một con số bỏ quên
// sẽ chặn mãi mãi.
func TestKhôngCóMốcLàmMớiThìVẫnCóHạnTrần(t *testing.T) {
	now := time.Now().UnixMilli()
	moi := Observation{ObservedAt: now - int64(time.Hour/time.Millisecond)}
	if moi.Stale(now) {
		t.Error("bản chụp một giờ trước đã bị coi là hết hạn")
	}
	cu := Observation{ObservedAt: now - int64(25*time.Hour/time.Millisecond)}
	if !cu.Stale(now) {
		t.Error("bản chụp hai mươi lăm giờ trước mà vẫn được coi là còn hạn")
	}
	if !(Observation{}).Stale(now) {
		t.Error("quan sát chưa bao giờ đọc được mà không bị coi là hết hạn")
	}
}

// Mốc làm mới về trên dây bằng bốn dạng khác nhau, cả bốn đã gặp thật.
func TestĐọcMốcLàmMớiBốnDạng(t *testing.T) {
	muon := time.Date(2026, 9, 20, 10, 0, 0, 0, time.UTC).UnixMilli()
	for _, c := range []struct {
		ten, vao string
		muon     int64
	}{
		{"mốc RFC 3339", "2026-09-20T10:00:00Z", muon},
		{"số giây", fmt.Sprint(muon / 1000), muon},
		{"số milli giây", fmt.Sprint(muon), muon},
		{"rỗng", "", 0},
		{"mốc 1970 nghĩa là không có lịch", "0", 0},
		{"rác", "không phải mốc nào", 0},
	} {
		if got := ParseResetTime(c.vao); got != c.muon {
			t.Errorf("%s: đọc %q ra %d, muốn %d", c.ten, c.vao, got, c.muon)
		}
	}
}

// Khoá đăng ký là CẶP nhà cung cấp và host, vì chín credential tương thích
// OpenAI trên máy thật trải trên bảy base URL với bảy API số dư khác nhau.
func TestKhoáĐăngKýTheoCặpVàCụThểThắngChung(t *testing.T) {
	giu := registered
	registered = map[string]Prober{}
	defer func() { registered = giu }()

	Register("openai-compatibility", "", fakeProbe{kind: "chung"})
	Register("openai-compatibility", "api.ai-box.vn", fakeProbe{kind: "rieng"})

	p, ok := ProberFor("openai-compatibility", "https://api.ai-box.vn/v1")
	if !ok || p.Kind() != "rieng" {
		t.Errorf("base URL có probe riêng mà chọn %v", p)
	}
	p, ok = ProberFor("openai-compatibility", "https://zendigikey.shop/v1")
	if !ok || p.Kind() != "chung" {
		t.Errorf("base URL không có probe riêng mà không tụt về bản chung, chọn %v", p)
	}
	if _, ok := ProberFor("chưa-ai-khai", ""); ok {
		t.Error("nhà cung cấp chưa khai mà vẫn tìm ra probe")
	}
}

func TestCắtHostTừBaseURLĐủKiểuViết(t *testing.T) {
	for vao, muon := range map[string]string{
		"https://api.ai-box.vn/v1":            "api.ai-box.vn",
		"api.ai-box.vn/v1":                    "api.ai-box.vn",
		"https://api.qwencoder.cloud/api/v1":  "api.qwencoder.cloud",
		"http://127.0.0.1:9/v1":               "127.0.0.1:9",
		"https://router.nguyenthanhha.com/v1": "router.nguyenthanhha.com",
		"":                                    "",
	} {
		if got := hostOf(vao); got != muon {
			t.Errorf("cắt host của %q ra %q, muốn %q", vao, got, muon)
		}
	}
}

// Probe kiro phải chọn ĐÚNG mặt phẳng, vì chọn sai là 400. Số đo trên
// credential thật: Builder ID không có profileArn thì phải đi Amazon Q, và mặt
// phẳng điều khiển trả 400 "Invalid profileArn." cho chính credential ấy.
func TestKiroChọnMặtPhẳngTheoProfileARN(t *testing.T) {
	builder := kiroCred{Region: "us-east-1"}
	got, err := builder.usageURL()
	if err != nil {
		t.Fatalf("Builder ID không dựng được đường: %v", err)
	}
	if want := "https://q.us-east-1.amazonaws.com/getUsageLimits"; got[:len(want)] != want {
		t.Errorf("Builder ID đi %q, muốn Amazon Q", got)
	}
	if contains(got, "profileArn") {
		t.Error("Builder ID mà vẫn gửi profileArn, đó chính là lời gọi trả 400")
	}

	idc := kiroCred{Region: "eu-central-1", ProfileARNCamel: "arn:aws:codewhisperer:::profile/X"}
	got, err = idc.usageURL()
	if err != nil {
		t.Fatalf("IDC không dựng được đường: %v", err)
	}
	if want := "https://management.eu-central-1.kiro.dev/getUsageLimits"; got[:len(want)] != want {
		t.Errorf("credential có ARN đi %q, muốn mặt phẳng điều khiển", got)
	}
	if !contains(got, "profileArn=arn") {
		t.Error("credential có ARN mà không gửi profileArn")
	}
}

// Bảng vùng ĐÓNG: vùng không nhận ra phải ra lỗi, không được ghép tên máy theo
// khuôn. Đoán tên máy là thứ đã sinh ra lời gọi tới một tên không có DNS.
func TestKiroVùngLạThìBáoLỗiChứKhôngĐoánTênMáy(t *testing.T) {
	if _, err := (kiroCred{Region: "ap-southeast-7"}).usageURL(); err == nil {
		t.Fatal("vùng không có trong bảng mà vẫn dựng ra được một đường gọi")
	}
}

// Kiro cho số tuyệt đối, nên probe phải quy ra phần trăm và ghi đúng mốc reset.
func TestKiroĐọcĐượcSốTuyệtĐối(t *testing.T) {
	than := `{
	  "nextDateReset": "2026-10-01T00:00:00Z",
	  "usageBreakdownList": [
	    {"currentUsage": 125, "usageLimit": 500, "resourceType": "AGENTIC_REQUEST", "unit": "REQUEST"}
	  ]
	}`
	obs := chayKiro(t, kiroCred{Region: "us-east-1", AccessTokenCamel: "tok"}, 200, than)
	if len(obs) != 1 {
		t.Fatalf("ra %d quan sát, muốn 1", len(obs))
	}
	o := obs[0]
	if o.Scope != "AGENTIC_REQUEST" {
		t.Errorf("scope = %q, muốn AGENTIC_REQUEST", o.Scope)
	}
	if o.Dimension != DimRequest {
		t.Errorf("đại lượng = %q, muốn request", o.Dimension)
	}
	got, ok := o.PercentUsed()
	if !ok || got != 25 {
		t.Errorf("125 trên 500 ra (%v, %v), muốn (25, true)", got, ok)
	}
	if want := ParseResetTime("2026-10-01T00:00:00Z"); o.ResetAt != want {
		t.Errorf("mốc reset = %d, muốn %d", o.ResetAt, want)
	}
}

// Nhà cung cấp trả lời được mà không khai bể nào: đó là "đã hỏi, không có số",
// KHÔNG phải lỗi và cũng KHÔNG phải đã cạn.
func TestKiroKhôngKhaiBểNàoThìLàKhôngCóSố(t *testing.T) {
	obs := chayKiro(t, kiroCred{Region: "us-east-1", AccessTokenCamel: "tok"},
		200, `{"usageBreakdownList": []}`)
	if len(obs) != 1 {
		t.Fatalf("ra %d quan sát, muốn 1", len(obs))
	}
	if _, ok := obs[0].PercentUsed(); ok {
		t.Error("nhà cung cấp không khai bể nào mà vẫn ra một con số phần trăm")
	}
}

func TestKiroMãLỗiThìLàLỗiChứKhôngPhảiĐãCạn(t *testing.T) {
	h := &fakeHost{status: 403, body: `{"message":"forbidden"}`}
	_, err := kiroProbe{}.Probe(context.Background(), h,
		Credential{AuthID: "a1", JSON: credJSON(t, kiroCred{Region: "us-east-1", AccessTokenCamel: "tok"})}, 1000)
	if err == nil {
		t.Fatal("403 mà probe báo thành công")
	}
}

// -------------------------------------------------------------- phụ trợ

type fakeProbe struct{ kind string }

func (fakeProbe) NeedsOAuth() bool { return false }

func (f fakeProbe) Kind() string   { return f.kind }
func (fakeProbe) Cadence() Cadence { return CadenceLong }
func (fakeProbe) Probe(context.Context, Host, Credential, int64) ([]Observation, error) {
	return nil, nil
}

type fakeHost struct {
	status  int
	body    string
	lastURL string
}

func (f *fakeHost) AuthJSON(context.Context, string) ([]byte, error) { return nil, nil }
func (f *fakeHost) HTTPDo(_ context.Context, req HTTPRequest) (HTTPResponse, error) {
	f.lastURL = req.URL
	return HTTPResponse{StatusCode: f.status, Body: []byte(f.body)}, nil
}

func chayKiro(t *testing.T, kc kiroCred, status int, body string) []Observation {
	t.Helper()
	h := &fakeHost{status: status, body: body}
	obs, err := kiroProbe{}.Probe(context.Background(), h,
		Credential{AuthID: "a1", JSON: credJSON(t, kc)}, 1000)
	if err != nil {
		t.Fatalf("probe kiro lỗi: %v", err)
	}
	return obs
}

func credJSON(t *testing.T, kc kiroCred) []byte {
	t.Helper()
	raw, err := json.Marshal(kc)
	if err != nil {
		t.Fatalf("dựng tệp xác thực giả: %v", err)
	}
	return raw
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
