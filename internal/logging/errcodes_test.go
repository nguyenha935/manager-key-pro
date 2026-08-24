package logging

import "testing"

// Mã lỗi phải phân biệt được từng nguyên nhân. Trước đây error_code NULL ở
// 495/501 hàng nên badge chỉ nói "Thất bại · upstream" cho năm loại lỗi khác
// nhau hoàn toàn — mỗi loại cần một cách xử lý khác.
//
// Mọi thân lỗi dưới đây là NGUYÊN VĂN lấy từ request_logs.error_message trên
// server thật.
func TestClassifyErrorRealBodies(t *testing.T) {
	cases := []struct {
		name    string
		outcome string
		status  int
		body    string
		want    string
	}{
		{"model dang nguoi", "failed", 500,
			`{"error":{"code":"model_cooldown","message":"All credentials for model claude-opus-5 are cooling down","model":"claude-opus-5","reset_seconds":2,"reset_time":"1s"}}`,
			CodeModelCooldown},
		{"api key nha cung cap het credit", "failed", 402,
			`{"error":{"message":"API key credit exhausted","type":"billing_error"},"type":"error"}`,
			CodeUpstreamCredit},
		{"khong con auth", "failed", 503,
			"auth_unavailable: no auth available (providers=claude, model=claude-sonnet-5); check Claude auth/key session and cooldown state via /v0/management/auth-files",
			CodeAuthUnavailable},
		{"model bi tat", "failed", 400,
			`{"error":{"message":"model is disabled: claude-fable-5","type":"invalid_request_error"},"type":"error"}`,
			CodeModelDisabled},
		{"upstream dang loi", "failed", 502,
			`{"error":{"message":"The upstream provider is failing right now. Please retry the request.","type":"invalid_request_error"},"type":"error"}`,
			CodeUpstreamFailing},
		{"client tu ngat", "canceled", 0, "context canceled", CodeClientCanceled},
		{"plugin chan vi het han muc", "rejected", 402,
			"all quota packages on this key are exhausted or expired",
			CodeQuotaExhausted},
		// Không thân lỗi, chỉ có HTTP status: vẫn phải phân loại được ở mức thô.
		{"chi co status 429", "failed", 429, "", CodeRateLimited},
		{"chi co status 502", "failed", 502, "", CodeUpstreamFailing},
		{"thanh cong", "succeeded", 200, "", CodeNone},
	}
	for _, tc := range cases {
		if got := ClassifyError(tc.outcome, tc.status, tc.body); got != tc.want {
			t.Errorf("%s: ClassifyError = %q, muon %q", tc.name, got, tc.want)
		}
	}
}

// invalid_request_error là mã bọc ngoài chung chung của CPA — nó xuất hiện trên
// cả "model bị tắt" và "upstream đang lỗi". Dùng nó làm kết luận sẽ gộp hai
// nguyên nhân khác nhau vào một mã.
func TestClassifyErrorDoesNotStopAtGenericWrapper(t *testing.T) {
	disabled := ClassifyError("failed", 400,
		`{"error":{"message":"model is disabled: claude-fable-5","type":"invalid_request_error"}}`)
	failing := ClassifyError("failed", 502,
		`{"error":{"message":"The upstream provider is failing right now. Please retry the request.","type":"invalid_request_error"}}`)
	if disabled == failing {
		t.Errorf("hai nguyen nhan khac nhau ra cung ma %q", disabled)
	}
	if disabled != CodeModelDisabled {
		t.Errorf("model bi tat ra %q", disabled)
	}
	if failing != CodeUpstreamFailing {
		t.Errorf("upstream loi ra %q", failing)
	}
}

// Câu tóm tắt phải bỏ vỏ JSON. UI trước đây in nguyên văn cả khối JSON.
func TestErrorSummaryStripsJSON(t *testing.T) {
	got := ErrorSummary(`{"error":{"code":"model_cooldown","message":"All credentials for model claude-opus-5 are cooling down","reset_seconds":2}}`)
	if got != "All credentials for model claude-opus-5 are cooling down (mở lại sau 2s)" {
		t.Errorf("ErrorSummary = %q", got)
	}
	if plain := ErrorSummary("context canceled"); plain != "context canceled" {
		t.Errorf("chuoi thuong bi doi thanh %q", plain)
	}
	if empty := ErrorSummary(""); empty != "" {
		t.Errorf("rong phai ra rong, ra %q", empty)
	}
	long := ErrorSummary(string(make([]byte, 400)))
	if len(long) > 210 {
		t.Errorf("khong cat bot chuoi dai: %d ky tu", len(long))
	}
}
