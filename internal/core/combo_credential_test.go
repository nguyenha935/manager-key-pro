package core

import (
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
)

// Combo của model-router: máy chủ báo credential của request gốc trước khi có
// credential nào, rồi plugin chạy lại request cho model đích dưới một mã request
// mới. Đo ngày 2026-09-25: 6 trên 6 request combo không có credential, và dòng
// chốt tính hệ số 1 thay vì 7,5 của relaygate.

const (
	credRelay     = "openai-compatibility:relaygate:e8e8e8e8e8e8"
	providerRelay = "openai-compatible-relaygate"
)

// frameCuốiDịch là khung usage cuối của một luồng máy chủ dịch sang định dạng
// Claude: nó khai lại token vào, đúng hình dạng đo được trên log gốc.
const frameCuốiDịch = `event: message_delta
data: {"type":"message_delta","usage":{"input_tokens":1000,"output_tokens":200}}

`

func (h *harness) chuẩnBịRelay() {
	h.t.Helper()
	h.attachCredit(10_000_000_000)
	h.putAuth(credRelay, "sk…1030", providerRelay, "https://api.relaygate.example/v1")
	h.setMult(pricing.ScopeProvider, providerRelay, 7.5)
}

func (h *harness) chạyKhungDịch(requestID string) {
	h.t.Helper()
	h.chunk(requestID, 0, frameStart(1000, 0))
	h.chunk(requestID, 1, frameText("chào Cậu"))
	h.chunk(requestID, 2, frameCuốiDịch)
	h.chunk(requestID, 3, frameStop)
}

// TestComboNhanCredentialTheoMaGoc: hook chọn credential của lượt chạy lại mang
// mã request lạ nhưng cùng mã request gốc.
func TestComboNhanCredentialTheoMaGoc(t *testing.T) {
	h := newHarness(t)
	h.chuẩnBịRelay()
	h.admit("c1", true, `{"messages":[]}`)
	// Lượt của request gốc: chưa có credential nào.
	h.picked("c1", "")
	// Lượt chạy lại cho model đích.
	payload := mustJSON(t, map[string]any{
		"RequestID": "chay-lai-c1", "TraceID": "trace-c1",
		"Metadata": map[string]any{"selected_auth_id": credRelay},
	})
	if _, err := h.engine.Picked(payload); err != nil {
		t.Fatal(err)
	}
	if s := h.authSnapshot("c1"); s.ID != credRelay || s.Provider != providerRelay {
		t.Fatalf("khi đang chạy, hàng request mang credential %+v", s)
	}

	h.chạyKhungDịch("c1")
	if m := h.settledMultiplier("c1"); m != 7.5 {
		t.Fatalf("hệ số %v, muốn 7,5", m)
	}
}

// TestComboLayCredentialCuaLuotDaPhucVu: hook chọn credential không về tới
// request gốc, nhưng bản ghi mức dùng của lượt đã phục vụ mang mã request gốc.
func TestComboLayCredentialCuaLuotDaPhucVu(t *testing.T) {
	h := newHarness(t)
	h.chuẩnBịRelay()
	h.admit("c2", true, `{"messages":[]}`)
	rec := map[string]any{
		"Provider": providerRelay, "Model": testModel, "APIKey": h.keyID,
		"AuthID": credRelay, "ExecutorType": "OpenAICompatExecutor",
		"RequestedAt": time.Now().UTC().Format(time.RFC3339Nano), "Latency": int64(900_000_000),
		"TraceID": "trace-c2",
		"Detail":  map[string]any{"InputTokens": 1000, "OutputTokens": 200, "TotalTokens": 1200},
	}
	if _, err := h.engine.Usage(mustJSON(t, rec)); err != nil {
		t.Fatal(err)
	}

	h.chạyKhungDịch("c2")
	if m := h.settledMultiplier("c2"); m != 7.5 {
		t.Fatalf("hệ số %v, muốn 7,5", m)
	}
	if s := h.authSnapshot("c2"); s.ID != credRelay || s.Provider != providerRelay || s.Label == "" {
		t.Fatalf("hàng request mang credential %+v", s)
	}
	var auth, provider string
	if err := h.db.SQL().QueryRow(`SELECT auth_id, provider FROM settlements
		WHERE request_id = 'c2' AND attempt_key = 'served'`).Scan(&auth, &provider); err != nil {
		t.Fatal(err)
	}
	if auth != credRelay || provider != providerRelay {
		t.Fatalf("dòng chốt mang %q / %q", auth, provider)
	}
}
