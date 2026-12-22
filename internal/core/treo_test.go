package core

import (
	"strings"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/live"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Ngày 2026-11-13 mười ba request chat treo bảy giờ kèm phần giữ chỗ, vì hook
// đưa chúng tới cửa chốt không tới. SettleStale phải chốt chúng theo số liệu
// đã gom: lượt đã trả chữ tính phần đã trả, lượt chưa trả gì hoàn nguyên.
func TestRequestMayChuImDuocChotSauMotGio(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(10_000_000)

	h.admit("treo-co-chu", true, `{"messages":[{"role":"user","content":"chào"}]}`)
	h.picked("treo-co-chu", "claude:oauth:A")
	h.chunk("treo-co-chu", 0, frameStart(1000, 0))
	h.chunk("treo-co-chu", 1, frameText("xin chào, đây là câu trả lời"))
	h.chunk("treo-co-chu", 2, frameDelta(200))

	h.admitĐịnhDạng("treo-openai", "openai", `{"messages":[{"role":"user","content":"`+strings.Repeat("rất dài ", 500)+`"}]}`)
	h.picked("treo-openai", "claude:oauth:A")
	h.khung("treo-openai", "openai", chữOpenAI, chữOpenAI)

	h.admit("treo-trong", true, `{"messages":[{"role":"user","content":"chào"}]}`)
	h.picked("treo-trong", "claude:oauth:A")

	// Lượt Live do chính plugin phục vụ từ đầu tới cuối: vòng dọn không đụng.
	adm := h.engine.AdmitDirect(request.InterceptPayload{
		RequestID: "live-dang-chay", SourceFormat: "gemini",
		Model: "Gemini 3.8 Live", RequestedModel: "Gemini 3.8 Live",
		Headers: map[string][]string{"X-Api-Key": {h.plaintext}}, Body: []byte(`{}`),
		Metadata: map[string]any{"request_path": live.Path("v1beta")},
	})
	if !adm.Admitted {
		t.Fatalf("lượt Live không qua cổng nhận: %+v", adm.Refusal)
	}

	now := store.Now()
	if n := h.engine.SettleStale(now+30*60_000, request.StaleAfter); n != 0 {
		t.Fatalf("chốt %d request mới im lặng nửa giờ, muốn 0", n)
	}
	if n := h.engine.SettleStale(now+request.StaleAfter.Milliseconds()+60_000, request.StaleAfter); n != 3 {
		t.Fatalf("chốt %d request, muốn 3", n)
	}

	// Vòng dọn báo failed thay cho một máy chủ im lặng, không phải nhà cung cấp làm đứt:
	// chiều vào ước lượng vẫn tính.
	if d := h.dòngVào("treo-openai"); d.vào == 0 || strings.Contains(d.ghiChú, "làm đứt") {
		t.Errorf("lượt openai treo chốt %+v", d)
	}

	coChu := h.requestRow("treo-co-chu")
	if coChu.FinalizedBy != request.ByStale || coChu.Outcome != "canceled" {
		t.Fatalf("lượt đã trả chữ: %+v, muốn canceled chốt bởi %s", coChu, request.ByStale)
	}
	if s, ok := h.settlement("treo-co-chu", "served"); !ok || s.Kind != "interrupted" || s.CostMicro <= 0 {
		t.Fatalf("dòng chốt của lượt đã trả chữ %+v (có %v), muốn interrupted có tiền", s, ok)
	}
	trong := h.requestRow("treo-trong")
	if trong.FinalizedBy != request.ByStale || trong.Outcome != "failed" {
		t.Fatalf("lượt chưa trả gì: %+v, muốn failed chốt bởi %s", trong, request.ByStale)
	}
	if c := h.viewCost("treo-trong"); c != 0 {
		t.Fatalf("lượt chưa trả gì bị tính %d micro", c)
	}
	for _, id := range []string{"treo-co-chu", "treo-trong"} {
		if st := h.holdStatus(id); st == "open" {
			t.Errorf("%s vẫn còn giữ chỗ", id)
		}
	}
	if row := h.requestRow("live-dang-chay"); row.HasFinal {
		t.Fatalf("vòng dọn chốt mất lượt Live đang chạy: %+v", row)
	}
	if h.holdStatus("live-dang-chay") != "open" {
		t.Fatal("lượt Live mất phần giữ chỗ")
	}

	// Gọi lại không chốt lần hai.
	if n := h.engine.SettleStale(now+2*request.StaleAfter.Milliseconds(), request.StaleAfter); n != 0 {
		t.Fatalf("lượt thứ hai chốt thêm %d request", n)
	}
	if n := h.countSettlements("treo-co-chu"); n != 1 {
		t.Fatalf("lượt đã trả chữ có %d dòng chốt, muốn 1", n)
	}
}

// Mốc im lặng tính từ hook CUỐI CÙNG tìm tới request, không tính từ lúc mở:
// một luồng dài đang chảy chữ không được bị chốt giữa chừng.
func TestMocImLangTinhTuHookCuoi(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	h.admit("luong-dai", true, `{"messages":[{"role":"user","content":"chào"}]}`)
	time.Sleep(60 * time.Millisecond)
	h.picked("luong-dai", "claude:oauth:A")
	h.chunk("luong-dai", 0, frameStart(1000, 0))

	if n := h.engine.SettleStale(store.Now(), 40*time.Millisecond); n != 0 {
		t.Fatalf("chốt %d request vừa nhận khung, muốn 0", n)
	}
	if row := h.requestRow("luong-dai"); row.HasFinal {
		t.Fatalf("luồng đang chảy bị chốt: %+v", row)
	}
}

// Lượt đã hẹn chốt và đang chờ bản ghi của máy chủ thuộc về goroutine của
// finalize. Vòng dọn không giành.
func TestVongDonBoQuaLuotDangHenChot(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)
	h.engine.HostWait = time.Hour

	h.admit("hen-chot", true, `{"messages":[{"role":"user","content":"chào"}]}`)
	h.picked("hen-chot", "claude:oauth:A")
	h.chunk("hen-chot", 0, frameStart(1000, 0))
	h.chunk("hen-chot", 1, frameText("xin chào"))
	h.chunk("hen-chot", 2, frameDelta(20))
	h.chunk("hen-chot", 3, frameStop)

	if n := h.engine.SettleStale(store.Now()+2*request.StaleAfter.Milliseconds(), request.StaleAfter); n != 0 {
		t.Fatalf("vòng dọn chốt %d lượt đang hẹn chốt, muốn 0", n)
	}
	if row := h.requestRow("hen-chot"); row.HasFinal {
		t.Fatalf("lượt đang hẹn chốt bị vòng dọn chốt: %+v", row)
	}
	h.engine.Flush()
	if row := h.requestRow("hen-chot"); row.FinalizedBy == request.ByStale {
		t.Fatalf("lượt hẹn chốt mang dấu của vòng dọn: %+v", row)
	}
}
