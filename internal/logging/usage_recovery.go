package logging

import (
	"encoding/json"
	"strings"
)

// Cứu TOKEN VÀO từ thân phản hồi đã lưu.
//
// VÌ SAO CẦN: token vào của một số nhà cung cấp không bao giờ tới được plugin,
// và lỗi nằm ở HOST chứ không ở đây. Đo trên DB thật ngày 28-29/08:
//
//	usage_records của credential api.xpiki.com: 341 hàng, input_tokens = 0 trên
//	335 hàng, trong khi output_tokens có đủ.
//
// Nguyên nhân chính xác, đọc từ thân phản hồi đã lưu của chính những request đó:
//
//  1. Dòng SSE đầu tiên (`message_start`) mang token vào, nhưng nó nằm LỒNG
//     trong `message`:
//     {"message":{…,"usage":{"input_tokens":265678,…}},"type":"message_start"}
//     Host đọc usage bằng gjson `Get("usage")` — CHỈ ở cấp cao nhất
//     (usage_helpers.go: ParseClaudeStreamUsage), nên dòng này không sinh usage.
//
//  2. Dòng `message_delta` cuối mang usage ở cấp cao nhất, host đọc được, nhưng
//     nhà cung cấp này KHÔNG lặp lại input_tokens ở đó:
//     "usage":{"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":838}
//
// Cộng hai điều: host publish đúng một usage record, mang output thật và input 0.
// Nhà cung cấp khác (kiro/pix4k) lặp lại input_tokens trong message_delta nên
// không bị — tức đây là lỗi PHỤ THUỘC NHÀ CUNG CẤP, không phải lỗi theo thời gian.
//
// Plugin cứu được vì token vào nằm ở chunk ĐẦU của stream: handleStreamChunk đã
// lưu nó vào request_logs.response_body từ rất lâu trước khi usage.handle chạy.
// Đo được 336/342 hàng gần đây cứu được; 14 hàng thân phản hồi không có usage
// node nào, 5 hàng bị chặt ở trần 64KB.
//
// GIỚI HẠN CÓ CHỦ ĐÍCH: hàm này chỉ đọc, không tính tiền. Nó trả về con số để
// hàng log nói đúng khối lượng đã phục vụ. Truy thu hạn mức/ví cho lượt gọi đã
// xong là quyết định của người vận hành, không phải hệ quả tự động của việc sửa
// hiển thị.

// RecoveredUsage là token đọc lại được từ thân phản hồi.
//
// OutputTokens có mặt vì giả định cũ ("token ra chưa bao giờ mất, host đọc được
// nó ở message_delta") ĐÃ ĐƯỢC ĐO VÀ SAI: 15 hàng trên DB thật có output_tokens
// trong thân mà cột DB bằng 0, tổng 6.328 token ra bị mất, và cả 15 hàng đó đang
// mang nhãn upstream_no_reply trong khi thân của chúng có content_block_delta +
// message_stop, tức upstream đã trả lời xong. Ví dụ hàng 40224: thân khai
// output_tokens 625 và có chữ thật, cột DB ghi 0.
//
// Đếm hai lần được chặn ở tầng GHI (SaveRecoveredOutput chỉ ghi khi cột đang 0)
// và ở AttachUsage (host khai thì số của host thắng, phần cứu bị xoá).
type RecoveredUsage struct {
	InputTokens         int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	// OutputTokens là token RA đọc lại được. Cùng luật chống đoán như token vào:
	// chỉ có giá trị khi thân khai ĐÚNG MỘT giá trị khác 0.
	OutputTokens int64
	// AmbiguousOutput: thân khai NHIỀU giá trị token ra khác nhau, nên không con
	// số nào là câu trả lời chắc chắn. Tách riêng khỏi Ambiguous (token vào) vì
	// một thân có thể nhập nhằng ở chiều này mà rõ ràng ở chiều kia.
	AmbiguousOutput bool
	// Found nói có tìm thấy usage node nào hay không. Phân biệt "thân phản hồi
	// không mang usage" (không cứu được, đừng thử lại) với "usage nói 0 token"
	// (đã có câu trả lời, và câu trả lời là 0).
	Found bool
	// Mixed: thân khai NHIỀU giá trị token vào khác nhau. Con số trả về khi đó là
	// GỘP MAX THEO TỪNG TRƯỜNG, không phải một lời từ chối.
	//
	// BẢN TRƯỚC TỪ CHỐI, VÀ SỰ TỪ CHỐI ĐÓ LÀ MỘT LỖI TIỀN. Lập luận cũ: response_body
	// của một hàng có thể chứa khung của NHIỀU lượt gọi (CPA retry sang credential
	// khác mà handleStreamChunk vẫn nối vào cùng hàng), nên "lấy giá trị lớn nhất là
	// đoán". Hệ quả: 86/388 hàng bị bỏ về 0 token, và hàng nào không tự đếm được nữa
	// thì miễn phí luôn.
	//
	// Lập luận đó bỏ qua hai chuyện:
	//
	//  1. NGUYÊN NHÂN THƯỜNG GẶP HƠN không phải hai lượt trộn, mà MỘT lượt khai usage
	//     qua NHIỀU KHUNG với các trường KHÁC NHAU. 9Router ghi thẳng lý do trong
	//     mergeUsage (usageTracking.js): "Anthropic splits usage across events:
	//     message_start has real input+cache (output is a placeholder 1),
	//     message_delta has the real cumulative output (input/cache absent)". Đúng
	//     trường hợp anh Hà mô tả: "model gửi cache chứ không gửi tổng context khiến
	//     log ghi sai". Từ chối cả nhóm này là bỏ đúng chỗ cần đọc.
	//  2. Với thân THẬT SỰ trộn hai lượt, max là input của lượt LỚN NHẤT — tức thu
	//     tiền MỘT lượt trong khi đã chạy hai. Đó là thu THIẾU, không phải thu sai
	//     người: cả hai lượt đều thuộc cùng request này. Thu thiếu một lượt vẫn hơn
	//     miễn phí cả hàng.
	//
	// Phép kiểm chéo request_bytes (store.InputTokensPlausible) vẫn đứng sau, nên một
	// con số gộp mà lệch thước vẫn bị loại và hàng rơi xuống bậc tự đếm.
	//
	// Cờ này KHÔNG gác gì nữa; nó chỉ để hiện chất lượng số liệu trên màn hình.
	Mixed bool
	// CacheSeparate: hình dạng đọc được thuộc họ mà cache TÁCH RỜI input, nên tổng
	// phải cộng cả ba khoản. Đọc từ TÊN TRƯỜNG (usageNode.cacheSeparate), không
	// suy từ độ lớn các con số.
	CacheSeparate bool
}

// Total là tổng token VÀO đã áp đúng quy ước của hình dạng đọc được.
//
// Cache TÁCH RỜI (Anthropic Messages: cache_read_input_tokens /
// cache_creation_input_tokens) thì ba khoản cộng lại. Cache LÀ TẬP CON
// (prompt_tokens_details.cached_tokens, input_tokens_details.cached_tokens,
// prompt_cache_hit_tokens, cachedContentTokenCount của Gemini) thì input đã gồm
// cache và cộng thêm là đếm hai lần.
//
// Quy ước do CacheSeparate quyết, và cờ đó đọc TÊN TRƯỜNG. Bản trước so số
// (input < cache) — xem chú thích ở usageNode.cacheSeparate để biết nó sai thế nào.
func (r RecoveredUsage) Total() int64 {
	if r.CacheSeparate {
		return r.InputTokens + r.CacheReadTokens + r.CacheCreationTokens
	}
	return r.InputTokens
}

// usageNode là hình dạng chung của mọi usage node hai họ nhà cung cấp dùng.
// Đọc CẢ HAI lối viết trong một struct vì một nhà cung cấp có thể trả dạng
// Anthropic ở message_start và dạng OpenAI ở dòng cuối (xpiki làm đúng thế).
type usageNode struct {
	// Anthropic Messages API
	InputTokens           *int64 `json:"input_tokens"`
	CacheReadInputTokens  *int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTok *int64 `json:"cache_creation_input_tokens"`
	// OpenAI-shaped (gateway dịch sang chat.completions)
	PromptTokens        *int64 `json:"prompt_tokens"`
	PromptTokensDetails *struct {
		CachedTokens         *int64 `json:"cached_tokens"`
		CachedCreationTokens *int64 `json:"cached_creation_tokens"`
		CacheCreationTokens  *int64 `json:"cache_creation_tokens"`
	} `json:"prompt_tokens_details"`
	// OpenAI Responses API: cùng tên input_tokens như Anthropic nhưng cache nằm ở
	// input_tokens_details, và ở đó nó ĐÃ NẰM TRONG input_tokens (khác Anthropic).
	InputTokensDetails *struct {
		CachedTokens *int64 `json:"cached_tokens"`
	} `json:"input_tokens_details"`
	// DeepSeek: cache-hit ở một tên riêng, và nó đã nằm trong prompt_tokens.
	PromptCacheHitTokens *int64 `json:"prompt_cache_hit_tokens"`
	// Token RA. Anthropic và OpenAI dùng hai tên khác nhau cho cùng một thứ.
	OutputTokens     *int64 `json:"output_tokens"`
	CompletionTokens *int64 `json:"completion_tokens"`
}

// geminiUsage là hình dạng Gemini/Antigravity — tên trường KHÔNG trùng gì với
// hai họ trên, nên nó là một struct riêng thay vì thêm trường vào usageNode.
//
// TotalTokenCount là TRỌNG TÀI, không phải một con số nữa: Gemini có surface báo
// đủ ba khoản, có surface chỉ báo total và để candidates = 0. Khuôn này lấy đúng
// từ 9Router (extractUsageFromResponse, requestDetail.js:47-70 — patch của anh
// Hà): candidates suy ra từ total khi nó bằng 0, và chuyện candidates ĐÃ GỒM
// thoughts hay chưa cũng do total phân xử vì nó không nhất quán giữa các surface.
type geminiUsage struct {
	PromptTokenCount        *int64 `json:"promptTokenCount"`
	CandidatesTokenCount    *int64 `json:"candidatesTokenCount"`
	TotalTokenCount         *int64 `json:"totalTokenCount"`
	CachedContentTokenCount *int64 `json:"cachedContentTokenCount"`
	ThoughtsTokenCount      *int64 `json:"thoughtsTokenCount"`
}

// toNode dịch hình dạng Gemini về usageNode, để phần còn lại của hàm chỉ biết
// MỘT hình dạng. Không dịch ở đây thì mỗi chỗ tiêu thụ phải nhớ hai luật.
//
// cachedContentTokenCount ĐÃ NẰM TRONG promptTokenCount (khác Anthropic), nên nó
// đi vào PromptTokensDetails.CachedTokens — nhánh "đã gồm" của inputOf.
func (g geminiUsage) toNode() (usageNode, bool) {
	if g.PromptTokenCount == nil && g.TotalTokenCount == nil {
		return usageNode{}, false
	}
	prompt := deref(g.PromptTokenCount)
	thoughts := deref(g.ThoughtsTokenCount)
	total := deref(g.TotalTokenCount)
	candidates := deref(g.CandidatesTokenCount)
	// Upstream chỉ báo total: suy ra phần ra. Không suy thì hàng đó đọc thành 0
	// token ra dù total nói khác.
	if candidates == 0 && total > 0 {
		candidates = total - prompt - thoughts
		if candidates < 0 {
			candidates = 0
		}
	}
	// thoughts đã nằm trong candidates hay chưa: total phân xử. Nếu
	// prompt+candidates+thoughts khớp total thì candidates CHƯA gồm thoughts nên
	// phải gộp; nếu prompt+candidates đã khớp thì nó gồm rồi.
	if thoughts > 0 && total > 0 &&
		prompt+candidates+thoughts == total && prompt+candidates != total {
		candidates += thoughts
	}
	node := usageNode{PromptTokens: &prompt, CompletionTokens: &candidates}
	if cached := deref(g.CachedContentTokenCount); cached > 0 {
		node.PromptTokensDetails = &struct {
			CachedTokens         *int64 `json:"cached_tokens"`
			CachedCreationTokens *int64 `json:"cached_creation_tokens"`
			CacheCreationTokens  *int64 `json:"cache_creation_tokens"`
		}{CachedTokens: &cached}
	}
	return node, true
}

// ollamaUsage là hình dạng NDJSON của Ollama: tên trường lại khác hẳn, và khung
// cuối tự nhận bằng "done": true.
type ollamaUsage struct {
	Done            *bool  `json:"done"`
	PromptEvalCount *int64 `json:"prompt_eval_count"`
	EvalCount       *int64 `json:"eval_count"`
}

func (o ollamaUsage) toNode() (usageNode, bool) {
	if o.Done == nil || !*o.Done || o.PromptEvalCount == nil {
		return usageNode{}, false
	}
	prompt := deref(o.PromptEvalCount)
	out := deref(o.EvalCount)
	return usageNode{PromptTokens: &prompt, CompletionTokens: &out}, true
}

func deref(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

// outputOf đọc token RA từ node.
func (u usageNode) outputOf() (out int64, any bool) {
	if u.OutputTokens != nil {
		return *u.OutputTokens, true
	}
	if u.CompletionTokens != nil {
		return *u.CompletionTokens, true
	}
	return 0, false
}

// inputOf đọc token vào từ node, ưu tiên lối viết Anthropic vì đó là dạng gốc
// của họ model đang phục vụ; lối OpenAI là bản dịch của gateway.
// cacheSeparate: node này thuộc hình dạng mà cache TÁCH RỜI input, quyết định
// bằng TÊN TRƯỜNG có mặt — không bằng phép so số.
//
// Bằng chứng là CPA source, không phải suy diễn:
//   - parseClaudeUsageNode (usage_helpers.go:720-755) đọc cache_read_input_tokens
//     / cache_creation_input_tokens rồi tính
//     TotalTokens = Input + Output + CacheRead + CacheCreation, kèm chú thích
//     "cache fields are independent from input_tokens in the Messages API", và
//     dựng NewIndependentTokenBreakdown.
//   - parseOpenAIStyleUsageNode (dòng 604-652) đọc
//     prompt_tokens_details.cached_tokens / input_tokens_details.cached_tokens,
//     lấy total_tokens THẲNG từ node, và dựng NewSubsetTokenBreakdown — cache là
//     TẬP CON của input.
//
// Đây cũng đúng khuôn canonicalizeUsage của 9Router (usageTracking.js:168-225,
// patch của anh Hà): phân biệt bằng SỰ CÓ MẶT của trường.
//
// Vì sao phép so số SAI: trên 2.307 hàng claude:apikey có cache, 2.281 hàng có
// input > cache chỉ vì prompt lớn hơn phần cache — phép so kết luận "đã gồm" và
// bỏ mất 254.371.691 token. Còn 14 hàng cùng nhà cung cấp có input=2,
// cache=748.437 thì phép so kết luận ngược lại. Cùng một quy ước, hai kết quả.
func (u usageNode) cacheSeparate() bool {
	return u.CacheReadInputTokens != nil || u.CacheCreationInputTok != nil
}

// cacheSubset báo node này dùng hình dạng mà cache ĐÃ NẰM TRONG input.
//
// Cần một phép dò RIÊNG, không phải !cacheSeparate(): một node chỉ khai input mà
// không khai cache nào thì KHÔNG nói gì về quy ước — nó không phải bằng chứng cho
// bên nào. Ba trạng thái, không phải hai.
func (u usageNode) cacheSubset() bool {
	if u.InputTokensDetails != nil && u.InputTokensDetails.CachedTokens != nil {
		return true
	}
	if u.PromptCacheHitTokens != nil {
		return true
	}
	if d := u.PromptTokensDetails; d != nil {
		return d.CachedTokens != nil || d.CachedCreationTokens != nil || d.CacheCreationTokens != nil
	}
	return false
}

func (u usageNode) inputOf() (in, cacheRead, cacheCreate int64, any bool) {
	if u.InputTokens != nil {
		in, any = *u.InputTokens, true
	} else if u.PromptTokens != nil {
		in, any = *u.PromptTokens, true
	}
	if u.CacheReadInputTokens != nil {
		cacheRead, any = *u.CacheReadInputTokens, true
	}
	if u.CacheCreationInputTok != nil {
		cacheCreate, any = *u.CacheCreationInputTok, true
	}
	// Responses API và DeepSeek: cache ĐÃ NẰM TRONG input/prompt_tokens, đúng như
	// prompt_tokens_details của Chat API. Đọc chúng ở cùng chỗ để một hình dạng
	// mới không sinh một nhánh quy ước mới.
	if d := u.InputTokensDetails; d != nil && cacheRead == 0 && d.CachedTokens != nil {
		cacheRead, any = *d.CachedTokens, true
	}
	if cacheRead == 0 && u.PromptCacheHitTokens != nil {
		cacheRead, any = *u.PromptCacheHitTokens, true
	}
	if d := u.PromptTokensDetails; d != nil {
		if cacheRead == 0 && d.CachedTokens != nil {
			cacheRead, any = *d.CachedTokens, true
		}
		if cacheCreate == 0 && d.CachedCreationTokens != nil {
			cacheCreate, any = *d.CachedCreationTokens, true
		}
		if cacheCreate == 0 && d.CacheCreationTokens != nil {
			cacheCreate, any = *d.CacheCreationTokens, true
		}
	}
	return in, cacheRead, cacheCreate, any
}

// sseFrame là khung SSE của Claude: token vào của xpiki nằm ở message.usage của
// khung message_start, chỗ host không đọc tới.
type sseFrame struct {
	Type    string     `json:"type"`
	Usage   *usageNode `json:"usage"`
	Message *struct {
		Usage *usageNode `json:"usage"`
	} `json:"message"`
	// choices[].usage: một số gateway OpenAI-shaped đặt usage trong chunk cuối.
	Choices []struct {
		Usage *usageNode `json:"usage"`
	} `json:"choices"`
	// response.usage: OpenAI Responses API (response.completed / response.done).
	// Cũng là chỗ Antigravity bọc usageMetadata của Gemini.
	Response *struct {
		Usage         *usageNode   `json:"usage"`
		UsageMetadata *geminiUsage `json:"usageMetadata"`
		// cpaUsageMetadata: xem chú thích ở CPAUsageMetadata dưới.
		CPAUsageMetadata *geminiUsage `json:"cpaUsageMetadata"`
	} `json:"response"`
	// usageMetadata: Gemini trực tiếp, không bọc.
	UsageMetadata *geminiUsage `json:"usageMetadata"`
	// cpaUsageMetadata — CHÍNH CPA ĐỔI TÊN TRƯỜNG NÀY, và thiếu nó là bỏ mất usage.
	//
	// FilterSSEUsageMetadata (usage_helpers.go:1135) chạy trên đường aistudio,
	// gemini và antigravity. Với mọi khung KHÔNG-terminal (chưa có finishReason) nó
	// đổi tên `usageMetadata` → `cpaUsageMetadata` rồi mới gửi xuôi dòng
	// (StripUsageMetadataFromJSON dòng 1199: SetRawBytes "cpaUsageMetadata" +
	// DeleteBytes "usageMetadata"). Lý do của host là để client không cộng dồn usage
	// giữa dòng.
	//
	// Hệ quả cho plugin: khung đi qua response.intercept_stream_chunk mang tên ĐÃ
	// ĐỔI, nên parser chỉ tìm `usageMetadata` đọc ra rỗng ở mọi khung trừ khung
	// cuối. Với một stream bị ngắt trước khung terminal thì KHÔNG khung nào còn tên
	// gốc — mất toàn bộ số liệu, và hàng rơi xuống bậc tự đếm.
	//
	// Hai tên trỏ về CÙNG một hình dạng geminiUsage, nên đọc cả hai là đủ; nodesOf
	// gộp MAX theo từng trường nên khung terminal và khung giữa dòng không đánh nhau.
	CPAUsageMetadata *geminiUsage `json:"cpaUsageMetadata"`
	// Ollama NDJSON: khung cuối tự nhận bằng "done": true, không có node usage.
	Done            *bool  `json:"done"`
	PromptEvalCount *int64 `json:"prompt_eval_count"`
	EvalCount       *int64 `json:"eval_count"`
}

// nodesOf trả về MỌI usage node trong một khung, đã dịch về một hình dạng.
//
// SÁU hình dạng, một hàm — đúng khuôn extractUsage của 9Router
// (usageTracking.js:250). Trước bản này mkp chỉ đọc hai họ (Anthropic và
// OpenAI-Chat) nên hàng của Gemini/Antigravity, Responses API, DeepSeek và Ollama
// rơi vào nhánh "thân không khai gì" — một kết luận SAI mà con trỏ một chiều rồi
// khoá lại vĩnh viễn.
func (f sseFrame) nodesOf() []usageNode {
	out := make([]usageNode, 0, 4)
	add := func(n *usageNode) {
		if n != nil {
			out = append(out, *n)
		}
	}
	add(f.Usage)
	if f.Message != nil {
		add(f.Message.Usage)
	}
	for i := range f.Choices {
		add(f.Choices[i].Usage)
	}
	// addGemini nhận CẢ HAI tên: usageMetadata (khung terminal) và cpaUsageMetadata
	// (khung giữa dòng, do FilterSSEUsageMetadata của CPA đổi tên). Một hàm cho cả
	// hai vì chúng là cùng một hình dạng — xem chú thích ở sseFrame.CPAUsageMetadata.
	addGemini := func(g *geminiUsage) {
		if g == nil {
			return
		}
		if node, ok := g.toNode(); ok {
			out = append(out, node)
		}
	}
	if f.Response != nil {
		add(f.Response.Usage)
		addGemini(f.Response.UsageMetadata)
		addGemini(f.Response.CPAUsageMetadata)
	}
	addGemini(f.UsageMetadata)
	addGemini(f.CPAUsageMetadata)
	if node, ok := (ollamaUsage{Done: f.Done, PromptEvalCount: f.PromptEvalCount,
		EvalCount: f.EvalCount}).toNode(); ok {
		out = append(out, node)
	}
	return out
}

// RecoverInputTokens đọc token VÀO mà thân phản hồi khai.
//
// Nhiều khung khai nhiều giá trị được GỘP MAX THEO TỪNG TRƯỜNG, đúng khuôn
// mergeUsage của 9Router: Anthropic tách usage qua hai khung — message_start mang
// input + cache thật (output là số giả 1), message_delta mang output tích luỹ thật
// mà không nhắc lại input. Lấy một khung là mất nửa số liệu, bất kể lấy khung nào.
// Xem RecoveredUsage.Mixed để biết vì sao bản trước từ chối cả nhóm này và vì sao
// sự từ chối đó là một lỗi tiền.
//
// Bậc thang này được chọn bằng ĐO, không bằng suy luận: xem chú thích ở
// RecoveredUsage.Mixed.
//
// Trả Found=false khi không khung nào khai token vào: khi đó không có gì để cứu
// và người gọi không nên ghi gì cả.
func RecoverInputTokens(responseBody string) RecoveredUsage {
	body := strings.TrimSpace(responseBody)
	if body == "" {
		return RecoveredUsage{}
	}
	out := RecoveredUsage{}
	// Mỗi giá trị input khác 0 gặp trong thân, kèm hai xô cache đi cùng nó. Khoá
	// theo input vì đó là con số dùng để phát hiện nhập nhằng.
	type buckets struct {
		cacheRead, cacheCreate int64
		separate               bool
	}
	// subsetSeen là bằng chứng CẢ THÂN: chỉ cần MỘT node khai kiểu tập-con là quy
	// ước của thân này đã rõ. Xem chỗ dùng nó ở cuối hàm.
	subsetSeen := false
	byInput := map[int64]buckets{}
	// Token ra đi theo cùng luật: tập các giá trị khác 0 gặp trong thân. Một phần
	// tử ⇒ đó là câu trả lời; nhiều hơn ⇒ nhập nhằng, không đoán.
	byOutput := map[int64]struct{}{}
	consider := func(node *usageNode) {
		if node == nil {
			return
		}
		// KHÔNG đặt Found ở đây. Found là hợp đồng của riêng token VÀO: nó nói
		// "thân có usage node, nên câu trả lời cho input đã có, và nếu input=0 thì
		// 0 CHÍNH LÀ câu trả lời". Một node chỉ khai token ra không trả lời gì về
		// token vào — đặt Found=true ở đây làm người gọi chốt input=0 lên hàng vẫn
		// đang chờ số thật. Nhánh cứu token ra không cần Found: nó gác bằng
		// OutputTokens > 0 và !AmbiguousOutput.
		if outTok, anyOut := node.outputOf(); anyOut && outTok > 0 {
			byOutput[outTok] = struct{}{}
		}
		in, cacheRead, cacheCreate, any := node.inputOf()
		if !any {
			return
		}
		out.Found = true
		if in == 0 && cacheRead == 0 && cacheCreate == 0 {
			// Khung khai token vào bằng 0 (message_start của lượt chưa tính xong):
			// là câu trả lời "chưa có", không phải một giá trị cạnh tranh.
			return
		}
		got := byInput[in]
		if cacheRead > got.cacheRead {
			got.cacheRead = cacheRead
		}
		if cacheCreate > got.cacheCreate {
			got.cacheCreate = cacheCreate
		}
		// Hình dạng đi CÙNG con số, và MỘT khung khai kiểu tách rời là đủ để chốt:
		// một thân có thể mang message_start kiểu Anthropic rồi khung cuối đã dịch
		// sang kiểu OpenAI (xpiki làm đúng thế). Khung tách rời là khung nói đúng
		// quy ước của upstream gốc, còn khung đã dịch là bản dịch của gateway.
		got.separate = got.separate || node.cacheSeparate()
		subsetSeen = subsetSeen || node.cacheSubset()
		byInput[in] = got
	}
	for _, payload := range jsonPayloads(body) {
		var frame sseFrame
		if errUnmarshal := json.Unmarshal([]byte(payload), &frame); errUnmarshal != nil {
			continue
		}
		for _, node := range frame.nodesOf() {
			consider(&node)
		}
	}
	switch len(byOutput) {
	case 0:
		// Không giá trị nào: thân không khai token ra, hoặc khai 0. Cả hai đều để
		// OutputTokens = 0 và không phải nhập nhằng.
	case 1:
		for o := range byOutput {
			out.OutputTokens = o
		}
	default:
		// NHIỀU giá trị token RA có HAI nguyên nhân khác nhau, và chỉ một trong hai
		// là nhập nhằng thật:
		//
		//  a. Anthropic tách usage qua hai khung: message_start mang
		//     output_tokens = 1 (PLACEHOLDER, không phải số đo), rồi message_delta
		//     mang số tích luỹ thật. 9Router giải bằng max-merge theo từng trường
		//     (mergeUsage, usageTracking.js:331 — "message_start has real
		//     input+cache (output is a placeholder 1)"). Coi đây là nhập nhằng là
		//     MẤT TRẮNG token ra của mọi hàng Anthropic streaming.
		//  b. Thân chứa khung của NHIỀU lượt gọi (CPA retry sang credential khác
		//     mà handleStreamChunk vẫn nối vào cùng hàng). Khi đó không con số nào
		//     thuộc riêng hàng này và phải trả AmbiguousOutput.
		//
		// Phân biệt: token ra của MỘT lượt là TÍCH LUỸ tăng dần, nên tập giá trị của
		// nó là một dãy mà giá trị lớn nhất là số cuối. Chỉ khi có từ ba giá trị
		// khác 0 trở lên, hoặc hai giá trị mà giá trị nhỏ KHÔNG phải placeholder
		// (> 1), thì mới là hai lượt trộn vào nhau.
		out.OutputTokens, out.AmbiguousOutput = resolveCumulativeOutput(byOutput)
	}
	// GỘP MAX THEO TỪNG TRƯỜNG — khuôn mergeUsage của 9Router.
	//
	// Từng trường một, không phải "chọn khung thắng": khung message_start khai
	// input+cache, khung message_delta khai output và bỏ trống input/cache. Chọn một
	// khung là mất nửa số liệu, bất kể chọn khung nào.
	//
	// CacheSeparate là phép HOẶC chứ không phải max: một khung khai kiểu tách rời là
	// đủ để chốt quy ước của upstream gốc, vì khung đã dịch sang dạng OpenAI là bản
	// dịch của gateway, không phải lời của nhà cung cấp.
	if len(byInput) == 0 {
		return out
	}
	out.Mixed = len(byInput) > 1
	for in, b := range byInput {
		if in > out.InputTokens {
			out.InputTokens = in
		}
		if b.cacheRead > out.CacheReadTokens {
			out.CacheReadTokens = b.cacheRead
		}
		if b.cacheCreate > out.CacheCreationTokens {
			out.CacheCreationTokens = b.cacheCreate
		}
		out.CacheSeparate = out.CacheSeparate || b.separate
	}
	// HÌNH DẠNG TẬP-CON THẮNG HÌNH DẠNG TÁCH-RỜI, và vế này là vế chống THU VƯỢT.
	//
	// Một thân có thể mang CẢ HAI quy ước: xpiki khai kiểu Anthropic ở message_start
	// rồi khung cuối đã dịch sang kiểu OpenAI. Với gộp max, hai khung đó cho
	// input = max(1200, 49200) = 49200 (số của khung đã dịch, ĐÃ GỘP cache) trong khi
	// cờ tách-rời vẫn bật vì khung đầu bật nó — Total() cộng thêm 48000 cache lần
	// nữa và ra 97.200 cho một prompt 49.200 token. THU GẤP ĐÔI.
	//
	// Phép kiểm chéo request_bytes KHÔNG bắt được: 200KB / 97.200 = 2,06 byte/token,
	// còn ngưỡng là 40. Nó chỉ chặn số giả lệch hàng nghìn lần, không chặn sai gấp đôi.
	//
	// 9Router giải đúng chuyện này và giải bằng SỰ CÓ MẶT của trường: mergeUsage gộp
	// max các trường thô, rồi canonicalizeUsage hỏi `usage.cached_tokens === undefined`
	// — có mặt thì đi nhánh passthrough, tức coi input đã gồm cache. Vế dưới đây là
	// đúng câu hỏi đó, viết ở mkp.
	//
	// Không dùng !cacheSeparate() vì cần BA trạng thái: khai tách-rời, khai tập-con,
	// và không khai gì (một khung chỉ có input thì không phải bằng chứng cho bên nào,
	// và coi nó là tập-con sẽ làm mất phần cache của thân Anthropic thuần).
	if subsetSeen {
		out.CacheSeparate = false
	}
	return out
}

// jsonPayloads bóc mọi khối JSON đáng thử trong thân phản hồi.
//
// Thân phản hồi có BA dạng, và cùng một hàm phải đọc được cả ba — đây là chỗ
// bản đầu của hàm này sai, đo được ngay trên dữ liệu thật:
//
//  1. non-stream: cả thân là MỘT object JSON;
//  2. SSE thô: "event: …" rồi "data: {…}", nối bằng newline;
//  3. SSE ĐÃ DỊCH: các object JSON TRẦN nối bằng newline, KHÔNG có tiền tố
//     "data:" — vì handleStreamChunk nhận chunk sau khi host dịch sang định
//     dạng client yêu cầu, và AppendResponseBody nối chúng bằng char(10).
//
// Bản đầu nhận dạng 1 bằng "bắt đầu bằng { và không chứa \ndata:", nên dạng 3
// rơi vào đó và bị Unmarshal như MỘT object 56KB → lỗi → bỏ cả thân. Kết quả đo
// được: cứu 33/336 hàng thay vì gần hết. Dạng 1 và dạng 3 không phân biệt được
// bằng ký tự đầu, nên đừng cố: cứ TÁCH THEO DÒNG, rồi mới thử cả thân như một
// khối khi thân chỉ có một dòng JSON. Một object JSON hợp lệ do encoder sinh ra
// không bao giờ chứa newline thô ngoài chuỗi, nên tách dòng là an toàn với dạng
// 1 thật (nó chỉ có một dòng).
func jsonPayloads(body string) []string {
	out := make([]string, 0, 8)
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "event:") || strings.HasPrefix(line, ":") {
			continue
		}
		if rest, isData := strings.CutPrefix(line, "data:"); isData {
			line = strings.TrimSpace(rest)
		}
		if line == "" || line == "[DONE]" || !strings.HasPrefix(line, "{") {
			continue
		}
		out = append(out, line)
	}
	// Thân một-object mà bị xuống dòng (JSON in đẹp, hoặc chuỗi có newline thô):
	// tách dòng không ra khối nào hợp lệ, nên thử nguyên thân làm bậc cuối.
	if len(out) == 0 && strings.HasPrefix(body, "{") {
		return []string{body}
	}
	return out
}

// resolveCumulativeOutput chọn con số token RA khi thân khai nhiều giá trị.
//
// Xem chú thích ở nhánh default của RecoverInputTokens để biết vì sao cần: giá trị
// 1 của message_start là PLACEHOLDER, không phải một số đo cạnh tranh.
//
// Chỉ nhận dạng đúng MỘT hình dạng an toàn — hai giá trị mà giá trị nhỏ là
// placeholder — và trả nhập nhằng cho mọi hình dạng khác. Nới rộng hơn (ví dụ
// "luôn lấy max") là đoán: với thân trộn hai lượt, max là số của lượt lớn hơn và
// nó không thuộc hàng này.
func resolveCumulativeOutput(byOutput map[int64]struct{}) (int64, bool) {
	if len(byOutput) != 2 {
		return 0, true
	}
	var small, large int64
	for o := range byOutput {
		if small == 0 || o < small {
			small = o
		}
		if o > large {
			large = o
		}
	}
	// placeholderOutput là giá trị Anthropic đặt ở message_start. Nó là HẰNG SỐ của
	// giao thức, không phải một ngưỡng tự chọn.
	const placeholderOutput = 1
	if small == placeholderOutput {
		return large, false
	}
	return 0, true
}
