package core

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/embed"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/systemone"
)

// openCodeGiả đóng vai đường /inference/systemone/v1/systemone của OpenCode.
// Mỗi lần gọi được ghi lại: đường, khoá, tiêu đề, thân.
type openCodeGiả struct {
	mu    sync.Mutex
	calls []lượtSystemOne
	trả   func(n int, c lượtSystemOne) (int, string)
}

type lượtSystemOne struct {
	Path    string
	Query   string
	Key     string
	Headers http.Header
	Body    map[string]any
	// Raw là thân nguyên như nhà cung cấp nhận, cho thân multipart.
	Raw []byte
}

func (p *openCodeGiả) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	c := lượtSystemOne{Path: r.URL.Path, Query: r.URL.RawQuery, Key: strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "),
		Headers: r.Header.Clone(), Raw: raw}
	_ = json.Unmarshal(raw, &c.Body)
	p.mu.Lock()
	n := len(p.calls)
	p.calls = append(p.calls, c)
	p.mu.Unlock()
	status, body := p.trả(n, c)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func (p *openCodeGiả) gọi() []lượtSystemOne {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]lượtSystemOne(nil), p.calls...)
}

// jevTrảLời là câu trả lời đúng khuôn đo được trên OpenCode ngày 2026-11-23,
// kể cả usage.cost và usage.opencode.
func jevTrảLời(c lượtSystemOne) string {
	return fmt.Sprintf(`{"model":%q,"answers":{"urgent":{"type":"noul","noul":0.96}},"usage":{"input_tokens":290,"output_tokens":23,"cost":0.0000122,"opencode":{"billing_source":"balance","list_cost":0.0000122}}}`,
		c.Body["model"])
}

const lỗi402 = `{"error":{"type":"invalid_request_error","message":"Insufficient balance. Top up at https://opencode.ai/console/org_SECRET123/billing?credits=1."}}`

type systemoneHarness struct {
	*harness
	svc     *systemone.Service
	up      *openCodeGiả
	base    string
	cpaCred string
}

// newSystemOneHarness dựng đường System One trên harness thật, với config.yaml
// có một khối openai-compatibility OpenCode y như máy thật (khoá, User-Agent,
// và tiêu đề thế chỗ "$CPA-SESSION-ID"). Đơn giá: 1 micro mỗi token vào, 2
// micro mỗi token ra, để tiền tính được bằng tay.
func newSystemOneHarness(t *testing.T) *systemoneHarness {
	t.Helper()
	h := &systemoneHarness{harness: newHarness(t)}
	// Như OpenCode thật: chỉ đường /inference/systemone/v1/systemone trả lời,
	// mọi đường khác 404, để phép dò đường phải tìm ra nó.
	h.up = &openCodeGiả{trả: func(_ int, c lượtSystemOne) (int, string) {
		if c.Path != "/inference/systemone/v1/systemone" {
			return 404, `{"error":{"message":"not found"}}`
		}
		return 200, jevTrảLời(c)
	}}
	srv := httptest.NewServer(h.up)
	t.Cleanup(srv.Close)
	h.base = srv.URL + "/inference/systemone"

	cfg := fmt.Sprintf(`port: 8317
openai-compatibility:
  - name: OpenCode
    base-url: %s/inference/go/openai/v1
    headers:
      User-Agent: "thu-cpa/1.0"
      x-opencode-session: "$CPA-SESSION-ID"
    api-key-entries:
      - api-key: khoa-cpa-opencode
    models:
      - name: hy4
`, srv.URL)
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := writeFile(path, cfg); err != nil {
		t.Fatalf("ghi config.yaml: %v", err)
	}
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('jev-1.13-free', 1000000, 2000000, 'admin', ?)`, store.Now()); err != nil {
		t.Fatalf("đặt giá: %v", err)
	}
	h.svc = systemone.New(h.db, h.engine, func() string { return path })
	h.svc.Secret = h.app.Secret
	ov, err := h.svc.Overview()
	if err != nil || len(ov.CPACredentials) != 1 {
		t.Fatalf("credential CPA: %+v, lỗi %v", ov.CPACredentials, err)
	}
	h.cpaCred = ov.CPACredentials[0].ID
	return h
}

func (h *systemoneHarness) addSource(in systemone.SourceInput) systemone.Source {
	h.t.Helper()
	if in.BaseURL == "" {
		in.BaseURL = h.base
	}
	if len(in.Models) == 0 {
		in.Models = []catalog.ConfigModel{{Name: "jev-1.13-free"}}
	}
	src, err := h.svc.SaveSource(in)
	if err != nil {
		h.t.Fatalf("lưu nguồn: %v", err)
	}
	return src
}

func (h *systemoneHarness) post(body string) (*httptest.ResponseRecorder, map[string]any) {
	h.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/systemone", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+h.plaintext)
	rec := httptest.NewRecorder()
	h.svc.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func (h *systemoneHarness) lastRequest() (id, kind, outcome, code, auth, detail string) {
	h.t.Helper()
	if err := h.db.SQL().QueryRow(`
		SELECT request_id, kind, outcome, error_code, selected_auth_id, error_detail
		  FROM requests ORDER BY started_at DESC, rowid DESC LIMIT 1`).
		Scan(&id, &kind, &outcome, &code, &auth, &detail); err != nil {
		h.t.Fatalf("đọc hàng request: %v", err)
	}
	return
}

const thânJev = `{"model":"jev-1.13-free","state":"Thanh toán lỗi ba ngày, tôi đang mất doanh thu.","questions":{"urgent":{"type":"noul","instructions":"Có cần xử lý gấp không?"}}}`

func TestSystemOneTinhTienTheoTokenNhaCungCapKhai(t *testing.T) {
	h := newSystemOneHarness(t)
	h.attachCredit(1_000_000_000)
	src := h.addSource(systemone.SourceInput{Name: "OpenCode", KeyFrom: h.cpaCred,
		Models: []catalog.ConfigModel{{Name: "jev-1.13-free"}}})

	rec, out := h.post(thânJev)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	if a, _ := out["answers"].(map[string]any); a["urgent"] == nil {
		t.Fatalf("thân trả: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "opencode") || strings.Contains(rec.Body.String(), "cost") {
		t.Errorf("câu trả khách còn phần của nhà cung cấp: %s", rec.Body.String())
	}

	calls := h.up.gọi()
	if len(calls) != 1 {
		t.Fatalf("muốn 1 lượt gọi, có %d", len(calls))
	}
	c := calls[0]
	if c.Path != "/inference/systemone/v1/systemone" || c.Key != "khoa-cpa-opencode" {
		t.Errorf("gọi %s bằng khoá %q", c.Path, c.Key)
	}
	if c.Headers.Get("User-Agent") != "thu-cpa/1.0" || c.Headers.Get("x-opencode-session") != "" {
		t.Errorf("tiêu đề gửi đi: UA=%q session=%q", c.Headers.Get("User-Agent"), c.Headers.Get("x-opencode-session"))
	}
	if q, _ := c.Body["questions"].(map[string]any); q["urgent"] == nil || c.Body["state"] == nil {
		t.Errorf("thân gửi đi: %v", c.Body)
	}

	id, kind, outcome, code, auth, _ := h.lastRequest()
	if kind != "decide" || outcome != "ok" || code != "" || auth != src.ID {
		t.Errorf("hàng request: kind=%s outcome=%s code=%s auth=%s", kind, outcome, code, auth)
	}
	s, ok := h.settlement(id, "served")
	if !ok {
		t.Fatalf("không có dòng chốt cho %s", id)
	}
	// 290 vào × 1 micro + 23 ra × 2 micro.
	if s.TotalTokens != 313 || s.Output != 23 || s.CostMicro != 290+2*23 || s.AuthID != src.ID ||
		s.Provider != systemone.OwnProvider {
		t.Errorf("dòng chốt: %+v", s)
	}
	if h.usedAmount() != s.CostMicro {
		t.Errorf("hạn mức đã dùng %d, dòng chốt %d", h.usedAmount(), s.CostMicro)
	}
	if st := h.holdStatus(id); st == "" || st == "held" {
		t.Errorf("phần giữ chỗ còn ở trạng thái %q", st)
	}
}

func TestSystemOneDoiNguonKhiHetCredit(t *testing.T) {
	h := newSystemOneHarness(t)
	h.attachCredit(1_000_000_000)
	a := h.addSource(systemone.SourceInput{Name: "A", KeyFrom: h.cpaCred, Priority: 10})
	b := h.addSource(systemone.SourceInput{Name: "B", APIKey: "khoa-rieng-b"})
	h.up.trả = func(_ int, c lượtSystemOne) (int, string) {
		if c.Key == "khoa-cpa-opencode" {
			return 402, lỗi402
		}
		return 200, jevTrảLời(c)
	}
	rec, _ := h.post(thânJev)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	calls := h.up.gọi()
	if len(calls) != 2 || calls[0].Key != "khoa-cpa-opencode" || calls[1].Key != "khoa-rieng-b" {
		t.Fatalf("thứ tự gọi: %+v", calls)
	}
	if _, _, _, _, auth, _ := h.lastRequest(); auth != b.ID {
		t.Errorf("nguồn phục vụ %s, muốn %s", auth, b.ID)
	}
	// A đang nghỉ 10 phút: lượt sau không gọi lại nó.
	if rec, _ := h.post(thânJev); rec.Code != 200 || len(h.up.gọi()) != 3 {
		t.Errorf("lượt hai: mã %d, %d lượt gọi", rec.Code, len(h.up.gọi()))
	}
	if ov, _ := h.svc.Overview(); ov.Sources[0].ID != a.ID || ov.Sources[0].Cooling == 0 {
		t.Errorf("nguồn A không được đánh dấu nghỉ: %+v", ov.Sources)
	}

	// Cả hai nguồn hết credit: khách nhận mã lỗi, KHÔNG nhận câu của nhà cung
	// cấp, và sổ không giữ đường link có mã tổ chức. Lưu lại nguồn A là gỡ thời
	// gian nghỉ của nó, như người vận hành sửa khoá.
	if _, err := h.svc.SaveSource(systemone.SourceInput{ID: a.ID, Name: "A", BaseURL: h.base, KeyFrom: h.cpaCred,
		Models: []catalog.ConfigModel{{Name: "jev-1.13-free"}}, Priority: 10}); err != nil {
		t.Fatal(err)
	}
	h.up.trả = func(int, lượtSystemOne) (int, string) { return 402, lỗi402 }
	rec, out := h.post(thânJev)
	if rec.Code != 402 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	if e, _ := out["error"].(map[string]any); e["type"] != "upstream_auth" {
		t.Errorf("lỗi trả khách: %v", out)
	}
	if strings.Contains(rec.Body.String(), "org_SECRET123") || strings.Contains(rec.Body.String(), "Top up") {
		t.Errorf("khách thấy câu lỗi của nhà cung cấp: %s", rec.Body.String())
	}
	_, _, outcome, _, _, detail := h.lastRequest()
	if outcome == "ok" || strings.Contains(detail, "org_SECRET123") || strings.Contains(detail, "http") {
		t.Errorf("hàng request: outcome=%s detail=%q", outcome, detail)
	}
}

// Lỗi của chính request ở đường đã chốt: trả thẳng lý do, không thử đường
// khác, không thử nguồn khác. (Nguồn chưa chốt đường thì 400 còn là "không
// phải khuôn này" và lượt ấy dò tiếp, xem TestDoDuongOpenAIQuaV1Decisions.)
func TestSystemOneLoiCuaRequestTraThang(t *testing.T) {
	h := newSystemOneHarness(t)
	h.attachCredit(1_000_000_000)
	h.addSource(systemone.SourceInput{Name: "A", KeyFrom: h.cpaCred, Priority: 10})
	h.addSource(systemone.SourceInput{Name: "B", APIKey: "khoa-rieng-b"})
	if rec, _ := h.post(thânJev); rec.Code != 200 {
		t.Fatalf("lượt chốt đường: mã %d", rec.Code)
	}
	trước, đãThu := len(h.up.gọi()), h.usedAmount()
	h.up.trả = func(int, lượtSystemOne) (int, string) {
		return 400, `{"error":{"type":"invalid_request_error","message":"questions.urgent.type must be noul, choice or score"}}`
	}
	rec, out := h.post(thânJev)
	if rec.Code != 400 || len(h.up.gọi())-trước != 1 {
		t.Fatalf("mã %d, %d lượt gọi; muốn 400 và đúng 1 lượt", rec.Code, len(h.up.gọi())-trước)
	}
	if e, _ := out["error"].(map[string]any); !strings.Contains(fmt.Sprint(e["message"]), "must be noul") {
		t.Errorf("khách không nhận lý do của nhà cung cấp: %v", out)
	}
	if id, _, _, _, _, _ := h.lastRequest(); h.usedAmount() != đãThu {
		t.Errorf("lượt hỏng %s bị tính %d", id, h.usedAmount()-đãThu)
	}
}

func TestSystemOneKiemKhungTruocKhiGoi(t *testing.T) {
	h := newSystemOneHarness(t)
	h.attachCredit(1_000_000_000)
	h.addSource(systemone.SourceInput{Name: "A", KeyFrom: h.cpaCred})
	rec, _ := h.post(`{"model":"jev-1.13-free","state":"x"}`)
	if rec.Code != 400 || len(h.up.gọi()) != 0 {
		t.Fatalf("mã %d, %d lượt gọi", rec.Code, len(h.up.gọi()))
	}
	var n int
	if err := h.db.SQL().QueryRow(`SELECT COUNT(*) FROM requests`).Scan(&n); err != nil || n != 0 {
		t.Errorf("thân sai khung vẫn mở %d hàng request (%v)", n, err)
	}
	// Model không nguồn nào khai: 404, không gọi ra ngoài.
	rec, _ = h.post(strings.Replace(thânJev, "jev-1.13-free", "jev-9", 1))
	if rec.Code != 404 || len(h.up.gọi()) != 0 {
		t.Errorf("model lạ: mã %d, %d lượt gọi", rec.Code, len(h.up.gọi()))
	}
}

func TestSystemOneGoiThuGhiKetQua(t *testing.T) {
	h := newSystemOneHarness(t)
	src := h.addSource(systemone.SourceInput{Name: "A", KeyFrom: h.cpaCred})
	p, err := h.svc.ProbeSource(t.Context(), src.ID, "")
	if err != nil || p.State != systemone.ProbeOK || p.HTTPStatus != 200 || p.Model != "jev-1.13-free" {
		t.Fatalf("gọi thử: %+v, lỗi %v", p, err)
	}
	ov, _ := h.svc.Overview()
	if ov.Sources[0].Probe.State != systemone.ProbeOK {
		t.Errorf("kết quả gọi thử không được ghi: %+v", ov.Sources[0].Probe)
	}
	// Lượt gọi thử không mở hàng request nào: nó không tính tiền khách nào.
	var n int
	if err := h.db.SQL().QueryRow(`SELECT COUNT(*) FROM requests`).Scan(&n); err != nil || n != 0 {
		t.Errorf("gọi thử mở %d hàng request", n)
	}
	h.up.trả = func(int, lượtSystemOne) (int, string) { return 402, lỗi402 }
	p, _ = h.svc.ProbeSource(t.Context(), src.ID, "")
	if p.State != systemone.ProbeFailed || p.HTTPStatus != 402 || strings.Contains(p.Detail, "org_SECRET123") {
		t.Errorf("gọi thử hỏng: %+v", p)
	}
}

// TestModelNguonRiengQuaCongPhucVu canh lỗi đo được ngày 2026-11-23 trên bản sao
// dữ liệu thật: cổng nhận chỉ tin /v1/models của CPA, nên model của nguồn
// embedding riêng (voyage-4) và model System One bị trả model_not_served.
func TestModelNguonRiengQuaCongPhucVu(t *testing.T) {
	h := newSystemOneHarness(t)
	if _, err := h.db.SQL().Exec(`INSERT INTO host_models (model, owned_by, provider_hint, seen_at)
		VALUES ('gpt-chat-x', 'x', '', ?)`, store.Now()); err != nil {
		t.Fatal(err)
	}
	h.addSource(systemone.SourceInput{Name: "A", KeyFrom: h.cpaCred,
		Models: []catalog.ConfigModel{{Name: "jev-1.14", Alias: "Jev"}}})
	emb := embed.New(h.db, h.engine, func() string { return "" })
	emb.Secret = h.app.Secret
	if _, err := emb.SaveProvider(embed.ProviderInput{Name: "Voyage", Dialect: embed.DialectOpenAI,
		BaseURL: "https://api.voyageai.com/v1", APIKey: "k", Models: []catalog.ConfigModel{{Name: "voyage-4"}}}); err != nil {
		t.Fatal(err)
	}
	app := &App{DB: h.db, Embed: emb, SystemOne: h.svc}
	served := servedAdapter{db: h.db, own: app.ownServes}
	for model, want := range map[string]bool{
		"gpt-chat-x": true, "voyage-4": true, "VOYAGE-4": true, "jev": true,
		"jev-1.14": false, // tên gửi nhà cung cấp, không phải tên khách gọi
		"model-la": false,
	} {
		if ok, known := served.Serves(model); ok != want || !known {
			t.Errorf("%s: phục vụ=%v có bằng chứng=%v, muốn %v", model, ok, known, want)
		}
	}
}
