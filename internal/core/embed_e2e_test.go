package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/embed"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// nhàCungCấpGiả đóng vai Google và một cổng tương thích OpenAI. Mỗi lần gọi
// được ghi lại để phép kiểm đếm được plugin đã gọi ra ngoài bao nhiêu lần, bằng
// khoá nào, với thân gì.
type nhàCungCấpGiả struct {
	mu    sync.Mutex
	calls []lượtGọiGiả
	// trả quyết định câu trả lời cho lượt gọi thứ n (đếm từ 0).
	trả func(n int, call lượtGọiGiả) (int, string)
}

type lượtGọiGiả struct {
	Path string
	Key  string
	Body map[string]any
}

func (p *nhàCungCấpGiả) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	call := lượtGọiGiả{Path: r.URL.Path, Key: r.Header.Get("x-goog-api-key")}
	if auth := r.Header.Get("Authorization"); auth != "" {
		call.Key = strings.TrimPrefix(auth, "Bearer ")
	}
	_ = json.Unmarshal(raw, &call.Body)
	p.mu.Lock()
	n := len(p.calls)
	p.calls = append(p.calls, call)
	p.mu.Unlock()
	status, body := p.trả(n, call)
	if status == http.StatusTooManyRequests {
		w.Header().Set("Retry-After", "30")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func (p *nhàCungCấpGiả) gọi() []lượtGọiGiả {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]lượtGọiGiả(nil), p.calls...)
}

// tokenMỗiCâu là số token Google giả khai cho mỗi câu.
const tokenMỗiCâu = 617

// googleTrảVector trả đúng khuôn batchEmbedContents đã đo trên Google thật:
// mỗi câu một vector 3 chiều, và usageMetadata.promptTokenCount.
func googleTrảVector(call lượtGọiGiả) string {
	reqs, _ := call.Body["requests"].([]any)
	vecs := make([]string, len(reqs))
	for i := range reqs {
		vecs[i] = fmt.Sprintf(`{"values":[0.5,-0.25,%d]}`, i)
	}
	return fmt.Sprintf(`{"embeddings":[%s],"usageMetadata":{"promptTokenCount":%d}}`,
		strings.Join(vecs, ","), tokenMỗiCâu*len(reqs))
}

// openaiTrảVector trả khuôn /embeddings của OpenAI, có hoặc không có usage.
func openaiTrảVector(call lượtGọiGiả, usage bool) string {
	n := 1
	if arr, ok := call.Body["input"].([]any); ok {
		n = len(arr)
	}
	data := make([]string, n)
	for i := range data {
		data[i] = fmt.Sprintf(`{"object":"embedding","index":%d,"embedding":[1,2,3,4]}`, i)
	}
	out := fmt.Sprintf(`{"object":"list","model":%q,"data":[%s]`, call.Body["model"], strings.Join(data, ","))
	if usage {
		out += fmt.Sprintf(`,"usage":{"prompt_tokens":%d,"total_tokens":%d}`, 40*n, 40*n)
	}
	return out + "}"
}

type embedHarness struct {
	*harness
	svc    *embed.Service
	google *nhàCungCấpGiả
	openai *nhàCungCấpGiả
}

// newEmbedHarness dựng đường embeddings trên harness thật, với config.yaml trỏ
// vào hai nhà cung cấp giả. Đơn giá 1.000.000 micro mỗi triệu token, tức một
// micro mỗi token, để mọi con số tiền tính được bằng tay.
func newEmbedHarness(t *testing.T) *embedHarness {
	t.Helper()
	h := &embedHarness{harness: newHarness(t)}
	h.google = &nhàCungCấpGiả{trả: func(_ int, c lượtGọiGiả) (int, string) { return 200, googleTrảVector(c) }}
	// Cổng OpenAI giả chỉ có /embeddings, như OpenAI thật: hai đường riêng của
	// khuôn Voyage trả 404 khi lượt gọi thử dò tới.
	h.openai = &nhàCungCấpGiả{trả: func(_ int, c lượtGọiGiả) (int, string) {
		if !strings.HasSuffix(c.Path, "/embeddings") {
			return 404, `{"error":{"message":"not found"}}`
		}
		return 200, openaiTrảVector(c, true)
	}}
	gs := httptest.NewServer(h.google)
	ops := httptest.NewServer(h.openai)
	t.Cleanup(gs.Close)
	t.Cleanup(ops.Close)

	cfg := fmt.Sprintf(`port: 8317
gemini-api-key:
  - api-key: gkey-a
    base-url: %[1]s
    models:
      - name: gemini-embedding-2
        alias: Gemini Embedding 2
      - name: gemini-flash-lite-latest
  - api-key: gkey-b
    base-url: %[1]s
    models:
      - name: gemini-embedding-2
        alias: Gemini Embedding 2
openai-compatibility:
  - name: thu
    base-url: %[2]s/v1
    api-key-entries:
      - api-key: okey-a
    models:
      - name: text-embedding-3-small
      - name: text-embedding-3-large
        alias: emb-lon
      - name: gpt-chat-x
claude-api-key:
  - api-key: ckey
    base-url: %[2]s/trunggian
    models:
      - name: voyage-3
vertex-api-key:
  - api-key: vkey
    models:
      - name: text-embedding-005
`, gs.URL, ops.URL)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := writeFile(path, cfg); err != nil {
		t.Fatalf("ghi config.yaml: %v", err)
	}
	for _, model := range []string{"gemini-embedding-2", "text-embedding-3-small", "voyage-3"} {
		if _, err := h.db.SQL().Exec(`
			INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
			VALUES (?, 1000000, 0, 'admin', ?)`, model, store.Now()); err != nil {
			t.Fatalf("đặt giá %s: %v", model, err)
		}
	}
	h.svc = embed.New(h.db, h.engine, func() string { return path })
	if _, err := h.svc.Scan(); err != nil {
		t.Fatalf("quét: %v", err)
	}
	return h
}

// post gửi POST /v1/embeddings bằng key của harness.
func (h *embedHarness) post(body string) (*httptest.ResponseRecorder, map[string]any) {
	h.t.Helper()
	return h.postWithKey(h.plaintext, body)
}

func (h *embedHarness) postWithKey(key, body string) (*httptest.ResponseRecorder, map[string]any) {
	h.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/embeddings", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	h.svc.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

// lastRequest đọc hàng request mới nhất cùng dòng chốt của nó.
func (h *embedHarness) lastRequest() (id, kind, outcome, code, auth string) {
	h.t.Helper()
	if err := h.db.SQL().QueryRow(`
		SELECT request_id, kind, COALESCE(outcome,''), COALESCE(error_code,''), COALESCE(selected_auth_id,'')
		  FROM requests ORDER BY started_at DESC, rowid DESC LIMIT 1`).
		Scan(&id, &kind, &outcome, &code, &auth); err != nil {
		h.t.Fatalf("đọc hàng request: %v", err)
	}
	return
}

func (h *embedHarness) targets() map[string]string {
	h.t.Helper()
	ov, err := h.svc.Overview()
	if err != nil {
		h.t.Fatalf("đọc bảng model: %v", err)
	}
	out := map[string]string{}
	for _, v := range ov.Targets {
		out[v.Kind+"|"+v.Model] = v.State + "/" + v.Dialect + "/" + v.DetectedBy
	}
	return out
}

func TestEmbedQuetNhanDungModel(t *testing.T) {
	h := newEmbedHarness(t)
	got := h.targets()
	want := map[string]string{
		"gemini:apikey|Gemini Embedding 2":                "pending/gemini/name",
		"openai-compatibility:thu|text-embedding-3-small": "pending/openai/name",
		"claude:apikey|voyage-3":                          "pending/openai/name",
		"vertex:apikey|text-embedding-005":                "unsupported//name",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, muốn %q", k, got[k], v)
		}
	}
	// Hai khoá Gemini cùng khai model, nên có HAI hàng cho tên ấy; model chữ
	// không được lọt vào.
	ov, _ := h.svc.Overview()
	n := 0
	for _, v := range ov.Targets {
		if v.Model == "Gemini Embedding 2" {
			n++
		}
		if v.Model == "gpt-chat-x" || v.Model == "gemini-flash-lite-latest" {
			t.Errorf("model chữ %s bị coi là embedding", v.Model)
		}
	}
	if n != 2 || len(ov.Targets) != 6 {
		t.Errorf("Gemini Embedding 2 có %d hàng, tổng %d hàng; muốn 2 và 6", n, len(ov.Targets))
	}
}

func TestEmbedGeminiTinhDungTokenNhaCungCapKhai(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	rec, out := h.post(`{"model":"Gemini Embedding 2","input":["xin chào","tạm biệt nhé bạn"],"dimensions":768}`)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	data, _ := out["data"].([]any)
	if len(data) != 2 || out["model"] != "Gemini Embedding 2" {
		t.Fatalf("thân trả: %s", rec.Body.String())
	}
	usage, _ := out["usage"].(map[string]any)
	if usage["prompt_tokens"] != float64(2*tokenMỗiCâu) {
		t.Errorf("usage trả khách %v, muốn %d", usage, 2*tokenMỗiCâu)
	}
	calls := h.google.gọi()
	if len(calls) != 1 || !strings.HasSuffix(calls[0].Path, "/v1beta/models/gemini-embedding-2:batchEmbedContents") {
		t.Fatalf("lượt gọi Google: %+v", calls)
	}
	reqs, _ := calls[0].Body["requests"].([]any)
	first, _ := reqs[0].(map[string]any)
	if first["model"] != "models/gemini-embedding-2" || first["outputDimensionality"] != float64(768) {
		t.Errorf("thân gửi Google: %v", first)
	}

	id, kind, outcome, code, auth := h.lastRequest()
	if kind != "embed" || outcome != "ok" || code != "" || !strings.HasPrefix(auth, "gemini:apikey:") {
		t.Errorf("hàng request: kind=%s outcome=%s code=%s auth=%s", kind, outcome, code, auth)
	}
	s, ok := h.settlement(id, "served")
	if !ok {
		t.Fatalf("không có dòng chốt cho %s", id)
	}
	if s.Kind != "served" || s.TotalTokens != 2*tokenMỗiCâu || s.CostMicro != 2*tokenMỗiCâu || s.AuthID != auth {
		t.Errorf("dòng chốt: %+v", s)
	}
	if h.usedAmount() != s.CostMicro {
		t.Errorf("hạn mức đã dùng %d, dòng chốt %d", h.usedAmount(), s.CostMicro)
	}
	if st := h.holdStatus(id); st == "" || st == "held" {
		t.Errorf("phần giữ chỗ còn ở trạng thái %q", st)
	}
}

func TestEmbedGeminiChiaLo100Cau(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	inputs := make([]string, 150)
	for i := range inputs {
		inputs[i] = fmt.Sprintf(`"câu %d"`, i)
	}
	rec, out := h.post(`{"model":"Gemini Embedding 2","input":[` + strings.Join(inputs, ",") + `]}`)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	calls := h.google.gọi()
	if len(calls) != 2 {
		t.Fatalf("muốn 2 lượt gọi (100 + 50), có %d", len(calls))
	}
	for i, want := range []int{100, 50} {
		reqs, _ := calls[i].Body["requests"].([]any)
		if len(reqs) != want {
			t.Errorf("lượt %d gửi %d câu, muốn %d", i, len(reqs), want)
		}
	}
	data, _ := out["data"].([]any)
	if len(data) != 150 {
		t.Fatalf("trả %d vector, muốn 150", len(data))
	}
	for i, d := range data {
		if m, _ := d.(map[string]any); m["index"] != float64(i) {
			t.Fatalf("vector %d mang index %v", i, m["index"])
		}
	}
	id, _, _, _, _ := h.lastRequest()
	if s, _ := h.settlement(id, "served"); s.TotalTokens != 150*tokenMỗiCâu {
		t.Errorf("token đã chốt %d, muốn %d", s.TotalTokens, 150*tokenMỗiCâu)
	}
}

func TestEmbedBase64DungKhuonFloat32(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	rec, out := h.post(`{"model":"Gemini Embedding 2","input":"x","encoding_format":"base64"}`)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	data, _ := out["data"].([]any)
	first, _ := data[0].(map[string]any)
	s, _ := first["embedding"].(string)
	raw, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(raw) != 3*4 {
		t.Fatalf("vector base64 %q giải ra %d byte, lỗi %v; muốn 12 byte", s, len(raw), err)
	}
}

func TestEmbedNhaCungCapKhongKhaiThiUocLuongVaGhiRo(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	h.openai.trả = func(_ int, c lượtGọiGiả) (int, string) { return 200, openaiTrảVector(c, false) }
	rec, _ := h.post(`{"model":"text-embedding-3-small","input":"một câu khá dài để có gì mà ước lượng"}`)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	if got := h.openai.gọi(); len(got) != 1 || got[0].Body["model"] != "text-embedding-3-small" ||
		got[0].Path != "/v1/embeddings" || got[0].Key != "okey-a" {
		t.Fatalf("lượt gọi cổng OpenAI: %+v", got)
	}
	id, _, outcome, _, _ := h.lastRequest()
	var source, note string
	var total, cost int64
	if err := h.db.SQL().QueryRow(`
		SELECT token_source, COALESCE(token_note,''), total_tokens, cost_micro
		  FROM settlements WHERE request_id = ? AND attempt_key = 'served'`, id).
		Scan(&source, &note, &total, &cost); err != nil {
		t.Fatalf("đọc dòng chốt: %v", err)
	}
	if outcome != "ok" || source != "estimated" || total <= 0 || cost != total ||
		!strings.Contains(note, "không khai") {
		t.Errorf("outcome=%s nguồn=%s token=%d tiền=%d ghi chú=%q", outcome, source, total, cost, note)
	}
}

// TestEmbedOpenAIDoiTenModelHaiChieu canh alias trên đường OpenAI: nhà cung cấp
// nhận tên gốc, khách nhận lại đúng tên mình gọi, và giá tra theo tên khách gọi
// như mọi request đi qua máy chủ.
func TestEmbedOpenAIDoiTenModelHaiChieu(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('emb-lon', 1000000, 0, 'admin', ?)`, store.Now()); err != nil {
		t.Fatalf("đặt giá: %v", err)
	}
	rec, out := h.post(`{"model":"emb-lon","input":["a","b"],"user":"giu-nguyen"}`)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	calls := h.openai.gọi()
	if len(calls) != 1 || calls[0].Body["model"] != "text-embedding-3-large" || calls[0].Body["user"] != "giu-nguyen" {
		t.Fatalf("thân gửi nhà cung cấp: %+v", calls)
	}
	if out["model"] != "emb-lon" {
		t.Errorf("khách nhận model %v, muốn emb-lon", out["model"])
	}
	id, _, _, _, _ := h.lastRequest()
	if s, _ := h.settlement(id, "served"); s.TotalTokens != 80 || s.CostMicro != 80 {
		t.Errorf("dòng chốt: %+v", s)
	}
}

func TestEmbed429ThuCredentialKhacChotMotLan(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	h.google.trả = func(n int, c lượtGọiGiả) (int, string) {
		if n == 0 {
			return 429, `{"error":{"code":429,"message":"Resource exhausted","status":"RESOURCE_EXHAUSTED"}}`
		}
		return 200, googleTrảVector(c)
	}
	rec, _ := h.post(`{"model":"Gemini Embedding 2","input":"x"}`)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	calls := h.google.gọi()
	if len(calls) != 2 || calls[0].Key == calls[1].Key {
		t.Fatalf("muốn 2 lượt gọi trên 2 khoá khác nhau: %+v", calls)
	}
	id, _, outcome, _, auth := h.lastRequest()
	if outcome != "ok" || h.countSettlements(id) != 1 {
		t.Errorf("outcome=%s, %d dòng chốt", outcome, h.countSettlements(id))
	}
	// Credential phục vụ là khoá của lượt gọi THỨ HAI, không phải khoá 429.
	ov, _ := h.svc.Overview()
	for _, v := range ov.Targets {
		if v.Model != "Gemini Embedding 2" {
			continue
		}
		if v.CredentialID == auth && v.Cooling != 0 {
			t.Errorf("credential đã phục vụ %s lại đang bị cho nghỉ", auth)
		}
		if v.CredentialID != auth && v.Cooling == 0 {
			t.Errorf("credential trả 429 %s không bị cho nghỉ", v.CredentialID)
		}
	}
	// Request kế tiếp không gọi lại khoá đang nghỉ.
	if rec, _ := h.post(`{"model":"Gemini Embedding 2","input":"y"}`); rec.Code != 200 {
		t.Fatalf("lượt hai: mã %d", rec.Code)
	}
	if calls := h.google.gọi(); calls[2].Key != calls[1].Key {
		t.Errorf("lượt hai gọi khoá %s đang nghỉ", calls[2].Key)
	}
}

func TestEmbed400TraThangKhongThuLaiKhongThu(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	h.google.trả = func(int, lượtGọiGiả) (int, string) {
		return 400, `{"error":{"code":400,"message":"input quá dài","status":"INVALID_ARGUMENT"}}`
	}
	rec, out := h.post(`{"model":"Gemini Embedding 2","input":"x"}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "input quá dài") {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	_ = out
	if n := len(h.google.gọi()); n != 1 {
		t.Errorf("lỗi của request bị thử lại %d lần", n)
	}
	id, _, outcome, code, _ := h.lastRequest()
	s, _ := h.settlement(id, "served")
	if outcome != "failed" || code != "upstream_rejected" || s.Kind != "released" || s.CostMicro != 0 {
		t.Errorf("outcome=%s code=%s dòng chốt=%+v", outcome, code, s)
	}
	if h.usedAmount() != 0 {
		t.Errorf("lượt hỏng vẫn tiêu %d hạn mức", h.usedAmount())
	}
	// Lỗi của khách KHÔNG làm cặp credential và model thành "failed". Duyệt
	// từng hàng chứ không qua targets(): hai khoá Gemini cùng khai một model,
	// và một map theo loại khối với tên model chỉ giữ được một trong hai.
	ov, _ := h.svc.Overview()
	for _, v := range ov.Targets {
		if v.State == "failed" {
			t.Errorf("%s trên %s bị đánh dấu failed vì lỗi của khách", v.Model, v.CredentialID)
		}
	}
}

func TestEmbedBiTuChoiThiKhongGoiNhaCungCap(t *testing.T) {
	h := newEmbedHarness(t)
	// Không gói, ví 0 đồng: cổng nhận trả hết hạn mức, như với mọi request.
	rec, _ := h.post(`{"model":"Gemini Embedding 2","input":"x"}`)
	if rec.Code != 429 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	if n := len(h.google.gọi()); n != 0 {
		t.Errorf("bị từ chối mà vẫn gọi Google %d lần", n)
	}
	_, kind, outcome, code, _ := h.lastRequest()
	if kind != "embed" || outcome != "failed" || code != "quota_exhausted" {
		t.Errorf("hàng request: kind=%s outcome=%s code=%s", kind, outcome, code)
	}
}

func TestEmbedModelKhongCoThi404VaHoanChoGiu(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	rec, _ := h.post(`{"model":"khong-ton-tai-embedding","input":"x"}`)
	if rec.Code != 404 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	id, _, outcome, code, _ := h.lastRequest()
	if outcome != "failed" || code != "model_not_served" {
		t.Errorf("outcome=%s code=%s", outcome, code)
	}
	if h.usedAmount() != 0 || h.holdStatus(id) == "held" {
		t.Errorf("model không có mà vẫn giữ hoặc tiêu hạn mức: dùng %d, giữ %q", h.usedAmount(), h.holdStatus(id))
	}
}

func TestEmbedKeySaiKhongMoHang(t *testing.T) {
	h := newEmbedHarness(t)
	rec, _ := h.postWithKey("sk-khong-ton-tai", `{"model":"Gemini Embedding 2","input":"x"}`)
	if rec.Code != 401 {
		t.Fatalf("mã %d", rec.Code)
	}
	var n int
	_ = h.db.SQL().QueryRow(`SELECT COUNT(*) FROM requests`).Scan(&n)
	if n != 0 || len(h.google.gọi()) != 0 {
		t.Errorf("key sai mở %d hàng và gọi Google %d lần", n, len(h.google.gọi()))
	}
}

func TestEmbedGoiThuGhiTrangThaiVaLoaiCapHong(t *testing.T) {
	h := newEmbedHarness(t)
	// Cổng trung gian của khối Claude không có /v1/embeddings.
	h.openai.trả = func(_ int, c lượtGọiGiả) (int, string) {
		if strings.HasPrefix(c.Path, "/trunggian") {
			return 404, `{"error":{"message":"not found"}}`
		}
		return 200, openaiTrảVector(c, true)
	}
	h.svc.SyncNow(context.Background())
	got := h.targets()
	if got["gemini:apikey|Gemini Embedding 2"] != "ok/gemini/name" ||
		got["openai-compatibility:thu|text-embedding-3-small"] != "ok/openai/name" ||
		got["claude:apikey|voyage-3"] != "failed/openai/name" ||
		got["vertex:apikey|text-embedding-005"] != "unsupported//name" {
		t.Fatalf("trạng thái sau gọi thử: %v", got)
	}
	// Địa chỉ của khối Claude được nối /v1, như bộ gọi của máy chủ.
	var thấy bool
	for _, c := range h.openai.gọi() {
		if c.Path == "/trunggian/v1/embeddings" {
			thấy = true
		}
	}
	if !thấy {
		t.Errorf("không gọi /trunggian/v1/embeddings: %+v", h.openai.gọi())
	}
	// Gọi thử không mở hàng request nào và không tiêu tiền của ai.
	var n int
	_ = h.db.SQL().QueryRow(`SELECT COUNT(*) FROM requests`).Scan(&n)
	if n != 0 {
		t.Errorf("gọi thử mở %d hàng request", n)
	}
	// Cặp hỏng không được đưa ra phục vụ.
	h.attachCredit(1_000_000_000)
	before := len(h.openai.gọi())
	if rec, _ := h.post(`{"model":"voyage-3","input":"x"}`); rec.Code != 404 {
		t.Errorf("model chỉ có trên cặp hỏng trả %d, muốn 404", rec.Code)
	}
	if len(h.openai.gọi()) != before {
		t.Errorf("vẫn gọi cặp đã hỏng")
	}
}

func TestEmbedMangTokenKhongGuiGemini(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	rec, _ := h.post(`{"model":"Gemini Embedding 2","input":[1,2,3]}`)
	if rec.Code != 400 || len(h.google.gọi()) != 0 {
		t.Errorf("mã %d, %d lượt gọi Google", rec.Code, len(h.google.gọi()))
	}
}

func writeFile(path, content string) error { return os.WriteFile(path, []byte(content), 0o600) }

// googleKhai trả vector như googleTrảVector nhưng khai đúng n token cho cả lô.
func googleKhai(n int) func(int, lượtGọiGiả) (int, string) {
	return func(_ int, c lượtGọiGiả) (int, string) {
		reqs, _ := c.Body["requests"].([]any)
		vecs := make([]string, len(reqs))
		for i := range reqs {
			vecs[i] = `{"values":[0.5,-0.25,1]}`
		}
		return 200, fmt.Sprintf(`{"embeddings":[%s],"usageMetadata":{"promptTokenCount":%d}}`,
			strings.Join(vecs, ","), n)
	}
}

func (h *embedHarness) chốtCủa(id string) (source, note string, total, cost, reqChars, reqBytes int64) {
	h.t.Helper()
	if err := h.db.SQL().QueryRow(`
		SELECT s.token_source, COALESCE(s.token_note,''), s.total_tokens, s.cost_micro,
		       r.request_chars, r.request_bytes
		  FROM settlements s JOIN requests r USING (request_id)
		 WHERE s.request_id = ? AND s.attempt_key = 'served'`, id).
		Scan(&source, &note, &total, &cost, &reqChars, &reqBytes); err != nil {
		h.t.Fatalf("đọc dòng chốt: %v", err)
	}
	return
}

// TestEmbedCauNganTinLoiKhaiThat dựng lại lượt thật c6e12c16 ngày 2026-10-16:
// một câu ngắn, Google khai 1 token. Bản cũ đo cả thân JSON, đọc ra hàng chục
// byte một token, bác lời khai đúng và thu 17 token.
func TestEmbedCauNganTinLoiKhaiThat(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	h.google.trả = googleKhai(1)
	rec, _ := h.post(`{"model":"Gemini Embedding 2","input":"xin chào"}`)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	id, _, _, _, _ := h.lastRequest()
	source, note, total, cost, reqChars, reqBytes := h.chốtCủa(id)
	if source != "upstream" || total != 1 || cost != 1 || strings.Contains(note, "không tương xứng") {
		t.Errorf("nguồn=%s token=%d tiền=%d ghi chú=%q, muốn lời khai 1 token được tin", source, total, cost, note)
	}
	if reqChars != 8 || reqBytes != 9 {
		t.Errorf("độ dài yêu cầu %d ký tự %d byte, muốn đúng phần chữ 8 và 9", reqChars, reqBytes)
	}
}

// TestEmbedLoiKhaiGianVanBiBac: đo trên phần chữ không được nới lớp kiểm chéo.
// 2.000 ký tự mà khai 1 token thì vẫn là lời khai gian.
func TestEmbedLoiKhaiGianVanBiBac(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	h.google.trả = googleKhai(1)
	rec, _ := h.post(`{"model":"Gemini Embedding 2","input":"` + strings.Repeat("a", 2000) + `"}`)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	id, _, _, _, _ := h.lastRequest()
	source, note, total, _, _, _ := h.chốtCủa(id)
	if source != "estimated" || total < 100 || !strings.Contains(note, "nhà cung cấp khai 1 token vào") {
		t.Errorf("nguồn=%s token=%d ghi chú=%q, muốn lời khai bị bác và ước lượng lại", source, total, note)
	}
}
