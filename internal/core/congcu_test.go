package core

import (
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Công cụ tạo ảnh của Codex: máy chủ gửi hai bản ghi trùng key, credential và mốc
// gọi, chỉ khác tên model. Ảnh có dòng chốt riêng theo giá model ảnh, và request
// vẫn là một request, một lượt gọi, một model đã phục vụ.

const (
	modelẢnh = "gpt-image-thu"
	credẢnh  = "codex:oauth:A"
)

// lượtẢnh giữ những gì hai bản ghi của một lượt dùng chung.
type lượtẢnh struct {
	h      *harness
	id, at string
}

func (h *harness) mởLượtẢnh(id string) lượtẢnh {
	h.t.Helper()
	h.admitĐịnhDạng(id, "openai-response", `{"messages":[]}`)
	h.picked(id, credẢnh)
	at := time.Now().Add(time.Duration(mốcGọi.Add(1)) * time.Millisecond)
	return lượtẢnh{h: h, id: id, at: at.UTC().Format(time.RFC3339Nano)}
}

func (l lượtẢnh) gửi(model string, m mứcDùng) {
	l.h.t.Helper()
	l.h.bảnGhiThô(map[string]any{
		"Provider": "codex", "Model": model, "Alias": testModel, "APIKey": l.h.keyID,
		"AuthID": credẢnh, "TraceID": "trace-" + l.id, "RequestedAt": l.at,
		"Latency": int64(900_000_000), "Detail": m.detail(),
	})
}

// chữ là bản ghi của model chữ: 1.000 vào, 50 ra, tức 1.500 micro.
func (l lượtẢnh) chữ() {
	l.h.t.Helper()
	l.gửi(testModel, mứcDùng{vào: 1000, ra: 50, tổng: 1050})
}

// ảnh là bản ghi của công cụ: 100 vào nhân 5, 6.000 ra nhân 40, tức 240.500 micro.
func (l lượtẢnh) ảnh() {
	l.h.t.Helper()
	l.gửi(modelẢnh, mứcDùng{vào: 100, ra: 6000, tổng: 6100})
}

func (l lượtẢnh) xong() {
	l.h.t.Helper()
	l.h.khung(l.id, "openai-response", usageResp(`{"input_tokens":1000,"output_tokens":50,"total_tokens":1050}`)...)
}

func harnessẢnh(t *testing.T) (*harness, góiGhim) {
	t.Helper()
	h := newHarness(t)
	h.giá(modelẢnh, 5_000_000, 40_000_000)
	h.gieoCredential(credẢnh, "codex")
	tiền, token, lượt := int64(10_000_000), int64(10_000_000), int64(100)
	g := h.gắnGóiGhim("anh", 10, nil, nil,
		plans.Line{Dimension: plans.DimensionCredit, TotalAmount: &tiền},
		plans.Line{Dimension: plans.DimensionToken, TotalAmount: &token},
		plans.Line{Dimension: plans.DimensionRequest, TotalAmount: &lượt})
	return h, g
}

// TestAnhTaoTrongLuotCoDongChotRieng chạy mọi thứ tự tới của hai bản ghi quanh lúc
// chốt. Kết quả phải như nhau.
func TestAnhTaoTrongLuotCoDongChotRieng(t *testing.T) {
	for tên, chạy := range map[string]func(l lượtẢnh){
		"cả hai trước lúc chốt":            func(l lượtẢnh) { l.chữ(); l.ảnh(); l.xong() },
		"ảnh tới trước":                    func(l lượtẢnh) { l.ảnh(); l.chữ(); l.xong() },
		"ảnh tới sau lúc chốt":             func(l lượtẢnh) { l.chữ(); l.xong(); l.ảnh() },
		"cả hai sau lúc chốt":              func(l lượtẢnh) { l.xong(); l.chữ(); l.ảnh() },
		"cả hai sau lúc chốt, ảnh trước":   func(l lượtẢnh) { l.xong(); l.ảnh(); l.chữ() },
		"ảnh trước, chốt, rồi tới bản chữ": func(l lượtẢnh) { l.ảnh(); l.xong(); l.chữ() },
		"máy chủ phát lại cả hai": func(l lượtẢnh) {
			l.chữ()
			l.ảnh()
			l.xong()
			l.ảnh()
			l.chữ()
			l.ảnh()
		},
	} {
		t.Run(tên, func(t *testing.T) {
			h, g := harnessẢnh(t)
			l := h.mởLượtẢnh("a1")
			chạy(l)

			if n := h.countSettlements("a1"); n != 2 {
				t.Fatalf("có %d dòng chốt, muốn 2: lượt trả lời và tấm ảnh", n)
			}
			chính, _ := h.settlement("a1", money.AttemptKeyServed)
			ảnh := h.settlementByKind("a1", money.KindTool)
			if chính.CostMicro != 1500 || ảnh.CostMicro != 240_500 || ảnh.ChargedQuota != 240_500 || ảnh.Output != 6000 {
				t.Fatalf("lượt trả lời %+v\ntấm ảnh %+v\nmuốn 1500 và 240500 micro", chính, ảnh)
			}
			// Cả hai dòng về cùng gói, mỗi dòng gói theo đơn vị của nó, và vẫn một lượt.
			for đơnVị, muốn := range map[string]int64{
				plans.DimensionCredit: 242_000, plans.DimensionToken: 7150, plans.DimensionRequest: 1,
			} {
				if có := h.usedByDimension(đơnVị); có != muốn {
					t.Errorf("gói %s đã dùng %d, muốn %d", đơnVị, có, muốn)
				}
			}
			var nhóm string
			if err := h.db.SQL().QueryRow(`SELECT group_id FROM settlements WHERE kind = 'tool'`).Scan(&nhóm); err != nil || nhóm != g.GroupID {
				t.Errorf("dòng ảnh vào nhóm %q (%v), muốn %q", nhóm, err, g.GroupID)
			}

			// Request vẫn có đúng một lượt gọi, của model chữ.
			var (
				lượt        int
				model       string
				output      int64
				resolved, k string
			)
			if err := h.db.SQL().QueryRow(`
				SELECT (SELECT COUNT(*) FROM attempts WHERE request_id = 'a1'), a.model, a.output,
				       r.model_resolved, r.outcome
				  FROM attempts a JOIN requests r ON r.request_id = a.request_id
				 WHERE a.request_id = 'a1'`).Scan(&lượt, &model, &output, &resolved, &k); err != nil {
				t.Fatal(err)
			}
			if lượt != 1 || model != testModel || output != 50 || resolved != testModel || k != "ok" {
				t.Errorf("%d lượt, model %q, %d token ra, model đã phục vụ %q, kết quả %q", lượt, model, output, resolved, k)
			}
			id, duyNhất, ok, err := request.ServedAttemptID(h.db, "a1")
			if err != nil || !ok || !duyNhất {
				t.Errorf("lượt đã phục vụ %d, duy nhất %v, có %v (%v)", id, duyNhất, ok, err)
			}
			// Màn hình log gắn tiền ảnh vào chính lượt gọi đã chạy công cụ.
			at, err := request.Attribute(h.db, "a1")
			if err != nil || len(at.Lines) != 2 {
				t.Fatalf("gắn dòng chốt về lượt gọi: %+v (%v)", at, err)
			}
			for khoá, lượtID := range at.Lines {
				if lượtID != id {
					t.Errorf("dòng %q gắn vào lượt %d, muốn %d", khoá, lượtID, id)
				}
			}
		})
	}
}

// TestAnhChuaCoGiaVanGhiSoVaHienTrongDanhSach: model ảnh chưa có giá thì phục vụ
// miễn phí như mọi model chưa có giá, nhưng số token và tên model phải hiện ra.
func TestAnhChuaCoGiaVanGhiSoVaHienTrongDanhSach(t *testing.T) {
	h, _ := harnessẢnh(t)
	if _, err := h.db.SQL().Exec(`DELETE FROM pricing WHERE model = ?`, modelẢnh); err != nil {
		t.Fatal(err)
	}
	l := h.mởLượtẢnh("a2")
	l.chữ()
	l.ảnh()
	l.xong()
	ảnh := h.settlementByKind("a2", money.KindTool)
	if ảnh.CostMicro != 0 || ảnh.TotalTokens != 6100 || ảnh.Uncovered != 0 {
		t.Fatalf("dòng ảnh %+v, muốn 0 micro và 6100 token", ảnh)
	}
	var rate string
	var n int
	if err := h.db.SQL().QueryRow(`
		SELECT (SELECT rate_json FROM settlements WHERE kind = 'tool'),
		       (SELECT COUNT(*) FROM unpriced_models WHERE model = ?)`, pricing.Canonical(modelẢnh)).
		Scan(&rate, &n); err != nil || n != 1 {
		t.Fatalf("model ảnh có %d dòng trong danh sách chưa có giá (%v), muốn 1", n, err)
	}
}

// TestKhachKhongNhanGiThiAnhChiThuChieuVao: request hoàn nguyên. Cùng luật với dòng
// thu chiều vào: khách không nhận được ảnh nên không trả tiền ảnh.
func TestKhachKhongNhanGiThiAnhChiThuChieuVao(t *testing.T) {
	h, _ := harnessẢnh(t)
	l := h.mởLượtẢnh("a3")
	l.chữ()
	l.ảnh()
	h.complete("a3", "failed", 500, "đứt trước khi có chữ")
	if ảnh := h.settlementByKind("a3", money.KindTool); ảnh.CostMicro != 500 || ảnh.Output != 0 {
		t.Fatalf("dòng ảnh %+v, muốn 500 micro cho 100 token vào", ảnh)
	}
}

// TestAnhConThieuDongChotDuocChotNot: tiến trình dừng sau khi dòng chính đã ghi mà
// dòng của ảnh chưa. Tiến trình mới chốt nốt, đúng một lần; request bị cắt vì tiến
// trình dừng thì không thu gì.
func TestAnhConThieuDongChotDuocChotNot(t *testing.T) {
	h, _ := harnessẢnh(t)
	if _, err := h.db.SQL().Exec(`CREATE TRIGGER ban BEFORE INSERT ON settlements WHEN NEW.kind = 'tool'
		BEGIN SELECT RAISE(ABORT, 'database is locked'); END`); err != nil {
		t.Fatal(err)
	}
	l := h.mởLượtẢnh("a4")
	l.chữ()
	l.ảnh()
	l.xong()
	cắt := h.mởLượtẢnh("a5")
	cắt.chữ()
	cắt.ảnh()
	if h.countSettlements("a4") != 1 {
		t.Fatal("tiền đề sai: chỉ dòng chính được ghi")
	}
	if _, err := h.db.SQL().Exec(`DROP TRIGGER ban`); err != nil {
		t.Fatal(err)
	}

	h.engine = &request.Engine{DB: h.db, Ledger: h.engine.Ledger, Gate: h.engine.Gate,
		Served: h.engine.Served, Settings: h.engine.Settings}
	if _, err := h.engine.CloseOrphans(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		h.engine.SettleStale(store.Now(), request.StaleAfter)
	}
	if ảnh := h.settlementByKind("a4", money.KindTool); ảnh.CostMicro != 240_500 || h.countSettlements("a4") != 2 {
		t.Errorf("dòng ảnh %+v, %d dòng chốt; muốn 240500 micro và 2 dòng", ảnh, h.countSettlements("a4"))
	}
	if n, tiền := h.countSettlements("a5"), h.viewCost("a5"); n != 1 || tiền != 0 {
		t.Errorf("request bị cắt có %d dòng chốt, %d micro; muốn chỉ dòng hoàn nguyên", n, tiền)
	}
}

// TestHaiRequestTrungMocGoiKhongThanhCongCu: hai request song song của một key mở
// trong cùng mili giây trên cùng credential. Bản ghi thứ hai là của request KHÁC,
// không được tính thành công cụ của request đầu.
func TestHaiRequestTrungMocGoiKhongThanhCongCu(t *testing.T) {
	h, _ := harnessẢnh(t)
	một := h.mởLượtẢnh("a6")
	hai := h.mởLượtẢnh("a7")
	hai.at = một.at
	một.chữ()
	hai.ảnh()
	một.xong()
	hai.xong()
	if x, y := h.countSettlements("a6"), h.countSettlements("a7"); x != 1 || y != 1 {
		t.Fatalf("%d và %d dòng chốt, muốn mỗi request một dòng", x, y)
	}
}

// TestDuongAnhKhongThuHaiLan: các đường /v1/images trả thân khai đúng mức dùng của
// công cụ ảnh, nên dòng chính đã thu nó.
func TestDuongAnhKhongThuHaiLan(t *testing.T) {
	h, _ := harnessẢnh(t)
	h.admitĐịnhDạng("a8", "openai-image", `{"prompt":"con mèo"}`)
	h.picked("a8", credẢnh)
	l := lượtẢnh{h: h, id: "a8", at: time.Now().UTC().Format(time.RFC3339Nano)}
	l.chữ()
	l.ảnh()
	h.body("a8", 200, `{"data":[{"b64_json":"aWJN"}],"usage":{"input_tokens":100,"output_tokens":6000,"total_tokens":6100}}`)
	if n := h.countSettlements("a8"); n != 1 {
		t.Fatalf("có %d dòng chốt, muốn 1", n)
	}
}

// TestTranNguonTinhCaCongCu: trần trên nguồn cộng cả phần của công cụ.
func TestTranNguonTinhCaCongCu(t *testing.T) {
	h, _ := harnessẢnh(t)
	l := h.mởLượtẢnh("a9")
	l.chữ()
	l.ảnh()
	l.xong()
	dùng, err := plans.SourceCapUsed(h.db, plans.SourceCap{Ref: "codex", Dimension: plans.DimensionToken, WindowHours: 1}, store.Now())
	if err != nil || dùng != 7150 {
		t.Fatalf("trần nguồn đếm %d token (%v), muốn 7150", dùng, err)
	}
}
