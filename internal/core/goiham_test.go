package core

import (
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/money"
)

// Câu trả lời chỉ gồm lệnh gọi hàm cũng là thứ khách đã nhận: tên hàm và đối số là
// chữ model sinh ra.

// lệnhGọiGemini là một khung Gemini chỉ có lệnh gọi hàm, đối số dài 2.800 ký tự.
func lệnhGọiGemini(chữKý string) string {
	return `data: {"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"ghi_tep","args":{"noi_dung":"` +
		strings.Repeat("abcde ", 460) + `"}},"thoughtSignature":"` + chữKý + `"}]}}]}`
}

// TestLuongChiCoLenhGoiHamDutTruocUsageVanThu: máy chủ dịch từ nguồn khác sang khuôn
// Gemini chỉ khai số liệu ở khung cuối, nên luồng đứt trước đó không có lời khai nào.
// Số ký tự là bằng chứng duy nhất rằng khách đã nhận lệnh gọi hàm.
func TestLuongChiCoLenhGoiHamDutTruocUsageVanThu(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000_000)
	h.gieoCredential("codex:oauth:A", "codex")
	thân := `{"contents":[{"parts":[{"text":"` + strings.Repeat("một hội thoại dài ", 300) + `"}]}]}`
	chạy := func(id, kết string, mã int, lỗi string, khung ...string) dòngVào {
		h.admitĐịnhDạng(id, "gemini", thân)
		h.picked(id, "codex:oauth:A")
		h.khung(id, "gemini", khung...)
		h.complete(id, kết, mã, lỗi)
		return h.dòngVào(id)
	}

	// 2.760 ký tự đối số cùng tên hàm và khung JSON, 2,8 ký tự một token.
	đủ := func(ra int64) bool { return ra >= 2_760*10/28 && ra <= 2_760*10/28+15 }
	nguồn := chạy("nguon-dut", "failed", 502, "upstream stream ended", lệnhGọiGemini(""), stopRỗng)
	if !đủ(nguồn.ra) || nguồn.vào != 0 || nguồn.tiền != nguồn.ra*10 {
		t.Errorf("nguồn làm đứt: %+v; muốn thu đúng phần lệnh gọi hàm đã trả", nguồn)
	}
	khách := chạy("khach-ngat", "canceled", 0, "context canceled", lệnhGọiGemini(""))
	if !đủ(khách.ra) || khách.vào == 0 {
		t.Errorf("khách tự ngắt: %+v; muốn thu cả chiều vào lẫn lệnh gọi hàm", khách)
	}
	// Chữ ký của khối suy luận không phải chữ, dài bao nhiêu cũng không đổi số tiền.
	if ký := chạy("co-chu-ky", "canceled", 0, "context canceled", lệnhGọiGemini(strings.Repeat("Ab+/", 5_000))); ký.ra != khách.ra {
		t.Errorf("chữ ký bị đếm: %d token ra, muốn %d", ký.ra, khách.ra)
	}
	for _, id := range []string{"nguon-dut", "khach-ngat"} {
		if r := h.requestRow(id); r.Outcome != "canceled" || r.ErrorCode != "interrupted_after_output" {
			t.Errorf("%s: log ghi %s/%s, muốn canceled/interrupted_after_output", id, r.Outcome, r.ErrorCode)
		}
	}

	// Khung có nội dung DUY NHẤT mà máy chủ báo mã lỗi ngay sau: chưa chắc nó đã tới
	// khách, nên vẫn hoàn nguyên như với chữ.
	chạy("chua-chac", "failed", 502, "khung hỏng", lệnhGọiGemini(""))
	if s, _ := h.settlement("chua-chac", money.AttemptKeyServed); s.Kind != money.KindReleased || s.CostMicro != 0 {
		t.Errorf("khung đầu bị loại: %+v, muốn hoàn nguyên", s)
	}
}

// TestThanResponsesChiCoLenhGoiHamVanThu: thân không luồng của Responses chỉ gồm lệnh
// gọi hàm mà nhà cung cấp không khai số liệu.
func TestThanResponsesChiCoLenhGoiHamVanThu(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000_000)
	h.gieoCredential("codex:oauth:A", "codex")
	chữ := strings.Repeat("abcde ", 460)
	for id, mục := range map[string]string{
		"ham":      `{"type":"function_call","call_id":"c1","name":"ghi_tep","arguments":"{\"noi_dung\":\"` + chữ + `\"}"}`,
		"tuy-bien": `{"type":"custom_tool_call","call_id":"c1","name":"ghi_tep","input":"` + chữ + `"}`,
	} {
		h.admitĐịnhDạng(id, "openai-response", `{"input":"ghi giúp một tệp"}`)
		h.picked(id, "codex:oauth:A")
		h.body(id, 200, `{"id":"r1","output":[{"type":"reasoning","summary":[]},`+mục+`]}`)
		d := h.dòngVào(id)
		if r := h.requestRow(id); r.Outcome != "ok" || d.ra < 2_760*10/28 || d.ra > 2_760*10/28+15 || d.tiền == 0 {
			t.Errorf("%s: log ghi %s/%s, dòng chốt %+v; muốn ok và thu phần lệnh gọi hàm", id, r.Outcome, r.ErrorCode, d)
		}
	}
}
