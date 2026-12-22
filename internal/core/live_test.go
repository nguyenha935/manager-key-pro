package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/nguyenha935/manager-key-pro/internal/live"
	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// googleGiả là máy chủ Gemini Live giả: trả setupComplete, rồi mỗi clientContent
// một lượt gồm âm thanh, lời đọc, và khung turnComplete mang usageMetadata,
// đúng hình dạng đo được trên Google ngày 2026-11-06.
type googleGiả struct {
	t       *testing.T
	srv     *httptest.Server
	wantKey string
	handle  string
	reject  int // mã HTTP trả ở bắt tay, 0 là nhận
	// cut: gửi âm thanh của lượt rồi đóng phiên 1011, không báo turnComplete.
	cut bool
	// late: gửi thêm một đoạn lời đọc SAU khung turnComplete.
	late bool
	// proactive: ngay sau turnComplete của lượt một, model tự nói tiếp.
	proactive bool
	// phát: từ lượt thứ hai, gửi thêm đoạn âm thanh này rồi chờ chờKhai mới báo
	// turnComplete kèm số liệu, như Google chờ khách nghe hết.
	phát    string
	chờKhai time.Duration
	// gọiHàm: trả lời bằng một lời gọi công cụ mang chữ này trong đối số, rồi chờ
	// kết quả công cụ. Số liệu chỉ tới sau kết quả ấy.
	gọiHàm   string
	prompt   int64
	response int64

	mu       sync.Mutex
	setups   []string // model trong setup nhận được
	inputs   int      // số clientContent nhận được
	queries  []string // chuỗi truy vấn của mọi lần bắt tay
	badKeys  int
	sessions int
}

func dựngGoogleGiả(t *testing.T, key string) *googleGiả {
	t.Helper()
	g := &googleGiả{t: t, wantKey: key, prompt: 548, response: 25}
	g.srv = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *googleGiả) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.queries = append(g.queries, r.URL.RawQuery)
	reject := g.reject
	if r.Header.Get("X-Goog-Api-Key") != g.wantKey {
		g.badKeys++
		reject = http.StatusForbidden
	}
	g.mu.Unlock()
	if reject != 0 {
		http.Error(w, "từ chối", reject)
		return
	}
	if !strings.HasSuffix(r.URL.Path, live.Path("v1beta")) {
		http.Error(w, "sai đường", http.StatusNotFound)
		return
	}
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = c.CloseNow() }()
	// Google nhận khung lớn (âm thanh, hình ảnh); trần mặc định 32 KB của thư
	// viện thì không.
	c.SetReadLimit(16 << 20)
	g.mu.Lock()
	g.sessions++
	g.mu.Unlock()
	ctx := context.Background()
	_, data, err := c.Read(ctx)
	if err != nil {
		return
	}
	var setup struct {
		Setup struct {
			Model string `json:"model"`
		} `json:"setup"`
	}
	_ = json.Unmarshal(data, &setup)
	g.mu.Lock()
	g.setups = append(g.setups, setup.Setup.Model)
	g.mu.Unlock()
	_ = c.Write(ctx, websocket.MessageText, []byte(`{"setupComplete":{}}`))
	if g.handle != "" {
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"sessionResumptionUpdate":{"newHandle":"`+g.handle+`","resumable":true}}`))
	}
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		if s := string(data); !strings.Contains(s, "clientContent") && !strings.Contains(s, "client_content") {
			continue
		}
		g.mu.Lock()
		turn := g.inputs
		g.inputs++
		g.mu.Unlock()
		if g.gọiHàm != "" {
			_ = c.Write(ctx, websocket.MessageText, []byte(`{"toolCall":{"functionCalls":[{"id":"c1","name":"ghi_tep","args":{"noi_dung":"`+g.gọiHàm+`"}}]}}`))
			continue
		}
		_ = c.Write(ctx, websocket.MessageBinary, []byte(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"mimeType":"audio/pcm;rate=24000","data":"AAAA"}}]}}}`))
		if g.cut {
			_ = c.Close(websocket.StatusInternalError, "Internal error encountered.")
			return
		}
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"serverContent":{"outputTranscription":{"text":"Xin chào"}}}`))
		if g.phát != "" && turn > 0 {
			_ = c.Write(ctx, websocket.MessageBinary, []byte(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"mimeType":"audio/pcm;rate=24000","data":"`+g.phát+`"}}]}}}`))
		}
		_ = c.Write(ctx, websocket.MessageText, []byte(`{"serverContent":{"generationComplete":true}}`))
		if g.phát != "" && turn > 0 {
			time.Sleep(g.chờKhai)
		}
		// Tổng KHÔNG gồm suy nghĩ, đúng như Google khai cho Live. Lượt hai
		// khai thêm phần đệm (nằm trong promptTokenCount) và token lời nhắc
		// dùng công cụ (nằm ngoài).
		prompt := g.prompt + int64(turn)*45
		extra := ""
		if turn > 0 {
			extra = `,"cachedContentTokenCount":100,"toolUsePromptTokenCount":10`
		}
		usage := fmt.Sprintf(`{"serverContent":{"turnComplete":true},"usageMetadata":{"promptTokenCount":%d,"responseTokenCount":%d,"totalTokenCount":%d,"promptTokensDetails":[{"modality":"TEXT","tokenCount":306},{"modality":"AUDIO","tokenCount":%d}],"responseTokensDetails":[{"modality":"AUDIO","tokenCount":%d}],"thoughtsTokenCount":32%s}}`,
			prompt, g.response, prompt+g.response, prompt-306, g.response, extra)
		_ = c.Write(ctx, websocket.MessageText, []byte(usage))
		if g.late {
			time.Sleep(g.chờKhai)
			_ = c.Write(ctx, websocket.MessageText, []byte(`{"serverContent":{"outputTranscription":{"text":" muộn"}}}`))
		}
		if g.proactive && turn == 0 {
			_ = c.Write(ctx, websocket.MessageBinary, []byte(`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"mimeType":"audio/pcm;rate=24000","data":"CCCC"}}]}}}`))
		}
	}
}

func (g *googleGiả) url() string { return g.srv.URL }

func (g *googleGiả) snapshot() (setups []string, inputs, sessions, badKeys int, queries []string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.setups...), g.inputs, g.sessions, g.badKeys, append([]string(nil), g.queries...)
}

// liveKhối là một khối gemini-api-key trong config.yaml thử.
type liveKhối struct {
	key, base string
	priority  int
}

func viếtConfigLive(t *testing.T, khối ...liveKhối) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("gemini-api-key:\n")
	for _, k := range khối {
		fmt.Fprintf(&b, "  - api-key: %s\n    base-url: %s\n    priority: %d\n    models:\n      - name: gemini-3.8-live\n        alias: Gemini 3.8 Live\n", k.key, k.base, k.priority)
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// cổngLive dựng đường Live trên một cổng có hạn đọc và ghi NGẮN, cùng kiểu
// cổng người dùng thật (30 giây): một phiên sống lâu hơn hạn ấy chứng minh
// hạn đã được gỡ khỏi kết nối đã nâng cấp.
func cổngLive(t *testing.T, h *harness, cfg string) (*live.Service, string) {
	t.Helper()
	svc := live.New(h.db, h.engine, func() string { return cfg })
	mux := http.NewServeMux()
	for _, p := range live.Routes() {
		mux.Handle("GET "+p, svc)
	}
	srv := httptest.NewUnstartedServer(mux)
	srv.Config.ReadTimeout = 300 * time.Millisecond
	srv.Config.WriteTimeout = 300 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)
	t.Cleanup(svc.Close)
	return svc, "ws" + strings.TrimPrefix(srv.URL, "http") + live.Path("v1beta")
}

func (h *harness) giáLive() {
	h.t.Helper()
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, reasoning_per_mtok,
			cache_read_per_mtok, cache_write_per_mtok, per_call_credit, hold_multiplier, origin, updated_at)
		VALUES ('gemini-3.8-live', 2000000, 8000000, 8000000, 1000000, 0, NULL, NULL, 'admin', ?)`, store.Now()); err != nil {
		h.t.Fatalf("đặt giá Live: %v", err)
	}
}

func nối(t *testing.T, url string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatalf("nối đường Live: %v", err)
	}
	t.Cleanup(func() { _ = c.CloseNow() })
	return c
}

func gửi(t *testing.T, c *websocket.Conn, msg string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
		t.Fatalf("gửi %s: %v", msg, err)
	}
}

// đọcTới đọc tới khi gặp khung chứa chuỗi cần tìm. Trả lỗi đóng nếu phiên đóng.
func đọcTới(t *testing.T, c *websocket.Conn, want string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			return err
		}
		if strings.Contains(string(data), want) {
			return nil
		}
	}
}

const setupLive = `{"setup":{"model":"models/gemini-3.8-live","generationConfig":{"responseModalities":["AUDIO"]}}}`
const hỏiLive = `{"clientContent":{"turns":[{"role":"user","parts":[{"text":"chào"}]}],"turnComplete":true}}`

type hàngLive struct {
	id, model, outcome, code string
	uncached, cacheRead, out int64
	reasoning, cost          int64
	note, source             string
}

func (h *harness) hàngLive() []hàngLive {
	h.t.Helper()
	rows, err := h.db.SQL().Query(`
		SELECT r.request_id, r.model_requested, r.outcome, r.error_code,
		       COALESCE(s.uncached_input, 0), COALESCE(s.cache_read, 0), COALESCE(s.output, 0),
		       COALESCE(s.reasoning, 0), COALESCE(s.cost_micro, 0),
		       COALESCE(s.token_note, ''), COALESCE(s.token_source, '')
		  FROM requests r LEFT JOIN settlements s ON s.request_id = r.request_id
		 WHERE r.kind = 'live' ORDER BY r.started_at, r.rowid`)
	if err != nil {
		h.t.Fatalf("đọc hàng Live: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var out []hàngLive
	for rows.Next() {
		var r hàngLive
		if err := rows.Scan(&r.id, &r.model, &r.outcome, &r.code, &r.uncached, &r.cacheRead,
			&r.out, &r.reasoning, &r.cost, &r.note, &r.source); err != nil {
			h.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

// chờHàng chờ tới khi đủ n hàng Live đã chốt: lượt chốt chạy sau khi khung
// cuối đã tới khách.
func (h *harness) chờHàng(n int) []hàngLive {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		rows := h.hàngLive()
		done := 0
		for _, r := range rows {
			if r.outcome != "" {
				done++
			}
		}
		if done >= n || time.Now().After(deadline) {
			return rows
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Hai lượt của một phiên thành hai request, mỗi request chốt đúng lời khai của
// lượt ấy, tên model gửi Google là tên gốc, và khoá của khách không đi tiếp.
func TestLiveMoiLuotLaMotRequest(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(1_000_000_000)
	g := dựngGoogleGiả(t, "khoa-google-1")
	_, url := cổngLive(t, h, viếtConfigLive(t, liveKhối{key: "khoa-google-1", base: g.url()}))

	c := nối(t, url+"?key="+h.plaintext)
	gửi(t, c, setupLive)
	if err := đọcTới(t, c, "setupComplete"); err != nil {
		t.Fatalf("không nhận setupComplete: %v", err)
	}
	// Lượt một: âm thanh trực tiếp từng gói rồi mới tới lời hỏi. Mọi gói đều
	// thuộc lượt đang mở, không gói nào được mở thêm hàng request.
	gửi(t, c, `{"realtimeInput":{"audio":{"mimeType":"audio/pcm;rate=16000","data":"AAAA"}}}`)
	gửi(t, c, `{"realtimeInput":{"audio":{"mimeType":"audio/pcm;rate=16000","data":"BBBB"}}}`)
	gửi(t, c, hỏiLive)
	if err := đọcTới(t, c, "turnComplete"); err != nil {
		t.Fatalf("lượt 1: %v", err)
	}
	// Quá hạn đọc/ghi 300 ms của cổng: kết nối vẫn phải sống.
	time.Sleep(400 * time.Millisecond)
	// Lượt hai mở bằng lời hỏi kèm 120 KB âm thanh base64. Đo thân này thì
	// phép kiểm chéo thấy hàng trăm byte một token và THAY lời khai của
	// Google bằng một ước lượng.
	gửi(t, c, `{"clientContent":{"turns":[{"role":"user","parts":[{"inlineData":{"mimeType":"audio/pcm;rate=16000","data":"`+strings.Repeat("QUFB", 40_000)+`"}}]}],"turnComplete":true}}`)
	if err := đọcTới(t, c, "turnComplete"); err != nil {
		t.Fatalf("lượt 2: %v", err)
	}
	time.Sleep(400 * time.Millisecond)
	_ = c.Close(websocket.StatusNormalClosure, "")

	rows := h.chờHàng(2)
	if len(rows) != 2 {
		t.Fatalf("muốn 2 hàng request cho 2 lượt, có %d: %+v", len(rows), rows)
	}
	// Giá 2 vào, 1 đệm đọc, 8 ra, 8 suy luận micro một token.
	// Lượt một: 548×2 + 25×8 + 32×8 = 1.552.
	// Lượt hai: vào 593 + 10 công cụ, trong đó 100 đệm, nên phần tươi 503:
	// 503×2 + 100×1 + 25×8 + 32×8 = 1.562.
	for i, want := range []struct{ in, cache, cost int64 }{{548, 0, 1552}, {503, 100, 1562}} {
		r := rows[i]
		if r.outcome != "ok" || r.uncached != want.in || r.cacheRead != want.cache || r.out != 25 || r.reasoning != 32 || r.cost != want.cost {
			t.Errorf("lượt %d: %+v, muốn ok, vào tươi %d, đệm %d, ra 25, suy luận 32, %d micro", i+1, r, want.in, want.cache, want.cost)
		}
		if r.source != "upstream" {
			t.Errorf("lượt %d: nguồn token %q, muốn upstream (lời khai được tin nguyên văn)", i+1, r.source)
		}
		if !strings.Contains(r.note, "AUDIO") {
			t.Errorf("lượt %d: ghi chú dòng chốt không nói phần âm thanh: %q", i+1, r.note)
		}
		if r.model != "Gemini 3.8 Live" {
			t.Errorf("lượt %d: model %q, muốn tên máy chủ phục vụ (alias)", i+1, r.model)
		}
	}
	setups, inputs, _, badKeys, queries := g.snapshot()
	if len(setups) != 1 || setups[0] != "models/gemini-3.8-live" || inputs != 2 {
		t.Errorf("Google nhận setup %v và %d lượt hỏi", setups, inputs)
	}
	if badKeys != 0 {
		t.Errorf("%d lần bắt tay không mang khoá khai trong config.yaml", badKeys)
	}
	for _, q := range queries {
		if strings.Contains(q, h.plaintext) || strings.Contains(q, "key=") {
			t.Errorf("khoá lọt vào địa chỉ gọi Google: %q", q)
		}
	}
}

// Hết hạn mức sau lượt đầu thì lượt sau bị từ chối TRƯỚC khi tới nhà cung cấp,
// và khách nhận mã đóng kèm lý do.
func TestLiveHetHanMucDongPhienTruocKhiGoi(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(1_000_000)
	g := dựngGoogleGiả(t, "khoa-google-1")
	g.prompt = 600_000 // 1,2 triệu micro: cạn gói ngay lượt đầu
	_, url := cổngLive(t, h, viếtConfigLive(t, liveKhối{key: "khoa-google-1", base: g.url()}))

	c := nối(t, url+"?key="+h.plaintext)
	gửi(t, c, setupLive)
	if err := đọcTới(t, c, "setupComplete"); err != nil {
		t.Fatal(err)
	}
	gửi(t, c, hỏiLive)
	if err := đọcTới(t, c, "turnComplete"); err != nil {
		t.Fatal(err)
	}
	h.chờHàng(1)
	gửi(t, c, hỏiLive)
	err := đọcTới(t, c, "turnComplete")
	var ce websocket.CloseError
	if !errors.As(err, &ce) || ce.Code != websocket.StatusPolicyViolation || !strings.Contains(ce.Reason, "quota_exhausted") {
		t.Fatalf("lượt hai phải bị đóng 1008 quota_exhausted, nhận %v", err)
	}
	if _, inputs, _, _, _ := g.snapshot(); inputs != 1 {
		t.Errorf("Google nhận %d lượt hỏi, muốn 1: lượt bị từ chối vẫn đi tiếp", inputs)
	}
}

// Credential đầu từ chối ở bắt tay thì phiên nối bằng credential kế, và
// credential hỏng nghỉ.
func TestLiveCredentialHongThuCredentialKe(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(1_000_000_000)
	hỏng := dựngGoogleGiả(t, "khoa-hong")
	hỏng.reject = http.StatusForbidden
	tốt := dựngGoogleGiả(t, "khoa-tot")
	_, url := cổngLive(t, h, viếtConfigLive(t,
		liveKhối{key: "khoa-hong", base: hỏng.url(), priority: 10},
		liveKhối{key: "khoa-tot", base: tốt.url(), priority: 0}))

	c := nối(t, url+"?key="+h.plaintext)
	gửi(t, c, setupLive)
	if err := đọcTới(t, c, "setupComplete"); err != nil {
		t.Fatalf("không nối được qua credential kế: %v", err)
	}
	gửi(t, c, hỏiLive)
	if err := đọcTới(t, c, "turnComplete"); err != nil {
		t.Fatal(err)
	}
	if _, inputs, _, _, _ := tốt.snapshot(); inputs != 1 {
		t.Errorf("credential tốt nhận %d lượt, muốn 1", inputs)
	}
}

// Setup thứ hai giữa phiên đổi được model, tức lách giá và danh sách model của
// key: phiên phải đóng và setup ấy không tới nhà cung cấp.
func TestLiveSetupThuHaiBiChan(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(1_000_000_000)
	g := dựngGoogleGiả(t, "khoa-google-1")
	_, url := cổngLive(t, h, viếtConfigLive(t, liveKhối{key: "khoa-google-1", base: g.url()}))

	c := nối(t, url+"?key="+h.plaintext)
	gửi(t, c, setupLive)
	if err := đọcTới(t, c, "setupComplete"); err != nil {
		t.Fatal(err)
	}
	gửi(t, c, `{"setup":{"model":"models/gemini-3.5-pro"}}`)
	err := đọcTới(t, c, "không bao giờ có")
	var ce websocket.CloseError
	if !errors.As(err, &ce) || ce.Code != websocket.StatusPolicyViolation {
		t.Fatalf("setup thứ hai phải bị đóng 1008, nhận %v", err)
	}
	if setups, _, _, _, _ := g.snapshot(); len(setups) != 1 {
		t.Errorf("Google nhận %d setup, muốn 1", len(setups))
	}
}

// Key lạ bị từ chối bằng HTTP 401 trước khi nâng cấp kết nối.
func TestLiveKeyLaTuChoiTruocKhiNangCap(t *testing.T) {
	h := newHarness(t)
	g := dựngGoogleGiả(t, "khoa-google-1")
	_, url := cổngLive(t, h, viếtConfigLive(t, liveKhối{key: "khoa-google-1", base: g.url()}))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx, url+"?key=sk-khong-co", nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("muốn 401 trước khi nâng cấp, nhận %v %v", resp, err)
	}
	if _, _, sessions, _, _ := g.snapshot(); sessions != 0 {
		t.Errorf("key lạ vẫn mở %d phiên tới Google", sessions)
	}
}

// Plugin tắt khi một lượt đang dở: khách nhận 1012, lượt dở chốt thành lỗi hệ
// thống và không thu đồng nào.
func TestLiveTatPluginKhongThuLuotDo(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(1_000_000_000)
	g := dựngGoogleGiả(t, "khoa-google-1")
	svc, url := cổngLive(t, h, viếtConfigLive(t, liveKhối{key: "khoa-google-1", base: g.url()}))

	c := nối(t, url+"?key="+h.plaintext)
	gửi(t, c, setupLive)
	if err := đọcTới(t, c, "setupComplete"); err != nil {
		t.Fatal(err)
	}
	h.engine.Flush()
	// Đóng trên luồng riêng: Close chờ khách trả khung đóng, và khách ở đây
	// chỉ đọc được khi luồng này rảnh.
	closed := make(chan struct{})
	go func() { svc.Close(); close(closed) }()
	err := đọcTới(t, c, "không bao giờ có")
	<-closed
	var ce websocket.CloseError
	if !errors.As(err, &ce) || ce.Code != websocket.StatusServiceRestart {
		t.Fatalf("muốn 1012 khi plugin tắt, nhận %v", err)
	}
	rows := h.chờHàng(1)
	if len(rows) != 1 || rows[0].code != "plugin_restarted" || rows[0].cost != 0 {
		t.Fatalf("lượt dở phải chốt plugin_restarted, 0 đồng: %+v", rows)
	}
}

// Handle nối lại phiên chỉ dùng được trên khoá đã cấp nó: phiên nối lại phải đi
// đúng credential ấy, dù bộ chọn thường ưu tiên credential khác.
func TestLiveNoiLaiDiDungCredential(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(1_000_000_000)
	a := dựngGoogleGiả(t, "khoa-a")
	a.handle = "handle-cua-a"
	b := dựngGoogleGiả(t, "khoa-b")
	// a ưu tiên cao để phiên đầu đi a, rồi đảo ưu tiên: phiên nối lại vẫn phải
	// về a vì handle là của a.
	cfg := viếtConfigLive(t, liveKhối{key: "khoa-a", base: a.url(), priority: 10}, liveKhối{key: "khoa-b", base: b.url(), priority: 0})
	_, url := cổngLive(t, h, cfg)

	c := nối(t, url+"?key="+h.plaintext)
	gửi(t, c, setupLive)
	if err := đọcTới(t, c, "sessionResumptionUpdate"); err != nil {
		t.Fatal(err)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")

	cfg2 := viếtConfigLive(t, liveKhối{key: "khoa-a", base: a.url(), priority: 0}, liveKhối{key: "khoa-b", base: b.url(), priority: 10})
	if err := os.Rename(cfg2, cfg); err != nil {
		t.Fatal(err)
	}
	c2 := nối(t, url+"?key="+h.plaintext)
	gửi(t, c2, `{"setup":{"model":"models/gemini-3.8-live","sessionResumption":{"handle":"handle-cua-a"}}}`)
	if err := đọcTới(t, c2, "setupComplete"); err != nil {
		t.Fatal(err)
	}
	if _, _, sa, _, _ := a.snapshot(); sa != 2 {
		t.Errorf("credential cấp handle nhận %d phiên, muốn 2", sa)
	}
	if _, _, sb, _, _ := b.snapshot(); sb != 0 {
		t.Errorf("phiên nối lại đi nhầm credential khác (%d phiên)", sb)
	}
}

// Tiến trình chết khi lượt embeddings và lượt Live đang chạy: lần khởi động
// sau phải đóng cả hai và hoàn phần giữ chỗ, như lượt chat.
func TestKhoiDongLaiDongCaHangEmbedVaLive(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(10_000_000)
	for _, r := range []struct{ id, path, model string }{
		{"emb-treo", "/v1/embeddings", testModel},
		{"live-treo", live.Path("v1beta"), "Gemini 3.8 Live"},
	} {
		adm := h.engine.AdmitDirect(request.InterceptPayload{
			RequestID: r.id, SourceFormat: "gemini", Model: r.model, RequestedModel: r.model,
			Headers: map[string][]string{"X-Api-Key": {h.plaintext}}, Body: []byte(`{}`),
			Metadata: map[string]any{"request_path": r.path},
		})
		if !adm.Admitted {
			t.Fatalf("%s không qua cổng nhận: %+v", r.id, adm.Refusal)
		}
	}
	for _, id := range []string{"emb-treo", "live-treo"} {
		if got := h.holdStatus(id); got != "open" {
			t.Fatalf("%s: phần giữ chỗ %q, muốn open: phép kiểm không đo gì", id, got)
		}
	}
	h.engine = &request.Engine{
		DB:       h.db,
		Ledger:   money.Ledger{Quota: quotaAdapter{db: h.db}, Wallet: walletAdapter{}},
		Gate:     gateAdapter{db: h.db, served: func(string) (bool, bool) { return true, true }},
		Served:   alwaysServed{},
		Settings: settingsAdapter{db: h.db},
	}
	n, err := h.engine.CloseOrphans()
	if err != nil || n != 2 {
		t.Fatalf("đóng được %d hàng treo (lỗi %v), muốn 2", n, err)
	}
	for _, id := range []string{"emb-treo", "live-treo"} {
		if row := h.requestRow(id); row.ErrorCode != "plugin_restarted" {
			t.Errorf("%s: mã lỗi %q, muốn plugin_restarted", id, row.ErrorCode)
		}
	}
	if got := h.usedAmount(); got != 0 {
		t.Fatalf("phần giữ chỗ chưa được hoàn: còn %d", got)
	}
	for _, id := range []string{"emb-treo", "live-treo"} {
		if got := h.holdStatus(id); got != "released" {
			t.Errorf("%s: phần giữ chỗ %q sau khi khởi động lại, muốn released", id, got)
		}
	}
}

// Nhà cung cấp đóng phiên giữa lượt, sau khi khách đã nhận âm thanh mà chưa có
// lời khai nào: lượt ấy là "đứt sau khi đã có đầu ra", mã đóng của Google tới
// khách nguyên văn, và chiều vào KHÔNG bị ước lượng từ độ dài khung mở lượt.
func TestLiveDutGiuaLuotKhongUocLuongTuThan(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(1_000_000_000)
	g := dựngGoogleGiả(t, "khoa-google-1")
	g.cut = true
	_, url := cổngLive(t, h, viếtConfigLive(t, liveKhối{key: "khoa-google-1", base: g.url()}))

	c := nối(t, url+"?key="+h.plaintext)
	gửi(t, c, `{"setup":{"model":"models/gemini-3.8-live","systemInstruction":{"parts":[{"text":"`+strings.Repeat("Hãy trả lời thật ngắn gọn. ", 400)+`"}]}}}`)
	if err := đọcTới(t, c, "setupComplete"); err != nil {
		t.Fatal(err)
	}
	gửi(t, c, hỏiLive)
	err := đọcTới(t, c, "turnComplete")
	var ce websocket.CloseError
	if !errors.As(err, &ce) || ce.Code != websocket.StatusInternalError || ce.Reason != "Internal error encountered." {
		t.Fatalf("khách phải nhận nguyên mã đóng của Google, nhận %v", err)
	}
	rows := h.chờHàng(1)
	if len(rows) != 1 || rows[0].outcome != "canceled" || rows[0].code != "interrupted_after_output" {
		t.Fatalf("muốn một lượt đứt sau khi đã có đầu ra: %+v", rows)
	}
	// Chiều vào chỉ gồm chữ khách gửi TRONG lượt ("chào", một token), không gồm
	// 10.000 ký tự của khung setup. Chiều ra là mẩu âm thanh khách đã nhận.
	if rows[0].uncached != 1 || rows[0].out != 1 {
		t.Errorf("chiều vào bị ước lượng từ khung mở lượt, hoặc chiều ra không tính: %+v", rows[0])
	}
}

// TestLiveCupMayTruocKhiKhaiSoVanTinhTien: khách nghe hết câu trả lời rồi cúp
// máy trước khung turnComplete, chỗ duy nhất mang số liệu. Bản trước chốt 0
// token, 0 đồng, 0 lượt, và làm thế được mãi.
func TestLiveCupMayTruocKhiKhaiSoVanTinhTien(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(1_000_000_000)
	g := dựngGoogleGiả(t, "khoa-google-1")
	// Bốn giây PCM 24 kHz 16 bit: 4 × 48.000 byte.
	g.phát, g.chờKhai = base64.StdEncoding.EncodeToString(make([]byte, 4*48_000)), 2*time.Second
	_, url := cổngLive(t, h, viếtConfigLive(t, liveKhối{key: "khoa-google-1", base: g.url()}))
	c := nối(t, url+"?key="+h.plaintext)
	c.SetReadLimit(1 << 20)
	gửi(t, c, setupLive)
	if err := đọcTới(t, c, "setupComplete"); err != nil {
		t.Fatal(err)
	}
	gửi(t, c, hỏiLive)
	if err := đọcTới(t, c, "turnComplete"); err != nil {
		t.Fatal(err)
	}
	gửi(t, c, hỏiLive)
	if err := đọcTới(t, c, "generationComplete"); err != nil {
		t.Fatal(err)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")

	rows := h.chờHàng(2)
	if len(rows) != 2 {
		t.Fatalf("muốn 2 lượt, có %+v", rows)
	}
	// 25 token một giây âm thanh; ngữ cảnh là lời khai của lượt một, 548 + 25,
	// cộng một token cho chữ "chào" khách gửi.
	r := rows[1]
	if r.out != 100 || r.uncached != 574 || r.cost != 574*2+100*8 || r.source != "estimated" {
		t.Errorf("lượt cúp máy phải tính 574 vào, 100 ra, có %+v", r)
	}
	if !strings.Contains(r.note, "4.0 giây âm thanh") {
		t.Errorf("ghi chú không nói đo từ đâu: %q", r.note)
	}
}

// TestLiveCupMaySauLoiGoiCongCuVanTinhTien: khách nhận lời gọi công cụ rồi cúp máy,
// không gửi kết quả. Đối số là chữ model đã sinh, nên lượt ấy tính theo độ dài của nó.
func TestLiveCupMaySauLoiGoiCongCuVanTinhTien(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(1_000_000_000)
	g := dựngGoogleGiả(t, "khoa-google-1")
	g.gọiHàm = strings.Repeat("abcde ", 6_500)
	_, url := cổngLive(t, h, viếtConfigLive(t, liveKhối{key: "khoa-google-1", base: g.url()}))
	c := nối(t, url+"?key="+h.plaintext)
	c.SetReadLimit(1 << 20)
	gửi(t, c, setupLive)
	gửi(t, c, hỏiLive)
	if err := đọcTới(t, c, "toolCall"); err != nil {
		t.Fatal(err)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")

	rows := h.chờHàng(1)
	if len(rows) != 1 {
		t.Fatalf("muốn 1 lượt, có %+v", rows)
	}
	// 39.000 ký tự với 2,8 ký tự một token là 13.928, cộng vài chục ký tự khung JSON.
	if r := rows[0]; r.out < 13_928 || r.out > 13_928+40 || r.uncached != 1 || r.source != "estimated" {
		t.Errorf("lời gọi công cụ 39.000 ký tự chỉ tính %d token ra: %+v", r.out, r)
	}
}

// Lời đọc tới SAU turnComplete thuộc lượt vừa xong: nó không được mở lượt mới,
// nếu không mỗi lượt sinh thêm một hàng request rỗng.
func TestLiveLoiDocMuonKhongMoLuotMoi(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(1_000_000_000)
	g := dựngGoogleGiả(t, "khoa-google-1")
	g.late = true
	_, url := cổngLive(t, h, viếtConfigLive(t, liveKhối{key: "khoa-google-1", base: g.url()}))
	c := nối(t, url+"?key="+h.plaintext)
	gửi(t, c, setupLive)
	if err := đọcTới(t, c, "setupComplete"); err != nil {
		t.Fatal(err)
	}
	gửi(t, c, hỏiLive)
	if err := đọcTới(t, c, "muộn"); err != nil {
		t.Fatal(err)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")
	h.chờHàng(1)
	time.Sleep(200 * time.Millisecond)
	if rows := h.hàngLive(); len(rows) != 1 || rows[0].outcome != "ok" {
		t.Fatalf("muốn đúng một hàng ok, có %+v", rows)
	}
}

// Model tự nói đúng lúc khách gửi lượt mới: hai luồng cùng muốn mở lượt, và
// chỉ được mở MỘT. Lặp nhiều phiên cho khe tranh chấp có dịp xảy ra; hàng nào
// mở mà không được chốt là hàng bị luồng kia ghi đè.
func TestLiveHaiLuongCungMoLuotChiMoMot(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(1_000_000_000)
	g := dựngGoogleGiả(t, "khoa-google-1")
	g.proactive = true
	_, url := cổngLive(t, h, viếtConfigLive(t, liveKhối{key: "khoa-google-1", base: g.url()}))
	const phiên = 10
	for i := 0; i < phiên; i++ {
		c := nối(t, url+"?key="+h.plaintext)
		gửi(t, c, setupLive)
		if err := đọcTới(t, c, "setupComplete"); err != nil {
			t.Fatal(err)
		}
		gửi(t, c, hỏiLive)
		if err := đọcTới(t, c, "turnComplete"); err != nil {
			t.Fatal(err)
		}
		gửi(t, c, hỏiLive)
		if err := đọcTới(t, c, "turnComplete"); err != nil {
			t.Fatal(err)
		}
		_ = c.Close(websocket.StatusNormalClosure, "")
	}
	h.chờHàng(2 * phiên)
	time.Sleep(200 * time.Millisecond)
	rows := h.hàngLive()
	treo := 0
	for _, r := range rows {
		if r.outcome == "" {
			treo++
		}
	}
	if len(rows) != 2*phiên || treo != 0 {
		t.Fatalf("%d phiên phải ra %d hàng đều đã chốt, có %d hàng, %d hàng treo", phiên, 2*phiên, len(rows), treo)
	}
}

// TestLiveMicMoMaModelChuaNoiThiKhongTinhTien: khách để mic mở, gói âm thanh kế
// tiếp đã mở lượt mới, rồi lời đọc muộn của lượt trước tới và khách cúp máy.
// Model chưa nói gì trong lượt mới, nên lượt ấy không có đồng nào.
func TestLiveMicMoMaModelChuaNoiThiKhongTinhTien(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(1_000_000_000)
	g := dựngGoogleGiả(t, "khoa-google-1")
	g.late, g.chờKhai = true, 300*time.Millisecond
	_, url := cổngLive(t, h, viếtConfigLive(t, liveKhối{key: "khoa-google-1", base: g.url()}))
	c := nối(t, url+"?key="+h.plaintext)
	gửi(t, c, setupLive)
	gửi(t, c, hỏiLive)
	if err := đọcTới(t, c, "turnComplete"); err != nil {
		t.Fatal(err)
	}
	gửi(t, c, `{"realtimeInput":{"audio":{"mimeType":"audio/pcm;rate=16000","data":"AAAA"}}}`)
	if err := đọcTới(t, c, "muộn"); err != nil {
		t.Fatal(err)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")
	rows := h.chờHàng(2)
	if len(rows) != 2 || rows[0].cost == 0 {
		t.Fatalf("muốn hai lượt, lượt đầu có tiền: %+v", rows)
	}
	if r := rows[1]; r.cost != 0 || r.uncached != 0 || r.out != 0 {
		t.Errorf("lượt model chưa nói gì mà bị tính tiền: %+v", r)
	}
}

// TestLiveMoiLuotMotKetNoiVanTinhChieuVao: khách cúp máy sớm ở MỌI lượt rồi nối
// lại bằng handle. Ngữ cảnh đi theo handle, và chữ khách gửi được tính, nên chia
// cuộc nói chuyện thành nhiều kết nối không làm chiều vào thành miễn phí.
func TestLiveMoiLuotMotKetNoiVanTinhChieuVao(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(1_000_000_000)
	g := dựngGoogleGiả(t, "khoa-google-1")
	g.handle, g.phát, g.chờKhai = "handle-1", base64.StdEncoding.EncodeToString(make([]byte, 48_000)), 2*time.Second
	_, url := cổngLive(t, h, viếtConfigLive(t, liveKhối{key: "khoa-google-1", base: g.url()}))
	mở := func(setup string) *websocket.Conn {
		c := nối(t, url+"?key="+h.plaintext)
		c.SetReadLimit(1 << 20)
		gửi(t, c, setup)
		if err := đọcTới(t, c, "sessionResumptionUpdate"); err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := mở(setupLive)
	gửi(t, c, hỏiLive)
	if err := đọcTới(t, c, "turnComplete"); err != nil {
		t.Fatal(err)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")
	thân := `":{"turns":[{"role":"user","parts":[{"text":"` + strings.Repeat("abcde ", 6_000) + `"}]}],"turnComplete":true}}`
	// Hai lối viết khoá của JSON protobuf phải tính như nhau.
	for _, k := range []struct{ content, resume string }{
		{"clientContent", "sessionResumption"}, {"client_content", "session_resumption"},
	} {
		c := mở(`{"setup":{"model":"models/gemini-3.8-live","` + k.resume + `":{"handle":"handle-1"}}}`)
		gửi(t, c, `{"`+k.content+thân)
		if err := đọcTới(t, c, "generationComplete"); err != nil {
			t.Fatal(err)
		}
		_ = c.Close(websocket.StatusNormalClosure, "")
	}
	rows := h.chờHàng(3)
	if len(rows) != 3 {
		t.Fatalf("muốn 3 lượt, có %+v", rows)
	}
	for _, r := range rows[1:] {
		if r.out != 25 || r.uncached < 573+36_000/6 || r.uncached > 573+36_000/3 {
			t.Errorf("lượt nối lại phải tính 573 token ngữ cảnh cộng 36.000 ký tự: %+v", r)
		}
	}
}

// TestLiveChuGuiKhiLuotCuConMoTinhVaoLuotKe: khách gửi lời hỏi dài trong lúc lượt
// trước còn chờ lời khai. Lời khai của lượt trước không gồm lời hỏi ấy, nên lượt
// trả lời nó phải mang nó.
func TestLiveChuGuiKhiLuotCuConMoTinhVaoLuotKe(t *testing.T) {
	h := newHarness(t)
	h.giáLive()
	h.attachCredit(1_000_000_000)
	g := dựngGoogleGiả(t, "khoa-google-1")
	g.phát, g.chờKhai = base64.StdEncoding.EncodeToString(make([]byte, 48_000)), 600*time.Millisecond
	_, url := cổngLive(t, h, viếtConfigLive(t, liveKhối{key: "khoa-google-1", base: g.url()}))
	c := nối(t, url+"?key="+h.plaintext)
	c.SetReadLimit(1 << 20)
	gửi(t, c, setupLive)
	gửi(t, c, hỏiLive)
	if err := đọcTới(t, c, "turnComplete"); err != nil {
		t.Fatal(err)
	}
	// Lượt hai: model trả lời xong, lời khai còn 600 ms nữa mới tới.
	gửi(t, c, hỏiLive)
	if err := đọcTới(t, c, "generationComplete"); err != nil {
		t.Fatal(err)
	}
	gửi(t, c, `{"clientContent":{"turns":[{"role":"user","parts":[{"text":"`+strings.Repeat("abcde ", 6_000)+`"}]}],"turnComplete":true}}`)
	if err := đọcTới(t, c, "turnComplete"); err != nil {
		t.Fatal(err)
	}
	if err := đọcTới(t, c, "generationComplete"); err != nil {
		t.Fatal(err)
	}
	_ = c.Close(websocket.StatusNormalClosure, "")
	rows := h.chờHàng(3)
	if len(rows) != 3 {
		t.Fatalf("muốn 3 lượt, có %+v", rows)
	}
	if r := rows[1]; r.source != "upstream" || r.uncached > 1_000 {
		t.Errorf("lượt đã có lời khai phải theo lời khai: %+v", r)
	}
	if r := rows[2]; r.uncached < 6_000 {
		t.Errorf("lượt trả lời 36.000 ký tự chỉ tính %d token vào: %+v", r.uncached, r)
	}
}
