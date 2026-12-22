package core

import (
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
)

// Combo của model-router: máy chủ báo credential của request gốc trước khi có
// credential nào, rồi plugin chạy lại request cho model đích dưới một mã request
// mới. Đo ngày 2026-09-25: 6 trên 6 request combo không có credential, và dòng
// chốt tính hệ số 1 thay vì 7,5 của hermesgate.

const (
	credHermes     = "openai-compatibility:hermesggate:e8e8e8e8e8e8"
	providerHermes = "openai-compatible-hermesggate"
)

// frameCuốiDịch là khung usage cuối của một luồng máy chủ dịch sang định dạng
// Claude: nó khai lại token vào, đúng hình dạng đo được trên log gốc.
const frameCuốiDịch = `event: message_delta
data: {"type":"message_delta","usage":{"input_tokens":1000,"output_tokens":200}}

`

func (h *harness) chuẩnBịHermes() {
	h.t.Helper()
	h.attachCredit(10_000_000_000)
	h.putAuth(credHermes, "sk…1030", providerHermes, "https://api.hermesgate.app/v1")
	h.setMult(pricing.ScopeProvider, providerHermes, 7.5)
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
	h.chuẩnBịHermes()
	h.admit("c1", true, `{"messages":[]}`)
	// Lượt của request gốc: chưa có credential nào.
	h.picked("c1", "")
	// Lượt chạy lại cho model đích.
	payload := mustJSON(t, map[string]any{
		"RequestID": "chay-lai-c1", "TraceID": "trace-c1",
		"Metadata": map[string]any{"selected_auth_id": credHermes},
	})
	if _, err := h.engine.Picked(payload); err != nil {
		t.Fatal(err)
	}
	if s := h.authSnapshot("c1"); s.ID != credHermes || s.Provider != providerHermes {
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
	h.chuẩnBịHermes()
	h.admit("c2", true, `{"messages":[]}`)
	rec := map[string]any{
		"Provider": providerHermes, "Model": testModel, "APIKey": h.keyID,
		"AuthID": credHermes, "ExecutorType": "OpenAICompatExecutor",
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
	if s := h.authSnapshot("c2"); s.ID != credHermes || s.Provider != providerHermes || s.Label == "" {
		t.Fatalf("hàng request mang credential %+v", s)
	}
	var auth, provider string
	if err := h.db.SQL().QueryRow(`SELECT auth_id, provider FROM settlements
		WHERE request_id = 'c2' AND attempt_key = 'served'`).Scan(&auth, &provider); err != nil {
		t.Fatal(err)
	}
	if auth != credHermes || provider != providerHermes {
		t.Fatalf("dòng chốt mang %q / %q", auth, provider)
	}
}
