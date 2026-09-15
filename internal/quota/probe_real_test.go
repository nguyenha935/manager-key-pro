package quota

import (
	"context"
	"testing"
)

// Phản hồi THẬT của chatgpt.com/backend-api/wham/usage, đo ngày 2026-09-15, đã
// bỏ account_id, user_id và email.
//
// Ba chỗ chỉ lộ ra khi gọi thật: secondary_window là null trên gói miễn phí,
// limit_window_seconds là 2.592.000 tức 30 ngày chứ không phải 5 giờ, và
// credits.balance là null chứ không phải 0.
const codexPhảnHồiThật = `{
  "plan_type": "free",
  "rate_limit": {
    "allowed": false,
    "limit_reached": true,
    "primary_window": {
      "used_percent": 100,
      "limit_window_seconds": 2592000,
      "reset_after_seconds": 1985821,
      "reset_at": 1791476668
    },
    "secondary_window": null
  },
  "credits": {
    "has_credits": false, "unlimited": false, "overage_limit_reached": false,
    "balance": null, "approx_local_messages": null, "approx_cloud_messages": null
  },
  "rate_limit_reset_credits": {"available_count": 0, "applicable_available_count": 0},
  "additional_rate_limits": [],
  "code_review_rate_limit": null,
  "rate_limit_reached_type": {"type": "rate_limit_reached", "details": "default"}
}`

func TestCodexĐọcĐúngPhảnHồiThật(t *testing.T) {
	h := &fakeHost{status: 200, body: codexPhảnHồiThật}
	obs, err := codexProbe{}.Probe(context.Background(), h,
		Credential{AuthID: "cre-1", JSON: []byte(`{"access_token":"tok"}`)}, 1_790_000_000_000)
	if err != nil {
		t.Fatalf("probe codex lỗi: %v", err)
	}
	if len(obs) != 1 {
		t.Fatalf("ra %d quan sát, muốn 1 — cửa sổ phụ null và số dư null đều"+
			" không được khai", len(obs))
	}
	o := obs[0]
	if o.Scope != "primary" {
		t.Errorf("scope = %q, muốn primary", o.Scope)
	}
	if o.Dimension != DimPercent {
		t.Errorf("đại lượng = %q, muốn percent — codex không cho mẫu số", o.Dimension)
	}
	if got, ok := o.PercentUsed(); !ok || got != 100 {
		t.Errorf("ra (%v, %v), muốn (100, true)", got, ok)
	}
	if want := int64(1_791_476_668_000); o.ResetAt != want {
		t.Errorf("mốc reset = %d, muốn %d — reset_at là SỐ GIÂY", o.ResetAt, want)
	}
}

// Số dư null KHÔNG được ghi thành 0. Ghi 0 là khai một credential hết tiền.
func TestCodexSốDưNullThìKhôngKhai(t *testing.T) {
	h := &fakeHost{status: 200, body: codexPhảnHồiThật}
	obs, _ := codexProbe{}.Probe(context.Background(), h,
		Credential{AuthID: "cre-1", JSON: []byte(`{"access_token":"tok"}`)}, 1000)
	for _, o := range obs {
		if o.Scope == "credits" {
			t.Errorf("số dư null mà vẫn khai thành một bể: %+v", o)
		}
	}
}

func TestCodexCóSốDưThìKhaiĐạiLượngTiền(t *testing.T) {
	than := `{"credits":{"has_credits":true,"unlimited":false,"balance":12.5},
	          "rate_limit":null}`
	h := &fakeHost{status: 200, body: than}
	obs, err := codexProbe{}.Probe(context.Background(), h,
		Credential{AuthID: "cre-1", JSON: []byte(`{"access_token":"tok"}`)}, 1000)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if len(obs) != 1 || obs[0].Scope != "credits" {
		t.Fatalf("ra %+v, muốn một bể credits", obs)
	}
	if obs[0].Dimension != DimCurrency {
		t.Errorf("đại lượng = %q, muốn currency", obs[0].Dimension)
	}
	// Số dư không có trần, nên KHÔNG quy ra phần trăm.
	if _, ok := obs[0].PercentUsed(); ok {
		t.Error("số dư tiền mà lại ra một con số phần trăm")
	}
	if obs[0].Used != 12.5 {
		t.Errorf("số dư = %v, muốn 12,5", obs[0].Used)
	}
}

// Phản hồi THẬT của retrieveUserQuotaSummary, đo ngày 2026-09-15.
const antigravityPhảnHồiThật = `{
  "description": "",
  "groups": [
    {
      "displayName": "Gemini Models",
      "buckets": [
        {"bucketId": "gemini-weekly", "displayName": "Weekly Limit Remaining",
         "window": "weekly", "resetTime": "2026-09-18T05:55:17Z",
         "remainingFraction": 0.91949594},
        {"bucketId": "gemini-5h", "displayName": "Five Hour Limit Remaining",
         "window": "5h", "resetTime": "2026-09-15T21:28:34Z",
         "remainingFraction": 1}
      ]
    },
    {
      "displayName": "Claude and GPT models",
      "buckets": [
        {"bucketId": "3p-weekly", "window": "weekly",
         "resetTime": "2026-09-21T04:00:42Z", "remainingFraction": 0.9397979},
        {"bucketId": "3p-5h", "window": "5h",
         "resetTime": "2026-09-15T21:28:26Z", "remainingFraction": 0.8843988}
      ]
    }
  ]
}`

func TestAntigravityĐọcĐúngPhảnHồiThật(t *testing.T) {
	h := &fakeHost{status: 200, body: antigravityPhảnHồiThật}
	obs, err := antigravityProbe{}.Probe(context.Background(), h,
		Credential{AuthID: "cre-1", JSON: []byte(`{"access_token":"tok","project_id":"p"}`)}, 1000)
	if err != nil {
		t.Fatalf("probe antigravity lỗi: %v", err)
	}
	if len(obs) != 4 {
		t.Fatalf("ra %d quan sát, muốn 4 bể", len(obs))
	}
	theo := map[string]Observation{}
	for _, o := range obs {
		theo[o.Scope] = o
	}
	for _, c := range []struct {
		scope string
		pct   float64
		reset string
	}{
		{"gemini-weekly", 8.050406000000003, "2026-09-18T05:55:17Z"},
		{"gemini-5h", 0, "2026-09-15T21:28:34Z"},
		{"3p-weekly", 6.020210000000002, "2026-09-21T04:00:42Z"},
		{"3p-5h", 11.560120000000002, "2026-09-15T21:28:26Z"},
	} {
		o, ok := theo[c.scope]
		if !ok {
			t.Errorf("thiếu bể %q", c.scope)
			continue
		}
		got, có := o.PercentUsed()
		if !có {
			t.Errorf("bể %q không có số", c.scope)
			continue
		}
		// So với sai số nhỏ: remainingFraction là số thực.
		if diff := got - c.pct; diff > 0.001 || diff < -0.001 {
			t.Errorf("bể %q đã dùng %v phần trăm, muốn khoảng %v", c.scope, got, c.pct)
		}
		if want := ParseResetTime(c.reset); o.ResetAt != want {
			t.Errorf("bể %q mốc reset = %d, muốn %d", c.scope, o.ResetAt, want)
		}
	}
}

// Thiếu remainingFraction là KHÔNG KHAI, không phải đã cạn. Đây là bài học
// OmniRoute đặt hẳn một cờ fractionReported để ghi lại.
func TestAntigravityThiếuTỷLệThìKhôngKhaiChứKhôngPhảiCạn(t *testing.T) {
	than := `{"groups":[{"buckets":[
	  {"bucketId":"gemini-5h","window":"5h","resetTime":"2026-09-15T21:28:34Z"}
	]}]}`
	h := &fakeHost{status: 200, body: than}
	obs, err := antigravityProbe{}.Probe(context.Background(), h,
		Credential{AuthID: "cre-1", JSON: []byte(`{"access_token":"tok","project_id":"p"}`)}, 1000)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if len(obs) != 1 {
		t.Fatalf("ra %d quan sát, muốn 1", len(obs))
	}
	if _, ok := obs[0].PercentUsed(); ok {
		t.Error("bể thiếu remainingFraction mà vẫn ra một con số")
	}
	// Mốc reset vẫn phải đọc được, vì nó nói khi nào dò lại.
	if obs[0].ResetAt != ParseResetTime("2026-09-15T21:28:34Z") {
		t.Errorf("mốc reset = %d, muốn đọc được dù thiếu tỷ lệ", obs[0].ResetAt)
	}
}

// Ba probe phải khai đủ trong bảng đăng ký, vì thiếu một dòng là cả một nhà
// cung cấp âm thầm tụt về trần thủ công.
func TestBaProbeĐãKhaiTrongBảngĐăngKý(t *testing.T) {
	for _, provider := range []string{"kiro", "codex", "antigravity"} {
		if _, ok := ProberFor(provider, ""); !ok {
			t.Errorf("nhà cung cấp %q chưa khai probe nào", provider)
		}
	}
}
