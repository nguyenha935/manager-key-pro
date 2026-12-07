package embed

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func TestDocRequestNhanDuCacHinhDang(t *testing.T) {
	cases := []struct {
		body  string
		count int
		items bool
		err   string
	}{
		{`{"model":"m","input":"một"}`, 1, true, ""},
		{`{"model":"m","input":["a","b","c"]}`, 3, true, ""},
		{`{"model":"m","input":[1,2,3]}`, 1, false, ""},
		{`{"model":"m","input":[[1,2],[3]]}`, 2, false, ""},
		{`{"model":"m","input":[]}`, 0, false, "rỗng"},
		{`{"model":"m"}`, 0, false, "input"},
		{`{"input":"x"}`, 0, false, "model"},
		{`{"model":"m","input":{"a":1}}`, 0, false, "input"},
		{`{"model":"m","input":"x","dimensions":0}`, 0, false, "dimensions"},
		{`{"model":"m","input":"x","encoding_format":"int8"}`, 0, false, "encoding_format"},
		{`[1,2]`, 0, false, "đối tượng"},
	}
	for _, c := range cases {
		req, err := parseEmbedRequest([]byte(c.body))
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("%s: lỗi %v, muốn chứa %q", c.body, err, c.err)
			}
			continue
		}
		if err != nil || req.count != c.count || (req.items != nil) != c.items {
			t.Errorf("%s: count=%d items=%v lỗi=%v", c.body, req.count, req.items, err)
		}
	}
	many := `{"model":"m","input":[` + strings.Repeat(`"x",`, maxInputs) + `"x"]}`
	if _, err := parseEmbedRequest([]byte(many)); err == nil {
		t.Errorf("%d câu lọt qua trần %d", maxInputs+1, maxInputs)
	}
}

func TestDiaChiGoiTheoLoaiKhoi(t *testing.T) {
	cases := []struct {
		kind, base, want string
	}{
		{"gemini:apikey", "", "https://generativelanguage.googleapis.com/v1beta/models/m-1:batchEmbedContents"},
		{"gemini-interactions:apikey", "https://gw.example/", "https://gw.example/v1beta/models/m-1:batchEmbedContents"},
		{"openai-compatibility:x", "https://api.x.example/v1/", "https://api.x.example/v1/embeddings"},
		{"openai-compatibility:x", "", ""},
		{"codex:apikey", "", "https://api.openai.com/v1/embeddings"},
		{"xai:apikey", "", "https://api.x.ai/v1/embeddings"},
		{"claude:apikey", "https://relay.example", "https://relay.example/v1/embeddings"},
		{"claude:apikey", "https://relay.example/v1", "https://relay.example/v1/embeddings"},
		{"vertex:apikey", "", ""},
	}
	for _, c := range cases {
		cred := catalog.ConfigCredential{Kind: c.kind, BaseURL: c.base}
		if got := endpointOf(cred, dialectOf(c.kind), "m-1"); got != c.want {
			t.Errorf("%s %q: %q, muốn %q", c.kind, c.base, got, c.want)
		}
	}
}

func TestPhanLoaiKetQuaGoi(t *testing.T) {
	cases := []struct {
		r    callResult
		want verdict
	}{
		{callResult{status: 200, vectors: 1}, verdictOK},
		{callResult{status: 200}, verdictTransient},
		{callResult{status: 0, message: "dial tcp"}, verdictTransient},
		{callResult{status: 429}, verdictTransient},
		{callResult{status: 503}, verdictTransient},
		{callResult{status: 401}, verdictCredential},
		{callResult{status: 403}, verdictCredential},
		{callResult{status: 404}, verdictModel},
		{callResult{status: 400}, verdictClient},
		{callResult{status: 422}, verdictClient},
	}
	for _, c := range cases {
		if got := classify(c.r); got != c.want {
			t.Errorf("%+v: %d, muốn %d", c.r, got, c.want)
		}
	}
}

func TestThoiGianChoTuNhaCungCap(t *testing.T) {
	h := http.Header{}
	h.Set("Retry-After", "42")
	if got := retryAfter(h, nil); got != 42*time.Second {
		t.Errorf("Retry-After: %s", got)
	}
	google := []byte(`{"error":{"code":429,"details":[{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"17s"}]}}`)
	if got := retryAfter(nil, google); got != 17*time.Second {
		t.Errorf("RetryInfo: %s", got)
	}
	if got := restFor(callResult{status: 429, retryAfter: time.Hour}); got != 10*time.Minute {
		t.Errorf("trần nghỉ: %s", got)
	}
}

func TestKhongGhiMatKhauProxyVaoNhatKy(t *testing.T) {
	if got := redactProxy("http://user:bimat@proxy:8080"); strings.Contains(got, "bimat") {
		t.Errorf("mật khẩu proxy lọt vào nhật ký: %s", got)
	}
}

func TestModelCuaNguonRiengBiDanhVaTrungChuHoa(t *testing.T) {
	base := ProviderInput{Name: "N", Dialect: DialectOpenAI, BaseURL: "https://x/v1"}
	in := base
	in.Models = []catalog.ConfigModel{{Name: "", Alias: "emb-nho"}}
	if err := validateProviderInput(&in); err == nil || !strings.Contains(err.Error(), "emb-nho") {
		t.Errorf("bí danh không tên model phải bị từ chối: %v", err)
	}
	in = base
	in.Models = []catalog.ConfigModel{{Name: "a", Alias: "Emb"}, {Name: "emb"}}
	if err := validateProviderInput(&in); err == nil {
		t.Error("tên khách gọi trùng khác chữ hoa phải bị từ chối")
	}
	in = base
	in.Models = []catalog.ConfigModel{{Name: "models/text-embedding-004", Alias: "emb"}, {}}
	if err := validateProviderInput(&in); err != nil || len(in.Models) != 1 || in.Models[0].Name != "text-embedding-004" {
		t.Errorf("hàng trống bỏ, tiền tố models/ bỏ: %v %+v", err, in.Models)
	}
}

func TestServeTuDoDaGiaoThucKhiStatePending(t *testing.T) {
	cases := []struct {
		ten     string
		model   string
		okPath  string
		okProto string
		okBody  string
	}{
		{
			ten:     "Voyage multimodal ở StatePending tự dò sang /multimodalembeddings",
			model:   "voyage-multimodal-3.5",
			okPath:  "/v1/multimodalembeddings",
			okProto: ProtocolMultimodal,
			okBody:  `{"data":[{"index":0,"embedding":[0.1,0.2,0.3]}],"usage":{"total_tokens":5}}`,
		},
		{
			ten:     "Voyage contextual ở StatePending tự dò sang /contextualizedembeddings",
			model:   "voyage-context-4",
			okPath:  "/v1/contextualizedembeddings",
			okProto: ProtocolContextual,
			okBody:  `{"data":[{"index":0,"data":[{"embedding":[0.4,0.5]}]}],"usage":{"total_tokens":7}}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.ten, func(t *testing.T) {
			var openAICalls atomic.Int32
			var targetCalls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/v1/embeddings":
					openAICalls.Add(1)
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"error":{"message":"Model ` + tc.model + ` is not supported by this endpoint"}}`))
				case tc.okPath:
					targetCalls.Add(1)
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(tc.okBody))
				default:
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte(`{"error":{"message":"not found"}}`))
				}
			}))
			defer srv.Close()

			db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
			if err != nil {
				t.Fatalf("mở db: %v", err)
			}
			defer func() { _ = db.Close() }()

			svc := New(db, nil, nil)
			svc.Secret = make([]byte, 32)
			saved, err := svc.SaveProvider(ProviderInput{
				Name:    "Voyage Test",
				Dialect: DialectOpenAI,
				BaseURL: srv.URL + "/v1",
				APIKey:  "pa-test-key-1234567890",
				Models:  []catalog.ConfigModel{{Name: tc.model}},
			})
			if err != nil {
				t.Fatalf("SaveProvider: %v", err)
			}
			now := store.Now()
			if _, err := db.SQL().Exec(`
				INSERT INTO extra_targets (kind, unit_id, model, upstream, provider, dialect, detected_by, enabled, state, state_at, seen_at)
				VALUES ('embed',?,?,?,?,?,?,1,?,?,?)`,
				saved.ID, tc.model, tc.model, saved.Provider, DialectOpenAI, DetectedByOwn, StatePending, now, now); err != nil {
				t.Fatalf("insert extra_targets: %v", err)
			}

			req, err := parseEmbedRequest([]byte(`{"model":"` + tc.model + `","input":["xin chào"]}`))
			if err != nil {
				t.Fatalf("parseEmbedRequest: %v", err)
			}

			// Lượt đầu tiên khi đang StatePending phải tự dò sang đúng giao thức và trả 200 ngay.
			out1 := svc.serve(context.Background(), req, nil, "kh-test")
			if !out1.result.Delivered || out1.result.HTTPStatus != http.StatusOK {
				t.Fatalf("lượt 1 thất bại: status=%d code=%s msg=%q", out1.result.HTTPStatus, out1.code, out1.message)
			}
			if !strings.Contains(out1.result.ResponseNote, "qua "+tc.okProto) {
				t.Errorf("lượt 1 không ghi đúng giao thức %s: %q", tc.okProto, out1.result.ResponseNote)
			}
			if openAICalls.Load() != 1 || targetCalls.Load() != 1 {
				t.Errorf("số lần gọi lượt 1 bất thường: openai=%d target=%d", openAICalls.Load(), targetCalls.Load())
			}

			var state string
			if err := db.SQL().QueryRow(`SELECT state FROM extra_targets WHERE kind = 'embed' AND unit_id = ? AND model = ?`, saved.ID, tc.model).Scan(&state); err != nil {
				t.Fatalf("đọc state: %v", err)
			}
			if state != StateOK {
				t.Errorf("embed_targets.state sau lượt 1 = %q, muốn %q", state, StateOK)
			}

			// Lượt thứ hai phải đi thẳng vào giao thức đã xác nhận, không gọi lại /v1/embeddings.
			out2 := svc.serve(context.Background(), req, nil, "kh-test")
			if !out2.result.Delivered || out2.result.HTTPStatus != http.StatusOK {
				t.Fatalf("lượt 2 thất bại: status=%d msg=%q", out2.result.HTTPStatus, out2.message)
			}
			if openAICalls.Load() != 1 || targetCalls.Load() != 2 {
				t.Errorf("lượt 2 gọi thừa /v1/embeddings: openai=%d target=%d", openAICalls.Load(), targetCalls.Load())
			}
		})
	}
}

func TestServeKhuDiaChiNoiBoKhiLoiKetNoi(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatalf("mở db: %v", err)
	}
	defer func() { _ = db.Close() }()

	svc := New(db, nil, nil)
	svc.Secret = make([]byte, 32)
	saved, err := svc.SaveProvider(ProviderInput{
		Name:    "Local Closed",
		Dialect: DialectOpenAI,
		BaseURL: "http://127.0.0.1:1/v1",
		APIKey:  "sk-proj-secret1234567890abcdef",
		Models:  []catalog.ConfigModel{{Name: "text-embedding-local"}},
	})
	if err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}
	now := store.Now()
	if _, err := db.SQL().Exec(`
		INSERT INTO extra_targets (kind, unit_id, model, upstream, provider, dialect, detected_by, enabled, state, state_at, seen_at)
		VALUES ('embed',?,?,?,?,?,?,1,?,?,?)`,
		saved.ID, "text-embedding-local", "text-embedding-local", saved.Provider, DialectOpenAI, DetectedByOwn, StatePending, now, now); err != nil {
		t.Fatalf("insert extra_targets: %v", err)
	}
	req, err := parseEmbedRequest([]byte(`{"model":"text-embedding-local","input":["ping"]}`))
	if err != nil {
		t.Fatalf("parseEmbedRequest: %v", err)
	}
	out := svc.serve(context.Background(), req, nil, "kh-test")
	if out.result.Delivered {
		t.Fatalf("mong lỗi kết nối, lại trả Delivered=true")
	}
	for _, bad := range []string{"127.0.0.1", "http://", ":1"} {
		if strings.Contains(out.message, bad) || strings.Contains(out.result.Error, bad) {
			t.Errorf("câu lỗi embed còn lộ %q: msg=%q err=%q", bad, out.message, out.result.Error)
		}
	}
}

func TestServeNhanhTienQuetKhongSinhHangMoCoiProtocols(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/embeddings":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Model voyage-context-4 is not supported by this endpoint"}}`))
		case "/v1/contextualizedembeddings":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"data":[{"index":0,"data":[{"embedding":[0.4,0.5]}]}],"usage":{"total_tokens":7}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"message":"not found"}}`))
		}
	}))
	defer srv.Close()

	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatalf("mở db: %v", err)
	}
	defer func() { _ = db.Close() }()

	svc := New(db, nil, nil)
	svc.Secret = make([]byte, 32)
	if _, err := svc.SaveProvider(ProviderInput{
		Name:    "Voyage PreScan",
		Dialect: DialectOpenAI,
		BaseURL: srv.URL + "/v1",
		APIKey:  "pa-test-key-1234567890",
		Models:  []catalog.ConfigModel{{Name: "voyage-context-4"}},
	}); err != nil {
		t.Fatalf("SaveProvider: %v", err)
	}
	// Cố ý KHÔNG chèn hàng vào embed_targets (mô phỏng nhánh dự phòng tiền-quét).
	req, err := parseEmbedRequest([]byte(`{"model":"voyage-context-4","input":["xin chào"]}`))
	if err != nil {
		t.Fatalf("parseEmbedRequest: %v", err)
	}
	out := svc.serve(context.Background(), req, nil, "kh-test")
	if !out.result.Delivered || out.result.HTTPStatus != http.StatusOK {
		t.Fatalf("nhánh tiền-quét phải phục vụ 200: status=%d msg=%q", out.result.HTTPStatus, out.message)
	}
	if !strings.Contains(out.result.ResponseNote, "qua contextual") {
		t.Errorf("nhánh tiền-quét không dò đúng giao thức contextual: %q", out.result.ResponseNote)
	}
	var orphanCount int
	if err := db.SQL().QueryRow(`SELECT COUNT(*) FROM extra_protocols WHERE kind = 'embed'`).Scan(&orphanCount); err != nil {
		t.Fatalf("đếm embed_protocols: %v", err)
	}
	if orphanCount != 0 {
		t.Fatalf("QA-73-1: nhánh tiền-quét để lại %d hàng mồ côi trong embed_protocols", orphanCount)
	}
}
