package logging

import "testing"

// LƯỢT CUỐI BỊ BỎ GIỮA CHỪNG PHẢI ĐƯỢC NÓI RA, dù request đã phục vụ.
//
// Hình dạng đo được trên hệ thật, request 930bcf82 (2026-09-06):
//
//	hàng request  : succeeded, KHÔNG mã lỗi, 471.336 token, 2.521.560 micro đã thu
//	lượt gọi duy nhất: outcome='abandoned', 0 token, 0 status, không câu lỗi
//
// 'abandoned' là nhãn ExpireStaleInFlight đóng cho một lượt đăng ký rồi không bao giờ
// publish usage — tức CPA bỏ nó giữa chừng. Chuỗi lượt gọi nói rõ điều đó, còn hàng
// request nói "thành công" trơn: admin mở modal thấy một lượt bị bỏ mà hàng trên vẫn
// xanh, không có gì giải thích.
//
// servedVerdict có nhánh cho lượt cuối 'failed' (giữ mã client-ngắt) và cho chuỗi
// retry, nhưng KHÔNG có nhánh nào cho 'abandoned' — nên hàng rơi xuống "thành công
// thẳng: KHÔNG mã, KHÔNG câu lỗi, KHÔNG status".
//
// Nhãn phải giữ 'succeeded': token đã sinh và tiền đã thu, gọi là thất bại là sai
// theo đúng bậc 2 của chuẩn. Nhưng phải có MÃ nói lượt cuối chưa được đóng bình
// thường.
func TestServedRequestWithAbandonedLastAttemptSaysSo(t *testing.T) {
	verdict := ClassifyFinal(FinalEvidence{
		HostOutcome:           "succeeded",
		AnyOutputServed:       true,
		AnyTokensServed:       true,
		HasLastAttempt:        true,
		LastOutcome:           "abandoned",
		TokenSource:           "response_body",
		RecoveredOutputTokens: 8244,
	})
	if verdict.Outcome != "succeeded" {
		t.Fatalf("outcome = %q, muốn succeeded — token đã sinh và tiền đã thu",
			verdict.Outcome)
	}
	if verdict.Code == CodeNone {
		t.Fatalf("không mã nào cho một request mà lượt cuối bị bỏ giữa chừng:" +
			" bảng log nói 'thành công' trơn, modal lại hiện lượt 'abandoned'")
	}
}

// Thành công SẠCH thì vẫn phải sạch: vế trên không được dán mã lên mọi hàng.
func TestCleanServedRequestKeepsNoCode(t *testing.T) {
	verdict := ClassifyFinal(FinalEvidence{
		HostOutcome:     "succeeded",
		AnyOutputServed: true,
		AnyTokensServed: true,
		HasLastAttempt:  true,
		LastOutcome:     "succeeded",
		TokenSource:     "provider",
	})
	if verdict.Outcome != "succeeded" {
		t.Fatalf("outcome = %q, muốn succeeded", verdict.Outcome)
	}
	if verdict.Code != CodeNone {
		t.Errorf("thành công sạch mà mang mã %q", verdict.Code)
	}
}
