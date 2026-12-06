package core

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/rerank"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func newRerankTestHarness(t *testing.T) (*harness, *rerank.Service) {
	t.Helper()
	h := newHarness(t)
	svc := rerank.New(h.db, h.engine, func() string { return "" })
	svc.Secret = h.app.Secret
	h.app.Rerank = svc
	return h, svc
}

func TestRerankE2ECohereV1V2SearchUnitsVaGoiLuot(t *testing.T) {
	h, svc := newRerankTestHarness(t)
	now := store.Now()
	// Đặt giá 2000 micro-credit / search_unit ($0.002/lượt).
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, per_call_credit, origin, updated_at)
		VALUES ('rerank-v3.5', 0, 0, 2000, 'admin', ?)`, now); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.SQL().Exec(`
		INSERT INTO key_packages (id, key_id, user_id, group_id, group_priority, quota_mode, dimension, total_amount, used_amount,
			window_hours, cycle_start, cycle_end, status, created_at, updated_at)
		VALUES ('kp-rr', ?, ?, 'grp-rr', 1, 'lifetime', 'request', 5, 0, 0, ?, 0, 'active', ?, ?)`,
		h.keyID, h.userID, now, now, now); err != nil {
		t.Fatal(err)
	}

	var gotRetDocs atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/rerank" {
			w.WriteHeader(404)
			return
		}
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		if b, _ := in["return_documents"].(bool); b {
			gotRetDocs.Store(true)
		}
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"results":[{"index":1,"relevance_score":0.97},{"index":0,"relevance_score":0.11}],"meta":{"billed_units":{"search_units":2}}}`))
	}))
	defer srv.Close()

	if _, err := svc.SaveProvider(rerank.ProviderInput{
		Name: "Cohere", Dialect: rerank.DialectCohere, BaseURL: srv.URL,
		APIKey: "cohere-k1", Models: []catalog.ConfigModel{{Name: "rerank-v3.5"}},
	}); err != nil {
		t.Fatal(err)
	}
	svc.SyncNow(context.Background())

	// Gọi /v2/rerank với return_documents: true.
	req := httptest.NewRequest(http.MethodPost, "/v2/rerank",
		strings.NewReader(`{"model":"rerank-v3.5","query":"mèo","documents":["chó","mèo đen"],"top_n":2,"return_documents":true}`))
	req.Header.Set("Authorization", "Bearer "+h.plaintext)
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("/v2/rerank mã %d: %s", rec.Code, rec.Body.String())
	}
	if gotRetDocs.Load() {
		t.Errorf("plugin phải gửi return_documents=false lên upstream rồi tự ghép từ RAM")
	}
	if rec.Header().Get("X-Request-Id") == "" {
		t.Errorf("thiếu tiêu đề X-Request-Id")
	}
	if !strings.Contains(rec.Body.String(), `"text":"mèo đen"`) || !strings.Contains(rec.Body.String(), `"search_units":2`) {
		t.Fatalf("phản hồi /v2/rerank sai: %s", rec.Body.String())
	}

	var kind, outcome string
	var costMicro, billedReq int64
	if err := h.db.SQL().QueryRow(`
		SELECT r.kind, r.outcome, s.cost_micro, s.billed_requests
		  FROM requests r JOIN settlements s ON s.request_id = r.request_id
		 ORDER BY r.started_at DESC LIMIT 1`).Scan(&kind, &outcome, &costMicro, &billedReq); err != nil {
		t.Fatal(err)
	}
	if kind != "rerank" || outcome != "ok" || costMicro != 4000 || billedReq != 1 {
		t.Fatalf("chốt tiền = kind=%s outcome=%s cost=%d req=%d, muốn rerank ok 4000 1", kind, outcome, costMicro, billedReq)
	}
	var used int64
	_ = h.db.SQL().QueryRow(`SELECT used_amount FROM key_packages WHERE id = 'kp-rr'`).Scan(&used)
	if used != 1 {
		t.Fatalf("gói request used_amount = %d, muốn 1", used)
	}
}

func TestRerankE2EVoyageVaTEIUocLuongCrossEncoder(t *testing.T) {
	h, svc := newRerankTestHarness(t)
	h.attachCredit(1_000_000_000)
	now := store.Now()
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('rerank-2', 1000000, 0, 'admin', ?),
		       ('bge-reranker-v2-m3', 1000000, 0, 'admin', ?)`, now, now); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/voyage/v1/rerank":
			w.WriteHeader(200)
			_, _ = w.Write([]byte(`{"data":[{"index":0,"relevance_score":0.91}],"usage":{"total_tokens":120}}`))
		case "/tei/rerank":
			w.WriteHeader(200)
			_, _ = w.Write([]byte(`[{"index":0,"score":0.1},{"index":1,"score":0.85}]`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	if _, err := svc.SaveProvider(rerank.ProviderInput{
		Name: "Voyage", Dialect: rerank.DialectVoyage, BaseURL: srv.URL + "/voyage/v1",
		APIKey: "voy-1", Models: []catalog.ConfigModel{{Name: "rerank-2"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveProvider(rerank.ProviderInput{
		Name: "TEI", Dialect: rerank.DialectTEI, BaseURL: srv.URL + "/tei",
		Models: []catalog.ConfigModel{{Name: "bge-reranker-v2-m3"}},
	}); err != nil {
		t.Fatal(err)
	}
	svc.SyncNow(context.Background())

	// 1. Voyage SDK (/v1/rerank + top_k + UA voyageai)
	req1 := httptest.NewRequest(http.MethodPost, "/v1/rerank",
		strings.NewReader(`{"model":"rerank-2","query":"q","documents":["doc0","doc1"],"top_k":1,"return_documents":true}`))
	req1.Header.Set("Authorization", "Bearer "+h.plaintext)
	req1.Header.Set("User-Agent", "voyageai-python/0.3")
	rec1 := httptest.NewRecorder()
	svc.ServeHTTP(rec1, req1)
	if rec1.Code != 200 || !strings.Contains(rec1.Body.String(), `"data":[`) || !strings.Contains(rec1.Body.String(), `"document":"doc0"`) {
		t.Fatalf("Voyage trả %d: %s", rec1.Code, rec1.Body.String())
	}
	var cost1 int64
	_ = h.db.SQL().QueryRow(`SELECT cost_micro FROM settlements ORDER BY settled_at DESC LIMIT 1`).Scan(&cost1)
	if cost1 != 120 {
		t.Fatalf("Voyage cost_micro = %d, muốn 120", cost1)
	}

	// 2. TEI không trả usage -> ước lượng cross-encoder
	req2 := httptest.NewRequest(http.MethodPost, "/v1/rerank",
		strings.NewReader(`{"model":"bge-reranker-v2-m3","query":"một câu truy vấn dài hai mươi ký tự","documents":["tài liệu một","tài liệu hai"],"top_n":1}`))
	req2.Header.Set("Authorization", "Bearer "+h.plaintext)
	rec2 := httptest.NewRecorder()
	svc.ServeHTTP(rec2, req2)
	if rec2.Code != 200 || !strings.Contains(rec2.Body.String(), `"index":1`) {
		t.Fatalf("TEI trả %d: %s", rec2.Code, rec2.Body.String())
	}
	var src2 string
	var cost2 int64
	_ = h.db.SQL().QueryRow(`SELECT token_source, cost_micro FROM settlements ORDER BY settled_at DESC LIMIT 1`).Scan(&src2, &cost2)
	if src2 != "estimated" || cost2 <= 0 {
		t.Fatalf("TEI ước lượng: source=%q cost=%d, muốn estimated và >0", src2, cost2)
	}
}

func TestRerankE2EFailoverMuonKhoaVaPhamViGoi(t *testing.T) {
	h, svc := newRerankTestHarness(t)
	now := store.Now()
	// Tạo nguồn Embeddings có khoá để rerank dự phòng mượn lại.
	c, n, _ := crypto.EncryptKey("shared-embed-key-555", h.app.Secret)
	if _, err := h.db.SQL().Exec(`
		INSERT INTO embed_providers (id, name, dialect, base_url, key_cipher, key_nonce, key_last4, models, created_at, updated_at)
		VALUES ('mkp-embed:e9', 'Jina Embed', 'openai', 'https://api.jina.ai/v1', ?, ?, '555', '[{"name":"jina-embeddings-v3"}]', ?, ?)`,
		c, n, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('jina-reranker-v2', 1000000, 0, 'admin', ?)`, now); err != nil {
		t.Fatal(err)
	}

	var gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bad/v1/rerank":
			w.WriteHeader(503)
			_, _ = w.Write([]byte(`{"error":{"message":"down at http://192.168.1.9:9999/secret"}}`))
		case "/good/v1/rerank":
			gotKey = r.Header.Get("Authorization")
			w.WriteHeader(200)
			_, _ = w.Write([]byte(`{"results":[{"index":0,"relevance_score":0.77}],"usage":{"total_tokens":50}}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()

	// Nguồn ưu tiên cao (1) bị 503; nguồn dự phòng (2) mượn khoá từ mkp-embed:e9 thành công.
	badP, err := svc.SaveProvider(rerank.ProviderInput{
		Name: "NguonLoi", Dialect: rerank.DialectOpenAI, BaseURL: srv.URL + "/bad/v1",
		APIKey: "bad-k", Priority: 1, Models: []catalog.ConfigModel{{Name: "jina-reranker-v2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SaveProvider(rerank.ProviderInput{
		Name: "NguonDuPhong", Dialect: rerank.DialectOpenAI, BaseURL: srv.URL + "/good/v1",
		KeyFrom: "mkp-embed:e9", Priority: 2, Models: []catalog.ConfigModel{{Name: "jina-reranker-v2"}},
	}); err != nil {
		t.Fatal(err)
	}
	svc.SyncNow(context.Background())

	// 1. Failover thành công sang nguồn mượn khoá.
	h.attachCredit(1_000_000_000)
	req := httptest.NewRequest(http.MethodPost, "/v1/rerank",
		bytes.NewReader([]byte(`{"model":"jina-reranker-v2","query":"hi","documents":["hello"]}`)))
	req.Header.Set("Authorization", "Bearer "+h.plaintext)
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	if rec.Code != 200 || gotKey != "Bearer shared-embed-key-555" {
		t.Fatalf("failover mã %d, auth=%q, body=%s", rec.Code, gotKey, rec.Body.String())
	}

	// 2. Hạn chế PackageScope chỉ cho phép nguồn badP (đang lỗi) -> trả lỗi sạch không lộ IP nội bộ!
	if _, err := h.db.SQL().Exec(`DELETE FROM key_packages WHERE key_id = ?`, h.keyID); err != nil {
		t.Fatal(err)
	}
	// Xoá cooldown để thử lại badP dưới scope giới hạn.
	_ = svc.Reprobe(badP.ID, "jina-reranker-v2")
	if _, err := h.db.SQL().Exec(`
		INSERT INTO key_packages (id, key_id, user_id, group_id, group_priority, quota_mode, dimension, total_amount, used_amount,
			window_hours, cycle_start, cycle_end, status, pkg_refs, created_at, updated_at)
		VALUES ('kp-only-bad', ?, ?, 'grp-ob', 1, 'lifetime', 'request', 10, 0, 0, ?, 0, 'active', ?, ?, ?)`,
		h.keyID, h.userID, now, `["mkp-rerank:`+badP.ID+`"]`, now, now); err != nil {
		t.Fatal(err)
	}
	req2 := httptest.NewRequest(http.MethodPost, "/v1/rerank",
		bytes.NewReader([]byte(`{"model":"jina-reranker-v2","query":"hi","documents":["hello"]}`)))
	req2.Header.Set("Authorization", "Bearer "+h.plaintext)
	rec2 := httptest.NewRecorder()
	svc.ServeHTTP(rec2, req2)
	if rec2.Code == 200 {
		t.Fatalf("PackageScope phải chặn không cho dùng nguồn dự phòng, nhận %d", rec2.Code)
	}
	if strings.Contains(rec2.Body.String(), "192.168.1.9") || strings.Contains(rec2.Body.String(), "http://") {
		t.Fatalf("lỗi trả khách vẫn lộ URL/IP nội bộ: %s", rec2.Body.String())
	}
}

func TestRerankE2EQuetConfigCPAV8VaTuDoGiaoThucKhiChuaProbe(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000_000_000)
	now := store.Now()
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('rerank-v3.5', 1000000, 0, 'admin', ?)`, now); err != nil {
		t.Fatal(err)
	}

	// Cổng trung gian khai dưới openai-compatibility nhưng nói giao thức Voyage (từ chối top_n, trả data[]).
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/rerank" {
			w.WriteHeader(404)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, hasTopN := body["top_n"]; hasTopN {
			w.WriteHeader(422)
			_, _ = w.Write([]byte(`{"detail":"top_n not accepted, use top_k"}`))
			return
		}
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"data":[{"index":1,"relevance_score":0.94}],"usage":{"total_tokens":88}}`))
	}))
	defer srv.Close()

	// Cấu hình khuôn CPA v8 thật (api-keys.openai-compatibility).
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	cfg := "server:\n  port: 8317\napi-keys:\n  openai-compatibility:\n    - name: tokenharbor\n      base-url: " + srv.URL + "/v1\n      keys:\n        - api-key: th-secret-9999\n      models:\n        - name: rerank-v3.5\n"
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}

	svc := rerank.New(h.db, h.engine, func() string { return cfgPath })
	svc.Secret = h.app.Secret
	h.app.Rerank = svc

	// Chỉ Scan (CHƯA Probe): cặp ở trạng thái pending với DialectOpenAI.
	rep, err := svc.Scan()
	if err != nil || rep.Targets != 1 {
		t.Fatalf("Scan CPA v8: %+v (%v)", rep, err)
	}
	ov, err := svc.Overview()
	if err != nil || len(ov.Targets) != 1 || ov.Targets[0].Dialect != rerank.DialectOpenAI {
		t.Fatalf("Overview CPA v8 target sai dialect: %+v (%v)", ov.Targets, err)
	}
	if len(ov.BorrowableKeys) != 1 || !strings.HasPrefix(ov.BorrowableKeys[0].Kind, "openai-compatibility:") {
		t.Fatalf("BorrowableKeys phải chứa credential openai-compatibility:tokenharbor, nhận %+v", ov.BorrowableKeys)
	}

	// Gọi trực tiếp khi cặp còn StatePending -> phải tự nhảy từ cohere (422) sang voyage (200)!
	req := httptest.NewRequest(http.MethodPost, "/v1/rerank",
		strings.NewReader(`{"model":"rerank-v3.5","query":"q","documents":["d0","d1"],"top_n":1}`))
	req.Header.Set("Authorization", "Bearer "+h.plaintext)
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"index":1`) {
		t.Fatalf("tự dò giao thức ở lượt gọi đầu thất bại: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRerankE2ECloseOrphansDongRequestVaHoanGiuCho(t *testing.T) {
	h, _ := newRerankTestHarness(t)
	h.attachCredit(1_000_000_000)
	now := store.Now()
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('rerank-v3.5', 1000000, 0, 'admin', ?)`, now); err != nil {
		t.Fatal(err)
	}
	reqID := request.NewID()
	adm := h.engine.AdmitDirect(request.InterceptPayload{
		RequestID: reqID, SourceFormat: "openai",
		Model: "rerank-v3.5", RequestedModel: "rerank-v3.5",
		Headers:  http.Header{"Authorization": {"Bearer " + h.plaintext}},
		Body:     []byte(`{"model":"rerank-v3.5","query":"q","documents":["a"]}`),
		Metadata: map[string]any{"request_path": "/v1/rerank"},
	})
	if !adm.Admitted {
		t.Fatalf("AdmitDirect thất bại: %+v", adm)
	}
	// Giả lập plugin khởi động lại khi request rerank còn treo chưa chốt.
	closed, err := h.engine.CloseOrphans()
	if err != nil || closed < 1 {
		t.Fatalf("CloseOrphans = (%d, %v), muốn >= 1", closed, err)
	}
	var outcome, code string
	var fin *int64
	if err := h.db.SQL().QueryRow(`SELECT outcome, error_code, finalized_at FROM requests WHERE request_id = ?`, reqID).Scan(&outcome, &code, &fin); err != nil {
		t.Fatal(err)
	}
	if fin == nil || outcome != "failed" || code != "plugin_restarted" {
		t.Fatalf("request rerank treo chưa được đóng đúng: outcome=%q code=%q fin=%v", outcome, code, fin)
	}
	var openHolds int
	_ = h.db.SQL().QueryRow(`SELECT COUNT(*) FROM holds WHERE request_id = ? AND status = 'held'`, reqID).Scan(&openHolds)
	if openHolds != 0 {
		t.Fatalf("vẫn còn %d hold mở cho request rerank đã đóng", openHolds)
	}
}

func TestRerankQA2TatModelChanNgayTaiGateKhongMoHoldVaKhongVaoOwnModels(t *testing.T) {
	h, svc := newRerankTestHarness(t)
	h.engine.Gate = gateAdapter{db: h.db, servedByKind: h.app.servedByKind}
	h.attachCredit(1_000_000_000)
	now := store.Now()
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('rr-on', 1000000, 0, 'admin', ?),
		       ('rr-off', 1000000, 0, 'admin', ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"results":[{"index":0,"relevance_score":0.9}],"usage":{"total_tokens":10}}`))
	}))
	defer srv.Close()

	p, err := svc.SaveProvider(rerank.ProviderInput{
		Name: "Jina", Dialect: rerank.DialectOpenAI, BaseURL: srv.URL + "/v1",
		APIKey: "k", Models: []catalog.ConfigModel{{Name: "rr-on"}, {Name: "rr-off"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Scan(); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetEnabled(p.ID, "rr-off", false); err != nil {
		t.Fatal(err)
	}

	// 1. OwnServedModels chỉ còn rr-on, không còn rr-off.
	own, err := store.OwnServedModels(h.db)
	if err != nil {
		t.Fatal(err)
	}
	hasOn, hasOff := false, false
	for _, m := range own {
		if m.Model == "rr-on" {
			hasOn = true
		}
		if m.Model == "rr-off" {
			hasOff = true
		}
	}
	if !hasOn || hasOff {
		t.Fatalf("OwnServedModels = %+v, muốn có rr-on và KHÔNG có rr-off", own)
	}

	// 2. Gọi rr-off phải bị Gate chặn ngay tại policy: 0 hold, 0 settlement.
	req := httptest.NewRequest(http.MethodPost, "/v1/rerank",
		strings.NewReader(`{"model":"rr-off","query":"q","documents":["a"]}`))
	req.Header.Set("Authorization", "Bearer "+h.plaintext)
	rec := httptest.NewRecorder()
	svc.ServeHTTP(rec, req)
	if rec.Code == 200 {
		t.Fatalf("rr-off đã tắt không được phục vụ")
	}
	var finBy, errCode string
	if err := h.db.SQL().QueryRow(`SELECT finalized_by, error_code FROM requests ORDER BY started_at DESC LIMIT 1`).Scan(&finBy, &errCode); err != nil {
		t.Fatal(err)
	}
	if finBy != "policy" || errCode != "model_not_served" {
		t.Fatalf("rr-off phải bị chặn ở policy/model_not_served, nhận %q/%q", finBy, errCode)
	}
	var holdsN, settlesN int
	_ = h.db.SQL().QueryRow(`SELECT COUNT(*) FROM holds`).Scan(&holdsN)
	_ = h.db.SQL().QueryRow(`SELECT COUNT(*) FROM settlements`).Scan(&settlesN)
	if holdsN != 0 || settlesN != 0 {
		t.Fatalf("chặn ở Gate không được mở hold/settlement: holds=%d settlements=%d", holdsN, settlesN)
	}

	// 3. rr-on vẫn phục vụ bình thường 200 OK.
	reqOn := httptest.NewRequest(http.MethodPost, "/v1/rerank",
		strings.NewReader(`{"model":"rr-on","query":"q","documents":["a"]}`))
	reqOn.Header.Set("Authorization", "Bearer "+h.plaintext)
	recOn := httptest.NewRecorder()
	svc.ServeHTTP(recOn, reqOn)
	if recOn.Code != 200 {
		t.Fatalf("rr-on mã %d: %s", recOn.Code, recOn.Body.String())
	}
}
