package logging

import "testing"

// MÃ "CHƯA CÓ GIÁ" KHÔNG ĐƯỢC BIẾN THÀNH "HẾT HẠN MỨC".
//
// Hai mã dẫn tới hai việc khác nhau hoàn toàn: quota_exhausted thì admin nạp gói,
// model_unpriced thì admin phải thêm giá hoặc đợi đồng bộ. Trộn chúng là dẫn admin
// đi sai đường, và không có gì trên màn hình nói ra điều đó.
//
// Đo trên hệ thật 2026-09-06: 26/26 hàng gpt-6-astra bị chặn vì chưa có giá đều
// mang quota_exhausted trong DB, trong khi response gốc trả model_unpriced. Nguyên
// nhân: ClassifyError với outcome 'rejected' trả quota_exhausted ở nhánh MẶC ĐỊNH
// khi không phép đoán theo câu chữ nào nhận ra mã, và không nhánh nào biết mã này.
func TestModelUnpricedSurvivesClassification(t *testing.T) {
	body := `{"error":{"type":"model_unpriced","message":"model has no configured price"}}`
	if got := ClassifyError("rejected", 503, body); got != CodeModelUnpriced {
		t.Fatalf("ClassifyError = %q, muốn %q", got, CodeModelUnpriced)
	}
}

// Mã của CHÍNH plugin phải thắng phép đoán theo câu chữ. Câu message của cổng nhận
// có thể chứa những chữ mà nhánh đoán bắt được ("quota", "balance"), nên nếu phép
// đoán chạy trước thì mã thật bị che.
func TestPluginCodeWinsOverMessageGuessing(t *testing.T) {
	body := `{"error":{"type":"model_unpriced","message":"no price, quota and balance untouched"}}`
	if got := ClassifyError("rejected", 503, body); got != CodeModelUnpriced {
		t.Fatalf("ClassifyError = %q, muốn %q — phép đoán theo câu chữ đã che mã thật", got, CodeModelUnpriced)
	}
}

// Hạn mức cạn thật thì vẫn phải là quota_exhausted. Vế sửa ở trên không được làm
// mất đường phân loại cũ.
func TestRealQuotaExhaustionStillClassified(t *testing.T) {
	body := `{"error":{"type":"quota_exhausted","message":"all quota packages are exhausted"}}`
	if got := ClassifyError("rejected", 402, body); got != CodeQuotaExhausted {
		t.Fatalf("ClassifyError = %q, muốn %q", got, CodeQuotaExhausted)
	}
}

// model_unpriced là quyết định của CHÍNH hệ này, nên nó thuộc nhóm 'policy'. Rơi
// vào nhánh default là bị dán 'upstream' — đọc như thể nhà cung cấp gây lỗi, trong
// khi chưa có lượt gọi upstream nào.
func TestModelUnpricedIsPolicyNotUpstream(t *testing.T) {
	verdict := ClassifyFinal(FinalEvidence{
		HostOutcome: "rejected",
		HostStatus:  503,
		HostError:   `{"error":{"type":"model_unpriced","message":"model has no configured price"}}`,
	})
	if verdict.Code != CodeModelUnpriced {
		t.Fatalf("verdict.Code = %q, muốn %q", verdict.Code, CodeModelUnpriced)
	}
	if verdict.UpstreamAttempted {
		t.Errorf("UpstreamAttempted = true, nhưng cổng nhận chặn trước khi gọi ra ngoài")
	}
	if verdict.UpstreamServed {
		t.Errorf("UpstreamServed = true, nhưng không lượt gọi nào chạy")
	}
}
