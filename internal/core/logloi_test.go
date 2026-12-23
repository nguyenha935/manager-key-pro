package core

import "testing"

// TestLogChiKhiLoi: chế độ "Chỉ khi lỗi" giữ nội dung của lượt hỏng và không giữ gì của lượt
// thành công. Bản trước nhận chế độ này nhưng xử lý y như chế độ thường.
func TestLogChiKhiLoi(t *testing.T) {
	const hỏi, đáp = `{"messages":[{"role":"user","content":"câu hỏi riêng"}]}`, `{"error":{"message":"nguồn hỏng"}}`
	đọc := func(h *harness, id string) (xin, trả string) {
		t.Helper()
		if err := h.db.SQL().QueryRow(`SELECT request_excerpt, response_excerpt FROM request_bodies WHERE request_id = ?`,
			id).Scan(&xin, &trả); err != nil {
			t.Fatal(err)
		}
		return xin, trả
	}
	for _, ca := range []struct {
		chếĐộ              string
		giữLượtTốt, giữLỗi bool
	}{{"normal", false, false}, {"error_only", false, true}, {"full", true, true}} {
		t.Run(ca.chếĐộ, func(t *testing.T) {
			h := newHarness(t)
			h.attachCredit(10_000_000)
			if err := SetSetting(h.db, "log_mode_global", ca.chếĐộ); err != nil {
				t.Fatal(err)
			}
			h.admit("tot", false, hỏi)
			h.picked("tot", "auth-1")
			h.body("tot", 200, thânXong)
			h.admit("hong", false, hỏi)
			h.picked("hong", "auth-1")
			h.body("hong", 502, đáp)
			h.complete("hong", "failed", 502, "nguồn hỏng")
			if r := h.requestRow("tot"); r.Outcome != "ok" {
				t.Fatalf("lượt tốt chốt %q", r.Outcome)
			}
			if r := h.requestRow("hong"); r.Outcome != "failed" {
				t.Fatalf("lượt hỏng chốt %q", r.Outcome)
			}
			xin, trả := đọc(h, "tot")
			if có := xin != "" || trả != ""; có != ca.giữLượtTốt {
				t.Errorf("lượt tốt: giữ nội dung = %v, muốn %v (%q, %q)", có, ca.giữLượtTốt, xin, trả)
			}
			if xin, _ = đọc(h, "hong"); (xin != "") != ca.giữLỗi {
				t.Errorf("lượt hỏng: giữ câu hỏi = %v, muốn %v", xin != "", ca.giữLỗi)
			}
		})
	}
}
