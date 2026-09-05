package logging

import "testing"

// BYTE CỦA TOOL-CALL LÀ OUTPUT CÓ TÍNH TIỀN.
//
// Bài học đo được ở 9Router (fix-kiro-usage-and-bad-body-scope, defect 1):
// totalContentLength thiếu tool.name.length + arguments nên lượt nào chỉ trả về
// một tool call báo OUT = 0 — 2.156 hàng Kiro của một account đọc thành miễn phí.
// Đúng hình dạng của 38 hàng gpt-5.6-sol ở mkp: thân đầy tool_calls, token 0.
func TestEstimateCountsToolCallBytesAsOutput(t *testing.T) {
	// Thân CHỈ có một tool call, không một ký tự text nào.
	body := `{"choices":[{"delta":{"tool_calls":[{"function":{"name":"exec_command",` +
		`"arguments":"{\"cmd\":\"rg -n pattern packages/core | head -160\"}"}}]}}]}
{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`
	got := EstimateUsage(EstimateInput{RequestBytes: 52, ResponseBody: body})
	if got.OutputTokens <= 0 {
		t.Fatalf("token RA = %d — lượt chỉ trả tool call đọc thành MIỄN PHÍ, đúng"+
			" 2.156 hàng Kiro đo được ở 9Router", got.OutputTokens)
	}
	if got.InputTokens <= 0 {
		t.Errorf("token VÀO = %d — có thân request mà không đếm", got.InputTokens)
	}

	// Cùng thân nhưng BỎ phần tool call: phải ra ít hơn. Đây là phép thử rằng byte
	// của tool call thật sự được cộng, không phải trùng hợp từ phần vỏ giao thức.
	bare := `{"choices":[{"delta":{}}]}
{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`
	if bareGot := EstimateUsage(EstimateInput{ResponseBody: bare}); bareGot.OutputTokens >= got.OutputTokens {
		t.Errorf("bỏ tool call mà token RA không giảm (%d vs %d) — phần đang đếm là"+
			" vỏ giao thức, không phải nội dung upstream sinh",
			bareGot.OutputTokens, got.OutputTokens)
	}
}

// Không có nội dung thì KHÔNG tự đếm: tự đếm cho một lượt chưa phục vụ là tính
// tiền một việc chưa xảy ra.
func TestEstimateRefusesWithoutServedContent(t *testing.T) {
	if got := EstimateUsage(EstimateInput{RequestBytes: 44}); got.Any() {
		t.Errorf("thân phản hồi RỖNG mà vẫn đếm ra %+v", got)
	}
	// Có thân nhưng thân không mang nội dung nào: chiều RA phải là 0.
	empty := `{"choices":[{"delta":{}}]}`
	if got := EstimateUsage(EstimateInput{ResponseBody: empty}); got.OutputTokens != 0 {
		t.Errorf("token RA = %d cho thân không nội dung", got.OutputTokens)
	}
}

// Không có SỐ ĐO thân request thì chiều VÀO bỏ trống — đoán token vào từ độ dài phản
// hồi là bịa. Chiều RA vẫn đếm được: nó đọc chính nội dung upstream đã trả.
func TestEstimateLeavesInputBlankWithoutRequestBody(t *testing.T) {
	body := `{"choices":[{"delta":{"content":"day la mot cau tra loi that su dai"}}]}`
	got := EstimateUsage(EstimateInput{ResponseBody: body})
	if got.InputTokens != 0 {
		t.Errorf("token VÀO = %d mà không có số đo thân request", got.InputTokens)
	}
	if got.OutputTokens <= 0 {
		t.Errorf("token RA = %d — nội dung có mà không đếm", got.OutputTokens)
	}
}

// Reasoning cũng là output upstream sinh: cả hai lối viết đều phải đếm.
func TestEstimateCountsReasoningAndAnthropicShapes(t *testing.T) {
	openai := `{"choices":[{"delta":{"reasoning_content":"suy nghi rat dai dong o day"}}]}`
	if got := EstimateUsage(EstimateInput{ResponseBody: openai}); got.OutputTokens <= 0 {
		t.Errorf("reasoning_content không được đếm: %+v", got)
	}
	anthropic := `{"type":"content_block_delta","delta":{"thinking":"suy nghi kieu anthropic"}}`
	if got := EstimateUsage(EstimateInput{ResponseBody: anthropic}); got.OutputTokens <= 0 {
		t.Errorf("delta.thinking không được đếm: %+v", got)
	}
}

// SÁU HÌNH DẠNG, MỘT HÀM. Trước bản này mkp chỉ đọc hai họ (Anthropic Messages và
// OpenAI Chat), nên hàng của Gemini/Antigravity, Responses API, DeepSeek và Ollama
// rơi vào nhánh "thân không khai gì" — kết luận SAI mà con trỏ một chiều khoá lại
// vĩnh viễn. Khuôn lấy từ extractUsage của 9Router (usageTracking.js:250).
func TestRecoverReadsAllProviderShapes(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		wantIn  int64
		wantOut int64
	}{
		{
			name:    "anthropic message_start",
			body:    `{"type":"message_start","message":{"usage":{"input_tokens":1200,"output_tokens":1}}}`,
			wantIn:  1200,
			wantOut: 1,
		},
		{
			name:    "openai chat chunk cuoi",
			body:    `{"choices":[{"finish_reason":"stop"}],"usage":{"prompt_tokens":900,"completion_tokens":40,"total_tokens":940}}`,
			wantIn:  900,
			wantOut: 40,
		},
		{
			name:    "openai responses api",
			body:    `{"type":"response.completed","response":{"usage":{"input_tokens":700,"output_tokens":30}}}`,
			wantIn:  700,
			wantOut: 30,
		},
		{
			name:    "gemini truc tiep",
			body:    `{"usageMetadata":{"promptTokenCount":500,"candidatesTokenCount":25,"totalTokenCount":525}}`,
			wantIn:  500,
			wantOut: 25,
		},
		{
			name:    "antigravity boc trong response",
			body:    `{"response":{"usageMetadata":{"promptTokenCount":640,"candidatesTokenCount":12,"totalTokenCount":652}}}`,
			wantIn:  640,
			wantOut: 12,
		},
		{
			name:    "ollama ndjson",
			body:    `{"model":"llama","done":true,"prompt_eval_count":333,"eval_count":21}`,
			wantIn:  333,
			wantOut: 21,
		},
	}
	for _, c := range cases {
		got := RecoverInputTokens(c.body)
		if !got.Found {
			t.Errorf("%s: Found=false — hình dạng này không đọc được, hàng của nhà cung"+
				" cấp đó sẽ hiện In=0 vĩnh viễn", c.name)
			continue
		}
		if got.Total() != c.wantIn {
			t.Errorf("%s: token VÀO = %d, muốn %d", c.name, got.Total(), c.wantIn)
		}
		if got.OutputTokens != c.wantOut {
			t.Errorf("%s: token RA = %d, muốn %d", c.name, got.OutputTokens, c.wantOut)
		}
	}
}

// Gemini: totalTokenCount là TRỌNG TÀI. Có surface chỉ báo total và để candidates
// = 0; và chuyện candidates ĐÃ GỒM thoughts hay chưa cũng không nhất quán giữa
// các surface, nên total phân xử. Khuôn từ 9Router (requestDetail.js:47-70).
func TestGeminiTotalArbitratesMissingCandidates(t *testing.T) {
	// candidates = 0 nhưng total > 0: phải suy ra phần RA từ total.
	body := `{"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":0,"thoughtsTokenCount":50,"totalTokenCount":1200}}`
	got := RecoverInputTokens(body)
	// total 1200 = prompt 1000 + RA 200, và RA gồm cả thoughts: phần suy ra
	// (1200−1000−50 = 150) là phần KHÔNG-reasoning, nên phải gộp 50 thoughts vào.
	// Trả 150 là bỏ sót đúng 50 token reasoning — mà reasoning đắt hơn output ở
	// phần lớn model, nên bỏ sót nó là thu thiếu tiền.
	if got.OutputTokens != 200 {
		t.Errorf("token RA = %d, muốn 200 (total 1200 − prompt 1000) — không suy từ"+
			" total thì hàng này đọc thành 0 token ra dù total nói khác", got.OutputTokens)
	}
	// candidates đã có và prompt+candidates+thoughts KHỚP total: candidates CHƯA
	// gồm thoughts nên phải gộp, nếu không phần reasoning bị bỏ (và reasoning đắt
	// hơn output ở phần lớn model).
	fold := `{"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":100,"thoughtsTokenCount":50,"totalTokenCount":1150}}`
	if gotFold := RecoverInputTokens(fold); gotFold.OutputTokens != 150 {
		t.Errorf("token RA = %d, muốn 150 (candidates 100 + thoughts 50 vì total khớp)",
			gotFold.OutputTokens)
	}
	// prompt+candidates ĐÃ khớp total: candidates gồm thoughts rồi, gộp nữa là
	// đếm hai lần.
	already := `{"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":150,"thoughtsTokenCount":50,"totalTokenCount":1150}}`
	if gotAlready := RecoverInputTokens(already); gotAlready.OutputTokens != 150 {
		t.Errorf("token RA = %d, muốn 150 (candidates đã gồm thoughts)", gotAlready.OutputTokens)
	}
}

// QUY ƯỚC CACHE ĐỌC TỪ TÊN TRƯỜNG, KHÔNG TỪ ĐỘ LỚN CON SỐ.
//
// Phép so `input < cache` sai và đo được: trên 2.307 hàng claude:apikey có cache,
// 2.281 hàng có input > cache CHỈ VÌ prompt lớn hơn phần cache — phép so kết luận
// "đã gồm" và bỏ mất 254.371.691 token; 14 hàng CÙNG nhà cung cấp có input=2 /
// cache=748.437 thì nó kết luận ngược lại. Cùng một quy ước, hai kết quả.
//
// Bằng chứng cho quy ước thật: CPA parseClaudeUsageNode tính
// Total = Input+Output+CacheRead+CacheCreation ("cache fields are independent from
// input_tokens in the Messages API"); parseOpenAIStyleUsageNode dựng
// NewSubsetTokenBreakdown — cache là TẬP CON.
func TestCacheConventionReadsFieldShapeNotMagnitude(t *testing.T) {
	// Anthropic: cache TÁCH RỜI, và input LỚN HƠN cache — phép so số cũ sẽ kết
	// luận sai "đã gồm" ở đúng hàng này.
	separate := `{"type":"message_start","message":{"usage":` +
		`{"input_tokens":102829,"cache_read_input_tokens":102232,"cache_creation_input_tokens":0,"output_tokens":104}}}`
	got := RecoverInputTokens(separate)
	if !got.CacheSeparate {
		t.Fatal("cache_read_input_tokens có mặt mà CacheSeparate=false")
	}
	if want := int64(102829 + 102232); got.Total() != want {
		t.Errorf("tổng VÀO = %d, muốn %d — đây đúng hình dạng làm mất 254 triệu token"+
			" khi quy ước đọc từ độ lớn con số", got.Total(), want)
	}

	// OpenAI: cache là TẬP CON, và input NHỎ HƠN cache là chuyện không xảy ra —
	// nhưng cứ dựng một hàng cache gần bằng input để chắc rằng không cộng thêm.
	subset := `{"usage":{"prompt_tokens":1198022,"completion_tokens":10,` +
		`"prompt_tokens_details":{"cached_tokens":1197991}}}`
	gotSubset := RecoverInputTokens(subset)
	if gotSubset.CacheSeparate {
		t.Error("prompt_tokens_details.cached_tokens là TẬP CON mà CacheSeparate=true")
	}
	if gotSubset.Total() != 1198022 {
		t.Errorf("tổng VÀO = %d, muốn 1198022 — cộng thêm cache là gấp đôi", gotSubset.Total())
	}

	// DeepSeek và Responses API: cùng nhánh TẬP CON, tên trường khác.
	for _, body := range []string{
		`{"usage":{"prompt_tokens":5000,"prompt_cache_hit_tokens":4000,"completion_tokens":7}}`,
		`{"type":"response.done","response":{"usage":{"input_tokens":6000,` +
			`"input_tokens_details":{"cached_tokens":5500},"output_tokens":9}}}`,
	} {
		if g := RecoverInputTokens(body); g.CacheSeparate {
			t.Errorf("hình dạng TẬP CON bị đọc thành tách rời: %s", body)
		}
	}
}

// PLACEHOLDER KHÁC NHẬP NHẰNG. Hai giá trị token ra có hai nguyên nhân, và chỉ một
// là nhập nhằng thật.
//
// Bài học từ mergeUsage của 9Router (usageTracking.js:326-331): "message_start has
// real input+cache (output is a placeholder 1), message_delta has the real
// cumulative output". Coi hình dạng đó là nhập nhằng là bỏ trắng token ra của MỌI
// hàng Anthropic streaming.
func TestPlaceholderOutputIsNotAmbiguity(t *testing.T) {
	// Dạng chuẩn Claude stream: 1 rồi 450. Placeholder, không phải hai lượt.
	split := `{"type":"message_start","message":{"usage":{"input_tokens":1200,"output_tokens":1}}}
{"type":"message_delta","usage":{"output_tokens":450}}`
	got := RecoverInputTokens(split)
	if got.AmbiguousOutput {
		t.Error("dạng chuẩn Claude stream bị đọc thành nhập nhằng — mất trắng token ra")
	}
	if got.OutputTokens != 450 {
		t.Errorf("token RA = %d, muốn 450 (số tích luỹ thật ở message_delta)", got.OutputTokens)
	}

	// HAI LƯỢT GỌI trộn trong một thân: cả hai giá trị đều là số đo thật, không
	// giá trị nào thuộc riêng hàng này. Phải nhập nhằng.
	twoCalls := `{"usage":{"output_tokens":100}}
{"usage":{"output_tokens":250}}`
	if two := RecoverInputTokens(twoCalls); !two.AmbiguousOutput || two.OutputTokens != 0 {
		t.Errorf("hai lượt trộn phải nhập nhằng, được %d/%v — max ở đây là số của lượt"+
			" khác, không thuộc hàng này", two.OutputTokens, two.AmbiguousOutput)
	}

	// BA giá trị: không hình dạng nào giải thích được, phải nhập nhằng.
	three := `{"usage":{"output_tokens":1}}
{"usage":{"output_tokens":100}}
{"usage":{"output_tokens":250}}`
	if got3 := RecoverInputTokens(three); !got3.AmbiguousOutput {
		t.Error("ba giá trị token ra mà không nhập nhằng — đang đoán")
	}
}

// ƯỚC LƯỢNG PHẢI ĐO ĐỦ CONTEXT, KHÔNG ĐO CÁI TRẦN.
//
// Bản trước nhận thân request đã lưu (cột request_context) và chia độ dài của nó
// cho 4. Cột đó bị capExcerpt chặn ở 32KB, nên với mọi prompt vượt trần nó trả về
// đúng một con số: (32.768 + 14 byte nhãn cắt)/4 = 8.195. Đo trên hệ thật
// 2026-09-01: cả 12 hàng ước lượng cùng ghi 8.195 dù thân phản hồi của chúng trải
// từ 6.964 tới 65.579 byte, và hàng 77538 trong nhóm có prompt thật 104.324 token
// — ước lượng thấp hơn 12,7 lần. Mọi lượt Claude Code đều vượt trần.
func TestEstimateMeasuresWholeContextNotTheCap(t *testing.T) {
	body := `{"choices":[{"delta":{"content":"tra loi"}}]}`

	// Prompt 104.324 token thật ⇒ ~417.296 byte. Đây là hình dạng hàng 77538.
	const realBytes = 417296
	got := EstimateUsage(EstimateInput{RequestBytes: realBytes, ResponseBody: body})
	if want := int64(float64(realBytes) / CharsPerToken); got.InputTokens != want {
		t.Fatalf("token VÀO = %d, muốn %d", got.InputTokens, want)
	}
	// Sai số so với số upstream thật đo (104.324) phải nhỏ, và tuyệt đối không
	// được là 8.195.
	if got.InputTokens == 8195 {
		t.Fatal("ước lượng vẫn đóng đinh ở 8.195 — đang đo cái trần 32KB, không đo prompt")
	}
	const upstream = 104324
	diff := got.InputTokens - upstream
	if diff < 0 {
		diff = -diff
	}
	if diff*100 > upstream {
		t.Errorf("ước lượng %d lệch quá 1%% so với số upstream đo (%d)", got.InputTokens, upstream)
	}

	// Trần cũ không còn ảnh hưởng gì: hai prompt khác nhau phải ra hai con số khác
	// nhau, kể cả khi cả hai đều vượt 32KB.
	small := EstimateUsage(EstimateInput{RequestBytes: 40000, ResponseBody: body})
	large := EstimateUsage(EstimateInput{RequestBytes: 400000, ResponseBody: body})
	if small.InputTokens == large.InputTokens {
		t.Errorf("hai prompt vượt trần ra cùng một con số (%d) — vẫn đang đo cái trần",
			small.InputTokens)
	}
}

// SỐ KÝ TỰ THẮNG SỐ BYTE, và đó là điều kiện để prompt tiếng Việt không bị đếm phồng.
//
// 9Router chia JSON.stringify(body).length cho 4 — length của JS đếm ĐƠN VỊ MÃ. Một
// ký tự tiếng Việt là 1 ký tự và 3 byte, nên chia số byte cho 4 là đếm gần gấp ba.
// Với thân toàn ASCII hai con số bằng nhau và không có gì để phân biệt; test này
// dựng đúng cái chênh đó.
func TestEstimatePrefersCharsOverBytes(t *testing.T) {
	body := `{"choices":[{"delta":{"content":"xong"}}]}`
	// 20.000 ký tự tiếng Việt ⇒ khoảng 60.000 byte.
	got := EstimateUsage(EstimateInput{
		RequestChars: 20000, RequestBytes: 60000, ResponseBody: body,
	})
	if want := int64(20000 / CharsPerToken); got.InputTokens != want {
		t.Fatalf("token VÀO = %d, muốn %d (đếm theo ký tự)", got.InputTokens, want)
	}
	if got.InputTokens == int64(60000/CharsPerToken) {
		t.Fatal("vẫn đang chia số BYTE — prompt tiếng Việt bị đếm phồng gấp ba")
	}
	// Hàng cũ (trước v30) không có số ký tự: bậc dự phòng đọc số byte, vẫn hơn 0.
	old := EstimateUsage(EstimateInput{RequestBytes: 60000, ResponseBody: body})
	if want := int64(60000 / CharsPerToken); old.InputTokens != want {
		t.Errorf("bậc dự phòng cho hàng cũ = %d, muốn %d", old.InputTokens, want)
	}
}

// CHIỀU RA ĐỌC BỘ ĐẾM CỘNG DỒN, KHÔNG ĐẾM LẠI THÂN ĐÃ CẮT.
//
// Cột response_body bị chặn ở 64KB (đầu 32 + đuôi 32), nên đếm lại trên nó là đếm
// thiếu đúng phần giữa đã bị cắt — sai số một chiều, luôn về phía thất thu, và càng
// lớn khi stream càng dài. served_content_chars được cộng ngay lúc khung đi qua nên
// nó không phụ thuộc trần lưu trữ.
func TestEstimatePrefersAccumulatedServedChars(t *testing.T) {
	// Thân ĐÃ CẮT chỉ còn một khung 4 ký tự, còn stream thật đã trả 120.000 ký tự.
	truncated := `{"choices":[{"delta":{"content":"xong"}}]}`
	got := EstimateUsage(EstimateInput{
		RequestChars: 1000, ServedContentChars: 120000, ResponseBody: truncated,
	})
	if want := int64(120000 / CharsPerToken); got.OutputTokens != want {
		t.Fatalf("token RA = %d, muốn %d (đọc bộ đếm cộng dồn)", got.OutputTokens, want)
	}
	// Không có bộ đếm (hàng cũ) thì mới rơi về đếm lại trên thân.
	fallback := EstimateUsage(EstimateInput{RequestChars: 1000, ResponseBody: truncated})
	if fallback.OutputTokens != 1 {
		t.Errorf("bậc dự phòng token RA = %d, muốn 1 (4 ký tự / 4)", fallback.OutputTokens)
	}
}

// PHẢN HỒI KHÔNG STREAM PHẢI ĐẾM ĐƯỢC KÝ TỰ RA.
//
// Bộ đếm cũ chỉ biết các hình dạng của SSE (delta, content_block, choices[].delta),
// nên với MỌI lượt không stream nó trả 0. Đo trên hệ thật 2026-09-05 ngay sau khi bật
// cột served_content_chars: hàng 76e94f64 và 61d631b2 có thân 247 byte và
// output_tokens 7 của host, mà bộ đếm ghi 0 — nhà cung cấp nào im lặng thì chiều RA
// của những hàng đó miễn phí.
func TestServedCharsCountsNonStreamingShapes(t *testing.T) {
	cases := []struct {
		ten  string
		body string
		muon int64
	}{
		{
			"Anthropic Messages không stream (content[] cấp cao nhất)",
			`{"id":"msg_1","type":"message","content":[{"type":"text","text":"mot hai ba"}],` +
				`"usage":{"input_tokens":10,"output_tokens":3}}`,
			int64(len("mot hai ba")),
		},
		{
			"Anthropic tool_use không stream: tên tool + input là output có tính tiền",
			`{"content":[{"type":"tool_use","name":"Read","input":{"path":"/a/b"}}]}`,
			int64(len("Read") + len(`{"path":"/a/b"}`)),
		},
		{
			"OpenAI không stream: message.tool_calls",
			`{"choices":[{"message":{"content":"","tool_calls":[{"function":` +
				`{"name":"grep","arguments":"{\"q\":\"x\"}"}}]}}]}`,
			int64(len("grep") + len(`{"q":"x"}`)),
		},
		{
			"Gemini: candidates[].content.parts[].text",
			`{"candidates":[{"content":{"parts":[{"text":"xin chao"}]}}]}`,
			int64(len([]rune("xin chao"))),
		},
	}
	for _, c := range cases {
		got := ServedContentChars(c.body)
		if got == 0 {
			t.Errorf("%s: đếm 0 ký tự ra — chiều RA của mọi hàng dạng này sẽ miễn phí", c.ten)
			continue
		}
		if got != c.muon {
			t.Errorf("%s: đếm %d ký tự, muốn %d", c.ten, got, c.muon)
		}
	}
}
