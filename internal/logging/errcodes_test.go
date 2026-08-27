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
		{"chi co status 502", "failed", 502, "", CodeUpstreamGatewayError},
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


// Các mã Q44: không phán nguyên nhân sâu hơn câu gốc của upstream.
func TestClassifyErrorNeutralAndSpecific(t *testing.T) {
	cases := []struct {
		name    string
		outcome string
		status  int
		body    string
		want    string
	}{
		// Kiro trả đúng câu này với 400 — upstream TỪ CHỐI model, không kết
		// luận "ngừng"/"đóng".
		{"kiro model disabled", "failed", 400,
			`{"error":{"message":"model is disabled: claude-fable-5","type":"invalid_request_error"}}`,
			CodeModelDisabled},
		// Apiforcode diễn đạt cùng ý bằng câu khác.
		{"apiforcode no channel", "failed", 503,
			`{"error":{"code":"model_not_found","message":"No available channel for model claude-opus-4-8 under group kr (distributor)","type":"new_api_error"}}`,
			CodeModelDisabled},
		// Đứt kết nối giữa response — đường truyền, không phải upstream lỗi.
		{"connection reset mid-response", "failed", 500,
			`read tcp 192.168.1.25:55002->168.144.38.73:443: read: connection reset by peer`,
			CodeConnectionBroken},
		// 503 kèm câu "Endpoint is unavailable" — quá tải/chưa sẵn sàng.
		{"endpoint unavailable", "failed", 503,
			`Error from provider (Console): Upstream request failed: Endpoint is unavailable.`,
			CodeUpstreamOverloaded},
		// 503 trần không câu chữ — KHÔNG được đoán mò là hết credential.
		{"bare 503", "failed", 503, ``, CodeUpstreamOverloaded},
		// Rate limit vẫn đúng (đi trước overloaded).
		{"rate limit 429", "failed", 429,
			`Rate limit exceeded. Please try again later.`,
			CodeRateLimited},
	}
	for _, tc := range cases {
		got := ClassifyError(tc.outcome, tc.status, tc.body)
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}


// Q45: "succeeded mà không token" phải mang nguyên nhân của LƯỢT CUỐI. 502
// (trang lỗi HTML của Cloudflare) là trường hợp đo được nhiều nhất — 323 hàng
// từng bị dán nhãn "không có token" trong khi con số cần thấy là 502.
func TestClassifyErrorKeeps502FromLastAttempt(t *testing.T) {
	cloudflare502 := `<!DOCTYPE html>
<!--[if lt IE 7]> <html class="no-js ie6 oldie" lang="en-US"> <![endif]-->
<title>502 Bad Gateway</title>`
	got := ClassifyError("failed", 502, cloudflare502)
	if got == CodeNoTokens {
		t.Fatalf("502 không được biến thành %q", CodeNoTokens)
	}
	if got == "" {
		t.Fatal("502 phải có mã lỗi, không được để rỗng")
	}
	// 502 = Bad Gateway: gateway trước upstream lỗi, chính upstream còn chưa
	// nhận request — mã riêng để phân biệt với upstream_failing (upstream nhận
	// rồi tự báo lỗi).
	if got != CodeUpstreamGatewayError {
		t.Errorf("502 -> %q, muốn %q", got, CodeUpstreamGatewayError)
	}
}
