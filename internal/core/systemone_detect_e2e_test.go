package core

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/systemone"
)

// nhàGiả đóng một nhà cung cấp System One với đúng các đường của nó: khoá
// "PHƯƠNG THỨC đường?truy vấn" → câu trả lời. Đường không khai trả 404, như máy
// chủ thật, để phép dò phải tự tìm ra đường đúng.
type nhàGiả struct {
	mu     sync.Mutex
	routes map[string]func(body map[string]any) (int, string)
	seen   []string
}

func (p *nhàGiả) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	k := r.Method + " " + r.URL.Path
	if r.URL.RawQuery != "" {
		k += "?" + r.URL.RawQuery
	}
	p.mu.Lock()
	p.seen = append(p.seen, k)
	h := p.routes[k]
	p.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if h == nil {
		w.WriteHeader(404)
		_, _ = io.WriteString(w, `{"detail":"Not Found"}`)
		return
	}
	status, out := h(body)
	w.WriteHeader(status)
	_, _ = io.WriteString(w, out)
}

func (p *nhàGiả) đã() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.seen...)
}

func trảJev(body map[string]any) (int, string) {
	return 200, jevTrảLời(lượtSystemOne{Body: body})
}

func dựngNhàGiả(t *testing.T, routes map[string]func(map[string]any) (int, string)) (*nhàGiả, string) {
	t.Helper()
	p := &nhàGiả{routes: routes}
	srv := httptest.NewServer(p)
	t.Cleanup(srv.Close)
	return p, srv.URL
}

func (h *systemoneHarness) nguồn(base string, models ...string) systemone.Source {
	h.t.Helper()
	var ms []catalog.ConfigModel
	for _, m := range models {
		ms = append(ms, catalog.ConfigModel{Name: m})
	}
	src, err := h.svc.SaveSource(systemone.SourceInput{Name: "N", BaseURL: base, APIKey: "khoa-nguon", Models: ms})
	if err != nil {
		h.t.Fatalf("lưu nguồn: %v", err)
	}
	return src
}

func (h *systemoneHarness) routeOf(id string) systemone.Route {
	h.t.Helper()
	ov, err := h.svc.Overview()
	if err != nil {
		h.t.Fatal(err)
	}
	for _, s := range ov.Sources {
		if s.ID == id {
			return s.Route
		}
	}
	h.t.Fatalf("không thấy nguồn %s", id)
	return systemone.Route{}
}

// TypeSafe chính chủ: gốc https://api.typesafe.ai, gọi /v1/systemone, liệt kê
// /v1/models theo khuôn {"models":[{name, description, release_date}]}.
func TestDoDuongTypeSafeChinhChu(t *testing.T) {
	h := newSystemOneHarness(t)
	h.attachCredit(1_000_000_000)
	p, base := dựngNhàGiả(t, map[string]func(map[string]any) (int, string){
		"POST /v1/systemone": trảJev,
		"GET /v1/models": func(map[string]any) (int, string) {
			return 200, `{"models":[{"name":"jev-latest","description":"x","release_date":"2026-10-14"},{"name":"jev-1.13.0","description":"y","release_date":"2026-09-15"}]}`
		},
	})
	src := h.nguồn(base, "jev-1.13-free")
	list, err := h.svc.ListModels(t.Context(), systemone.ListInput{ID: src.ID, BaseURL: base})
	if err != nil || list.Kind != systemone.ListTypeSafe || len(list.Models) != 2 || list.Models[0].ID != "jev-1.13.0" {
		t.Fatalf("danh sách: %+v, lỗi %v", list, err)
	}
	probe, err := h.svc.ProbeSource(t.Context(), src.ID, "")
	if err != nil || probe.State != systemone.ProbeOK || len(probe.Attempts) != 1 {
		t.Fatalf("gọi thử: %+v, lỗi %v", probe, err)
	}
	rt := h.routeOf(src.ID)
	if rt.CallURL != base+"/v1/systemone" || rt.CallState != systemone.RouteOK ||
		rt.ListURL != base+"/v1/models" || rt.ListKind != systemone.ListTypeSafe {
		t.Errorf("đường đã lưu: %+v", rt)
	}
	before := len(p.đã())
	if rec, _ := h.post(thânJev); rec.Code != 200 {
		t.Fatalf("lượt thật: %d %s", rec.Code, rec.Body.String())
	}
	if got := p.đã()[before:]; len(got) != 1 || got[0] != "POST /v1/systemone" {
		t.Errorf("lượt thật phải đi thẳng đường đã lưu: %v", got)
	}
}

// Nguồn OpenCode lưu từ bản trước mang gốc …/systemone/v1: chưa có đường đã
// dò, lượt thật tự thử /v1/v1/systemone (404) rồi /systemone, và lưu đường ấy.
func TestDoDuongNguonCuCoV1VanChay(t *testing.T) {
	h := newSystemOneHarness(t)
	h.attachCredit(1_000_000_000)
	old := h.addSource(systemone.SourceInput{Name: "OpenCode cũ", BaseURL: h.base + "/v1", KeyFrom: h.cpaCred})
	if rec, _ := h.post(thânJev); rec.Code != 200 {
		t.Fatalf("lượt đầu: %d %s", rec.Code, rec.Body.String())
	}
	calls := h.up.gọi()
	if len(calls) != 2 || calls[0].Path != "/inference/systemone/v1/v1/systemone" || calls[1].Path != "/inference/systemone/v1/systemone" {
		t.Fatalf("thứ tự dò: %+v", calls)
	}
	if rt := h.routeOf(old.ID); rt.CallURL != h.base+"/v1/systemone" || rt.CallState != systemone.RouteOK {
		t.Errorf("đường đã lưu: %+v", rt)
	}
	if rec, _ := h.post(thânJev); rec.Code != 200 || len(h.up.gọi()) != 3 {
		t.Errorf("lượt hai phải gọi thẳng một lần: mã %d, tổng %d lượt", rec.Code, len(h.up.gọi()))
	}
}

// AI/ML API: thân System One nhưng đường là /v1/decisions.
func TestDoDuongAIMLDungV1Decisions(t *testing.T) {
	h := newSystemOneHarness(t)
	h.attachCredit(1_000_000_000)
	_, base := dựngNhàGiả(t, map[string]func(map[string]any) (int, string){"POST /v1/decisions": trảJev})
	src := h.nguồn(base, "jev-1.13-free")
	probe, _ := h.svc.ProbeSource(t.Context(), src.ID, "")
	if probe.State != systemone.ProbeOK || len(probe.Attempts) != 3 {
		t.Fatalf("gọi thử: %+v", probe)
	}
	if rt := h.routeOf(src.ID); rt.CallURL != base+"/v1/decisions" {
		t.Errorf("đường đã lưu: %+v", rt)
	}
}

// OpenRouter: /v1/models mặc định chỉ có model chat (đo được 0 model quyết
// định); phải hỏi ?output_modalities=decisions. Giá theo pricing.prompt.
func TestDoDanhSachKieuOpenRouter(t *testing.T) {
	h := newSystemOneHarness(t)
	p, base := dựngNhàGiả(t, map[string]func(map[string]any) (int, string){
		"GET /api/v1/models": func(map[string]any) (int, string) {
			return 200, `{"data":[{"id":"openai/gpt-6","architecture":{"modality":"text->text","output_modalities":["text"]}}]}`
		},
		"GET /api/v1/models?output_modalities=decisions": func(map[string]any) (int, string) {
			return 200, `{"data":[{"id":"typesafe/jev-1.14","name":"TypeSafe: Jev 1.14","architecture":{"modality":"text+image->decisions","output_modalities":["decisions"]},"pricing":{"prompt":"0.000000042","completion":"0"}},{"id":"google/gemini-decision-1","architecture":{"output_modalities":["decisions"]}}]}`
		},
	})
	list, err := h.svc.ListModels(t.Context(), systemone.ListInput{BaseURL: base + "/api", APIKey: "k"})
	if err != nil || list.Kind != systemone.ListMarked || len(list.Models) != 2 {
		t.Fatalf("danh sách: %+v, lỗi %v (đã hỏi %v)", list, err, p.đã())
	}
	jev := list.Models[1]
	if jev.ID != "typesafe/jev-1.14" || jev.InputPrice == nil || *jev.InputPrice < 0.0419 || *jev.InputPrice > 0.0421 {
		t.Errorf("model và giá niêm yết: %+v", jev)
	}
	if len(list.Attempts) != 2 || !strings.Contains(list.Attempts[0].Note, "không model quyết định nào") {
		t.Errorf("lần thử: %+v", list.Attempts)
	}
}

// Venice (?type=decision), AI/ML API (/models, type internal/decisions),
// Vercel (type evaluation), Baseten (tiền tố decision-models/).
func TestDoDanhSachCacDauHieuKhac(t *testing.T) {
	h := newSystemOneHarness(t)
	cases := []struct {
		ten    string
		routes map[string]func(map[string]any) (int, string)
		want   string
	}{
		{"Venice", map[string]func(map[string]any) (int, string){
			"GET /api/v1/models": func(map[string]any) (int, string) {
				return 200, `{"data":[{"id":"llama","type":"text"}]}`
			},
			"GET /api/v1/models?type=decision": func(map[string]any) (int, string) {
				return 200, `{"data":[{"id":"jev-latest","type":"decision"}]}`
			},
		}, "jev-latest"},
		{"AI/ML API", map[string]func(map[string]any) (int, string){
			"GET /api/models": func(map[string]any) (int, string) {
				return 200, `{"data":[{"id":"gpt-x","type":"chat-completion"},{"id":"typesafe/jev","type":"internal/decisions"}]}`
			},
		}, "typesafe/jev"},
		{"Vercel", map[string]func(map[string]any) (int, string){
			"GET /api/v1/models": func(map[string]any) (int, string) {
				return 200, `{"object":"list","data":[{"id":"openai/gpt-6","type":"language"},{"id":"typesafe-ai/jev","type":"evaluation"}]}`
			},
		}, "typesafe-ai/jev"},
		{"Baseten", map[string]func(map[string]any) (int, string){
			"GET /api/v1/models": func(map[string]any) (int, string) {
				return 200, `{"data":[{"id":"deepseek-ai/DeepSeek-V4"},{"id":"decision-models/baseten-bison-latest"}]}`
			},
		}, "decision-models/baseten-bison-latest"},
	}
	for _, c := range cases {
		_, base := dựngNhàGiả(t, c.routes)
		list, err := h.svc.ListModels(t.Context(), systemone.ListInput{BaseURL: base + "/api", APIKey: "k"})
		if err != nil || len(list.Models) != 1 || list.Models[0].ID != c.want {
			t.Errorf("%s: %+v, lỗi %v", c.ten, list, err)
		}
	}
}

// Danh sách không đánh dấu gì (kiểu OpenAI trơn) chỉ được dùng khi không
// đường nào cho danh sách có đánh dấu, và khi ấy hiện hết.
func TestDoDanhSachKhongDanhDauLaPhuongAnCuoi(t *testing.T) {
	h := newSystemOneHarness(t)
	_, base := dựngNhàGiả(t, map[string]func(map[string]any) (int, string){
		"GET /v1/models": func(map[string]any) (int, string) {
			return 200, `{"object":"list","data":[{"id":"typesafe-jev-1.13.0","object":"model"},{"id":"llama-3","object":"model"}]}`
		},
	})
	list, err := h.svc.ListModels(t.Context(), systemone.ListInput{BaseURL: base, APIKey: "k"})
	if err != nil || list.Kind != systemone.ListUnmarked || len(list.Models) != 2 || len(list.Attempts) != 4 {
		t.Errorf("danh sách: %+v, lỗi %v", list, err)
	}
}

// Không đường nào trả answers mà có đường 401: lưu đường ấy ở trạng thái
// tentative, nói rõ lý do; khách gọi thì nhận lỗi của nguồn, không dò lại.
func TestDoDuongKhoaHongLuuTentative(t *testing.T) {
	h := newSystemOneHarness(t)
	h.attachCredit(1_000_000_000)
	_, base := dựngNhàGiả(t, map[string]func(map[string]any) (int, string){
		"POST /v1/systemone": func(map[string]any) (int, string) {
			return 401, `{"detail":{"error_type":"authentication_error","message":"Cannot authenticate with the server. Please check your API key and try again."}}`
		},
	})
	src := h.nguồn(base, "jev-1.13-free")
	probe, _ := h.svc.ProbeSource(t.Context(), src.ID, "")
	if probe.State != systemone.ProbeFailed || probe.HTTPStatus != 401 || !strings.Contains(probe.Detail, "Cannot authenticate") {
		t.Fatalf("gọi thử: %+v", probe)
	}
	if rt := h.routeOf(src.ID); rt.CallURL != base+"/v1/systemone" || rt.CallState != systemone.RouteTentative {
		t.Errorf("đường đã lưu: %+v", rt)
	}
}

// Không đường nào khớp (ví dụ Cloudflare, OpenAI Decisions): gọi thử báo rõ,
// lượt thật trả lỗi kèm danh sách đường đã thử, không tính tiền.
func TestDoDuongKhongDuongNaoKhop(t *testing.T) {
	h := newSystemOneHarness(t)
	h.attachCredit(1_000_000_000)
	_, base := dựngNhàGiả(t, nil)
	src := h.nguồn(base, "jev-1.13-free")
	probe, _ := h.svc.ProbeSource(t.Context(), src.ID, "")
	if probe.State != systemone.ProbeFailed || len(probe.Attempts) != 4 || !strings.Contains(probe.Detail, "không đường gọi nào khớp") {
		t.Fatalf("gọi thử: %+v", probe)
	}
	if rt := h.routeOf(src.ID); rt.CallURL != "" {
		t.Errorf("không khớp mà vẫn lưu đường: %+v", rt)
	}
	rec, _ := h.post(thânJev)
	if rec.Code == 200 || h.usedAmount() != 0 {
		t.Errorf("lượt thật: mã %d, đã thu %d", rec.Code, h.usedAmount())
	}
	_, _, _, _, _, detail := h.lastRequest()
	if !strings.Contains(detail, "không đường gọi nào") {
		t.Errorf("sổ không ghi lý do: %q", detail)
	}
}

// Đổi địa chỉ gốc là bỏ đường đã dò.
func TestDoiDiaChiGocThiDoLai(t *testing.T) {
	h := newSystemOneHarness(t)
	_, base := dựngNhàGiả(t, map[string]func(map[string]any) (int, string){"POST /v1/systemone": trảJev})
	src := h.nguồn(base, "jev-1.13-free")
	if p, _ := h.svc.ProbeSource(t.Context(), src.ID, ""); p.State != systemone.ProbeOK {
		t.Fatalf("gọi thử: %+v", p)
	}
	if _, err := h.svc.SaveSource(systemone.SourceInput{ID: src.ID, Name: "N", BaseURL: base + "/khac",
		Models: []catalog.ConfigModel{{Name: "jev-1.13-free"}}}); err != nil {
		t.Fatal(err)
	}
	if rt := h.routeOf(src.ID); rt.CallURL != "" {
		t.Errorf("đổi gốc mà còn đường cũ: %+v", rt)
	}
}
