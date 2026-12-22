package core

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestAnhTiengKhongKhaiUsageVanTinhTien: nhà cung cấp trả ảnh hay tiếng mà không
// khai usage thì lượt ấy từng thành "không có nội dung" và miễn phí, kể cả khi
// model đặt giá cố định mỗi lượt.
func TestAnhTiengKhongKhaiUsageVanTinhTien(t *testing.T) {
	h := newHarness(t)
	năm := int64(50)
	h.attach(plans.Line{Dimension: plans.DimensionRequest, TotalAmount: &năm})
	if _, err := h.db.SQL().Exec(`UPDATE pricing SET per_call_credit = 40000 WHERE model = ?`, testModel); err != nil {
		t.Fatal(err)
	}
	const ảnh = `{"created":1,"data":[{"url":"https://cdn.example/a.png"}]}`
	for _, ca := range []struct {
		id, loại, thân string
		mã             int
		tiền           int64
	}{
		{"anh", "application/json", ảnh, 200, 40000},
		{"tieng", "audio/mpeg", "\xff\xfb\x90\x00nhị phân", 200, 40000},
		{"anh-loi", "application/json", ảnh, 502, 0},
		{"tieng-loi", "audio/mpeg", "\xff", 500, 0},
		{"video-cho", "application/json", `{"request_id":"video_1"}`, 200, 0},
		// Mỗi lần hỏi "xong chưa" đều trả lại đường dẫn này, nên chưa thu: xem HasMedia.
		{"video-xong", "application/json", `{"status":"done","video":{"url":"https://cdn.example/a.mp4"}}`, 200, 0},
	} {
		h.admit(ca.id, false, `{"prompt":"một con mèo"}`)
		h.picked(ca.id, "claude:oauth:A")
		if _, err := h.engine.Body(mustJSON(t, map[string]any{
			"RequestID": ca.id, "StatusCode": ca.mã, "Body": []byte(ca.thân),
			"ResponseHeaders": map[string][]string{"content-type": {ca.loại}},
		})); err != nil {
			t.Fatal(err)
		}
		s, có := h.settlement(ca.id, "served")
		if !có || s.CostMicro != ca.tiền {
			t.Errorf("%s: thu %d micro (có dòng chốt: %v), muốn %d", ca.id, s.CostMicro, có, ca.tiền)
		}
		if ca.tiền > 0 {
			if row := h.requestRow(ca.id); row.Outcome != "ok" {
				t.Errorf("%s: kết quả %q %q, muốn ok", ca.id, row.Outcome, row.ErrorCode)
			}
		}
	}
	if n := h.usedByDimension(plans.DimensionRequest); n != 2 {
		t.Errorf("gói đếm %d lượt, muốn 2", n)
	}
}

// TestGhiTienHongThiChotLai: giao dịch chốt gặp cơ sở dữ liệu bận. Các đường do
// chính plugin phục vụ chỉ gọi cửa chốt một lần, nên vòng dọn phải chốt lại bằng
// đúng số liệu cũ, không chờ một giờ.
func TestGhiTienHongThiChotLai(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)
	adm := h.engine.AdmitDirect(request.InterceptPayload{
		RequestID: "rr", SourceFormat: "openai", Model: testModel, RequestedModel: testModel,
		Headers: map[string][]string{"Authorization": {"Bearer " + h.plaintext}},
		Body:    []byte(`{"query":"q","documents":["a"]}`), Metadata: map[string]any{"request_path": "/v1/rerank"},
	})
	if !adm.Admitted {
		t.Fatalf("không qua cổng nhận: %+v", adm.Refusal)
	}
	if _, err := h.db.SQL().Exec(`CREATE TRIGGER ban BEFORE INSERT ON settlements
		BEGIN SELECT RAISE(ABORT, 'database is locked'); END`); err != nil {
		t.Fatal(err)
	}
	h.engine.FinishRerank(request.RerankResult{RequestID: "rr", HTTPStatus: 200, Delivered: true, InputTokens: 700, UsageReported: true})
	if h.countSettlements("rr") != 0 || h.holdStatus("rr") != "open" {
		t.Fatal("tiền đề sai: lần chốt đầu phải hỏng")
	}
	if _, err := h.db.SQL().Exec(`DROP TRIGGER ban`); err != nil {
		t.Fatal(err)
	}
	if n := h.engine.SettleStale(store.Now(), request.StaleAfter); n != 1 {
		t.Fatalf("vòng dọn chốt lại %d lượt, muốn 1", n)
	}
	s, _ := h.settlement("rr", "served")
	if s.Kind != "served" || s.CostMicro != 700 || h.holdStatus("rr") == "open" {
		t.Errorf("chốt lại ra %+v, giữ chỗ %s; muốn served 700 micro và đã đóng", s, h.holdStatus("rr"))
	}
	if n := h.engine.SettleStale(store.Now(), request.StaleAfter); n != 0 || h.countSettlements("rr") != 1 {
		t.Errorf("vòng sau chốt thêm %d lượt, có %d dòng chốt", n, h.countSettlements("rr"))
	}
}

// TestTatPluginChotNotLuotGhiHong: lượt đang chờ chốt lại mà plugin tắt thì phải được chốt
// ngay, vì số liệu chỉ nằm trong bộ nhớ. Khách huỷ trước lúc tắt vẫn là khách huỷ.
func TestTatPluginChotNotLuotGhiHong(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)
	h.admit("huy", true, `{"messages":[]}`)
	h.picked("huy", "claude:oauth:A")
	h.chunk("huy", 0, frameStart(400, 0))
	h.chunk("huy", 1, frameText("một phần"))
	h.chunk("huy", 2, frameDelta(50))
	if _, err := h.db.SQL().Exec(`CREATE TRIGGER ban BEFORE INSERT ON settlements
		BEGIN SELECT RAISE(ABORT, 'database is locked'); END`); err != nil {
		t.Fatal(err)
	}
	h.complete("huy", "canceled", 0, "client đóng kết nối")
	if h.countSettlements("huy") != 0 {
		t.Fatal("tiền đề sai: lần chốt đầu phải hỏng")
	}
	if _, err := h.db.SQL().Exec(`DROP TRIGGER ban`); err != nil {
		t.Fatal(err)
	}
	h.engine.Flush()
	s, có := h.settlement("huy", "served")
	if !có || s.Kind != "interrupted" || s.CostMicro != 900 {
		t.Errorf("tắt plugin chốt ra %+v (có dòng chốt: %v), muốn interrupted 900 micro", s, có)
	}
}

// TestTenComboKemMucVanGiuCho: combo gọi kèm mức suy luận phải giữ chỗ như combo ấy, nếu
// không ví cạn vẫn qua cổng.
func TestTenComboKemMucVanGiuCho(t *testing.T) {
	h := newHarness(t)
	h.engine.Combos = comboGiả{"bo-ba": {testModel}}
	if _, err := h.db.SQL().Exec(`UPDATE keys SET overflow_to_wallet = 1`); err != nil {
		t.Fatal(err)
	}
	for i, tên := range []string{"bo-ba", "bo-ba(high)"} {
		adm := h.engine.AdmitDirect(request.InterceptPayload{
			RequestID: "cb" + strconv.Itoa(i), SourceFormat: "openai", Model: tên, RequestedModel: tên,
			Headers: http.Header{"Authorization": {"Bearer " + h.plaintext}}, Body: []byte(`{"messages":[]}`),
			Metadata: map[string]any{"request_path": "/v1/chat/completions"},
		})
		if adm.Admitted {
			t.Errorf("%s: ví 0 đồng mà vẫn qua cổng nhận", tên)
		}
	}
}

// TestTenModelNhieuDangBiTuChoiNgay: tên dựng để nhân ra hàng nghìn dạng không được tới
// phép tra giá, và không để lại gì trong bảng tên chưa có giá.
func TestTenModelNhieuDangBiTuChoiNgay(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)
	tên := strings.Repeat("a/", 60) + strings.Repeat("()", 40)
	adm := h.engine.AdmitDirect(request.InterceptPayload{
		RequestID: "roi", SourceFormat: "openai", Model: tên, RequestedModel: tên,
		Headers: http.Header{"Authorization": {"Bearer " + h.plaintext}}, Body: []byte(`{"input":"a"}`),
		Metadata: map[string]any{"request_path": "/v1/embeddings"},
	})
	if adm.Admitted || adm.Refusal == nil || adm.Refusal.HTTPStatus != http.StatusBadRequest {
		t.Fatalf("tên %d ký tự: %+v", len(tên), adm)
	}
	var n int
	if err := h.db.SQL().QueryRow(`SELECT COUNT(*) FROM unpriced_models`).Scan(&n); err != nil || n != 0 {
		t.Errorf("ghi %d tên vào bảng chưa có giá (%v)", n, err)
	}
}

type comboGiả map[string][]string

func (c comboGiả) Targets(model string) []string { return c[model] }
