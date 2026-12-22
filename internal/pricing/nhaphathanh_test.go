package pricing

import (
	"context"
	"testing"
)

// Các mã khối dưới đây là mã thật models.dev dùng, đọc ngày 2026-12-22.

func hangTheoTen(t *testing.T, parse func([]byte) ([]BaseRow, error), raw string) map[string]BaseRow {
	t.Helper()
	rows, err := parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]BaseRow{}
	for _, r := range rows {
		out[r.Model] = r
	}
	return out
}

// TestModelsDevNhanKhoiCuaChinhNhaLam: models.dev đặt mã khối theo tên cổng bán,
// không theo tên nhà phát hành. Bản trước chỉ biết "zhipu", "moonshot", "qwen",
// nên giá niêm yết của GLM, Kimi, Qwen bị coi là giá bán lại và model tính theo
// trung vị của các nhà bán lại.
func TestModelsDevNhanKhoiCuaChinhNhaLam(t *testing.T) {
	const raw = `{
	"zai":{"models":{"glm-5.3-flash":{"cost":{"input":0.15,"output":0.5}}}},
	"zhipuai":{"models":{"glm-5.3-flash":{"cost":{"input":0.11952,"output":0.41831}},"glm-noi-dia":{"cost":{"input":0.3,"output":0.9}}}},
	"zai-coding-plan":{"models":{"glm-5.3-flash":{"cost":{"input":0.01,"output":0.01}},"glm-chi-trong-goi":{"cost":{"input":0.01,"output":0.01}}}},
	"moonshotai":{"models":{"kimi-k3":{"cost":{"input":0.6,"output":2.5}}}},
	"moonshotai-cn":{"models":{"kimi-k3":{"cost":{"input":0.5,"output":2}}}},
	"alibaba":{"models":{"qwen3.8-max":{"cost":{"input":1.2,"output":6}},"kimi-k3":{"cost":{"input":0.9,"output":4}},"minimax-m3":{"cost":{"input":0.9,"output":4}},"qvq-max":{"cost":{"input":0.8,"output":3.2}}}},
	"alibaba-token-plan-cn":{"models":{"qwen3.8-max":{"cost":{"input":0.02,"output":0.02}}}},
	"openai":{"models":{"text-embedding-3-small":{"cost":{"input":0.02,"output":0}}}},
	"ban-lai-1":{"models":{"glm-5.3-flash":{"cost":{"input":0.07,"output":0.2}},"glm-noi-dia":{"cost":{"input":0.1,"output":0.3}},"kimi-k3":{"cost":{"input":0.3,"output":1}},"qwen3.8-max":{"cost":{"input":0.4,"output":2}},"minimax-m3":{"cost":{"input":0.3,"output":1}},"qvq-max":{"cost":{"input":0.1,"output":0.1}},"text-embedding-3-small":{"cost":{"input":0.09,"output":0}}}},
	"ban-lai-2":{"models":{"glm-5.3-flash":{"cost":{"input":0.09,"output":0.3}},"glm-noi-dia":{"cost":{"input":0.1,"output":0.3}},"kimi-k3":{"cost":{"input":0.3,"output":1}},"qwen3.8-max":{"cost":{"input":0.4,"output":2}},"minimax-m3":{"cost":{"input":0.3,"output":1}},"qvq-max":{"cost":{"input":0.1,"output":0.1}},"text-embedding-3-small":{"cost":{"input":0.09,"output":0}}}}
	}`
	got := hangTheoTen(t, parseModelsDev, raw)
	for _, c := range []struct {
		ten, model string
		in, out    float64
		pub        bool
	}{
		{"cổng quốc tế thắng cổng nội địa, nhà bán lại và gói thuê bao", "glm-5.3-flash", 0.15, 0.5, true},
		{"chỉ có cổng nội địa thì vẫn thắng nhà bán lại", "glm-noi-dia", 0.3, 0.9, true},
		{"Kimi theo Moonshot, không theo khối alibaba bán kèm", "kimi-k3", 0.6, 2.5, true},
		{"Qwen theo alibaba", "qwen3.8-max", 1.2, 6, true},
		{"model của hãng khác trong khối alibaba là hàng bán lại", "minimax-m3", 0.3, 1, false},
		{"tên lạ trong khối của nhà phát hành vẫn là của họ", "qvq-max", 0.8, 3.2, true},
		{"khối openai giữ như trước", "text-embedding-3-small", 0.02, 0, true},
	} {
		canGia(t, c.ten, got[c.model], c.in, c.out)
		if got[c.model].IsPublisher != c.pub {
			t.Errorf("%s: cờ nhà phát hành = %v, muốn %v", c.ten, got[c.model].IsPublisher, c.pub)
		}
	}
	if r, co := got["glm-chi-trong-goi"]; co {
		t.Errorf("giá trong gói thuê bao thành giá niêm yết: %+v", r)
	}
}

// TestLiteLLMCatTienToNhaPhatHanh: hàng "zai/glm-5" phải về đúng tên glm-5, nếu
// không nó thua hàng mang đúng tên của nguồn khác. Và chủ không gian tên chỉ là
// nhà phát hành của model do chính họ làm ra.
func TestLiteLLMCatTienToNhaPhatHanh(t *testing.T) {
	got := hangTheoTen(t, parseLiteLLM, `{
	"zai/glm-5":{"input_cost_per_token":1e-6,"output_cost_per_token":3.2e-6},
	"openrouter/z-ai/glm-5":{"input_cost_per_token":4e-7,"output_cost_per_token":1.4e-6},
	"moonshotai/kimi-k3":{"input_cost_per_token":6e-7,"output_cost_per_token":2.5e-6},
	"dashscope/qwen3.8-max":{"input_cost_per_token":1.2e-6,"output_cost_per_token":6e-6},
	"claude-opus-5":{"input_cost_per_token":5e-6,"output_cost_per_token":2.5e-5},
	"vertex_ai/claude-opus-5":{"input_cost_per_token":6e-6,"output_cost_per_token":3e-5}
	}`)
	for model, gia := range map[string][2]float64{
		"glm-5": {1, 3.2}, "kimi-k3": {0.6, 2.5}, "qwen3.8-max": {1.2, 6}, "claude-opus-5": {5, 25},
	} {
		canGia(t, model, got[model], gia[0], gia[1])
		if !got[model].IsPublisher {
			t.Errorf("%s không mang cờ nhà phát hành", model)
		}
	}
}

// TestGLMTinhTheoGiaNiemYet đi trọn đường đồng bộ rồi tra giá.
func TestGLMTinhTheoGiaNiemYet(t *testing.T) {
	db := newDB(t)
	stubFetch(t, map[string]string{
		sourceURL(t, "models.dev"): `{"zai":{"models":{"glm-5":{"cost":{"input":1,"output":3.2}}}},
			"a":{"models":{"glm-5":{"cost":{"input":0.5,"output":1.6}}}},"b":{"models":{"glm-5":{"cost":{"input":0.4,"output":1.4}}}}}`,
		sourceURL(t, "litellm"):    `{"zai/glm-5":{"input_cost_per_token":0.000001,"output_cost_per_token":0.0000032}}`,
		sourceURL(t, "openrouter"): `{"data":[{"id":"z-ai/glm-5","pricing":{"prompt":"0.0000004","completion":"0.0000014"}}]}`,
	})
	if _, err := SyncAll(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	for _, model := range []string{"glm-5", "z-ai/glm-5"} {
		if got := giaiGia(t, db, model); got.InputPerMtok != 1_000_000 || got.OutputPerMtok != 3_200_000 {
			t.Fatalf("%s: vào %v ra %v, muốn giá niêm yết 1000000 và 3200000", model, got.InputPerMtok, got.OutputPerMtok)
		}
	}
}
