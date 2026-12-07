package live

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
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

func TestDocKhungNhaCungCap(t *testing.T) {
	m, ok := parseServer([]byte(`{"serverContent":{"turnComplete":true},"usageMetadata":{"promptTokenCount":548,"responseTokenCount":25,"totalTokenCount":573,"thoughtsTokenCount":32,"promptTokensDetails":[{"modality":"TEXT","tokenCount":306},{"modality":"AUDIO","tokenCount":242}]}}`))
	if !ok || !m.turnComplete() || m.hasContent() || m.UsageMetadata == nil || m.UsageMetadata.response() != 25 {
		t.Fatalf("khung usage: %+v", m)
	}
	if n := usageNote(*m.UsageMetadata); n != "Gemini Live, vào TEXT 306 + AUDIO 242" {
		t.Errorf("ghi chú: %q", n)
	}
	for _, in := range []string{
		`{"serverContent":{"modelTurn":{"parts":[{"inlineData":{"data":"AA"}}]}}}`,
		`{"serverContent":{"outputTranscription":{"text":"chào"}}}`,
		`{"toolCall":{"functionCalls":[{"name":"f"}]}}`,
	} {
		if m, _ := parseServer([]byte(in)); !m.hasContent() {
			t.Errorf("%s: không nhận ra nội dung", in)
		}
	}
	for _, in := range []string{`{"setupComplete":{}}`, `{"serverContent":{"generationComplete":true}}`, `{"toolCall":null}`} {
		if m, _ := parseServer([]byte(in)); m.hasContent() {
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
