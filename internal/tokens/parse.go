// Package tokens đọc số token từ khung phản hồi, đếm lượng nội dung đã phục
// vụ, và nhận ra khung cuối của một luồng.
//
// Đây là gói THUẦN: không chạm cơ sở dữ liệu, không biết tiền, không biết
// request. Nhờ vậy nó kiểm được bằng khung thật lấy từ hệ đang chạy, và mọi
// quyết định về token chỉ nằm ở một chỗ.
//
// Vì sao gói này tồn tại: nhà cung cấp khai số token theo sáu hình dạng khác
// nhau, và cùng một con số mang hai nghĩa khác nhau tuỳ hình dạng. Cụ thể,
// phần đọc lại từ bộ nhớ đệm có khi nằm TRONG số token vào, có khi nằm NGOÀI.
// Đoán sai chiều đó là thu thiếu hoặc thu gấp đôi.
package tokens

import (
	"encoding/json"
	"strings"
)

// PlaceholderOutput là ngưỡng dưới của "đã trả chữ thật".
//
// TIỀN ĐỀ CŨ SAI, và audit 2026-09-21 bác nó bằng số: khung message_start trên
// log gốc khai output_tokens bằng 0, cả ở bản upstream thô (33 trên 33 lần) lẫn
// bản đã dịch (809 trên 809 lần), KHÔNG lần nào bằng 1. Nên đây không phải hằng
// của giao thức như ghi chú cũ nói.
//
// VẪN GIỮ BẰNG 1, có lý do: nó chỉ đổi kết quả cho lượt khai đúng 1 token ra mà
// KHÔNG gửi ký tự nào, vì Reconcile lấy ServedChars > 0 làm vế trước. Một token
// không có chữ thì hạ xuống 0 chỉ được thêm một dòng tính tiền gần bằng không,
// còn nếu có nhà cung cấp nào thật sự đặt 1 làm chỗ trống thì hạ xuống 0 sẽ
// TRỪ TIỀN một luồng đứt ngay đầu. Đổi một hằng để gọn mắt mà mở đường thu sai
// là đánh đổi tồi.
const PlaceholderOutput = 1

// node là hình dạng chung mà mọi cách khai đều được dịch về.
//
// Đọc CẢ HAI lối viết trong một cấu trúc vì một nhà cung cấp có thể trả lối
// Anthropic ở khung mở đầu và lối OpenAI ở khung cuối.
type node struct {
	// Anthropic Messages: phần bộ nhớ đệm nằm NGOÀI input_tokens.
	InputTokens           *int64 `json:"input_tokens"`
	CacheReadInputTokens  *int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTok *int64 `json:"cache_creation_input_tokens"`
	// OpenAI Chat: phần bộ nhớ đệm nằm TRONG prompt_tokens.
	PromptTokens        *int64        `json:"prompt_tokens"`
	PromptTokensDetails *cacheDetails `json:"prompt_tokens_details"`
	// OpenAI Responses: cùng tên input_tokens như Anthropic nhưng phần đệm nằm
	// ở input_tokens_details, và ở đó nó ĐÃ nằm trong input_tokens.
	InputTokensDetails *cacheDetails `json:"input_tokens_details"`
	// DeepSeek: phần đệm mang tên riêng, đã nằm trong prompt_tokens.
	PromptCacheHitTokens *int64 `json:"prompt_cache_hit_tokens"`
	// SÁU TÊN DƯỚI ĐÂY NẰM NGAY Ở CẤP usage, không trong một khối details nào,
	// và bộ đọc trước không chạm tới một cái nào.
	//
	// Quét TOÀN BỘ 3.045 tệp log của ba endpoint thật ngày 2026-09-21, gom theo
	// ĐƯỜNG DẪN JSON đầy đủ chứ không theo tên lá — đó là phép đo lẽ ra phải
	// làm từ đầu, vì tìm theo tên lá không bao giờ cho biết trường nằm ở tầng
	// nào. Số lần xuất hiện ở cấp usage, và số lần mang giá trị khác 0:
	//
	//	cached_tokens               2.418 lần, lớn nhất 705.024
	//	input_uncached_tokens       1.215 lần,  91 lần khác 0, lớn nhất 172.824
	//	prompt_cache_miss_tokens    1.212 lần, 1.213 lần khác 0, lớn nhất 626.555
	//	completion_thinking_tokens  1.212 lần, 1.087 lần khác 0, lớn nhất 32.886
	//	cache_write_tokens          1.212 lần, 1.213 lần khác 0, lớn nhất 626.555
	//	reasoning_tokens            1.087 lần, 3.441 lần khác 0, lớn nhất 32.886
	//
	// KHÔNG khai prompt_cache_write_tokens dù nó xuất hiện 1.213 lần: mọi lần
	// đều bằng 0, nên một bản vá cho nó là bản vá không số đo nào đòi.
	CachedTokensTop       *int64 `json:"cached_tokens"`
	CacheWriteTokensTop   *int64 `json:"cache_write_tokens"`
	InputUncachedTokens   *int64 `json:"input_uncached_tokens"`
	PromptCacheMissTokens *int64 `json:"prompt_cache_miss_tokens"`
	ReasoningTokensTop    *int64 `json:"reasoning_tokens"`
	ThinkingTokensTop     *int64 `json:"completion_thinking_tokens"`
	// Token ra. Hai họ dùng hai tên cho cùng một thứ.
	OutputTokens        *int64 `json:"output_tokens"`
	CompletionTokens    *int64 `json:"completion_tokens"`
	OutputTokensDetails *struct {
		ReasoningTokens *int64 `json:"reasoning_tokens"`
		// THINKING_TOKENS, và nó gần như có ở MỌI lượt.
		//
		// Đọc trực tiếp trên log gốc: 59 trong 60 tệp gần nhất của endpoint
		// v1-messages có thinking_tokens, trong khung message_delta cùng chỗ
		// với input_tokens và cache_read_input_tokens. Hai họ đặt hai tên cho
		// cùng một thứ, và khai một tên nghĩa là bỏ mất phần suy luận của cả
		// một họ nhà cung cấp.
		ThinkingTokens *int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
	CompletionTokensDetails *struct {
		ReasoningTokens *int64 `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
	TotalTokens *int64 `json:"total_tokens"`
}

// cacheDetails là khối chi tiết đệm của họ OpenAI. Chat gọi nó là
// prompt_tokens_details, Responses gọi là input_tokens_details, và phần đệm GHI
// mang ba tên tuỳ cổng: cache_write_tokens (OpenRouter, và v1-responses đo trên
// log gốc ngày 2026-09-21), cached_creation_tokens (máy chủ khi dịch từ Claude),
// cache_creation_tokens. Máy chủ nhận cả ba ở cả hai khối, nên một kiểu dùng
// chung: khai riêng từng khối là cách bỏ sót một tên ở một khối, và phần đệm ghi
// ấy bị thu theo giá vào thường.
type cacheDetails struct {
	CachedTokens         *int64 `json:"cached_tokens"`
	CacheWriteTokens     *int64 `json:"cache_write_tokens"`
	CachedCreationTokens *int64 `json:"cached_creation_tokens"`
	CacheCreationTokens  *int64 `json:"cache_creation_tokens"`
}

// write là phần đệm ghi. Máy chủ ghi cùng một con số dưới hai tên trong một
// khối, nên lấy tên đầu tiên khác 0 chứ không cộng.
func (d *cacheDetails) write() *int64 {
	var có *int64
	for _, v := range []*int64{d.CacheWriteTokens, d.CachedCreationTokens, d.CacheCreationTokens} {
		if v != nil && *v != 0 {
			return v
		}
		if có == nil {
			có = v
		}
	}
	return có
}

// geminiNode là hình dạng Gemini và Antigravity. Tên trường không trùng gì với
// hai họ trên nên nó là một cấu trúc riêng.
type geminiNode struct {
	PromptTokenCount        *int64 `json:"promptTokenCount"`
	CandidatesTokenCount    *int64 `json:"candidatesTokenCount"`
	TotalTokenCount         *int64 `json:"totalTokenCount"`
	CachedContentTokenCount *int64 `json:"cachedContentTokenCount"`
	ThoughtsTokenCount      *int64 `json:"thoughtsTokenCount"`
}

// toNode dịch hình dạng Gemini về hình dạng chung.
//
// Tổng là TRỌNG TÀI chứ không phải một con số nữa: có bề mặt khai đủ ba khoản,
// có bề mặt chỉ khai tổng và để phần ra bằng 0. Và chuyện phần suy luận đã nằm
// trong phần ra hay chưa cũng không nhất quán giữa các bề mặt, nên tổng là thứ
// duy nhất phân xử được.
//
// cachedContentTokenCount ĐÃ nằm trong promptTokenCount, khác Anthropic, nên nó
// đi vào nhánh "đã gồm".
func (g geminiNode) toNode() (node, bool) {
	if g.PromptTokenCount == nil && g.TotalTokenCount == nil {
		return node{}, false
	}
	prompt := deref(g.PromptTokenCount)
	thoughts := deref(g.ThoughtsTokenCount)
	total := deref(g.TotalTokenCount)
	candidates := deref(g.CandidatesTokenCount)

	// Chỉ khai tổng: suy ra phần ra, nếu không hàng đó đọc thành 0 token ra
	// trong khi tổng nói khác.
	if candidates == 0 && total > 0 {
		candidates = total - prompt - thoughts
		if candidates < 0 {
			candidates = 0
		}
	}
	// Phần suy luận đã nằm trong phần ra hay chưa: để tổng phân xử.
	if thoughts > 0 && total > 0 &&
		prompt+candidates+thoughts == total && prompt+candidates != total {
		candidates += thoughts
	}

	out := node{PromptTokens: &prompt, CompletionTokens: &candidates}
	if total > 0 {
		out.TotalTokens = &total
	}
	if thoughts > 0 {
		out.CompletionTokensDetails = &struct {
			ReasoningTokens *int64 `json:"reasoning_tokens"`
		}{ReasoningTokens: &thoughts}
	}
	if cached := deref(g.CachedContentTokenCount); cached > 0 {
		out.PromptTokensDetails = &cacheDetails{CachedTokens: &cached}
	}
	return out, true
}

// frame là một khung đã tách khỏi luồng. Các trường ở đây là mọi chỗ mà sáu
// hình dạng có thể giấu số liệu.
type frame struct {
	Type    string `json:"type"`
	Usage   *node  `json:"usage"`
	Message *struct {
		Usage *node `json:"usage"`
	} `json:"message"`
	Choices []struct {
		Usage        *node   `json:"usage"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Response *struct {
		Usage         *node       `json:"usage"`
		UsageMetadata *geminiNode `json:"usageMetadata"`
		// Chính máy chủ đổi tên trường này ở các khung giữa dòng, để trình
		// khách không tự cộng dồn. Khung tới tay plugin vì thế mang tên đã
		// đổi, và chỉ đọc tên gốc là mất số liệu của mọi luồng bị ngắt trước
		// khung cuối.
		CPAUsageMetadata *geminiNode `json:"cpaUsageMetadata"`
	} `json:"response"`
	UsageMetadata    *geminiNode `json:"usageMetadata"`
	CPAUsageMetadata *geminiNode `json:"cpaUsageMetadata"`
	// Gemini trực tiếp: phần kết thúc nằm ở candidates.
	Candidates []struct {
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	// Ollama: khung cuối tự nhận bằng done, và số liệu nằm ngay trên khung.
	Done            *bool  `json:"done"`
	PromptEvalCount *int64 `json:"prompt_eval_count"`
	EvalCount       *int64 `json:"eval_count"`
}

func deref(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

// nodesOf trả mọi chỗ khai số liệu trong một khung, đã dịch về hình dạng chung.
func (f frame) nodesOf() []node {
	out := make([]node, 0, 4)
	add := func(n *node) {
		if n != nil {
			out = append(out, *n)
		}
	}
	addGemini := func(g *geminiNode) {
		if g == nil {
			return
		}
		if n, ok := g.toNode(); ok {
			out = append(out, n)
		}
	}

	add(f.Usage)
	if f.Message != nil {
		add(f.Message.Usage)
	}
	for i := range f.Choices {
		add(f.Choices[i].Usage)
	}
	if f.Response != nil {
		add(f.Response.Usage)
		addGemini(f.Response.UsageMetadata)
		addGemini(f.Response.CPAUsageMetadata)
	}
	addGemini(f.UsageMetadata)
	addGemini(f.CPAUsageMetadata)

	// Ollama khai thẳng trên khung cuối.
	if f.Done != nil && *f.Done && f.PromptEvalCount != nil {
		prompt := deref(f.PromptEvalCount)
		eval := deref(f.EvalCount)
		out = append(out, node{PromptTokens: &prompt, CompletionTokens: &eval})
	}
	return out
}

// Payloads bóc mọi khối JSON đáng đọc trong một đoạn thân phản hồi.
//
// Thân tới đây có ba dạng và cùng một hàm phải đọc được cả ba:
//
//  1. không luồng: cả thân là một đối tượng JSON;
//  2. luồng thô: dòng "event: …" rồi "data: {…}";
//  3. luồng đã dịch: các đối tượng JSON trần, nối bằng xuống dòng, không có
//     tiền tố "data:", vì máy chủ đã dịch khung sang định dạng trình khách
//     trước khi đưa cho plugin.
//
// Cả đoạn là MỘT khối JSON hợp lệ thì đọc nguyên khối, rồi mới tách theo dòng.
// Bản trước tách dòng trước, dựa trên tiền đề "JSON do máy sinh không chứa xuống
// dòng thô ngoài chuỗi", và tiền đề ấy sai: phản hồi /v1/images/edits là JSON in
// đẹp 26 dòng. Tách dòng ra hai mảnh "{" không đọc được, khung usage mất, và lượt
// trả ảnh thành công (HTTP 200, 1.372 token ảnh ra) bị ghi "no_output". Luồng
// dạng 3 có nhiều khối nên không phải một khối hợp lệ, vẫn đi đường tách dòng.
func Payloads(body string) []string {
	if t := strings.TrimSpace(body); strings.HasPrefix(t, "{") && json.Valid([]byte(t)) {
		return []string{t}
	}
	out := make([]string, 0, 8)
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "event:") || strings.HasPrefix(line, ":") {
			continue
		}
		if rest, isData := strings.CutPrefix(line, "data:"); isData {
			line = strings.TrimSpace(rest)
		}
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		out = append(out, line)
	}
	if len(out) == 0 && strings.HasPrefix(strings.TrimSpace(body), "{") {
		return []string{strings.TrimSpace(body)}
	}
	return out
}

// parseFrame đọc một khối JSON thành khung. Khối hỏng trả về không có gì thay
// vì lỗi: thân bị cắt giữa chừng là chuyện thường, và một khối hỏng không nói
// gì về các khối còn lại.
func parseFrame(payload string) (frame, bool) {
	var f frame
	if err := json.Unmarshal([]byte(payload), &f); err != nil {
		return frame{}, false
	}
	return f, true
}
