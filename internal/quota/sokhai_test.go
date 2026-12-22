package quota

import (
	"context"
	"encoding/json"
	"testing"
)

// SốKhai phải đọc được mọi hình dạng nhà cung cấp đã gửi thật, và không bao giờ
// làm vỡ lần giải mã.
func TestSốKhaiĐọcĐượcSốChuỗiVàKhôngKhai(t *testing.T) {
	ca := []struct {
		tên  string
		json string
		có   bool
		giá  float64
	}{
		{"số nguyên", `{"v":8}`, true, 8},
		{"số thực", `{"v":8.5}`, true, 8.5},
		{"số không", `{"v":0}`, true, 0},
		{"khoa học", `{"v":1.7908128E+9}`, true, 1.7908128e9},
		// Đây là hình dạng đã làm vỡ 34.780 lần dò: chuỗi "0".
		{"chuỗi số", `{"v":"0"}`, true, 0},
		{"chuỗi số thực", `{"v":"12.25"}`, true, 12.25},
		{"null", `{"v":null}`, false, 0},
		{"thiếu hẳn", `{}`, false, 0},
		{"chuỗi rỗng", `{"v":""}`, false, 0},
		{"chuỗi không phải số", `{"v":"unlimited"}`, false, 0},
		{"bool", `{"v":true}`, false, 0},
	}
	for _, c := range ca {
		var thân struct{ V SốKhai }
		if err := json.Unmarshal([]byte(c.json), &thân); err != nil {
			t.Errorf("%s: giải mã lỗi %v, kiểu này không bao giờ được trả lỗi", c.tên, err)
			continue
		}
		if thân.V.Có != c.có || (c.có && thân.V.Giá != c.giá) {
			t.Errorf("%s: ra (%v, %v), muốn (%v, %v)", c.tên, thân.V.Có, thân.V.Giá, c.có, c.giá)
		}
	}
}

// MỘT TRƯỜNG LẠ KHÔNG ĐƯỢC LÀM VỠ CẢ BẢN ĐỌC.
//
// Đây là phép kiểm cho đúng phản hồi đã đo thật ngày 2026-09-18 trên credential
// một credential codex: rate_limit hoàn hảo, nhưng credits.balance là chuỗi "0". Bản
// trước mất cả hai cửa sổ vì một dấu ngoặc kép, và hai credential đã thất bại
// 34.780 lần.
func TestTrườngLạKhôngLàmVỡBảnĐọcCodex(t *testing.T) {
	thân := `{
	  "plan_type": "k12",
	  "rate_limit": {
	    "allowed": true, "limit_reached": false,
	    "primary_window": {"used_percent": 0, "limit_window_seconds": 18000,
	                       "reset_after_seconds": 18000, "reset_at": 1789709585},
	    "secondary_window": {"used_percent": 8, "limit_window_seconds": 604800,
	                         "reset_after_seconds": 390824, "reset_at": 1790082409}
	  },
	  "credits": {"has_credits": false, "unlimited": false, "balance": "0",
	              "approx_local_messages": [0, 0], "approx_cloud_messages": [0, 0]}
	}`
	h := &fakeHost{status: 200, body: thân}
	obs, err := codexProbe{}.Probe(context.Background(), h,
		Credential{AuthID: "cre-1", JSON: []byte(`{"access_token":"tok"}`)}, 1_790_000_000_000)
	if err != nil {
		t.Fatalf("dò lỗi: %v", err)
	}
	theoScope := map[string]Observation{}
	for _, o := range obs {
		theoScope[o.Scope] = o
	}
	for scope, muốn := range map[string]float64{"primary": 100, "secondary": 92} {
		o, có := theoScope[scope]
		if !có {
			t.Fatalf("mất cửa sổ %q, các bể đọc được: %v", scope, theoScope)
		}
		if o.RemainingPercent == nil || *o.RemainingPercent != muốn {
			t.Errorf("%s còn lại %v, muốn %v", scope, o.RemainingPercent, muốn)
		}
	}
	// balance là chuỗi "0" nhưng vẫn phải đọc ra được, và ra đúng số không chứ
	// không phải "không khai": nhà cung cấp có khai, họ chỉ khai bằng chuỗi.
	if o, có := theoScope["credits"]; !có {
		t.Error("không đọc được số dư khai bằng chuỗi")
	} else if o.Used != 0 || o.Dimension != DimCurrency {
		t.Errorf("số dư ra %v %s, muốn 0 %s", o.Used, o.Dimension, DimCurrency)
	}
}
