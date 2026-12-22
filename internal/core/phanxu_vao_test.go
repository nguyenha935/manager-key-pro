package core

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// Bản ghi máy chủ phân xử chiều vào khi khung phản hồi đã dịch mất phần chia đệm.
//
// Mọi hàng của TestBanGhiPhanXuChieuVao chép từ phép đo trên CPA 8.1.2 thật với
// nguồn giả ngày 2026-12-22: nguồn Claude khai 5.000 vào, 20.000 đọc đệm, 90.000
// ghi đệm; nguồn OpenAI và Codex khai 100.000 vào trong đó 90.000 ghi đệm; đều
// 100 token ra.

// admitĐịnhDạng nhận một request của trình khách nói định dạng format.
func (h *harness) admitĐịnhDạng(requestID, format, body string) {
	h.t.Helper()
	if _, err := h.engine.Admit(mustJSON(h.t, map[string]any{
		"RequestID": requestID, "TraceID": "trace-" + requestID, "SourceFormat": format,
		"Model": testModel, "RequestedModel": testModel, "Stream": true, "Body": []byte(body),
		"Metadata": map[string]any{"mkp.key_id": h.keyID, "mkp.user_id": h.userID,
			"request_path": "/v1/chat/completions"},
	})); err != nil {
		h.t.Fatalf("cổng vào: %v", err)
	}
}

// khung gửi lần lượt các khung của một luồng ở định dạng format.
func (h *harness) khung(requestID, format string, frames ...string) {
	h.t.Helper()
	for i, f := range frames {
		if _, err := h.engine.Chunk(mustJSON(h.t, map[string]any{
			"RequestID": requestID, "ChunkIndex": i, "Body": []byte(f), "SourceFormat": format,
		})); err != nil {
			h.t.Fatalf("khung luồng: %v", err)
		}
	}
}

// mứcDùng là số liệu của một bản ghi máy chủ, đúng tên trường nó gửi.
//
// Lượt Claude chỉ ghi đệm thì máy chủ chép phần ghi sang CachedTokens; đệmChép dựng đúng
// bản ghi ấy.
type mứcDùng struct {
	vào, đọc, ghi, ra, suyLuận, tổng int64
	đệmChép                          bool
}

// ghiLượt gửi một bản ghi thành công mang mã request gốc của requestID.
func (h *harness) ghiLượt(requestID, provider, authID string, m mứcDùng) {
	h.t.Helper()
	at := time.Now().Add(time.Duration(mốcGọi.Add(1)) * time.Millisecond)
	h.bảnGhiThô(map[string]any{
		"Provider": provider, "Model": testModel, "Alias": testModel, "APIKey": h.keyID,
		"AuthID": authID, "TraceID": "trace-" + requestID, "Latency": int64(900_000_000),
		"RequestedAt": at.UTC().Format(time.RFC3339Nano), "Detail": m.detail(),
	})
}

func (m mứcDùng) detail() map[string]any {
	cached := m.đọc
	if m.đệmChép {
		cached = m.ghi
	}
	return map[string]any{
		"InputTokens": m.vào, "CachedTokens": cached, "CacheReadTokens": m.đọc,
		"CacheCreationTokens": m.ghi, "OutputTokens": m.ra, "ReasoningTokens": m.suyLuận,
		"TotalTokens": m.tổng,
	}
}

func (h *harness) bảnGhiThô(rec map[string]any) {
	h.t.Helper()
	if _, err := h.engine.Usage(mustJSON(h.t, rec)); err != nil {
		h.t.Fatalf("bản ghi mức dùng: %v", err)
	}
}

type dòngVào struct {
	vào, đọc, ghi, ra, tổng, tiền int64
	nguồn, chấtLượng, ghiChú      string
}

func (h *harness) dòngVào(requestID string) dòngVào {
	h.t.Helper()
	var d dòngVào
	if err := h.db.SQL().QueryRow(`
		SELECT uncached_input, cache_read, cache_write, output + reasoning, total_tokens, cost_micro,
		       token_source, token_quality, token_note
		  FROM settlements WHERE request_id = ? AND attempt_key = 'served'`, requestID).
		Scan(&d.vào, &d.đọc, &d.ghi, &d.ra, &d.tổng, &d.tiền, &d.nguồn, &d.chấtLượng, &d.ghiChú); err != nil {
		h.t.Fatalf("đọc dòng chốt %s: %v", requestID, err)
	}
	return d
}

const (
	chữOpenAI = `data: {"choices":[{"delta":{"content":"xin chào"},"finish_reason":null}]}`
	hếtOpenAI = `data: [DONE]`
	chữResp   = `data: {"type":"response.output_text.delta","delta":"xin chào"}`
	chữGemini = `data: {"candidates":[{"content":{"parts":[{"text":"xin chào"}]}}]}`
	stopRỗng  = `data: {"candidates":[{"content":{"parts":[]},"finishReason":"STOP"}]}`
)

func usageOpenAI(usage string) []string {
	return []string{chữOpenAI, `data: {"choices":[],"usage":` + usage + `}`, hếtOpenAI}
}

func usageResp(usage string) []string {
	return []string{chữResp, `data: {"type":"response.completed","response":{"usage":` + usage + `}}`}
}

func usageClaude(usage string) []string {
	return []string{
		`data: {"type":"message_start","message":{"usage":{"input_tokens":31,"output_tokens":0}}}`,
		`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"xin chào"}}`,
		`data: {"type":"message_delta","usage":` + usage + `}`,
		`data: {"type":"message_stop"}`,
	}
}

func TestBanGhiPhanXuChieuVao(t *testing.T) {
	bgClaude := mứcDùng{vào: 5000, đọc: 20000, ghi: 90000, ra: 100, tổng: 115100}
	bgOpenAI := mứcDùng{vào: 100000, ghi: 90000, ra: 100, tổng: 100100}
	bgChỉGhi := mứcDùng{vào: 5000, ghi: 90000, ra: 100, tổng: 95100, đệmChép: true}
	const compat = "openai-compatible-thu"
	for i, ca := range []struct {
		tên, format, provider string
		khung                 []string
		bảnGhi                mứcDùng
		vào, đọc, ghi, ra     int64
		ghiChú                string
	}{
		{"chat <- claude", "openai", "claude", usageOpenAI(`{"prompt_tokens":115000,"completion_tokens":100,"total_tokens":115100,` +
			`"prompt_tokens_details":{"cached_tokens":20000,"cached_creation_tokens":90000,"cache_write_tokens":90000}}`),
			bgClaude, 5000, 20000, 90000, 100, ""},
		{"responses <- claude", "openai-response", "claude", usageResp(`{"input_tokens":115000,"output_tokens":100,"total_tokens":115100,` +
			`"input_tokens_details":{"cached_tokens":20000}}`),
			bgClaude, 5000, 20000, 90000, 100, tokens.NoteHostSplit},
		{"claude <- claude", "claude", "claude", usageClaude(`{"input_tokens":5000,"cache_read_input_tokens":20000,` +
			`"cache_creation_input_tokens":90000,"output_tokens":100}`),
			bgClaude, 5000, 20000, 90000, 100, ""},
		{"claude <- codex", "claude", "codex", usageClaude(`{"input_tokens":10000,"cache_creation_input_tokens":90000,"output_tokens":100}`),
			bgOpenAI, 10000, 0, 90000, 100, ""},
		// Máy chủ trước 8.1.2 quên trừ phần ghi đệm khỏi input_tokens khi dịch.
		{"claude <- codex, máy chủ cũ", "claude", "codex", usageClaude(`{"input_tokens":100000,"cache_creation_input_tokens":90000,"output_tokens":100}`),
			bgOpenAI, 10000, 0, 90000, 100, tokens.NoteHostDouble},
		{"chat <- openai", "openai", compat, usageOpenAI(`{"prompt_tokens":100000,"completion_tokens":100,"total_tokens":100100,` +
			`"prompt_tokens_details":{"cache_write_tokens":90000}}`),
			bgOpenAI, 10000, 0, 90000, 100, ""},
		{"chat <- codex", "openai", "codex", usageOpenAI(`{"prompt_tokens":100000,"completion_tokens":100,"total_tokens":100100,` +
			`"prompt_tokens_details":{"cached_tokens":0,"cache_write_tokens":90000,"cached_creation_tokens":90000}}`),
			bgOpenAI, 10000, 0, 90000, 100, ""},
		{"responses <- openai", "openai-response", compat, usageResp(`{"input_tokens":100000,"output_tokens":100,"total_tokens":100100}`),
			bgOpenAI, 10000, 0, 90000, 100, tokens.NoteHostSplit},
		{"gemini <- claude", "gemini", "claude", []string{chữGemini,
			`data: {"candidates":[{"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":0,"candidatesTokenCount":100,"totalTokenCount":100}}`},
			bgClaude, 5000, 20000, 90000, 100, tokens.NoteHostMissing},
		// Bản dịch cũ khai phần tươi làm tổng và gộp hai loại đệm vào một tên.
		{"gemini <- claude, máy chủ cũ", "gemini", "claude", []string{chữGemini,
			`data: {"candidates":[{"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5000,"cachedContentTokenCount":110000,"candidatesTokenCount":100,"totalTokenCount":5100}}`},
			bgClaude, 5000, 20000, 90000, 100, tokens.NoteHostInput},
		{"gemini <- openai", "gemini", compat, []string{stopRỗng, chữGemini, stopRỗng,
			`data: {"candidates":[],"usageMetadata":{"promptTokenCount":100000,"candidatesTokenCount":100,"totalTokenCount":100100}}`},
			bgOpenAI, 10000, 0, 90000, 100, tokens.NoteHostSplit},
		{"gemini <- codex", "gemini", "codex", []string{chữGemini,
			`data: {"candidates":[{"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":100000,"candidatesTokenCount":100,"totalTokenCount":100100}}`},
			bgOpenAI, 10000, 0, 90000, 100, tokens.NoteHostSplit},
		// Hai mẫu thật của một nguồn plugin: khai kiểu gồm cả đệm, và tên nhà cung cấp
		// không nằm trong nhóm quy ước nào.
		{"devin, chỉ ghi đệm", "openai-response", "devin", usageResp(`{"input_tokens":145463,"output_tokens":2592,"total_tokens":148055}`),
			mứcDùng{vào: 145463, ghi: 145461, ra: 2592, tổng: 148055}, 2, 0, 145461, 2592, tokens.NoteHostSplit},
		{"devin, đọc và ghi đệm", "claude", "devin", usageClaude(`{"input_tokens":10990,"cache_read_input_tokens":121593,"output_tokens":100}`),
			mứcDùng{vào: 132583, đọc: 121593, ghi: 10988, ra: 100, tổng: 132683}, 2, 121593, 10988, 100, tokens.NoteHostSplit},
		// Lượt đầu của một hội thoại: chỉ ghi đệm, không đọc gì.
		{"responses <- claude, chỉ ghi đệm", "openai-response", "claude", usageResp(`{"input_tokens":95000,"output_tokens":100,"total_tokens":95100,` +
			`"input_tokens_details":{"cached_tokens":0}}`),
			bgChỉGhi, 5000, 0, 90000, 100, tokens.NoteHostSplit},
		{"gemini <- claude, chỉ ghi đệm", "gemini", "claude", []string{chữGemini,
			`data: {"candidates":[{"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":0,"candidatesTokenCount":100,"totalTokenCount":100}}`},
			bgChỉGhi, 5000, 0, 90000, 100, tokens.NoteHostMissing},
		{"claude <- claude, chỉ ghi đệm", "claude", "claude", usageClaude(`{"input_tokens":5000,"cache_creation_input_tokens":90000,"output_tokens":100}`),
			bgChỉGhi, 5000, 0, 90000, 100, ""},
	} {
		t.Run(ca.tên, func(t *testing.T) {
			h := newHarness(t)
			h.attachCredit(10_000_000_000)
			id := fmt.Sprintf("px%d", i)
			cred := ca.provider + ":oauth:A"
			h.gieoCredential(cred, ca.provider)
			h.admitĐịnhDạng(id, ca.format, `{"messages":[]}`)
			h.picked(id, cred)
			h.ghiLượt(id, ca.provider, cred, ca.bảnGhi)
			h.khung(id, ca.format, ca.khung...)
			h.complete(id, "succeeded", 200, "")

			d := h.dòngVào(id)
			if d.vào != ca.vào || d.đọc != ca.đọc || d.ghi != ca.ghi || d.ra != ca.ra {
				t.Fatalf("chốt vào %d, đọc %d, ghi %d, ra %d; muốn %d, %d, %d, %d (ghi chú %q)",
					d.vào, d.đọc, d.ghi, d.ra, ca.vào, ca.đọc, ca.ghi, ca.ra, d.ghiChú)
			}
			if d.tổng != ca.vào+ca.đọc+ca.ghi+ca.ra {
				t.Errorf("tổng %d không bằng tổng các khoản", d.tổng)
			}
			// 1 mỗi token vào, 0,1 đọc đệm, 1,25 ghi đệm, 10 mỗi token ra; làm tròn lên.
			phầnTrăm := 100*ca.vào + 10*ca.đọc + 125*ca.ghi + 1000*ca.ra
			if muốn := (phầnTrăm + 99) / 100; d.tiền != muốn {
				t.Errorf("thu %d micro, muốn %d", d.tiền, muốn)
			}
			if d.nguồn != "upstream" || d.chấtLượng != "complete" {
				t.Errorf("nguồn %q, chất lượng %q: mọi con số đều là lời khai", d.nguồn, d.chấtLượng)
			}
			if ca.ghiChú == "" && strings.Contains(d.ghiChú, "bản ghi của máy chủ") {
				t.Errorf("khung đã đúng mà ghi chú nói đã phân xử: %q", d.ghiChú)
			}
			if !strings.Contains(d.ghiChú, ca.ghiChú) {
				t.Errorf("ghi chú %q thiếu %q", d.ghiChú, ca.ghiChú)
			}
			// Bản ghi đã phân xử thì không còn lệch với dòng chốt.
			var lệch int64
			if err := h.db.SQL().QueryRow(`SELECT COALESCE(divergence_micro, 0) FROM attempts WHERE request_id = ?`,
				id).Scan(&lệch); err != nil || lệch != 0 {
				t.Errorf("độ lệch %d micro (%v), muốn 0", lệch, err)
			}
		})
	}
}

// TestHaiLuotThanhCongThiKhongPhanXu: combo đổi đích sau khi đích đầu đã trả lời
// thì request có hai bản ghi thành công, và không biết bản nào nói về chữ khách đã
// nhận. Khung giữ nguyên.
func TestHaiLuotThanhCongThiKhongPhanXu(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000_000)
	h.gieoCredential("claude:oauth:A", "claude")
	h.admitĐịnhDạng("hai", "openai-response", `{"messages":[]}`)
	h.picked("hai", "claude:oauth:A")
	for range 2 {
		h.ghiLượt("hai", "claude", "claude:oauth:A", mứcDùng{vào: 5000, đọc: 20000, ghi: 90000, ra: 100, tổng: 115100})
	}
	h.khung("hai", "openai-response", usageResp(`{"input_tokens":115000,"output_tokens":100,"total_tokens":115100,`+
		`"input_tokens_details":{"cached_tokens":20000}}`)...)
	if d := h.dòngVào("hai"); d.vào != 95000 || d.đọc != 20000 || d.ghi != 0 {
		t.Fatalf("chốt %+v; muốn giữ nguyên 95000, 20000, 0 của khung", d)
	}
}

// TestDuongAnhKhongLayChieuVaoCuaModelChu: đường ảnh của codex trả về mức dùng của
// công cụ ảnh, còn bản ghi khai mức dùng của model chữ đứng sau. Chiều ra lệch nhau
// nên bản ghi không được phân xử.
func TestDuongAnhKhongLayChieuVaoCuaModelChu(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000_000)
	h.gieoCredential("codex:oauth:A", "codex")
	h.admitĐịnhDạng("anh", "openai-image", `{"prompt":"con mèo"}`)
	h.picked("anh", "codex:oauth:A")
	h.ghiLượt("anh", "codex", "codex:oauth:A", mứcDùng{vào: 1500, ra: 60, tổng: 1560})
	h.body("anh", 200, `{"data":[{"b64_json":"aWJN"}],"usage":{"input_tokens":50,"output_tokens":1372,"total_tokens":1422}}`)
	if d := h.dòngVào("anh"); d.vào != 50 || d.ra != 1372 {
		t.Fatalf("chốt vào %d, ra %d; muốn 50 và 1372 của chính tấm ảnh", d.vào, d.ra)
	}
}

// TestGhiDemCuaModelKhongCoPhiRieng: model không có phí ghi đệm riêng thì phần ghi vẫn là
// token vào. Để nó 0 đồng là lượt đầu của mọi hội thoại gần như miễn phí.
func TestGhiDemCuaModelKhongCoPhiRieng(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000_000)
	for _, q := range []string{
		`INSERT INTO pricing_base (source, model, input_per_mtok, output_per_mtok, cached_per_mtok, is_publisher, synced_at)
		 VALUES ('models.dev', 'gpt-5.4', 1, 10, 0.1, 1, 1)`,
		`INSERT INTO pricing_alias (alias, target, origin, updated_at) VALUES ('` + testModel + `', 'gpt-5.4', 'admin', 1)`,
		`DELETE FROM pricing`,
	} {
		if _, err := h.db.SQL().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	h.gieoCredential("codex:oauth:A", "codex")
	h.admitĐịnhDạng("ghi", "openai-response", `{"messages":[]}`)
	h.picked("ghi", "codex:oauth:A")
	h.ghiLượt("ghi", "codex", "codex:oauth:A", mứcDùng{vào: 100000, ghi: 90000, ra: 100, tổng: 100100})
	h.khung("ghi", "openai-response", usageResp(`{"input_tokens":100000,"output_tokens":100,"total_tokens":100100}`)...)
	h.complete("ghi", "succeeded", 200, "")
	if d := h.dòngVào("ghi"); d.ghi != 90000 || d.tiền != 101000 {
		t.Fatalf("ghi đệm %d token, thu %d micro; muốn 90000 và 101000 như token vào thường", d.ghi, d.tiền)
	}
}

// TestBanGhiCuaLuotTruocKhongPhanXu: đích đầu trả gần như rỗng rồi combo sang đích sau.
// Bản ghi của đích sau tới muộn hơn khung cuối, nên lúc chốt chỉ thấy bản ghi của đích
// đầu, và hai bên tình cờ cùng tổng chiều vào. Chiều ra lệch nói đó không phải lượt đã
// phục vụ.
func TestBanGhiCuaLuotTruocKhongPhanXu(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000_000)
	h.gieoCredential("claude:oauth:A", "claude")
	h.admitĐịnhDạng("muon", "openai-response", `{"messages":[]}`)
	h.picked("muon", "claude:oauth:A")
	h.ghiLượt("muon", "claude", "claude:oauth:A", mứcDùng{vào: 5000, đọc: 20, ghi: 90000, ra: 1, tổng: 95021})
	h.khung("muon", "openai-response", usageResp(`{"input_tokens":95020,"output_tokens":400,"total_tokens":95420,`+
		`"input_tokens_details":{"cached_tokens":90020}}`)...)
	h.complete("muon", "succeeded", 200, "")
	if d := h.dòngVào("muon"); d.vào != 5000 || d.đọc != 90020 || d.ghi != 0 {
		t.Fatalf("chốt %+v; muốn giữ 5000, 90020, 0 của khung đã phục vụ", d)
	}
}
