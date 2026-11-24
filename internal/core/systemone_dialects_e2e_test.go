package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/systemone"
)

// nhàKhuôn đóng một nhà cung cấp có khuôn và kiểu khoá riêng, dựng theo ví dụ
// trong tài liệu chính chủ của nhà ấy (tra ngày 2026-11-24). Đường không khai
// trả 404. Mỗi lượt ghi đường, tiêu đề và thân.
type nhàKhuôn struct {
	mu     sync.Mutex
	routes map[string]func(r *http.Request, body map[string]any) (int, string)
	calls  []lượtKhuôn
}

type lượtKhuôn struct {
	Key     string
	Headers http.Header
	Body    map[string]any
}

func (p *nhàKhuôn) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	k := r.Method + " " + r.URL.Path
	p.mu.Lock()
	p.calls = append(p.calls, lượtKhuôn{Key: k, Headers: r.Header.Clone(), Body: body})
	h := p.routes[k]
	p.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if h == nil {
		w.WriteHeader(404)
		_, _ = io.WriteString(w, `{"errors":[{"code":10404,"message":"No route for that URI"}]}`)
		return
	}
	status, out := h(r, body)
	w.WriteHeader(status)
	_, _ = io.WriteString(w, out)
}

func (p *nhàKhuôn) lượt() []lượtKhuôn {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]lượtKhuôn(nil), p.calls...)
}

func dựngNhàKhuôn(t *testing.T, routes map[string]func(*http.Request, map[string]any) (int, string)) (*nhàKhuôn, string) {
	t.Helper()
	p := &nhàKhuôn{routes: routes}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	return p, srv.URL
}

func (h *systemoneHarness) nguồnKhuôn(base string, models ...catalog.ConfigModel) systemone.Source {
	h.t.Helper()
	h.attachCredit(1_000_000_000)
	src, err := h.svc.SaveSource(systemone.SourceInput{Name: "N", BaseURL: base, APIKey: "khoa-nguon", Models: models})
	if err != nil {
		h.t.Fatalf("lưu nguồn: %v", err)
	}
	return src
}

func (h *systemoneHarness) đặtGiá(model string) {
	h.t.Helper()
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES (?, 1000000, 2000000, 'admin', 1)`, model); err != nil {
		h.t.Fatal(err)
	}
}

// Câu hỏi đủ ba kiểu, như khách gửi bằng SDK TypeSafe.
const thânBaKiểu = `{"model":"%s","state":%s,"questions":{
 "damaged":{"type":"noul","instructions":"Does the customer report a damaged item?","criteria":{"true":"The product itself is broken.","false":"Anything else."}},
 "department":{"type":"choice","instructions":"Which department should handle this?","criteria":{"shipping":"Delivery and tracking.","billing":"Payments and refunds."}},
 "severity":{"type":"score","instructions":"How severe is this issue?","criteria":["Cosmetic",{"label":"Workaround available"},"Fully blocked"]}}}`

func khoáBearer(r *http.Request) string {
	return strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
}

// OpenAI Decisions: gốc https://api.openai.com, đường /v1/decisions trùng
// AI/ML API nhưng khuôn khác. Thân System One bị trả 400, plugin thử khuôn
// OpenAI ở cùng đường, dịch hai chiều và chốt đường.
func TestDoDuongOpenAIQuaV1Decisions(t *testing.T) {
	h := newSystemOneHarness(t)
	h.đặtGiá("gpt-6-luna-decisions")
	var sent map[string]any
	p, base := dựngNhàKhuôn(t, map[string]func(*http.Request, map[string]any) (int, string){
		"POST /v1/decisions": func(r *http.Request, b map[string]any) (int, string) {
			if khoáBearer(r) != "khoa-nguon" {
				return 401, `{"error":{"message":"Incorrect API key provided","type":"invalid_request_error","code":"invalid_api_key"}}`
			}
			if _, ok := b["state"]; ok {
				return 400, `{"error":{"message":"Unrecognized request argument supplied: state","type":"invalid_request_error","param":null,"code":null}}`
			}
			sent = b
			// Ví dụ của tài liệu OpenAI, theo thứ tự câu hỏi plugin gửi.
			return 200, `{"model":"gpt-6-luna","answers":[
 {"type":"predicate","name":"damaged","probability":0.95},
 {"type":"choice","name":"department","choice":"billing","probabilities":[{"value":"billing","probability":0.95},{"value":"shipping","probability":0.05}],"confidence":0.93},
 {"type":"score","name":"severity","score":1.1,"probabilities":[{"value":0,"label":"Cosmetic","probability":0.1},{"value":1,"label":"{\"label\":\"Workaround available\"}","probability":0.7},{"value":2,"label":"Fully blocked","probability":0.2}],"confidence":0.55}],
 "usage":{"input_tokens":42,"input_tokens_details":{"cached_tokens":0,"cache_write_tokens":0},"output_tokens":0,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":42}}`
		},
	})
	src := h.nguồnKhuôn(base, catalog.ConfigModel{Name: "gpt-6-luna", Alias: "gpt-6-luna-decisions"})

	rec, out := h.post(fmt.Sprintf(thânBaKiểu, "gpt-6-luna-decisions", `{"message":"The package arrived with a broken screen."}`))
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	if rt := h.routeOf(src.ID); rt.CallURL != base+"/v1/decisions" || rt.CallKind != systemone.KindOpenAI ||
		rt.CallAuth != systemone.AuthBearer || rt.CallState != systemone.RouteOK {
		t.Errorf("đường đã lưu: %+v", rt)
	}
	// Thân gửi OpenAI: mảng câu hỏi có name, predicate kèm tiêu chí trong câu,
	// choices và levels; state object đi bằng input_json.
	qs, _ := sent["questions"].([]any)
	if len(qs) != 3 || sent["model"] != "gpt-6-luna" {
		t.Fatalf("thân gửi OpenAI: %v", sent)
	}
	q0, q1, q2 := qs[0].(map[string]any), qs[1].(map[string]any), qs[2].(map[string]any)
	if q0["name"] != "damaged" || q0["type"] != "predicate" ||
		!strings.Contains(fmt.Sprint(q0["instructions"]), "True means: The product itself is broken.") {
		t.Errorf("câu predicate: %v", q0)
	}
	if ch := fmt.Sprint(q1["choices"]); q1["type"] != "choice" || !strings.Contains(ch, "value:billing") || !strings.Contains(ch, "Delivery and tracking.") {
		t.Errorf("câu choice: %v", q1)
	}
	if lv := fmt.Sprint(q2["levels"]); q2["type"] != "score" || !strings.Contains(lv, "label:Cosmetic") || !strings.Contains(lv, `{"label":"Workaround available"}`) {
		t.Errorf("câu score: %v", q2)
	}
	if in := fmt.Sprint(sent["input"]); !strings.Contains(in, "input_json") || !strings.Contains(in, "broken screen") {
		t.Errorf("input: %v", sent["input"])
	}
	// Câu trả khách là khuôn System One khoá theo mã câu hỏi.
	a, _ := out["answers"].(map[string]any)
	d, _ := a["damaged"].(map[string]any)
	dep, _ := a["department"].(map[string]any)
	sev, _ := a["severity"].(map[string]any)
	if d["type"] != "noul" || d["noul"] != 0.95 {
		t.Errorf("noul: %v", d)
	}
	if pr, _ := dep["probabilities"].(map[string]any); dep["choice"] != "billing" || pr["shipping"] != 0.05 || dep["confidence"] != 0.93 {
		t.Errorf("choice: %v", dep)
	}
	leg, _ := sev["legend"].(map[string]any)
	pr, _ := sev["probabilities"].(map[string]any)
	if sev["score"] != 1.1 || leg["0"] != "Cosmetic" || fmt.Sprint(leg["1"]) != "map[label:Workaround available]" || pr["2"] != 0.2 {
		t.Errorf("score: %v", sev)
	}
	if out["model"] != "gpt-6-luna-decisions" || strings.Contains(rec.Body.String(), "cached_tokens") {
		t.Errorf("model hoặc usage trả khách: %s", rec.Body.String())
	}
	id, _, outcome, _, _, _ := h.lastRequest()
	if s, ok := h.settlement(id, "served"); !ok || outcome != "ok" || s.CostMicro != 42 {
		t.Errorf("dòng chốt: %+v outcome %s", s, outcome)
	}

	// Đường đã chốt: lượt sau đi thẳng một lần.
	trước := len(p.lượt())
	if rec, _ := h.post(fmt.Sprintf(thânBaKiểu, "gpt-6-luna-decisions", `"x"`)); rec.Code != 200 || len(p.lượt())-trước != 1 {
		t.Errorf("lượt sau: mã %d, %d lượt gọi", rec.Code, len(p.lượt())-trước)
	}
	if in := sent["input"]; in != "x" {
		t.Errorf("state chữ phải đi nguyên: %v", in)
	}
}

// OpenAI từ chối một câu: khách nhận 422 nói rõ câu nào, không bị tính tiền.
// Request có ảnh thì plugin từ chối trước khi gọi.
func TestOpenAITuChoiVaKhongNhanAnh(t *testing.T) {
	h := newSystemOneHarness(t)
	p, base := dựngNhàKhuôn(t, map[string]func(*http.Request, map[string]any) (int, string){
		"POST /v1/decisions": func(_ *http.Request, b map[string]any) (int, string) {
			if _, ok := b["state"]; ok {
				return 400, `{"error":{"message":"Unrecognized request argument supplied: state"}}`
			}
			return 200, `{"model":"gpt-6-luna","answers":[{"type":"refusal","name":"urgent"}],"usage":{"input_tokens":30,"output_tokens":0}}`
		},
	})
	h.nguồnKhuôn(base, catalog.ConfigModel{Name: "jev-1.13-free"})
	rec, out := h.post(thânJev)
	if e, _ := out["error"].(map[string]any); rec.Code != 422 || !strings.Contains(fmt.Sprint(e["message"]), "từ chối trả lời câu urgent") {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	if h.usedAmount() != 0 {
		t.Errorf("lượt bị từ chối bị tính %d", h.usedAmount())
	}
	trước := len(p.lượt())
	rec, out = h.post(`{"model":"jev-1.13-free","state":"photo","questions":{"a":{"type":"noul","instructions":"?"}},"assets":{"photo":{"type":"image","format":"png","data_base64":"iVBORw0KGgo="}}}`)
	if e, _ := out["error"].(map[string]any); rec.Code != 400 || !strings.Contains(fmt.Sprint(e["message"]), "không nhận ảnh") || len(p.lượt()) != trước {
		t.Errorf("request có ảnh: mã %d, %d lượt gọi thêm, thân %s", rec.Code, len(p.lượt())-trước, rec.Body.String())
	}
}

// Google Decisions: khoá ở x-goog-api-key, Bearer bị 401; input thay state,
// tiêu chí noul đổi tên, usage tổng đổi về input/output, không có model.
func TestDoDuongGoogleDecisions(t *testing.T) {
	h := newSystemOneHarness(t)
	h.đặtGiá("gemini-decision-1")
	var sent map[string]any
	_, base := dựngNhàKhuôn(t, map[string]func(*http.Request, map[string]any) (int, string){
		"POST /v1beta/decisions": func(r *http.Request, b map[string]any) (int, string) {
			if r.Header.Get("x-goog-api-key") != "khoa-nguon" {
				return 401, `{"error":{"code":401,"message":"API keys are not supported by this API. Expected OAuth2 access token.","status":"UNAUTHENTICATED"}}`
			}
			sent = b
			return 200, `{"answers":{
 "damaged":{"type":"noul","noul":0.97,"confidence":0.97},
 "department":{"type":"choice","choice":"billing","probabilities":{"billing":0.9,"shipping":0.1},"confidence":0.9},
 "severity":{"type":"score","score":1.2,"probabilities":{"0":0.1,"1":0.6,"2":0.3},"legend":{"0":"Cosmetic","1":"Workaround available","2":"Fully blocked"},"confidence":0.6}},
 "usage":{"total_input_tokens":315,"input_tokens_by_modality":[{"modality":"TEXT","tokens":315}],"total_output_tokens":0,"total_tokens":315}}`
		},
	})
	src := h.nguồnKhuôn(base, catalog.ConfigModel{Name: "gemini-decision-1"})
	rec, out := h.post(fmt.Sprintf(thânBaKiểu, "gemini-decision-1", `{"message":"broken screen"}`))
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	if rt := h.routeOf(src.ID); rt.CallURL != base+"/v1beta/decisions" || rt.CallKind != systemone.KindGoogle || rt.CallAuth != systemone.AuthGoogle {
		t.Errorf("đường đã lưu: %+v", rt)
	}
	qs, _ := sent["questions"].(map[string]any)
	dmg, _ := qs["damaged"].(map[string]any)
	crit, _ := dmg["criteria"].(map[string]any)
	sev, _ := qs["severity"].(map[string]any)
	if sent["input"] != `{"message":"broken screen"}` || sent["state"] != nil ||
		crit["true_description"] != "The product itself is broken." || crit["true"] != nil ||
		fmt.Sprint(sev["criteria"]) != `[Cosmetic {"label":"Workaround available"} Fully blocked]` {
		t.Errorf("thân gửi Google: %v", sent)
	}
	a, _ := out["answers"].(map[string]any)
	if d, _ := a["damaged"].(map[string]any); d["noul"] != 0.97 || d["confidence"] != nil {
		t.Errorf("noul: %v", d)
	}
	if out["model"] != "gemini-decision-1" || strings.Contains(rec.Body.String(), "total_") {
		t.Errorf("câu trả khách: %s", rec.Body.String())
	}
	id, _, _, _, _, _ := h.lastRequest()
	if s, ok := h.settlement(id, "served"); !ok || s.CostMicro != 315 {
		t.Errorf("dòng chốt: %+v", s)
	}
}

// Cloudflare Workers AI, model bên thứ ba: POST <gốc>/run với thân bọc
// {"model","input"}, câu trả lời có thể trong phong bì result. Ảnh multipart
// của khách được đổi sang data_base64 vì đường này chỉ nhận JSON.
func TestDoDuongCloudflareJev(t *testing.T) {
	h := newSystemOneHarness(t)
	var sent []map[string]any
	_, base := dựngNhàKhuôn(t, map[string]func(*http.Request, map[string]any) (int, string){
		"POST /client/v4/accounts/acc/ai/run": func(r *http.Request, b map[string]any) (int, string) {
			if khoáBearer(r) != "khoa-nguon" {
				return 401, `{"result":null,"success":false,"errors":[{"code":10000,"message":"Authentication error"}],"messages":[]}`
			}
			if b["input"] == nil || b["model"] != "typesafe/jev" {
				return 400, `{"result":null,"success":false,"errors":[{"code":7003,"message":"Envelope needs model and input"}],"messages":[]}`
			}
			sent = append(sent, b)
			return 200, `{"result":{"model":"jev-1.13.0","answers":{"urgent":{"type":"noul","noul":0.96}},"usage":{"input_tokens":426,"output_tokens":73}},"success":true,"errors":[],"messages":[]}`
		},
	})
	base += "/client/v4/accounts/acc/ai"
	src := h.nguồnKhuôn(base, catalog.ConfigModel{Name: "typesafe/jev", Alias: "jev-1.13-free"})
	rec, out := h.post(thânJev)
	if rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	if rt := h.routeOf(src.ID); rt.CallURL != base+"/run" || rt.CallKind != systemone.KindCloudflare {
		t.Errorf("đường đã lưu: %+v", rt)
	}
	in, _ := sent[0]["input"].(map[string]any)
	if in["model"] != nil || in["state"] == nil || in["questions"] == nil {
		t.Errorf("input gửi Cloudflare: %v", in)
	}
	if out["model"] != "jev-1.13-free" || out["success"] != nil || out["answers"] == nil {
		t.Errorf("câu trả khách: %s", rec.Body.String())
	}
	id, _, _, _, _, _ := h.lastRequest()
	if s, ok := h.settlement(id, "served"); !ok || s.CostMicro != 426+2*73 {
		t.Errorf("dòng chốt: %+v", s)
	}

	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1, 2, 3}, 50)...)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	hd := textproto.MIMEHeader{}
	hd.Set("Content-Disposition", `form-data; name="request"`)
	hd.Set("Content-Type", "application/json")
	pw, _ := mw.CreatePart(hd)
	_, _ = io.WriteString(pw, `{"model":"jev-1.13-free","state":"photo","questions":{"a":{"type":"noul","instructions":"?"}},"assets":{"photo":{"type":"image","part":"asset-0"}}}`)
	hd = textproto.MIMEHeader{}
	hd.Set("Content-Disposition", `form-data; name="asset-0"; filename="asset-0"`)
	hd.Set("Content-Type", "image/png")
	pw, _ = mw.CreatePart(hd)
	_, _ = pw.Write(png)
	_ = mw.Close()
	if rec := h.postRaw(buf.Bytes(), map[string]string{"Content-Type": mw.FormDataContentType()}); rec.Code != 200 {
		t.Fatalf("multipart: mã %d, thân %s", rec.Code, rec.Body.String())
	}
	in, _ = sent[1]["input"].(map[string]any)
	asset := fmt.Sprint(in["assets"])
	if !strings.Contains(asset, "format:png") || !strings.Contains(asset, "data_base64:iVBORw0KGgo") || strings.Contains(asset, "part:") {
		t.Errorf("assets gửi Cloudflare: %s", asset)
	}
}

// Cloudflare, model của chính Cloudflare: id đầy đủ trên đường dẫn, thân System
// One không bọc với tên ngắn (schema của Clef đòi model khớp ^(clef|clef-flash)$).
func TestDoDuongCloudflareClef(t *testing.T) {
	h := newSystemOneHarness(t)
	_, base := dựngNhàKhuôn(t, map[string]func(*http.Request, map[string]any) (int, string){
		"POST /client/v4/accounts/acc/ai/run": func(*http.Request, map[string]any) (int, string) {
			return 400, `{"result":null,"success":false,"errors":[{"code":5006,"message":"required properties at '/' are 'model,state,questions'"}],"messages":[]}`
		},
		"POST /client/v4/accounts/acc/ai/run/@cf/cloudflare/clef": func(_ *http.Request, b map[string]any) (int, string) {
			if b["model"] != "clef" {
				return 400, `{"errors":[{"code":5006,"message":"model must match ^(clef|clef-flash)$"}]}`
			}
			return 200, `{"result":{"model":"clef","answers":{"urgent":{"type":"noul","noul":0.9}},"usage":{"input_tokens":120,"output_tokens":0}},"success":true,"errors":[],"messages":[]}`
		},
	})
	base += "/client/v4/accounts/acc/ai"
	src := h.nguồnKhuôn(base, catalog.ConfigModel{Name: "@cf/cloudflare/clef", Alias: "jev-1.13-free"})
	if rec, _ := h.post(thânJev); rec.Code != 200 {
		t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
	}
	if rt := h.routeOf(src.ID); rt.CallURL != base+"/run/{model}" || rt.CallKind != systemone.KindSystemOne {
		t.Errorf("đường đã lưu: %+v", rt)
	}
}

// Microsoft Foundry: gốc là <resource>/providers/microsoft, khuôn System One,
// khoá ở tiêu đề api-key. ScaleDown: /v1/scaledown, khoá ở x-api-key, usage có
// cost phải bỏ.
func TestDoDuongMicrosoftVaScaleDown(t *testing.T) {
	cases := []struct {
		ten, path, header, auth, prefix string
	}{
		{"Microsoft", "POST /providers/microsoft/v1/systemone", "api-key", systemone.AuthAPIKey, "/providers/microsoft"},
		{"ScaleDown", "POST /v1/scaledown", "x-api-key", systemone.AuthXAPIKey, ""},
	}
	for _, c := range cases {
		t.Run(c.ten, func(t *testing.T) {
			h := newSystemOneHarness(t)
			_, base := dựngNhàKhuôn(t, map[string]func(*http.Request, map[string]any) (int, string){
				c.path: func(r *http.Request, b map[string]any) (int, string) {
					if r.Header.Get(c.header) != "khoa-nguon" {
						return 401, `{"detail":"` + c.header + ` header is required"}`
					}
					return 200, fmt.Sprintf(`{"model":"microsoft-decision-1","answers":{"urgent":{"noul":0.98,"type":"noul"}},"usage":{"input_tokens":87,"output_tokens":3,"cost":0.0000026}}`)
				},
			})
			src := h.nguồnKhuôn(base+c.prefix, catalog.ConfigModel{Name: "jev-1.13-free"})
			rec, _ := h.post(thânJev)
			if rec.Code != 200 || strings.Contains(rec.Body.String(), "cost") {
				t.Fatalf("mã %d, thân %s", rec.Code, rec.Body.String())
			}
			rt := h.routeOf(src.ID)
			if rt.CallAuth != c.auth || rt.CallKind != systemone.KindSystemOne || rt.CallState != systemone.RouteOK {
				t.Errorf("đường đã lưu: %+v", rt)
			}
		})
	}
}

// Khoá sai: mọi kiểu gửi khoá đều 401 ở đường có thật thì dừng, không đi tiếp
// các đường khác, và lưu đường tạm.
func TestKhoaBiMoiKieuTuChoiThiDung(t *testing.T) {
	h := newSystemOneHarness(t)
	p, base := dựngNhàKhuôn(t, map[string]func(*http.Request, map[string]any) (int, string){
		"POST /v1/systemone": func(*http.Request, map[string]any) (int, string) {
			return 401, `{"detail":{"message":"Cannot authenticate with the server."}}`
		},
	})
	src := h.nguồnKhuôn(base, catalog.ConfigModel{Name: "jev-1.13-free"})
	probe, _ := h.svc.ProbeSource(t.Context(), src.ID, "")
	if len(p.lượt()) != 4 || probe.HTTPStatus != 401 || len(probe.Attempts) != 4 {
		t.Errorf("%d lượt gọi, gọi thử %+v", len(p.lượt()), probe)
	}
	for i, a := range probe.Attempts {
		if a.Auth == "" || a.Kind != systemone.KindSystemOne || (i > 0 && a.Auth == probe.Attempts[i-1].Auth) {
			t.Errorf("lần thử %d: %+v", i, a)
		}
	}
	if rt := h.routeOf(src.ID); rt.CallState != systemone.RouteTentative || rt.CallURL != base+"/v1/systemone" {
		t.Errorf("đường đã lưu: %+v", rt)
	}
}

// Đường dò bởi bản #56 (bảng cũ systemone_routes) vẫn được dùng: không dò lại,
// khuôn System One, khoá Bearer. Đường cũ đặt ở chỗ không ứng viên nào trúng,
// nên chỉ đọc bảng cũ mới gọi được.
func TestDuongCuCuaBan56VanDung(t *testing.T) {
	h := newSystemOneHarness(t)
	src := h.nguồnOpenCode()
	h.up.trả = func(_ int, c lượtSystemOne) (int, string) {
		if c.Path != "/inference/rieng/systemone" {
			return 404, `{}`
		}
		return 200, jevTrảLời(c)
	}
	cũ := strings.TrimSuffix(h.base, "/systemone") + "/rieng/systemone"
	if _, err := h.db.SQL().Exec(`INSERT INTO systemone_routes (source_id, base_url, call_url, call_state, detected_at)
		VALUES (?, ?, ?, 'ok', 1)`, src.ID, h.base, cũ); err != nil {
		t.Fatal(err)
	}
	if rec, _ := h.post(thânJev); rec.Code != 200 || len(h.up.gọi()) != 1 {
		t.Fatalf("mã %d, %d lượt gọi", rec.Code, len(h.up.gọi()))
	}
	if rt := h.routeOf(src.ID); rt.CallURL != cũ || rt.CallKind != systemone.KindSystemOne || rt.CallAuth != systemone.AuthBearer {
		t.Errorf("đường đọc từ bảng cũ: %+v", rt)
	}
}
