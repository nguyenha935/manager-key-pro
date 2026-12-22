package live

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"os"
	"path/filepath"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func TestTimModelTrongKhoi(t *testing.T) {
	c := catalog.ConfigCredential{
		Prefix:   "goc",
		Excluded: []string{"*-preview"},
		Models: []catalog.ConfigModel{
			{Name: "gemini-3.8-live", Alias: "Gemini 3.8 Live"},
			{Name: "gemini-3.5-live-translate-preview"},
		},
	}
	cases := []struct {
		model, upstream, exposed string
		ok                       bool
	}{
		{"Gemini 3.8 Live", "gemini-3.8-live", "Gemini 3.8 Live", true},
		{"gemini-3.8-live", "gemini-3.8-live", "Gemini 3.8 Live", true},
		{"goc/Gemini 3.8 Live", "gemini-3.8-live", "goc/Gemini 3.8 Live", true},
		{"goc/gemini-3.8-live", "gemini-3.8-live", "goc/Gemini 3.8 Live", true},
		{"GEMINI-3.8-LIVE", "gemini-3.8-live", "Gemini 3.8 Live", true},
		{"gemini 3.8 live", "gemini-3.8-live", "Gemini 3.8 Live", true},
		{"GOC/gemini-3.8-live", "gemini-3.8-live", "goc/Gemini 3.8 Live", true},
		{"GoC/GEMINI 3.8 LIVE", "gemini-3.8-live", "goc/Gemini 3.8 Live", true},
		{"gemini-3.5-live-translate-preview", "", "", false},
		{"gemini-3.8-flash", "", "", false},
	}
	for _, k := range cases {
		up, ex, ok := matchModel(c, k.model)
		if up != k.upstream || ex != k.exposed || ok != k.ok {
			t.Errorf("%q: (%q, %q, %v), muốn (%q, %q, %v)", k.model, up, ex, ok, k.upstream, k.exposed, k.ok)
		}
	}
}

func TestDuongVaDiaChi(t *testing.T) {
	for _, p := range []string{
		"/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent",
		"/v1beta/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent",
	} {
		if v, ok := versionOf(p); !ok || v != "v1beta" {
			t.Errorf("%s: %q %v", p, v, ok)
		}
	}
	if _, ok := versionOf("/ws/google.ai.generativelanguage.v1alpha.GenerativeService.BidiGenerateContentConstrained"); ok {
		t.Error("đường token tạm thời không được nhận")
	}
	cases := []struct{ base, want string }{
		{"", "wss://generativelanguage.googleapis.com/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"},
		{"https://gw.example/", "wss://gw.example/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"},
		{"http://127.0.0.1:9000", "ws://127.0.0.1:9000/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"},
	}
	for _, k := range cases {
		if got, err := endpoint(k.base, "v1beta"); err != nil || got != k.want {
			t.Errorf("%q: %q %v, muốn %q", k.base, got, err, k.want)
		}
	}
	if _, err := endpoint("ftp://x", "v1beta"); err == nil {
		t.Error("base-url ftp lọt qua")
	}
}

// Viết lại setup chỉ đổi đúng tên model; mọi trường khác đi nguyên văn.
func TestVietLaiSetupChiDoiModel(t *testing.T) {
	in := `{"setup":{"model":"models/Gemini 3.8 Live","generationConfig":{"responseModalities":["AUDIO"]},"sessionResumption":{"handle":"h-1"},"systemInstruction":{"parts":[{"text":"chào"}]}}}`
	m, err := parseSetup([]byte(in))
	if err != nil || m.model != "Gemini 3.8 Live" || m.handle != "h-1" {
		t.Fatalf("đọc setup: %+v %v", m, err)
	}
	out, err := m.forUpstream("gemini-3.8-live")
	if err != nil {
		t.Fatal(err)
	}
	var got, want map[string]map[string]any
	_ = json.Unmarshal(out, &got)
	_ = json.Unmarshal([]byte(in), &want)
	want["setup"]["model"] = "models/gemini-3.8-live"
	gb, _ := json.Marshal(got)
	wb, _ := json.Marshal(want)
	if string(gb) != string(wb) {
		t.Errorf("setup viết lại:\n%s\nmuốn:\n%s", gb, wb)
	}
	for _, bad := range []string{`{"clientContent":{}}`, `{"setup":{}}`, `{"setup":{"model":"models/"}}`, `[]`} {
		if _, err := parseSetup([]byte(bad)); err == nil {
			t.Errorf("%s lọt qua", bad)
		}
	}
}

func TestPhanLoaiKhungCuaKhach(t *testing.T) {
	cases := map[string]int{
		`{"clientContent":{"turns":[]}}`:              clientInput,
		`{"realtimeInput":{"audio":{"data":"AAAA"}}}`: clientInput,
		`{"toolResponse":{"functionResponses":[]}}`:   clientInput,
		`{"setup":{"model":"models/x"}}`:              clientSetup,
		`{"somethingElse":{}}`:                        clientOther,
		`không phải json`:                             clientOther,
	}
	for in, want := range cases {
		if got := classifyClient([]byte(in)); got != want {
			t.Errorf("%s: %d, muốn %d", in, got, want)
		}
	}
	if b := inputBody([]byte(`{"realtimeInput":{"audio":{"data":"AAAA"}}}`)); strings.Contains(string(b), "AAAA") {
		t.Errorf("âm thanh lọt vào thân lưu log: %s", b)
	}
}

func TestDemChuKhachGui(t *testing.T) {
	for in, want := range map[string]int64{
		`{"client_content":{"turns":[{"parts":[{"text":"chào"}]}]}}`: 4,
		`{"realtime_input":{"text":"alo"}}`:                          3,
		`{"tool_response":{"a":1}}`:                                  7,
		`{"toolResponse":{"a":"\u00e0\u00e1"}}`:                      10,
		`{"toolResponse":{"a":"àá"}}`:                                10,
		`{"clientContent":{"turns":[{"parts":[{"text":"chào"},{"inlineData":{"data":"QUFBQUFB"}}]},{"parts":[{"text":"em"}]}]}}`: 6,
		`{"realtimeInput":{"text":"alo"}}`:              3,
		`{"realtimeInput":{"audio":{"data":"QUFBQQ"}}}`: 0,
		`{"toolResponse":{"a":1}}`:                      7,
		`hỏng`:                                          0,
	} {
		if text, tool := inputChars([]byte(in)); text+tool != want {
			t.Errorf("%s: đếm %d, muốn %d", in, text+tool, want)
		}
	}
	ảnh := `{"toolResponse":{"functionResponses":[{"parts":[{"inlineData":{"mimeType":"image/png","data":"` + strings.Repeat("QUJD", 50_000) + `"}}]}]}}`
	if _, tool := inputChars([]byte(ảnh)); tool > 300 {
		t.Errorf("ảnh base64 trong kết quả công cụ bị đếm %d ký tự chữ", tool)
	}
	for _, in := range []string{`{"client_content":{}}`, `{"realtime_input":{}}`, `{"tool_response":{}}`} {
		if classifyClient([]byte(in)) != clientInput {
			t.Errorf("%s: không nhận ra nội dung của khách", in)
		}
	}
	if b := inputBody([]byte(`{"realtime_input":{"audio":{"data":"AAAA"}}}`)); strings.Contains(string(b), "AAAA") {
		t.Errorf("âm thanh lọt vào thân lưu log: %s", b)
	}
	if m, err := parseSetup([]byte(`{"setup":{"model":"m","session_resumption":{"handle":"h1"}}}`)); err != nil || m.handle != "h1" {
		t.Errorf("không đọc được session_resumption: %+v %v", m, err)
	}
}

func TestDocKhungNhaCungCap(t *testing.T) {
	m, ok := parseServer([]byte(`{"serverContent":{"turnComplete":true},"usageMetadata":{"promptTokenCount":548,"responseTokenCount":25,"totalTokenCount":573,"thoughtsTokenCount":32,"promptTokensDetails":[{"modality":"TEXT","tokenCount":306},{"modality":"AUDIO","tokenCount":242}]}}`))
	if !ok || !m.turnComplete() || m.startsTurn() || m.UsageMetadata == nil || m.UsageMetadata.response() != 25 {
		t.Fatalf("khung usage: %+v", m)
	}
	if n := usageNote(*m.UsageMetadata); n != "Gemini Live, vào TEXT 306 + AUDIO 242" {
		t.Errorf("ghi chú: %q", n)
	}
	for _, in := range []string{
		`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"AA"}}]}}}`,
		`{"toolCall":{"functionCalls":[{"name":"f"}]}}`,
	} {
		if m, _ := parseServer([]byte(in)); !m.startsTurn() {
			t.Errorf("%s: không nhận ra nội dung", in)
		}
	}
	for _, in := range []string{`{"setupComplete":{}}`, `{"serverContent":{"outputTranscription":{"text":"chào"}}}`, `{"serverContent":{"generationComplete":true}}`, `{"toolCall":null}`} {
		if m, _ := parseServer([]byte(in)); m.startsTurn() {
			t.Errorf("%s: nhận nhầm là nội dung", in)
		}
	}
	old, _ := parseServer([]byte(`{"usageMetadata":{"candidatesTokenCount":7}}`))
	if old.UsageMetadata.response() != 7 {
		t.Error("không đọc candidatesTokenCount khi thiếu responseTokenCount")
	}
	r, _ := parseServer([]byte(`{"sessionResumptionUpdate":{"newHandle":"h","resumable":false}}`))
	if r.resumeHandle() != "" {
		t.Error("handle không nối lại được vẫn bị ghim")
	}
}

// TestDoPhanModelDaGui: lời gọi công cụ và mã chạy được là chữ model sinh ra, nên
// chúng được đo như câu trả lời. Khoá null là không có gì.
func TestDoPhanModelDaGui(t *testing.T) {
	const gọi = `{"functionCalls":[{"args":{"q":"phở bò"},"id":"c1","name":"tim_mon"}]}`
	for _, ca := range []struct {
		khung       string
		tiếng, kýTự int64
	}{
		{`{"serverContent":{"modelTurn":{"parts":[{"text":"chào em"}]}}}`, 0, 7},
		{`{"serverContent":{"modelTurn":{"parts":[{"executableCode":{"language":"PYTHON","code":"print(1)"}}]}}}`, 0, 8},
		{`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"mimeType":"audio/pcm;rate=24000","data":"` +
			base64.StdEncoding.EncodeToString(make([]byte, 48_000)) + `"}}]}}}`, 1000, 0},
		{`{"toolCall":` + gọi + `}`, 0, int64(utf8.RuneCountInString(gọi))},
		{`{"toolCall":` + gọi + `,"serverContent":{"modelTurn":{"parts":[{"text":"chào"}]}}}`, 0, int64(utf8.RuneCountInString(gọi)) + 4},
		{`{"toolCall":` + gọi + `,"serverContent":{"generationComplete":true}}`, 0, int64(utf8.RuneCountInString(gọi))},
		{`{"toolCall":null}`, 0, 0},
		{`{"serverContent":{"modelTurn":null,"outputTranscription":{"text":"chào"}}}`, 0, 0},
	} {
		m, ok := parseServer([]byte(ca.khung))
		if !ok {
			t.Fatalf("%.80s: không đọc được khung", ca.khung)
		}
		if tiếng, kýTự := m.output(); tiếng != ca.tiếng || kýTự != ca.kýTự {
			t.Errorf("%.80s: %d ms, %d ký tự; muốn %d và %d", ca.khung, tiếng, kýTự, ca.tiếng, ca.kýTự)
		}
	}
}

func TestLyDoDongKhongCatGiuaKyTu(t *testing.T) {
	long := strings.Repeat("Hạn mức đã dùng hết ", 20)
	got := trimReason(long)
	if len(got) > maxCloseReason || !utf8.ValidString(got) {
		t.Errorf("lý do %d byte, hợp lệ %v", len(got), utf8.ValidString(got))
	}
	if trimReason("ngắn") != "ngắn" {
		t.Error("lý do ngắn bị cắt")
	}
}

func TestPhanLoaiLanDongTruocSetup(t *testing.T) {
	cases := []struct {
		code   websocket.StatusCode
		reason string
		want   verdict
	}{
		{websocket.StatusInvalidFramePayloadData, "The requested combination of response modalities (TEXT) is not supported", verdictClient},
		{websocket.StatusPolicyViolation, "API key not valid. Please pass a valid API key.", verdictCredential},
		{websocket.StatusPolicyViolation, "Resource has been exhausted (e.g. check quota).", verdictTransient},
		{websocket.StatusPolicyViolation, "models/x is not found for API version v1beta", verdictOther},
		{websocket.StatusInternalError, "", verdictTransient},
		{-1, "", verdictTransient},
		{1007, "API key not valid. Please pass a valid API key.", verdictCredential},
		{1007, "Invalid value at 'setup.x': API key not valid", verdictClient},
	}
	for _, k := range cases {
		if got := classifyClose(k.code, k.reason); got != k.want {
			t.Errorf("%d %q: %d, muốn %d", k.code, k.reason, got, k.want)
		}
	}
	if forwardable(websocket.StatusAbnormalClosure) != websocket.StatusInternalError ||
		forwardable(websocket.StatusNoStatusRcvd) != websocket.StatusNormalClosure ||
		forwardable(websocket.StatusPolicyViolation) != websocket.StatusPolicyViolation {
		t.Error("mã đóng chuyển tiếp sai")
	}
}

// TestNguonImLangVanNghi: nhà cung cấp nhận setup rồi im tới hết giờ chờ là lỗi của khoá,
// khác với kết nối bị cắt ngay sau setup.
func TestNguonImLangVanNghi(t *testing.T) {
	setup, err := parseSetup([]byte(`{"setup":{"model":"models/gemini-3.8-live"}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []struct {
		imLặng bool
		want   verdict
	}{{true, verdictTransient}, {false, verdictUnclear}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer func() { _ = c.CloseNow() }()
			_, _, _ = c.Read(context.Background())
			if k.imLặng {
				_, _, _ = c.Read(context.Background())
			}
		}))
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		sess := &session{svc: &Service{}, version: "v1beta", setup: setup}
		_, fail, got := sess.attempt(ctx, candidate{upstream: "gemini-3.8-live",
			cred: catalog.ConfigCredential{ID: "k", BaseURL: srv.URL, APIKey: "k"}}, "")
		cancel()
		srv.Close()
		if fail == nil || got != k.want {
			t.Errorf("im lặng=%v: %d (%+v), muốn %d", k.imLặng, got, fail, k.want)
		}
	}
}

func TestTenModelLive(t *testing.T) {
	for _, m := range []string{"gemini-3.8-live", "gemini-live-2.5-flash", "Gemini 3.5 Transcribe Live"} {
		if !liveName(m) {
			t.Errorf("%q không nhận là model Live", m)
		}
	}
	for _, m := range []string{"olive-7b", "gemini-3.8-flash", "livebench"} {
		if liveName(m) {
			t.Errorf("%q nhận nhầm là model Live", m)
		}
	}
}

func TestUpstreamEndingKhuURLVaIP(t *testing.T) {
	var sess session
	e1 := sess.upstreamEnding(errors.New(`dial tcp 10.0.0.5:8443: wss://10.0.0.5:8443/ws/live?key=AIzaSyDummyKey1234567890abcd refused`))
	for _, bad := range []string{"10.0.0.5", "8443", "wss://", "AIzaSy"} {
		if strings.Contains(e1.detail, bad) {
			t.Errorf("upstreamEnding(lỗi mạng) còn lộ %q trong detail: %q", bad, e1.detail)
		}
	}
	e2 := sess.upstreamEnding(websocket.CloseError{
		Code:   websocket.StatusPolicyViolation,
		Reason: "rejected by https://internal.host:9000/v1 from [::1]:8080",
	})
	for _, bad := range []string{"internal.host", "9000", "::1", "8080", "https://"} {
		if strings.Contains(e2.detail, bad) || strings.Contains(e2.reason, bad) {
			t.Errorf("upstreamEnding(CloseError) còn lộ %q: reason=%q detail=%q", bad, e2.reason, e2.detail)
		}
	}
}

func TestQA742LiveOverviewClusterEnabledVaCooling(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "live-qa742.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	cfg := `port: 8317
gemini-api-key:
  - api-key: gkey-live-1
    models:
      - name: gemini-3.8-live
  - api-key: gkey-live-2
    models:
      - name: gemini-3.8-live
`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := New(db, nil, func() string { return cfgPath })
	if _, err := svc.Scan(); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	ov0, err := svc.Overview()
	if err != nil {
		t.Fatal(err)
	}
	if len(ov0.Targets) != 1 || !ov0.Targets[0].IsCluster || len(ov0.Targets[0].Members) != 2 || ov0.Targets[0].MemberCount != 2 || ov0.Targets[0].ActiveMembers != 2 {
		t.Fatalf("cụm Live không đúng: %+v", ov0.Targets)
	}
	m0 := ov0.Targets[0].Members[0].CredentialID
	m1 := ov0.Targets[0].Members[1].CredentialID
	now := store.Now()

	// Cooling chỉ 1/2 khoá -> hàng cụm phải Cooling == 0.
	svc.mu.Lock()
	svc.cool[m0] = now + 60_000
	svc.mu.Unlock()
	ov1, err := svc.Overview()
	if err != nil {
		t.Fatal(err)
	}
	if ov1.Targets[0].Cooling != 0 {
		t.Fatalf("QA-74-2: chỉ 1/2 khoá cooling mà TargetView.Cooling = %d, muốn 0", ov1.Targets[0].Cooling)
	}
	coolMembers := 0
	for _, mem := range ov1.Targets[0].Members {
		if mem.Cooling {
			coolMembers++
		}
	}
	if coolMembers != 1 {
		t.Fatalf("muốn đúng 1 thành viên cooling, nhận %d", coolMembers)
	}

	// Cooling cả 2/2 khoá -> hàng cụm trả min(until).
	svc.mu.Lock()
	svc.cool[m1] = now + 30_000
	svc.mu.Unlock()
	ov2, err := svc.Overview()
	if err != nil {
		t.Fatal(err)
	}
	if ov2.Targets[0].Cooling != now+30_000 {
		t.Fatalf("QA-74-2: cả 2/2 khoá cooling mà TargetView.Cooling = %d, muốn %d", ov2.Targets[0].Cooling, now+30_000)
	}

	// Tắt 1 khoá lẻ trong cụm -> ActiveMembers giảm từ 2 xuống 1, MemberCount giữ nguyên 2.
	if err := svc.SetEnabled(m0, ov2.Targets[0].Model, false); err != nil {
		t.Fatalf("SetEnabled(member false): %v", err)
	}
	ovHalf, err := svc.Overview()
	if err != nil {
		t.Fatal(err)
	}
	if ovHalf.Targets[0].MemberCount != 2 || ovHalf.Targets[0].ActiveMembers != 1 {
		t.Fatalf("QA-74-2: sau tắt 1 khoá lẻ MemberCount=%d ActiveMembers=%d, muốn 2 và 1", ovHalf.Targets[0].MemberCount, ovHalf.Targets[0].ActiveMembers)
	}

	// Tắt cả cụm -> mọi Members[i].Enabled phải là false.
	if err := svc.SetEnabled(ov2.Targets[0].CredentialID, ov2.Targets[0].Model, false); err != nil {
		t.Fatalf("SetEnabled(cluster false): %v", err)
	}
	ov3, err := svc.Overview()
	if err != nil {
		t.Fatal(err)
	}
	if ov3.Targets[0].Enabled {
		t.Fatal("hàng cụm phải ở trạng thái Enabled=false")
	}
	for _, mem := range ov3.Targets[0].Members {
		if mem.Enabled {
			t.Fatalf("QA-74-2: tắt cả cụm nhưng thành viên %s vẫn Enabled=true", mem.CredentialID)
		}
	}
}

// TestLyDoDongPhienChoKhach: lý do nói về tài khoản gốc không tới khách; lỗi của chính
// setup và phiên kết thúc bình thường thì nguyên văn.
func TestLyDoDongPhienChoKhach(t *testing.T) {
	for _, ca := range []struct {
		mã     websocket.StatusCode
		lýDo   string
		nguyên bool
	}{
		{1011, "Quota exceeded for project 1234567", false},
		{1011, "Permission denied on project 1234567", false},
		{1007, "API key not valid. Please pass a valid API key.", false},
		{1008, "Generative Language API has not been used in project 1234567 before or it is disabled.", false},
		{1008, "This API method requires billing to be enabled.", false},
		{1011, "Internal error encountered.", true},
		{1007, "Request contains an invalid argument: quota_user", true},
		{1008, "session expired", true},
		{1000, "bye", true},
		{1000, "Quota exceeded for project 1234567", false},
		{1008, "", true},
	} {
		if got := clientReason(ca.mã, ca.lýDo); (got == ca.lýDo) != ca.nguyên {
			t.Errorf("%d %q: khách đọc %q", ca.mã, ca.lýDo, got)
		}
	}
}
