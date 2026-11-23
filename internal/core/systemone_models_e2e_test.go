package core

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/api"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/systemone"
)

// danhSáchOpenCode là khuôn /inference/v1/models của OpenCode đo ngày
// 2026-11-24, rút gọn: một model chat, một model embedding, hai model System One.
const danhSáchOpenCode = `{"object":"list","data":[
 {"id":"gpt-6-luna","name":"GPT-6 Luna","type":"chat","api":{"responses":{"base_url":"https://opencode.ai/inference/openai/v1"}},"cost":{"text":{"input":{"price":1.25},"output":{"price":10}}}},
 {"id":"voyage-4","name":"Voyage 4","type":"embedding","api":{"embeddings":{}}},
 {"id":"jev-1.13-free","name":"Jev 1.13 Free","type":"decision","api":{"systemone":{"base_url":"https://opencode.ai/inference/systemone/v1"}},"cost":{"text":{"input":{"price":0},"output":{"price":0}}}},
 {"id":"jev-1.14","name":"Jev 1.14","type":"decision","api":{"systemone":{"base_url":"https://opencode.ai/inference/systemone/v1"}},"cost":{"text":{"input":{"price":0.042},"output":{"price":0}}}}
]}`

func TestSystemOneLayDanhSachModelKieuOpenCode(t *testing.T) {
	h := newSystemOneHarness(t)
	var seen []string
	var keys []string
	h.up.trả = func(_ int, c lượtSystemOne) (int, string) {
		seen = append(seen, c.Path)
		keys = append(keys, c.Key)
		if c.Path == "/inference/v1/models" {
			return 200, danhSáchOpenCode
		}
		return 404, `{"error":{"message":"not found"}}`
	}
	out, err := h.svc.ListModels(t.Context(), systemone.ListInput{BaseURL: h.base, KeyFrom: h.cpaCred})
	if err != nil {
		t.Fatal(err)
	}
	// Bốn đường dưới gốc /inference/systemone đều 404, đường thứ năm bỏ đoạn
	// systemone mới là chỗ OpenCode liệt kê.
	if len(seen) != 5 || seen[4] != "/inference/v1/models" || seen[0] != "/inference/systemone/v1/models" {
		t.Errorf("thứ tự hỏi: %v", seen)
	}
	if keys[4] != "khoa-cpa-opencode" {
		t.Errorf("hỏi danh sách bằng khoá %q", keys[4])
	}
	if out.Kind != systemone.ListMarked || out.Total != 4 || len(out.Models) != 2 || out.Error != "" {
		t.Fatalf("danh sách: %+v", out)
	}
	byID := map[string]systemone.ListedModel{}
	for _, m := range out.Models {
		byID[m.ID] = m
	}
	// Harness có giá admin cho jev-1.13-free, không có cho jev-1.14.
	if !byID["jev-1.13-free"].Priced || byID["jev-1.14"].Priced {
		t.Errorf("đánh dấu giá MKP: %+v", out.Models)
	}
	if p := byID["jev-1.14"].InputPrice; p == nil || *p != 0.042 {
		t.Errorf("giá niêm yết jev-1.14: %v", p)
	}
}

func TestSystemOneLayDanhSachBangKhoaRiengDaLuu(t *testing.T) {
	h := newSystemOneHarness(t)
	src := h.addSource(systemone.SourceInput{Name: "B", APIKey: "khoa-rieng-b"})
	var key string
	h.up.trả = func(_ int, c lượtSystemOne) (int, string) {
		key = c.Key
		return 200, `{"data":[{"id":"jev-a","object":"model"},{"id":"jev-b","object":"model"}]}`
	}
	// Form sửa nguồn không gửi lại khoá: dùng khoá đã lưu của nguồn.
	out, err := h.svc.ListModels(t.Context(), systemone.ListInput{ID: src.ID, BaseURL: h.base})
	if err != nil {
		t.Fatal(err)
	}
	if key != "khoa-rieng-b" || out.Kind != systemone.ListUnmarked || len(out.Models) != 2 {
		t.Errorf("khoá %q, danh sách %+v", key, out)
	}
	// Khoá vừa gõ trên form thắng khoá đã lưu.
	if _, err := h.svc.ListModels(t.Context(), systemone.ListInput{ID: src.ID, BaseURL: h.base, APIKey: "khoa-moi"}); err != nil || key != "khoa-moi" {
		t.Errorf("khoá vừa gõ: %q, lỗi %v", key, err)
	}
}

func TestSystemOneLayDanhSachHongNoiRoLyDo(t *testing.T) {
	h := newSystemOneHarness(t)
	h.up.trả = func(int, lượtSystemOne) (int, string) { return 401, `{"error":{"message":"bad key"}}` }
	out, err := h.svc.ListModels(t.Context(), systemone.ListInput{BaseURL: h.base, KeyFrom: h.cpaCred})
	if err != nil || out.Error == "" || len(out.Attempts) == 0 {
		t.Fatalf("danh sách hỏng phải có lý do: %+v, lỗi %v", out, err)
	}
	for _, a := range out.Attempts {
		if a.Status != 401 || a.Note != "bad key" {
			t.Errorf("lần thử %+v", a)
		}
	}
	if _, err := h.svc.ListModels(t.Context(), systemone.ListInput{BaseURL: h.base, KeyFrom: "khong-co"}); err == nil {
		t.Error("credential CPA không có mà vẫn lấy danh sách")
	}
}

// TestTuyenQuanTriLayDanhSachModel đi qua đúng tuyến quản trị mà trang gọi.
func TestTuyenQuanTriLayDanhSachModel(t *testing.T) {
	h := newSystemOneHarness(t)
	h.up.trả = func(_ int, c lượtSystemOne) (int, string) {
		if c.Path == "/inference/v1/models" {
			return 200, danhSáchOpenCode
		}
		return 404, `{}`
	}
	app := &api.App{DB: h.db, StartedAt: store.Now(), SystemOne: h.svc}
	body, _ := json.Marshal(map[string]any{"base_url": h.base, "key_from": h.cpaCred})
	raw, err := app.Dispatch("POST", "/systemone/models", body)
	if err != nil {
		t.Fatal(err)
	}
	var env api.Envelope
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("vỏ: %s (%v)", raw, err)
	}
	var res struct {
		StatusCode int    `json:"StatusCode"`
		Body       []byte `json:"Body"`
	}
	if err := json.Unmarshal(env.Result, &res); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 || !strings.Contains(string(res.Body), `"jev-1.14"`) || strings.Contains(string(res.Body), `"gpt-6-luna"`) {
		t.Errorf("tuyến trả %d: %s", res.StatusCode, res.Body)
	}
	// Nhà cung cấp hỏng: tuyến trả 200 kèm error và từng đường đã thử, để form
	// hiện lý do ngay, không phải một mã 503 câm.
	h.up.trả = func(int, lượtSystemOne) (int, string) { return 503, `{}` }
	raw, _ = app.Dispatch("POST", "/systemone/models", body)
	_ = json.Unmarshal(raw, &env)
	_ = json.Unmarshal(env.Result, &res)
	if res.StatusCode != 200 || !strings.Contains(string(res.Body), `"error"`) || !strings.Contains(string(res.Body), `"status":503`) {
		t.Errorf("lỗi nhà cung cấp qua tuyến phải trả 200 kèm lý do: %d %s", res.StatusCode, res.Body)
	}
}
