package rerank

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func TestEndpointOfChongLapV1VaChuanHoaCohere(t *testing.T) {
	cases := []struct {
		base, dialect, proto, want string
	}{
		{"https://api.jina.ai", DialectOpenAI, ProtocolCohere, "https://api.jina.ai/v1/rerank"},
		{"https://api.jina.ai/v1", DialectOpenAI, ProtocolCohere, "https://api.jina.ai/v1/rerank"},
		{"https://api.jina.ai/v1/", DialectOpenAI, ProtocolCohere, "https://api.jina.ai/v1/rerank"},
		{"https://api.voyageai.com/v1", DialectVoyage, ProtocolVoyage, "https://api.voyageai.com/v1/rerank"},
		{"https://api.cohere.com/compatibility/v1", DialectOpenAI, ProtocolCohere, "https://api.cohere.com/v2/rerank"},
		{"https://api.cohere.com", DialectCohere, ProtocolCohere, "https://api.cohere.com/v2/rerank"},
		{"http://127.0.0.1:8080", DialectTEI, ProtocolTEI, "http://127.0.0.1:8080/rerank"},
		{"https://gw.example.com/v2", DialectOpenAI, ProtocolCohere, "https://gw.example.com/v2/rerank"},
		{"https://api.cohere.com/v2/rerank", DialectCohere, ProtocolCohere, "https://api.cohere.com/v2/rerank"},
	}
	for _, tc := range cases {
		if got := endpointOf(tc.base, tc.dialect, tc.proto); got != tc.want {
			t.Errorf("endpointOf(%q, %q, %q) = %q, muốn %q", tc.base, tc.dialect, tc.proto, got, tc.want)
		}
	}
}

func TestParseVaFormatBaKhuonClient(t *testing.T) {
	body := []byte(`{"model":"rerank-v3.5","query":"mèo","documents":["a",{"text":"b"}],"top_n":2,"return_documents":true}`)
	reqV2, err := parseRerankRequest(body, "/v2/rerank", "cohere-python/5.0")
	if err != nil || reqV2.format != formatCohereV2 || !reqV2.returnDocuments || len(reqV2.docs) != 2 {
		t.Fatalf("parse /v2/rerank: (%+v, %v)", reqV2, err)
	}
	outV2, err := formatClientResponse(reqV2, "req-1", callResult{
		status: 200, items: []rankedItem{{Index: 1, Score: 0.9}, {Index: 0, Score: 0.2}},
		searchUnits: 1, tokens: 42, usage: true,
	})
	if err != nil || !strings.Contains(string(outV2), `"text":"b"`) || !strings.Contains(string(outV2), `"search_units":1`) {
		t.Fatalf("format Cohere v2: %s (%v)", outV2, err)
	}

	// Voyage SDK với top_k
	reqVoy, err := parseRerankRequest([]byte(`{"model":"rerank-2","query":"q","documents":["d0","d1"],"top_k":1,"return_documents":true}`), "/v1/rerank", "voyageai/0.3")
	if err != nil || reqVoy.format != formatVoyage || reqVoy.topN != 1 {
		t.Fatalf("parse Voyage: (%+v, %v)", reqVoy, err)
	}
	outVoy, err := formatClientResponse(reqVoy, "req-2", callResult{
		status: 200, items: []rankedItem{{Index: 1, Score: 0.88}}, tokens: 55, usage: true,
	})
	if err != nil || !strings.Contains(string(outVoy), `"data":[`) || !strings.Contains(string(outVoy), `"document":"d1"`) {
		t.Fatalf("format Voyage: %s (%v)", outVoy, err)
	}

	// Index vượt biên phải báo lỗi, không panic.
	if _, err := formatClientResponse(reqV2, "req-bad", callResult{status: 200, items: []rankedItem{{Index: 9, Score: 0.5}}}); err == nil {
		t.Fatalf("index vượt biên phải trả lỗi")
	}
}

func TestBaGiaoThucUpstreamVaKhuLoiNoiBo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cohere/v2/rerank":
			w.WriteHeader(200)
			_, _ = w.Write([]byte(`{"results":[{"index":1,"relevance_score":0.95}],"meta":{"billed_units":{"search_units":2}}}`))
		case "/voyage/v1/rerank":
			var req map[string]any
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req["top_k"] == nil {
				w.WriteHeader(400)
				return
			}
			w.WriteHeader(200)
			_, _ = w.Write([]byte(`{"data":[{"index":0,"relevance_score":0.8}],"usage":{"total_tokens":77}}`))
		case "/tei/rerank":
			w.WriteHeader(200)
			_, _ = w.Write([]byte(`[{"index":0,"score":0.2},{"index":1,"score":0.9}]`))
		case "/bad/v1/rerank":
			w.WriteHeader(200)
			_, _ = w.Write([]byte(`{"results":[{"index":99,"relevance_score":0.9}]}`))
		default:
			w.WriteHeader(502)
			_, _ = w.Write([]byte(`{"error":{"message":"upstream http://10.0.0.5:8080/internal crashed"}}`))
		}
	}))
	defer srv.Close()

	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	svc := New(db, nil, nil)
	req := rerankRequest{model: "m", query: "q", docs: []string{"d0", "d1"}, topN: 1}

	rC := svc.invoke(context.Background(), catalog.ConfigCredential{BaseURL: srv.URL + "/cohere", APIKey: "k"}, "", target{Upstream: "m", Dialect: DialectCohere}, ProtocolCohere, req)
	if !rC.ok() || rC.searchUnits != 2 || rC.items[0].Index != 1 {
		t.Fatalf("callCohere = %+v", rC)
	}
	rV := svc.invoke(context.Background(), catalog.ConfigCredential{BaseURL: srv.URL + "/voyage/v1", APIKey: "k"}, "", target{Upstream: "m", Dialect: DialectVoyage}, ProtocolVoyage, req)
	if !rV.ok() || rV.tokens != 77 {
		t.Fatalf("callVoyage = %+v", rV)
	}
	rT := svc.invoke(context.Background(), catalog.ConfigCredential{BaseURL: srv.URL + "/tei"}, "", target{Upstream: "m", Dialect: DialectTEI}, ProtocolTEI, req)
	if !rT.ok() || len(rT.items) != 1 || rT.items[0].Index != 1 {
		t.Fatalf("callTEI = %+v", rT)
	}
	rBad := svc.invoke(context.Background(), catalog.ConfigCredential{BaseURL: srv.URL + "/bad/v1"}, "", target{Upstream: "m", Dialect: DialectOpenAI}, ProtocolCohere, req)
	if rBad.ok() {
		t.Fatalf("index vượt biên không được coi là ok: %+v", rBad)
	}
	rErr := svc.invoke(context.Background(), catalog.ConfigCredential{BaseURL: srv.URL + "/err/v1"}, "", target{Upstream: "m", Dialect: DialectOpenAI}, ProtocolCohere, req)
	if strings.Contains(rErr.message, "10.0.0.5") || strings.Contains(rErr.message, "http://") {
		t.Fatalf("lỗi còn lộ URL/IP nội bộ: %q", rErr.message)
	}
}

func TestMuonKhoaEmbedVaBaoLoiKhiNguonGocBiXoa(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	sec, _ := crypto.ParseSecret("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	embSrc, err := extraprov.SaveSource(db, sec, extraprov.KindEmbed, extraprov.SourceInput{
		Name: "Voyage Embed", Dialect: "openai", BaseURL: "https://api.voyageai.com/v1",
		APIKey: "voyage-shared-key-7777", Models: []catalog.ConfigModel{{Name: "voyage-4"}},
	}, extraprov.SaveOptions{RequireBaseURL: true})
	if err != nil {
		t.Fatal(err)
	}

	svc := New(db, nil, nil)
	svc.Secret = sec
	p, err := svc.SaveProvider(ProviderInput{
		Name: "Voyage Rerank", Dialect: DialectVoyage, BaseURL: "https://api.voyageai.com/v1",
		KeyFrom: embSrc.ID, Models: []catalog.ConfigModel{{Name: "rerank-2"}},
	})
	if err != nil {
		t.Fatalf("SaveProvider key_from: %v", err)
	}
	if p.KeyLast4 != "7777" || !p.HasKey {
		t.Fatalf("SaveProvider = %+v", p)
	}
	// Xác minh không nhân bản key_cipher trong DB.
	var ownKeyCount int
	_ = db.SQL().QueryRow(`SELECT COUNT(*) FROM extra_source_keys WHERE source_id = ?`, p.ID).Scan(&ownKeyCount)
	if ownKeyCount != 0 {
		t.Fatalf("nguồn mượn khoá không được lưu bản mã trùng, lại có %d khoá riêng", ownKeyCount)
	}
	units, _, err := svc.scanUnits()
	if err != nil || len(units) != 1 || len(units[0].Members) != 1 || units[0].Members[0].APIKey != "voyage-shared-key-7777" {
		t.Fatalf("giải khoá mượn = %+v, %v", units, err)
	}

	// Xoá nguồn embed gốc -> Providers() phải báo Error rõ ràng, không crash.
	if err := extraprov.DeleteSource(db, extraprov.KindEmbed, embSrc.ID); err != nil {
		t.Fatal(err)
	}
	prs, err := svc.Providers()
	if err != nil || len(prs) != 1 || prs[0].Error == "" {
		t.Fatalf("sau khi xoá nguồn embed gốc phải báo lỗi rõ ràng: %+v (%v)", prs, err)
	}
}

func TestTatModelKhongLachQuaVongDuPhongVaObjectRong(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	sec, _ := crypto.ParseSecret("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	svc := New(db, nil, nil)
	svc.Secret = sec
	p, err := svc.SaveProvider(ProviderInput{
		Name: "Jina", Dialect: DialectOpenAI, BaseURL: "https://api.jina.ai/v1",
		APIKey: "jina-k", Models: []catalog.ConfigModel{{Name: "jina-reranker-v2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Trước Scan vẫn có ứng viên dự phòng.
	cands0, _, err := svc.candidates("jina-reranker-v2")
	if err != nil || len(cands0) != 1 {
		t.Fatalf("trước Scan muốn 1 ứng viên, được %d (%v)", len(cands0), err)
	}
	if _, err := svc.Scan(); err != nil {
		t.Fatal(err)
	}
	// Tắt cặp -> KHÔNG được lách qua vòng dự phòng.
	if err := svc.SetEnabled(p.ID, "jina-reranker-v2", false); err != nil {
		t.Fatal(err)
	}
	cands1, _, err := svc.candidates("jina-reranker-v2")
	if err != nil || len(cands1) != 0 {
		t.Fatalf("sau khi tắt enabled=0 vẫn lọt %d ứng viên (%v)", len(cands1), err)
	}

	// Object rỗng trong documents vẫn hợp lệ (RAG chunk trống) và format cắt đúng top_n + sort giảm dần.
	req, err := parseRerankRequest([]byte(`{"model":"m","query":"q","documents":["a",{"title":"","body":""},"c"],"top_n":1}`), "/v1/rerank", "")
	if err != nil || len(req.docs) != 3 || req.docs[1] != "" {
		t.Fatalf("parse object rỗng: %+v (%v)", req, err)
	}
	out, err := formatClientResponse(req, "r1", callResult{
		status: 200,
		items:  []rankedItem{{Index: 0, Score: 0.2}, {Index: 2, Score: 0.9}},
	})
	if err != nil || !strings.Contains(string(out), `"index":2`) || strings.Contains(string(out), `"index":0`) {
		t.Fatalf("formatClientResponse phải sort giảm dần và cắt top_n=1: %s (%v)", out, err)
	}
}

func TestScrubKhuIPv4IPv6TrongChuoiDialTCP(t *testing.T) {
	c1 := scrub(`Post "http://10.0.0.5:8080/rerank": dial tcp 10.0.0.5:8080: connect: connection refused`)
	if strings.Contains(c1, "10.0.0.5") || strings.Contains(c1, "8080") {
		t.Fatalf("QA-1: còn lộ IPv4:port trong dial tcp: %q", c1)
	}
	if !strings.Contains(c1, "dial tcp <máy chủ>: connect") {
		t.Fatalf("QA-1: scrub nuốt khoảng trắng hoặc sai định dạng: %q", c1)
	}
	c2 := scrub(`dial tcp [::1]:8080: i/o timeout`)
	if strings.Contains(c2, "::1") || strings.Contains(c2, "8080") {
		t.Fatalf("QA-1: còn lộ IPv6:port: %q", c2)
	}
	if c2 != `dial tcp <máy chủ>: i/o timeout` {
		t.Fatalf("QA-1: scrub IPv6 = %q", c2)
	}
	c3 := scrub(`connect to (192.168.1.9:9999), failed at 172.16.0.2`)
	if strings.Contains(c3, "192.168.1.9") || strings.Contains(c3, "172.16.0.2") || strings.Contains(c3, "9999") {
		t.Fatalf("QA-1: còn lộ IP trong ngoặc/cuối chuỗi: %q", c3)
	}
}

func TestRecordLiveKhongSinhHangMoCoiKhiChuaCoTarget(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatalf("mở db: %v", err)
	}
	defer func() { _ = db.Close() }()

	svc := New(db, nil, nil)
	svc.recordLive(target{CredentialID: "mkp-rerank:ghost", Model: "rerank-2"}, ProtocolVoyage, callResult{status: 200, usage: true}, verdictOK, false)
	var orphanCount int
	if err := db.SQL().QueryRow(`SELECT COUNT(*) FROM extra_protocols WHERE kind = 'rerank'`).Scan(&orphanCount); err != nil {
		t.Fatalf("đếm rerank_protocols: %v", err)
	}
	if orphanCount != 0 {
		t.Fatalf("QA-73-1: recordLive để lại %d hàng mồ côi trong rerank_protocols", orphanCount)
	}
}
