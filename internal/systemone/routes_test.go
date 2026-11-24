package systemone

import (
	"reflect"
	"strings"
	"testing"
)

func TestDuongGoiThuTheoThuTu(t *testing.T) {
	got := callCandidates("https://api.typesafe.ai/")
	b := "https://api.typesafe.ai"
	want := []callCandidate{
		{b + "/v1/systemone", KindSystemOne}, {b + "/systemone", KindSystemOne},
		{b + "/v1/decisions", KindSystemOne}, {b + "/v1/decisions", KindOpenAI},
		{b + "/decisions", KindSystemOne}, {b + "/decisions", KindOpenAI}, {b + "/decisions", KindGoogle},
		{b + "/v1/scaledown", KindSystemOne}, {b + "/v1beta/decisions", KindGoogle},
		{b + "/run", KindCloudflare}, {b + "/run/{model}", KindSystemOne},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("TypeSafe: %v", got)
	}
	// Gốc đã kèm /v1 (OpenCode lưu từ bản trước): đường thứ hai là đường đúng.
	if got := callCandidates("https://opencode.ai/inference/systemone/v1"); got[1].URL != "https://opencode.ai/inference/systemone/v1/systemone" {
		t.Errorf("gốc có /v1: %v", got)
	}
}

func TestDiaChiDanhSachThuTheoThuTu(t *testing.T) {
	got := listCandidates("https://opencode.ai/inference/systemone/v1")
	idx := func(s string) int {
		for i, v := range got {
			if v == s {
				return i
			}
		}
		return -1
	}
	for _, must := range []string{
		"https://opencode.ai/inference/systemone/v1/v1/models",
		"https://opencode.ai/inference/systemone/v1/models",
		"https://opencode.ai/inference/v1/models",
		"https://opencode.ai/inference/systemone/v1/models?output_modalities=decisions",
		"https://opencode.ai/inference/systemone/v1/models?type=decision",
	} {
		if idx(must) < 0 {
			t.Errorf("thiếu %s trong %v", must, got)
		}
	}
	if len(got) != len(dedupe(got)) {
		t.Errorf("trùng đường: %v", got)
	}
	if got := listCandidates("https://api.typesafe.ai"); got[0] != "https://api.typesafe.ai/v1/models" || len(got) != 4 {
		t.Errorf("TypeSafe: %v", got)
	}
}

func TestDocDanhSachMoiKhuon(t *testing.T) {
	cases := []struct {
		ten, raw, kind string
		ids            []string
	}{
		{"TypeSafe", `{"models":[{"name":"jev-latest","description":"x","release_date":"2026-10-14"}]}`, ListTypeSafe, []string{"jev-latest"}},
		{"OpenCode", `{"data":[{"id":"jev-1.14","name":"Jev","type":"decision","api":{"systemone":{}}},{"id":"gpt","type":"chat","api":{"responses":{}}}]}`, ListMarked, []string{"jev-1.14"}},
		{"OpenRouter", `{"data":[{"id":"typesafe/jev-1.14","architecture":{"output_modalities":["decisions"]}},{"id":"x","architecture":{"output_modalities":["text"]}}]}`, ListMarked, []string{"typesafe/jev-1.14"}},
		{"Vercel", `{"data":[{"id":"typesafe-ai/jev","type":"evaluation"},{"id":"openai/gpt-6","type":"language"}]}`, ListMarked, []string{"typesafe-ai/jev"}},
		{"AI/ML", `[{"id":"typesafe/jev","type":"internal/decisions"},{"id":"typesafe/jev-router","type":"chat-completion"}]`, ListMarked, []string{"typesafe/jev"}},
		{"Baseten", `{"data":[{"id":"decision-models/baseten-bison-latest"},{"id":"deepseek"}]}`, ListMarked, []string{"decision-models/baseten-bison-latest"}},
		{"OpenAI trơn", `{"object":"list","data":[{"id":"a","object":"model"},{"id":"b","object":"model"}]}`, ListUnmarked, []string{"a", "b"}},
		{"chỉ có model chat", `{"data":[{"id":"x","architecture":{"output_modalities":["text"]}}]}`, ListMarked, nil},
	}
	for _, c := range cases {
		pl, ok := parseList([]byte(c.raw))
		var ids []string
		for _, e := range pl.entries {
			ids = append(ids, entryID(e))
		}
		if !ok || pl.kind != c.kind || !reflect.DeepEqual(ids, c.ids) {
			t.Errorf("%s: ok=%v kind=%s ids=%v", c.ten, ok, pl.kind, ids)
		}
	}
	for _, bad := range []string{`{"detail":"Not Found"}`, `"x"`, `{"models":"x"}`} {
		if _, ok := parseList([]byte(bad)); ok {
			t.Errorf("%s bị coi là danh sách", bad)
		}
	}
	// OpenCode có cả id lẫn name: không phải khuôn TypeSafe.
	if pl, _ := parseList([]byte(`{"models":[{"id":"a","name":"A"}]}`)); pl.kind == ListTypeSafe {
		t.Error("mục có id bị coi là khuôn TypeSafe")
	}
}

func TestDocLoiMoiKhuon(t *testing.T) {
	cases := map[string]string{
		`{"error":{"message":"Insufficient balance"}}`:                                                     "Insufficient balance",
		`{"error":"Provide your API key in the Authorization: Bearer header."}`:                            "Provide your API key",
		`{"detail":"max_tokens_exceeded"}`:                                                                 "max_tokens_exceeded",
		`{"detail":{"error_type":"authentication_error","message":"Cannot authenticate"}}`:                 "Cannot authenticate",
		`{"detail":[{"loc":["body","questions","a","criteria"],"msg":"Field required","type":"missing"}]}`: "body.questions.a.criteria: Field required",
		`{"title":"Unauthorized","status":401,"message":"Invalid key"}`:                                    "Invalid key",
	}
	for raw, want := range cases {
		if got := errorMessage([]byte(raw), 400); !strings.Contains(got, want) {
			t.Errorf("%s → %q, muốn chứa %q", raw, got, want)
		}
	}
}

// TestBoTruongCuaCacNhaCungCap dùng khuôn OpenRouter, Vercel và AI/ML API
// theo tài liệu chính chủ.
func TestBoTruongCuaCacNhaCungCap(t *testing.T) {
	raw := `{"id":"gen-dec-1","provider":"TypeSafe","model":"typesafe/jev-1.14-20261014","answers":{"a":{"type":"noul","noul":0.9}},
		"usage":{"input_tokens":10,"output_tokens":1,"cost":0.0000004,"cost_details":{"x":1},"is_byok":false},
		"provider_metadata":{"gateway":{"cost":"1"}},"meta":{"usd_spent":1,"provider":"typesafe"},"annotations":[]}`
	clean, in, out, usage, ok := sanitize([]byte(raw), "jev")
	if !ok || !usage || in != 10 || out != 1 {
		t.Fatalf("ok=%v usage=%v in=%d out=%d", ok, usage, in, out)
	}
	for _, leak := range []string{"gen-dec", "TypeSafe", "cost", "is_byok", "provider_metadata", "usd_spent", "20261014"} {
		if strings.Contains(string(clean), leak) {
			t.Errorf("câu trả khách còn %q: %s", leak, clean)
		}
	}
}
