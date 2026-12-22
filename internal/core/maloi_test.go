package core

import (
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/money"
)

// Luồng kết thúc bằng mã lỗi: khách chỉ được miễn phí khi thật sự không nhận chữ
// nào. Máy chủ ghi HTTP 200 cùng khung đầu, nên mã 500 hay 502 báo ở lượt kết thúc
// không nói gì về các khung đã đi trước nó.

// TestLuongDutSauKhiKhachCoChuVanThu dựng đúng luồng đo trên CPA 8.1.2: nguồn gửi
// bốn mẩu chữ rồi một khung lỗi, khách nhận HTTP 200 và đủ bốn mẩu. Phép kiểm này
// trước đây đòi hoàn nguyên, dựa trên log gốc ghi 502 và 0 ký tự; log ấy chỉ chụp
// phần ghi SAU lỗi.
func TestLuongDutSauKhiKhachCoChuVanThu(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000_000)
	for _, mã := range []int{500, 502} {
		id := map[int]string{500: "e500", 502: "e502"}[mã]
		h.admit(id, true, `{"messages":[]}`)
		h.picked(id, "claude:oauth:B")
		h.chunk(id, 0, frameStart(1000, 0))
		for i := 1; i <= 4; i++ {
			h.chunk(id, i, frameText("một mẩu chữ khách đã đọc xong"))
		}
		h.complete(id, "failed", mã, "upstream stream ended with incomplete SSE data frame")

		s, ok := h.settlement(id, money.AttemptKeyServed)
		if !ok || s.Kind != money.KindInterrupted || s.CostMicro <= 1000 || s.ChargedQuota != s.CostMicro {
			t.Fatalf("mã %d: dòng chốt %+v (%v), muốn bị ngắt, thu cả chiều vào lẫn phần chữ đã trả", mã, s, ok)
		}
		if r := h.requestRow(id); r.Outcome != "canceled" || r.ErrorCode != "interrupted_after_output" {
			t.Fatalf("mã %d: log ghi %s/%s, muốn canceled/interrupted_after_output", mã, r.Outcome, r.ErrorCode)
		}
	}
}

// TestMaLoiKhiChuaCoChuNaoToiKhachThiHoanNguyen: ba lối một request kết thúc bằng mã
// lỗi mà khách không có gì trong tay.
func TestMaLoiKhiChuaCoChuNaoToiKhachThiHoanNguyen(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000_000)
	mở := func(id string, stream bool) {
		h.admit(id, stream, `{"messages":[]}`)
		h.picked(id, "claude:oauth:B")
	}
	mở("chua-chu", true)
	h.chunk("chua-chu", 0, frameStart(1000, 0))
	h.complete("chua-chu", "failed", 500, "đứt trước chữ đầu tiên")

	// Máy chủ kiểm khung SAU hook: khung đầu tiên có chữ bị loại thì không ghi gì.
	mở("bi-loai", true)
	h.chunk("bi-loai", 0, frameStart(1000, 0))
	h.chunk("bi-loai", 1, frameText("khung này máy chủ loại trước khi ghi"))
	h.complete("bi-loai", "failed", 502, "khung SSE hỏng")

	mở("than-loi", false)
	h.body("than-loi", 502, `{"content":[{"text":"nguồn trả một trang báo lỗi rất dài"}],"usage":{"input_tokens":900,"output_tokens":40}}`)

	for _, id := range []string{"chua-chu", "bi-loai", "than-loi"} {
		s, ok := h.settlement(id, money.AttemptKeyServed)
		if !ok || s.Kind != money.KindReleased || s.CostMicro != 0 {
			t.Errorf("%s: dòng chốt %+v (%v), muốn hoàn nguyên 0 micro", id, s, ok)
		}
		if r := h.requestRow(id); r.Outcome != "failed" || r.ErrorCode != "upstream_error" {
			t.Errorf("%s: log ghi %s/%s, muốn failed/upstream_error", id, r.Outcome, r.ErrorCode)
		}
	}
}

// TestKhachHuySauKhiCoChuVanThu: khách tự ngắt sau khi đã nhận chữ, máy chủ
// không có mã lỗi nào để trả. Lượt ấy vẫn là bị ngắt sau khi có chữ, và vẫn thu.
func TestKhachHuySauKhiCoChuVanThu(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000_000)
	h.admit("e2", true, `{"messages":[]}`)
	h.picked("e2", "claude:oauth:B")
	h.chunk("e2", 0, frameStart(1000, 0))
	h.chunk("e2", 1, frameText("khách đã đọc đoạn này rồi mới ngắt"))
	h.complete("e2", "canceled", 0, "context canceled")

	s, ok := h.settlement("e2", money.AttemptKeyServed)
	if !ok || s.Kind != money.KindInterrupted || s.CostMicro <= 0 {
		t.Fatalf("dòng chốt %+v (%v), muốn bị ngắt và có thu", s, ok)
	}
}

// TestNguonLamDutLuongKhongKhaiVaoThiChiThuPhanDaTra: định dạng openai khai usage ở khung
// cuối, nên nguồn đứt giữa chừng là không ai khai chiều vào. Số đoán từ độ dài thân tính
// trọn theo giá thường không được đổ lên khách vì một lỗi không phải của họ. Khách tự
// ngắt thì vẫn tính cả chiều vào.
func TestNguonLamDutLuongKhongKhaiVaoThiChiThuPhanDaTra(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000_000)
	h.gieoCredential("codex:oauth:A", "codex")
	thân := `{"messages":[{"role":"user","content":"` + strings.Repeat("một hội thoại rất dài ", 3000) + `"}]}`
	for _, ca := range []struct {
		id, kết string
		mã      int
		lỗi     string
		cóVào   bool
	}{
		{"nguon-dut", "failed", 502, "upstream stream ended", false},
		{"khach-ngat", "canceled", 0, "context canceled", true},
		// Khách tự ngắt mà lỗi đọc luồng về trước nhãn canceled.
		{"khach-ngat-500", "failed", 500, "read body: context canceled", true},
	} {
		h.admitĐịnhDạng(ca.id, "openai", thân)
		h.picked(ca.id, "codex:oauth:A")
		h.khung(ca.id, "openai", chữOpenAI, chữOpenAI, chữOpenAI)
		h.complete(ca.id, ca.kết, ca.mã, ca.lỗi)
		d := h.dòngVào(ca.id)
		if (d.vào > 0) != ca.cóVào || d.ra == 0 || d.tiền == 0 {
			t.Errorf("%s: %+v; muốn thu phần đã trả, chiều vào có tính: %v", ca.id, d, ca.cóVào)
		}
	}
}
