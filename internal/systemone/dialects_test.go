package systemone

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/textproto"
	"strings"
	"testing"
)

func reqOf(t *testing.T, js string) decideRequest {
	t.Helper()
	r, err := parseRequest([]byte(js))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestKieuGuiKhoa(t *testing.T) {
	for style, header := range map[string]string{
		AuthBearer: "Authorization", AuthAPIKey: "Api-Key", AuthXAPIKey: "X-Api-Key", AuthGoogle: "X-Goog-Api-Key",
	} {
		h := http.Header{}
		setAuth(h, style, "k")
		if len(h) != 1 || h.Get(header) == "" {
			t.Errorf("%s: %v", style, h)
		}
	}
	h := http.Header{}
	setAuth(h, AuthBearer, "")
	if len(h) != 0 {
		t.Errorf("nguồn không khoá vẫn gửi tiêu đề khoá: %v", h)
	}
}

func TestUnwrapResult(t *testing.T) {
	inner := `{"model":"m","answers":{"a":{"type":"noul","noul":0.5}}}`
	if got := string(unwrapResult([]byte(`{"result":` + inner + `,"success":true,"errors":[]}`))); got != inner {
		t.Errorf("gỡ phong bì: %s", got)
	}
	if got := string(unwrapResult([]byte(inner))); got != inner {
		t.Errorf("không phong bì phải giữ nguyên: %s", got)
	}
	if got := string(unwrapResult([]byte(`{"result":null,"success":false}`))); got != `{"result":null,"success":false}` {
		t.Errorf("result null: %s", got)
	}
}

func TestOpenAIDichCauTraLoiTheoViTriKhiKhongCoTen(t *testing.T) {
	req := reqOf(t, `{"model":"m","state":"x","questions":{"b":{"type":"noul"},"a":{"type":"score","criteria":["lo","hi"]}}}`)
	// Thứ tự gửi là tên đã sắp: a rồi b.
	out, err := decodeOpenAI([]byte(`{"model":"gpt-6-luna","answers":[
		{"type":"score","name":null,"score":0.8,"confidence":0.7,"probabilities":[{"value":0,"label":"lo","probability":0.2},{"value":1,"label":"hi","probability":0.8}]},
		{"type":"predicate","name":null,"probability":0.3}],"usage":{"input_tokens":5,"output_tokens":0,"total_tokens":5}}`), req)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Answers map[string]map[string]any `json:"answers"`
		Usage   map[string]any            `json:"usage"`
	}
	_ = json.Unmarshal(out, &got)
	if got.Answers["b"]["noul"] != 0.3 || got.Answers["a"]["score"] != 0.8 || got.Usage["total_tokens"] != nil {
		t.Errorf("dịch: %s", out)
	}
	if _, err := decodeOpenAI([]byte(`{"answers":[{"type":"refusal","name":"b"}]}`), req); !errors.As(err, new(*refusalError)) {
		t.Errorf("refusal: %v", err)
	}
}

func TestKhuonDichTuChoiThuKhongChoDuoc(t *testing.T) {
	box := reqOf(t, `{"model":"m","state":"x","questions":{"r":{"type":"box","instructions":"red"}}}`)
	assets := reqOf(t, `{"model":"m","state":"photo","questions":{"a":{"type":"noul"}},"assets":{"photo":{"type":"image","format":"png","data_base64":"AA=="}}}`)
	for _, kind := range []string{KindGoogle, KindOpenAI} {
		for name, r := range map[string]decideRequest{"box": box, "assets": assets} {
			_, err := encode(kind, r, "m", "https://x")
			var le *localError
			if !errors.As(err, &le) {
				t.Errorf("%s %s: %v", kind, name, err)
			}
		}
	}
	// System One và Cloudflare chở được cả hai.
	for _, kind := range []string{KindSystemOne, KindCloudflare} {
		if _, err := encode(kind, box, "m", "https://x"); err != nil {
			t.Errorf("%s box: %v", kind, err)
		}
	}
}

func TestDoiPhanMultipartSangBase64(t *testing.T) {
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="asset-0"; filename="asset-0"`)
	jpg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 1, 2}
	out, err := inlineAssets(json.RawMessage(`{"photo":{"type":"image","part":"asset-0"},"inline":{"type":"image","format":"png","data_base64":"AA=="}}`),
		[]part{{header: h, data: jpg}})
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, `"format":"jpg"`) || !strings.Contains(s, `"data_base64":"/9j/4AEC"`) || strings.Contains(s, `"part"`) ||
		!strings.Contains(s, `"data_base64":"AA=="`) {
		t.Errorf("assets: %s", s)
	}
	if _, err := inlineAssets(json.RawMessage(`{"p":{"type":"image","part":"asset-9"}}`), nil); err == nil {
		t.Error("phần không có phải bị từ chối")
	}
	if _, err := inlineAssets(json.RawMessage(`{"p":{"type":"image","part":"asset-0"}}`), []part{{header: h, data: []byte("GIF89a")}}); err == nil {
		t.Error("ảnh không phải PNG/JPEG phải bị từ chối")
	}
}

func TestDocLoiCloudflare(t *testing.T) {
	got := errorMessage([]byte(`{"result":null,"success":false,"errors":[{"code":2052,"message":"Insufficient balance"}],"messages":[]}`), 402)
	if got != "Insufficient balance" {
		t.Errorf("lỗi Cloudflare: %q", got)
	}
}
