package core

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
)

// Bộ kiểm này canh A3: mã plugin từ chối bằng ở cổng chọn credential phải sống
// tới lúc chốt.
//
// Trước đợt này nó chết ngay tại chỗ: refusal đi qua envelope lỗi, máy chủ huỷ
// request, rồi đường chốt suy mã TỪ ĐẦU từ lượt kết thúc của máy chủ. Đo được
// trên bản chạy thật: 0 hàng mang provider_not_allowed hay binding_unavailable
// trong toàn bộ lịch sử, trong khi có 111 hàng upstream_rejected không phân
// biệt được cái nào thật ra là plugin chặn.

// pickWithMeta gọi hook chọn credential kèm khối metadata máy chủ đã vá gửi.
func (h *harness) pickWithMeta(requestID string, providers []string) {
	h.t.Helper()
	meta := map[string]any{}
	if requestID != "" {
		meta[metaPluginRequestID] = requestID
	}
	payload := mustJSON(h.t, map[string]any{
		"Provider": "codex", "Model": testModel,
		"Candidates": []map[string]any{{"ID": "cred-mot", "Provider": "codex"}},
		"Options": map[string]any{
			"Headers":  map[string][]string{"X-Api-Key": {h.plaintext}},
			"Metadata": meta,
		},
	})
	_ = providers
	if _, _, err := h.app.Pick(payload); err != nil {
		h.t.Fatalf("chọn credential: %v", err)
	}
}

// chanNhaCungCap khoá key vào một nhà cung cấp khác, để cổng chọn credential
// chắc chắn từ chối.
func (h *harness) chanNhaCungCap() {
	h.t.Helper()
	if _, err := h.db.SQL().Exec(
		`UPDATE keys SET allowed_providers = ? WHERE id = ?`,
		`["gemini"]`, h.keyID); err != nil {
		h.t.Fatalf("đặt danh sách nhà cung cấp: %v", err)
	}
}

// TestMaTuChoiCuaSchedulerSongToiLucChot là vế chính.
func TestMaTuChoiCuaSchedulerSongToiLucChot(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000_000)
	h.chanNhaCungCap()

	const reqID = "req-tu-choi"
	h.admitByHeader(reqID)
	h.pickWithMeta(reqID, nil)

	// Máy chủ huỷ request rồi báo hỏng, y như nó vẫn làm sau một refusal.
	if _, err := h.engine.Complete(mustJSON(t, map[string]any{
		"RequestID": reqID, "Outcome": "failed", "StatusCode": 403,
		"Error": "plugin refused",
	})); err != nil {
		t.Fatalf("lượt kết thúc: %v", err)
	}

	row := h.requestRow(reqID)
	ketQua, ma := row.Outcome, row.ErrorCode
	if ma != string(outcome.CodeProviderNotAllowed) {
		t.Fatalf("mã = %q, muốn %q: mã của plugin không sống tới lúc chốt",
			ma, outcome.CodeProviderNotAllowed)
	}
	if ketQua != string(outcome.Failed) {
		t.Fatalf("kết quả = %q", ketQua)
	}
}

// TestKhongCoMaRequestNhanVanSong là ĐƯỜNG CHÍNH, không phải đường lùi.
//
// Máy chủ bản nguyên gốc không đưa mã request tới hook chọn credential. Bản
// trước giải bằng một bản vá vào mã nguồn máy chủ; bản này ghép theo key và
// model trong bộ nhớ của chính plugin, nên nhãn sống mà không cần vá gì.
//
// Phép kiểm này trước đây canh điều NGƯỢC LẠI: thiếu mã request thì nhãn mất.
// Đó là hành vi cũ, và nó đúng vào lúc ấy. Nay nó là điều phải KHÔNG xảy ra.
func TestKhongCoMaRequestNhanVanSong(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000_000)
	h.chanNhaCungCap()

	const reqID = "req-khong-ma"
	h.admitByHeader(reqID)
	h.pickWithMeta("", nil)

	if _, err := h.engine.Complete(mustJSON(t, map[string]any{
		"RequestID": reqID, "Outcome": "failed", "StatusCode": 403,
		"Error": "plugin refused",
	})); err != nil {
		t.Fatalf("lượt kết thúc: %v", err)
	}

	ma := h.requestRow(reqID).ErrorCode
	if ma != string(outcome.CodeProviderNotAllowed) {
		t.Fatalf("mã = %q, muốn %q: không có mã request thì phép ghép theo"+
			" key và model phải đỡ, nếu không thì hàng này đổ lỗi cho nhà"+
			" cung cấp về một lần chặn của chính plugin",
			ma, outcome.CodeProviderNotAllowed)
	}
}

// Không có request nào đang chạy của key ấy thì KHÔNG gắn bừa, và đường chốt
// vẫn phải ra một mã chứ không được rỗng.
func TestKhongCoRequestDangChayThiKhongGanBua(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000_000)
	h.chanNhaCungCap()

	// Chọn credential mà KHÔNG mở hàng request nào trước đó.
	h.pickWithMeta("", nil)

	const reqID = "req-mo-sau"
	h.admitByHeader(reqID)
	if _, err := h.engine.Complete(mustJSON(t, map[string]any{
		"RequestID": reqID, "Outcome": "failed", "StatusCode": 403,
		"Error": "upstream hong",
	})); err != nil {
		t.Fatalf("lượt kết thúc: %v", err)
	}

	ma := h.requestRow(reqID).ErrorCode
	if ma == string(outcome.CodeProviderNotAllowed) {
		t.Fatal("dán nhãn từ chối lên một request mở SAU lần từ chối")
	}
	if ma == "" {
		t.Fatal("mất luôn cả mã cũ, tức phép ghép làm hỏng đường chốt")
	}
}

// TestMaLaCuaDungRequest canh chỗ dễ sai nhất: mã request sai thì KHÔNG được
// dán nhãn nhầm sang request khác.
func TestMaLaCuaDungRequest(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000_000)
	h.chanNhaCungCap()

	const reqA, reqB = "req-a", "req-b"
	h.admitByHeader(reqA)
	h.admitByHeader(reqB)
	// Từ chối được ghi cho A.
	h.pickWithMeta(reqA, nil)

	for _, id := range []string{reqA, reqB} {
		if _, err := h.engine.Complete(mustJSON(t, map[string]any{
			"RequestID": id, "Outcome": "failed", "StatusCode": 403,
			"Error": "plugin refused",
		})); err != nil {
			t.Fatalf("lượt kết thúc %s: %v", id, err)
		}
	}

	if ma := h.requestRow(reqA).ErrorCode; ma != string(outcome.CodeProviderNotAllowed) {
		t.Fatalf("A mang mã %q", ma)
	}
	if ma := h.requestRow(reqB).ErrorCode; ma == string(outcome.CodeProviderNotAllowed) {
		t.Fatal("B bị dán nhãn từ chối của A")
	}
}

// TestDaTraChuThiKhongDanNhanTuChoi canh luật xuyên suốt của gói outcome: đã
// trả chữ cho người dùng thì chuyện gì xảy ra sau đó cũng không xoá được việc
// đã phục vụ.
func TestDaTraChuThiKhongDanNhanTuChoi(t *testing.T) {
	v := outcome.Decide(outcome.Input{
		Host:          outcome.HostFailed,
		HTTPStatus:    403,
		PluginRefusal: outcome.CodeProviderNotAllowed,
		RealOutput:    true,
	})
	if v.Code == outcome.CodeProviderNotAllowed {
		t.Fatalf("đã trả chữ mà vẫn dán nhãn từ chối: %+v", v)
	}
	if v.Code != outcome.CodeInterruptedAfterOutput {
		t.Fatalf("mã = %q, muốn %q", v.Code, outcome.CodeInterruptedAfterOutput)
	}
}
