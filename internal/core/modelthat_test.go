package core

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// Model thật của dòng chốt: tên phía máy chủ của lượt gọi đã phục vụ, ghép theo
// mã request gốc. Combo không còn miễn phí, tên gửi nhà cung cấp không được
// đem tra giá, và tổng chiều vào của bản ghi phân xử khi khung khai thiếu.

// comboCố là bảng combo dựng sẵn cho phép kiểm, cùng hợp đồng với nguồn đọc
// config.yaml của máy chủ.
type comboCố map[string][]string

func (c comboCố) Targets(model string) []string { return c[model] }

func (comboCố) Owns(string) bool { return false }

// Hai giá biết trước. testModel là 1 micro mỗi token vào, 10 mỗi token ra.
const (
	modelĐích = "gpt-dich"
	comboTên  = "bao-an"
)

func (h *harness) giá(model string, vao, ra float64) {
	h.t.Helper()
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
			cache_read_per_mtok, cache_write_per_mtok, per_call_credit, hold_multiplier,
			origin, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, NULL, NULL, 'admin', ?)`,
		model, vao, ra, ra, vao/10, vao*1.25, store.Now()); err != nil {
		h.t.Fatalf("đặt giá %s: %v", model, err)
	}
}

func (h *harness) admitModel(requestID, model string) []byte {
	h.t.Helper()
	payload := mustJSON(h.t, map[string]any{
		"RequestID": requestID, "TraceID": "trace-" + requestID,
		"SourceFormat": "claude", "Model": model, "RequestedModel": model, "Stream": true,
		"Body": []byte(`{"messages":[]}`),
		"Metadata": map[string]any{
			"mkp.key_id": h.keyID, "mkp.user_id": h.userID, "request_path": "/v1/messages",
		},
	})
	raw, err := h.engine.Admit(payload)
	if err != nil {
		h.t.Fatalf("cổng vào: %v", err)
	}
	return raw
}

// mốcGọi cấp mốc gọi riêng cho mỗi bản ghi: khoá chống phát lại của bảng lượt
// gọi là (key, credential, mốc gọi), nên hai bản ghi cùng mili giây là một.
var mốcGọi atomic.Int64

// bảnGhi là một lượt gọi máy chủ báo, kèm mã request gốc khi traceOf khác rỗng.
type bảnGhi struct {
	traceOf, model, alias string
	vao, đệm, ra          int64
}

func (h *harness) gửi(b bảnGhi) {
	h.t.Helper()
	// Mốc gọi quanh BÂY GIỜ: bản ghi không có mã gốc chỉ ghép được về request
	// đang mở trong cửa sổ thời gian của nó.
	at := time.Now().Add(time.Duration(mốcGọi.Add(1)) * time.Millisecond)
	rec := map[string]any{
		"Provider": "claude", "Model": b.model, "Alias": b.alias, "APIKey": h.keyID,
		"AuthID": "claude:oauth:B", "ExecutorType": "ClaudeExecutor",
		"RequestedAt": at.UTC().Format(time.RFC3339Nano), "Latency": int64(900_000_000),
		"ResponseModel": b.model,
		"Detail": map[string]any{
			"InputTokens": b.vao, "CacheReadTokens": b.đệm, "OutputTokens": b.ra,
			"TotalTokens": b.vao + b.đệm + b.ra,
		},
	}
	if b.traceOf != "" {
		rec["TraceID"] = "trace-" + b.traceOf
	}
	if _, err := h.engine.Usage(mustJSON(h.t, rec)); err != nil {
		h.t.Fatalf("bản ghi mức dùng: %v", err)
	}
}

// phụcVụ chạy các khung của một lượt: 1.000 token vào, cacheRead token đệm,
// 200 token ra.
func (h *harness) phụcVụ(requestID string, cacheRead int64) {
	h.t.Helper()
	h.chunk(requestID, 0, frameStart(1000, cacheRead))
	h.chunk(requestID, 1, frameText("chào bạn"))
	h.chunk(requestID, 2, frameDelta(200))
	h.chunk(requestID, 3, frameStop)
}

type dòngModel struct {
	requested, resolved, settled, note string
	uncached, cost                     int64
}

func (h *harness) dòngModel(requestID string) (dòngModel, bool) {
	h.t.Helper()
	var d dòngModel
	err := h.db.SQL().QueryRow(`
		SELECT r.model_requested, r.model_resolved, s.model, s.token_note,
		       s.uncached_input, s.cost_micro
		  FROM requests r JOIN settlements s ON s.request_id = r.request_id
		 WHERE r.request_id = ? AND s.attempt_key = 'served'`, requestID).
		Scan(&d.requested, &d.resolved, &d.settled, &d.note, &d.uncached, &d.cost)
	return d, err == nil
}

func (h *harness) chờDòng(requestID string, trong time.Duration) (dòngModel, bool) {
	h.t.Helper()
	hạn := time.Now().Add(trong)
	for {
		if d, ok := h.dòngModel(requestID); ok {
			return d, true
		}
		if time.Now().After(hạn) {
			return dòngModel{}, false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// harnessCombo dựng harness có combo bao-an trỏ testModel TRƯỚC, gpt-dich SAU.
// Thứ tự ấy là cả điểm của phép kiểm: đích dùng để giữ chỗ là đích đầu, nên chỉ
// khi dòng chốt thật sự đọc bản ghi thì tiền mới theo gpt-dich.
func harnessCombo(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	h.giá(modelĐích, 2_000_000, 20_000_000)
	h.engine.Combos = comboCố{comboTên: {testModel, modelĐích}}
	h.attachCredit(10_000_000_000)
	return h
}

// TestComboChotTheoDichDaPhucVu: người gọi dùng combo, máy chủ phục vụ bằng
// đích thứ hai. Tiền và tên trên log theo đích ấy, tên đã gọi giữ nguyên.
func TestComboChotTheoDichDaPhucVu(t *testing.T) {
	h := harnessCombo(t)
	h.admitModel("m1", comboTên)
	h.picked("m1", "claude:oauth:B")
	h.gửi(bảnGhi{traceOf: "m1", model: "cx/" + modelĐích, alias: modelĐích, vao: 1000, ra: 200})
	h.phụcVụ("m1", 0)

	d, ok := h.dòngModel("m1")
	if !ok {
		t.Fatal("không có dòng chốt")
	}
	if d.settled != modelĐích || d.resolved != modelĐích || d.requested != comboTên {
		t.Fatalf("model chốt %q, log %q, đã gọi %q; muốn %q, %q, %q",
			d.settled, d.resolved, d.requested, modelĐích, modelĐích, comboTên)
	}
	// 1.000 vào nhân 2 cộng 200 ra nhân 20.
	if d.cost != 6000 {
		t.Fatalf("thu %d micro, muốn 6000 theo giá %s", d.cost, modelĐích)
	}
}

// TestChoBanGhiRoiMoiChot: khung cuối tới TRƯỚC bản ghi. Không được chốt ngay
// theo tên combo; chốt khi bản ghi tới, theo đích đã phục vụ.
func TestChoBanGhiRoiMoiChot(t *testing.T) {
	h := harnessCombo(t)
	h.engine.HostWait = 2 * time.Second
	// Chạy TRƯỚC lúc đóng cơ sở dữ liệu: t.Cleanup gọi ngược thứ tự đăng ký.
	t.Cleanup(h.engine.Flush)
	h.admitModel("m2", comboTên)
	h.picked("m2", "claude:oauth:B")
	h.phụcVụ("m2", 0)

	if n := h.countSettlements("m2"); n != 0 {
		t.Fatalf("đã có %d dòng chốt trước khi bản ghi của máy chủ tới", n)
	}
	h.gửi(bảnGhi{traceOf: "m2", model: "cx/" + modelĐích, alias: modelĐích, vao: 1000, ra: 200})

	d, ok := h.chờDòng("m2", time.Second)
	if !ok {
		t.Fatal("bản ghi đã tới mà request vẫn chưa chốt")
	}
	if d.settled != modelĐích || d.cost != 6000 {
		t.Fatalf("chốt %q với %d micro, muốn %q với 6000", d.settled, d.cost, modelĐích)
	}
}

// TestHetGioThiChotTheoDichGiuCho: bản ghi không bao giờ tới. Lượt vẫn chốt sau
// HostWait, theo đích dùng để giữ chỗ, và nói rõ ra.
func TestHetGioThiChotTheoDichGiuCho(t *testing.T) {
	h := harnessCombo(t)
	h.engine.HostWait = 100 * time.Millisecond
	// Chạy TRƯỚC lúc đóng cơ sở dữ liệu: t.Cleanup gọi ngược thứ tự đăng ký.
	t.Cleanup(h.engine.Flush)
	h.admitModel("m3", comboTên)
	h.picked("m3", "claude:oauth:B")
	h.phụcVụ("m3", 0)

	d, ok := h.chờDòng("m3", time.Second)
	if !ok {
		t.Fatal("hết giờ chờ mà request vẫn chưa chốt")
	}
	if d.settled != comboTên || d.cost != 3000 {
		t.Fatalf("chốt %q với %d micro, muốn %q với 3000 theo đích đầu", d.settled, d.cost, comboTên)
	}
	if !strings.Contains(d.note, request.NoteComboNoHost) {
		t.Fatalf("ghi chú %q không nói vì sao tính theo đích giữ chỗ", d.note)
	}
}

// TestComboGiuChoTheoDich: combo không có giá của riêng nó nhưng không được đi
// qua cổng nhận mà không giữ chỗ.
func TestComboGiuChoTheoDich(t *testing.T) {
	h := newHarness(t)
	h.engine.Combos = comboCố{comboTên: {testModel}}
	h.topUp(10_000_000)
	h.allowOverflow()
	h.admitModel("m4", comboTên)
	if held := h.heldWallet("m4"); held <= 0 {
		t.Fatalf("combo giữ %d micro, muốn giữ như đích của nó", held)
	}
}

// TestTenGuiNhaCungCapKhongDemTraGia: tên gửi nhà cung cấp có giá riêng, khác
// tên phía máy chủ. Giá phải theo tên phía máy chủ.
func TestTenGuiNhaCungCapKhongDemTraGia(t *testing.T) {
	h := newHarness(t)
	h.giá("jev-"+testModel, 42_000, 0)
	h.attachCredit(10_000_000_000)
	h.admit("m5", true, `{"messages":[]}`)
	h.picked("m5", "claude:oauth:B")
	h.gửi(bảnGhi{traceOf: "m5", model: "jev-" + testModel, alias: testModel, vao: 1000, ra: 200})
	h.phụcVụ("m5", 0)

	d, ok := h.dòngModel("m5")
	if !ok || d.settled != testModel || d.cost != 3000 {
		t.Fatalf("dòng %+v (%v), muốn chốt %q với 3000 micro", d, ok, testModel)
	}
}

// TestTongVaoCuaBanGhiLonHonKhungThiLay: khung khai 1.000 vào và 800 đệm, bản
// ghi của máy chủ khai 1.500 vào và 800 đệm. Phần chênh 500 là vào không đệm.
func TestTongVaoCuaBanGhiLonHonKhungThiLay(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000_000)
	h.admit("m6", true, `{"messages":[]}`)
	h.picked("m6", "claude:oauth:B")
	h.gửi(bảnGhi{traceOf: "m6", model: testModel, alias: testModel, vao: 1500, đệm: 800, ra: 200})
	h.phụcVụ("m6", 800)

	d, ok := h.dòngModel("m6")
	if !ok || d.uncached != 1500 {
		t.Fatalf("dòng %+v (%v), muốn 1500 token vào không đệm", d, ok)
	}
	if !strings.Contains(d.note, tokens.NoteHostInput) {
		t.Fatalf("ghi chú %q không nói tổng vào lấy theo bản ghi", d.note)
	}
}

// TestBanGhiKhaiThapHonThiGiuKhung: phân xử chỉ theo chiều thêm.
func TestBanGhiKhaiThapHonThiGiuKhung(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000_000)
	h.admit("m7", true, `{"messages":[]}`)
	h.picked("m7", "claude:oauth:B")
	h.gửi(bảnGhi{traceOf: "m7", model: testModel, alias: testModel, vao: 400, ra: 200})
	h.phụcVụ("m7", 0)

	d, ok := h.dòngModel("m7")
	if !ok || d.uncached != 1000 || strings.Contains(d.note, tokens.NoteHostInput) {
		t.Fatalf("dòng %+v (%v), muốn giữ 1000 token vào của khung", d, ok)
	}
}

// TestGhepBangDoanThiKhongPhanXu: bản ghi không có mã gốc, ghép bằng credential.
// Đường ấy từng ghép chéo request song song, nên tổng của nó không được dùng.
func TestGhepBangDoanThiKhongPhanXu(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000_000)
	h.admit("m8", true, `{"messages":[]}`)
	h.picked("m8", "claude:oauth:B")
	h.gửi(bảnGhi{model: testModel, alias: testModel, vao: 1500, đệm: 800, ra: 200})
	h.phụcVụ("m8", 800)

	var cách string
	if err := h.db.SQL().QueryRow(
		`SELECT match_method FROM attempts WHERE request_id = 'm8'`).Scan(&cách); err != nil {
		t.Fatalf("lượt gọi không ghép về m8: %v", err)
	}
	d, ok := h.dòngModel("m8")
	if !ok || d.uncached != 1000 {
		t.Fatalf("dòng %+v (%v) ghép bằng %q, muốn giữ 1000 token vào của khung", d, ok, cách)
	}
}

// TestFlushChotLuotDangCho: tắt plugin giữa lúc chờ. Lượt đang chờ phải chốt
// ngay, không đợi hết HostWait.
func TestFlushChotLuotDangCho(t *testing.T) {
	h := harnessCombo(t)
	h.engine.HostWait = time.Minute
	// Chạy TRƯỚC lúc đóng cơ sở dữ liệu: t.Cleanup gọi ngược thứ tự đăng ký.
	t.Cleanup(h.engine.Flush)
	h.admitModel("m9", comboTên)
	h.picked("m9", "claude:oauth:B")
	h.phụcVụ("m9", 0)

	batDau := time.Now()
	h.engine.Flush()
	if trôi := time.Since(batDau); trôi > 2*time.Second {
		t.Fatalf("Flush mất %s, lượt đang chờ không được đánh thức", trôi)
	}
	if _, ok := h.dòngModel("m9"); !ok {
		t.Fatal("tắt plugin xong mà lượt đang chờ vẫn chưa chốt")
	}
}

// TestLuotTieuThuTinhTheoTenPhiaMayChu: dòng thu chiều vào của lượt không có
// chữ cũng tra giá theo tên phía máy chủ. Tên gửi nhà cung cấp ở đây chưa có
// giá, nên tra theo nó là không thu được gì.
func TestLuotTieuThuTinhTheoTenPhiaMayChu(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)
	h.admit("m10", true, `{"messages":[]}`)
	h.picked("m10", "claude:oauth:B")
	h.gửi(bảnGhi{traceOf: "m10", model: "ten-rieng-cua-nha-cung-cap", alias: testModel, vao: 5000, ra: 0})
	h.complete("m10", "failed", 500, "đứt trước khi có chữ")

	d, ok := h.dòngTiêuThụ("m10")
	if !ok || d.cost != 5000 {
		t.Fatalf("dòng thu %+v (%v), muốn 5000 micro theo giá %s", d, ok, testModel)
	}
}

// TestDichChuaCoGiaThiGiuGiaLucNhan: combo phục vụ bằng một đích chưa có giá.
// Tên thật vẫn hiện, tiền tính theo đơn giá lúc nhận, không phải 0 đồng.
func TestDichChuaCoGiaThiGiuGiaLucNhan(t *testing.T) {
	h := harnessCombo(t)
	h.admitModel("m11", comboTên)
	h.picked("m11", "claude:oauth:B")
	h.gửi(bảnGhi{traceOf: "m11", model: "dich-chua-co-gia", alias: "dich-chua-co-gia", vao: 1000, ra: 200})
	h.phụcVụ("m11", 0)

	d, ok := h.dòngModel("m11")
	if !ok || d.settled != "dich-chua-co-gia" || d.cost != 3000 {
		t.Fatalf("dòng %+v (%v), muốn tên thật với 3000 micro theo đích giữ chỗ", d, ok)
	}
	if !strings.Contains(d.note, request.NoteRealUnpriced) {
		t.Fatalf("ghi chú %q không nói model đã phục vụ chưa có giá", d.note)
	}
}
