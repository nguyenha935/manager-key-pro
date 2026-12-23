package tokens

import (
	"strings"
	"testing"
)

// Kiểm chéo chiều ra khi nhà cung cấp khai suy luận NGOÀI token ra.
//
// Bộ đếm ký tự đếm cả chữ suy luận, nên vế token cũng phải gồm phần suy luận đã
// khai. So với riêng token ra thì một lượt nghĩ dài đáp ngắn bị coi là khai hụt,
// và khách trả phần suy luận hai lần: một lần theo lời khai, một lần trong số ước
// lượng thay cho token ra.
//
// 5.200 ký tự với tỷ lệ 2,8 là 1.857 token; ngưỡng nghi ngờ của nó là 433.
func TestKiemCheoChieuRaTinhCaSuyLuanTachRoi(t *testing.T) {
	chữ := strings.Repeat("abcd ", 1040)
	openAI := func(trường, usage string) []string {
		return []string{
			`{"choices":[{"delta":{"` + trường + `":"` + chữ + `"}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":` + usage + `}`,
		}
	}
	gemini := func(part, usage string) []string {
		return []string{
			`{"candidates":[{"content":{"parts":[{"text":"` + chữ + `"` + part + `}]}}]}`,
			`{"candidates":[{"finishReason":"STOP"}],"usageMetadata":` + usage + `}`,
		}
	}
	const nghĩ = `,"thought":true`

	for _, ca := range []struct {
		tên, định, nguồn string
		khung            []string
		ra, suyLuận      int64
		từ               Source
	}{
		{"OpenAI Chat qua antigravity, nghĩ dài đáp ngắn", "openai", "antigravity",
			openAI("reasoning_content", `{"prompt_tokens":1000,"completion_tokens":20,"total_tokens":2520,
				"completion_tokens_details":{"reasoning_tokens":1500}}`),
			20, 1500, SourceUpstream},
		{"Gemini không khai tổng, nghĩ dài đáp ngắn", "gemini", "gemini",
			gemini(nghĩ, `{"promptTokenCount":1000,"candidatesTokenCount":20,"thoughtsTokenCount":1500}`),
			20, 1500, SourceUpstream},
		{"Gemini qua antigravity, tổng gồm token công cụ", "gemini", "antigravity",
			gemini(nghĩ, `{"promptTokenCount":1000,"candidatesTokenCount":20,"thoughtsTokenCount":1500,
				"toolUsePromptTokenCount":30,"totalTokenCount":2550}`),
			20, 1500, SourceUpstream},

		// Khai hụt thật thì vẫn thay, và phần suy luận đã khai nằm TRONG số ước lượng.
		{"khai hụt, không có suy luận", "openai", "antigravity",
			openAI("content", `{"prompt_tokens":1000,"completion_tokens":20,"total_tokens":1020}`),
			1857, 0, SourceEstimated},
		{"khai hụt, có ít suy luận", "openai", "antigravity",
			openAI("content", `{"prompt_tokens":1000,"completion_tokens":20,"total_tokens":1120,
				"completion_tokens_details":{"reasoning_tokens":100}}`),
			1757, 100, SourceEstimated},
		{"khai hụt, Gemini khai đủ tổng", "gemini", "gemini",
			gemini("", `{"promptTokenCount":1000,"candidatesTokenCount":20,"thoughtsTokenCount":100,"totalTokenCount":1120}`),
			1757, 100, SourceEstimated},
		// Đệm lớn hơn token vào thì phần suy luận khai riêng không vào được dòng chốt, nên nó
		// không chứng minh được gì cho chiều ra.
		{"đệm lớn hơn token vào", "gemini", "gemini",
			gemini(nghĩ, `{"promptTokenCount":1000,"cachedContentTokenCount":20000,"candidatesTokenCount":20,"thoughtsTokenCount":1500}`),
			1857, 0, SourceEstimated},

		// Suy luận nằm TRONG token ra: không đổi gì.
		{"tổng nói suy luận nằm trong token ra", "openai", "antigravity",
			openAI("reasoning_content", `{"prompt_tokens":1000,"completion_tokens":1520,"total_tokens":2520,
				"completion_tokens_details":{"reasoning_tokens":1500}}`),
			20, 1500, SourceUpstream},
		{"Gemini khai đủ tổng, nghĩ dài đáp ngắn", "gemini", "gemini",
			gemini(nghĩ, `{"promptTokenCount":1000,"candidatesTokenCount":20,"thoughtsTokenCount":1500,"totalTokenCount":2520}`),
			20, 1500, SourceUpstream},
		{"OpenAI khai hụt", "openai", "openai",
			openAI("content", `{"prompt_tokens":1000,"completion_tokens":20,"total_tokens":1020,
				"completion_tokens_details":{"reasoning_tokens":10}}`),
			1847, 10, SourceEstimated},
	} {
		t.Run(ca.tên, func(t *testing.T) {
			var (
				u    Usage
				kýTự int64
			)
			for _, k := range ca.khung {
				u.Merge(k)
				kýTự += ContentChars(k)
			}
			if kýTự != 5200 {
				t.Fatalf("khung mẫu có %d ký tự, muốn 5200", kýTự)
			}
			kq := Reconcile(ReconcileInput{Usage: u, ServedChars: kýTự,
				RequestChars: 4000, RequestBytes: 4000,
				SourceFormat: ca.định, Provider: ca.nguồn})
			if kq.Shape.UncachedInput != 1000 || kq.Shape.Output != ca.ra || kq.Shape.Reasoning != ca.suyLuận {
				t.Errorf("vào %d, ra %d, suy luận %d; muốn 1000, %d, %d (%s)", kq.Shape.UncachedInput,
					kq.Shape.Output, kq.Shape.Reasoning, ca.ra, ca.suyLuận, kq.Note)
			}
			if kq.Source != ca.từ {
				t.Errorf("nguồn %q, muốn %q (%s)", kq.Source, ca.từ, kq.Note)
			}
		})
	}
}
