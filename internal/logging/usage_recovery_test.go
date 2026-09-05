package logging

import "testing"

// Thân phản hồi thật của xpiki (id 35491 trên DB): token vào nằm ở
// message.usage của khung message_start, khung cuối KHÔNG lặp lại nó.
const xpikiStreamBody = `: heartbeat

event: message_start
data: {"message":{"content":[],"id":"msg_01jyxq","model":"claude-fable-5","role":"assistant","type":"message","usage":{"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"input_tokens":265678,"output_tokens":0}},"type":"message_start"}

event: ping
data: {"type":"ping"}

event: message_delta
data: {"delta":{"stop_reason":"tool_use"},"type":"message_delta","usage":{"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":838}}

event: message_stop
data: {"type":"message_stop"}
`

func TestRecoversInputFromNestedMessageStart(t *testing.T) {
	got := RecoverInputTokens(xpikiStreamBody)
	if !got.Found {
		t.Fatal("Found = false, muốn true: khung message_start có khai token vào")
	}
	if got.InputTokens != 265678 {
		t.Errorf("InputTokens = %d, muốn 265678 (đọc từ message.usage)", got.InputTokens)
	}
	if got.Total() != 265678 {
		t.Errorf("Total() = %d, muốn 265678", got.Total())
	}
}

// Dạng OpenAI của cùng gateway: usage ở cấp cao nhất, prompt_tokens.
func TestRecoversInputFromOpenAIShape(t *testing.T) {
	body := `{"choices":[{"finish_reason":"stop","index":0}],"id":"msg_01QZ",` +
		`"usage":{"completion_tokens":525,"prompt_tokens":197692,` +
		`"prompt_tokens_details":{"cached_creation_tokens":0,"cached_tokens":0},` +
		`"total_tokens":198217}}`
	got := RecoverInputTokens(body)
	if !got.Found || got.InputTokens != 197692 {
		t.Errorf("InputTokens = %d (found=%v), muốn 197692", got.InputTokens, got.Found)
	}
}

// Chunk SSE dạng OpenAI: usage nằm ở dòng data cuối.
func TestRecoversInputFromOpenAIStreamChunk(t *testing.T) {
	body := `data: {"choices":[{"delta":{"content":"hi"},"index":0}],"id":"m"}

data: {"choices":[{"delta":{},"finish_reason":"stop","index":0}],"id":"m","usage":{"completion_tokens":525,"prompt_tokens":197692,"total_tokens":198217}}

data: [DONE]
`
	got := RecoverInputTokens(body)
	if !got.Found || got.InputTokens != 197692 {
		t.Errorf("InputTokens = %d (found=%v), muốn 197692", got.InputTokens, got.Found)
	}
}

// Cache đọc/tạo mới phải theo về cùng, vì cột "In" của bảng log cộng cả ba.
func TestRecoversCacheBuckets(t *testing.T) {
	body := `{"usage":{"input_tokens":10,"cache_read_input_tokens":900,` +
		`"cache_creation_input_tokens":90,"output_tokens":5}}`
	got := RecoverInputTokens(body)
	if got.InputTokens != 10 || got.CacheReadTokens != 900 || got.CacheCreationTokens != 90 {
		t.Errorf("got in=%d cr=%d cc=%d, muốn 10/900/90",
			got.InputTokens, got.CacheReadTokens, got.CacheCreationTokens)
	}
	if got.Total() != 1000 {
		t.Errorf("Total() = %d, muốn 1000", got.Total())
	}
}

// Thân KHÔNG có usage node nào: Found=false, để người gọi biết đây là hàng
// không cứu được thay vì ghi 0 lên một hàng có thể có token thật.
func TestNoUsageNodeMeansNotFound(t *testing.T) {
	body := `event: content_block_delta
data: {"delta":{"text":"hello"},"type":"content_block_delta"}
`
	if got := RecoverInputTokens(body); got.Found {
		t.Errorf("Found = true trên thân không có usage; got %+v", got)
	}
	if got := RecoverInputTokens(""); got.Found || got.Total() != 0 {
		t.Errorf("thân rỗng phải trả rỗng; got %+v", got)
	}
}

// Chỉ có output: KHÔNG được coi là cứu được token vào. Đây là chỗ dễ sai nhất —
// nhận Found=true rồi ghi input 0 lên hàng đúng ra vẫn đang chờ số thật.
func TestOutputOnlyUsageIsNotAnInputAnswer(t *testing.T) {
	body := `{"usage":{"output_tokens":838}}`
	if got := RecoverInputTokens(body); got.Found {
		t.Errorf("usage chỉ có output không phải câu trả lời cho token vào; got %+v", got)
	}
}

// Thân bị chặt ở trần 64KB: khung cuối vỡ JSON, các khung trước vẫn phải đọc
// được — đúng lý do quét MỌI khung thay vì chỉ đọc khung cuối.
func TestTruncatedBodyStillYieldsEarlierFrame(t *testing.T) {
	body := `event: message_start
data: {"message":{"usage":{"input_tokens":12345,"output_tokens":0}},"type":"message_start"}

event: content_block_delta
data: {"delta":{"partial_json":"{\"comm`
	got := RecoverInputTokens(body)
	if !got.Found || got.InputTokens != 12345 {
		t.Errorf("InputTokens = %d (found=%v), muốn 12345 dù thân bị chặt",
			got.InputTokens, got.Found)
	}
}

// Nhiều khung cùng khai một con số: KHÔNG cộng dồn. Token vào của một lượt gọi
// là con số cố định, không tích luỹ như token ra.
func TestManyFramesDoNotSum(t *testing.T) {
	body := `data: {"message":{"usage":{"input_tokens":100}},"type":"message_start"}

data: {"type":"message_delta","usage":{"input_tokens":100,"output_tokens":7}}
`
	if got := RecoverInputTokens(body); got.InputTokens != 100 {
		t.Errorf("InputTokens = %d, muốn 100 (không phải 200)", got.InputTokens)
	}
}

// Thân khai HAI giá trị token vào khác nhau: GỘP MAX, và đánh dấu Mixed.
//
// Bản trước trả về 0 cho ca này ("không con số nào thuộc riêng hàng"), và sự từ chối
// đó làm 86/388 hàng mất trắng token — hàng nào không tự đếm được nữa thì miễn phí
// luôn. Max là input của lượt LỚN NHẤT trong chuỗi: thu THIẾU so với hai lượt đã
// chạy, nhưng cả hai lượt đều thuộc chính request này, nên đây là thu thiếu chứ
// không phải thu sai người. Phép kiểm chéo request_bytes vẫn đứng sau.
func TestTwoDifferentInputsMergesToMax(t *testing.T) {
	body := `data: {"message":{"usage":{"input_tokens":191396}},"type":"message_start"}

data: {"message":{"usage":{"input_tokens":204545}},"type":"message_start"}
`
	got := RecoverInputTokens(body)
	if !got.Mixed {
		t.Errorf("Mixed = false trên thân hai giá trị; got %+v", got)
	}
	if got.InputTokens != 204545 {
		t.Errorf("InputTokens = %d, muốn 204545 (max theo từng trường)", got.InputTokens)
	}
}

// KHUNG TÁCH USAGE CỦA ANTHROPIC — chính ca anh Hà mô tả: "model gửi cache chứ
// không gửi tổng context khiến log ghi sai".
//
// message_start mang input + cache thật; khung sau đã dịch sang dạng OpenAI và chỉ
// mang phần cache. Lấy một khung là mất nửa số liệu; gộp max theo TỪNG trường thì
// cả ba số đều về đủ.
func TestSplitUsageFramesMergePerField(t *testing.T) {
	body := `data: {"message":{"usage":{"input_tokens":1200,"cache_read_input_tokens":48000}},"type":"message_start"}

data: {"type":"message_delta","usage":{"cache_creation_input_tokens":900,"output_tokens":314}}
`
	got := RecoverInputTokens(body)
	if got.InputTokens != 1200 {
		t.Errorf("InputTokens = %d, muốn 1200", got.InputTokens)
	}
	if got.CacheReadTokens != 48000 {
		t.Errorf("CacheReadTokens = %d, muốn 48000", got.CacheReadTokens)
	}
	if got.CacheCreationTokens != 900 {
		t.Errorf("CacheCreationTokens = %d, muốn 900", got.CacheCreationTokens)
	}
	if !got.CacheSeparate {
		t.Error("CacheSeparate = false: hình dạng Anthropic phải được nhận ra")
	}
	if want := int64(1200 + 48000 + 900); got.Total() != want {
		t.Errorf("Total = %d, muốn %d", got.Total(), want)
	}
}

// Cùng một lượt khai lại nhiều lần cùng con số: KHÔNG nhập nhằng.
func TestSameInputRepeatedIsNotAmbiguous(t *testing.T) {
	body := `data: {"message":{"usage":{"input_tokens":100}},"type":"message_start"}

data: {"type":"message_delta","usage":{"input_tokens":100,"output_tokens":7}}
`
	got := RecoverInputTokens(body)
	if got.Mixed || got.InputTokens != 100 {
		t.Errorf("got %+v, muốn in=100 và không lẫn nhiều giá trị", got)
	}
}

// message_start khai 0 (lượt chưa tính xong) rồi khung sau khai số thật: khung 0
// không phải một giá trị cạnh tranh, nên vẫn cứu được.
func TestZeroFrameDoesNotCreateAmbiguity(t *testing.T) {
	body := `data: {"message":{"usage":{"input_tokens":0,"output_tokens":0}},"type":"message_start"}

data: {"type":"message_delta","usage":{"input_tokens":8080,"output_tokens":7}}
`
	got := RecoverInputTokens(body)
	if got.Mixed || got.InputTokens != 8080 {
		t.Errorf("got %+v, muốn in=8080 và không lẫn nhiều giá trị", got)
	}
}

// Thân stream ĐÃ DỊCH: các object JSON trần nối bằng newline, không có "data:".
// Bản đầu của jsonPayloads coi cả thân là MỘT object nên bỏ hết — cứu 33/336 thay
// vì 330/336. Giữ ca này để lỗi đó không quay lại.
func TestTranslatedStreamWithoutDataPrefix(t *testing.T) {
	body := `{"choices":[{"delta":{"content":"a"},"index":0}],"object":"chat.completion.chunk"}
{"choices":[{"delta":{},"finish_reason":"stop","index":0}],"object":"chat.completion.chunk","usage":{"completion_tokens":525,"prompt_tokens":197692,"total_tokens":198217}}`
	got := RecoverInputTokens(body)
	if !got.Found || got.InputTokens != 197692 {
		t.Errorf("got %+v, muốn in=197692 (object trần nối bằng newline)", got)
	}
}

// Token RA phải theo ĐÚNG luật chống đoán như token vào.
//
// Ca nhập nhằng là ca quan trọng nhất: response_body của một hàng có thể chứa
// khung của NHIỀU lượt gọi (CPA retry sang credential khác thì
// handleStreamChunk vẫn nối tiếp vào cùng hàng). Khi đó chọn giá trị nào cũng là
// đoán, và đoán ở đây nghĩa là ghi sai khối lượng đã phục vụ vào cột tiền nhìn.
func TestRecoverOutputTokens(t *testing.T) {
	cases := []struct {
		name          string
		body          string
		wantOut       int64
		wantAmbiguous bool
	}{
		{
			// Hình dạng hàng 40224 trên DB thật: thân khai output_tokens 625, cột DB
			// ghi 0. Giả định cũ trong chú thích của file này ("token ra chưa bao giờ
			// mất") sai đúng ở dạng này.
			name: "message_delta khai token ra: đọc được",
			body: `event: message_start` + "\n" +
				`data: {"type":"message_start","message":{"usage":{"input_tokens":22902,"output_tokens":1}}}` + "\n" +
				`event: message_delta` + "\n" +
				`data: {"type":"message_delta","usage":{"output_tokens":625}}`,
			// message_start khai 1, message_delta khai 625 — HAI giá trị trong CÙNG
			// một lượt gọi, và đây là DẠNG CHUẨN của Claude stream.
			//
			// Bản trước trả nhập nhằng ở đây, tức bỏ trắng 625 token ra của MỌI hàng
			// Anthropic streaming. Lập luận cũ ("hai giá trị thì không đoán") gộp
			// hình dạng này với hình dạng thật sự nhập nhằng — thân trộn khung của
			// hai lượt gọi.
			//
			// Giá trị 1 ở message_start là PLACEHOLDER của giao thức, không phải một
			// số đo cạnh tranh: 9Router nói đúng chuyện này ở mergeUsage
			// (usageTracking.js:326-331 — "message_start has real input+cache (output
			// is a placeholder 1), message_delta has the real cumulative output") và
			// giải bằng max-merge theo từng trường. Nên câu trả lời là 625.
			wantOut: 625,
		},
		{
			name:    "chỉ một giá trị token ra: đọc được",
			body:    `data: {"type":"message_delta","usage":{"output_tokens":625}}`,
			wantOut: 625,
		},
		{
			// Lối viết OpenAI cho cùng một thứ.
			name:    "completion_tokens (lối OpenAI)",
			body:    `{"usage":{"prompt_tokens":100,"completion_tokens":42}}`,
			wantOut: 42,
		},
		{
			// Thân của 68 hàng đo được: upstream nhận prompt, tính tiền vào, rồi im.
			// Không khai token ra ⇒ không có gì để cứu, và KHÔNG phải nhập nhằng.
			name:    "chỉ khai token vào: token ra để 0",
			body:    `{"input_tokens": 22902}`,
			wantOut: 0,
		},
		{
			// Hai lượt gọi nối trong một thân: 2 giá trị token ra khác nhau.
			name: "hai lượt gọi trong một thân: nhập nhằng",
			body: `data: {"usage":{"output_tokens":100}}` + "\n" +
				`data: {"usage":{"output_tokens":250}}`,
			wantOut: 0, wantAmbiguous: true,
		},
		{
			// Khai LẶP LẠI cùng một giá trị là chuyện thường, không phải nhập nhằng.
			name: "cùng giá trị khai hai lần: không nhập nhằng",
			body: `data: {"usage":{"output_tokens":838}}` + "\n" +
				`data: {"usage":{"output_tokens":838}}`,
			wantOut: 838,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := RecoverInputTokens(tc.body)
			if got.OutputTokens != tc.wantOut {
				t.Errorf("OutputTokens = %d, muốn %d", got.OutputTokens, tc.wantOut)
			}
			if got.AmbiguousOutput != tc.wantAmbiguous {
				t.Errorf("AmbiguousOutput = %v, muốn %v", got.AmbiguousOutput, tc.wantAmbiguous)
			}
		})
	}
}

// THÂN TRỘN HAI QUY ƯỚC CACHE KHÔNG ĐƯỢC ĐẾM CACHE HAI LẦN.
//
// Đây là lỗ mà phép gộp max mở ra, và nó là lỗ THU VƯỢT chứ không phải thu thiếu —
// nên nó nặng hơn mọi ca khác trong file này.
//
// Hình dạng thật, đã ghi trong chú thích của chính parser này: xpiki khai kiểu
// Anthropic ở message_start (input 1.200, cache_read 48.000 TÁCH RỜI) rồi khung cuối
// đã dịch sang kiểu OpenAI (prompt_tokens 49.200 ĐÃ GỘP cache, cached_tokens 48.000).
// Gộp max lấy input = 49.200 của khung sau, mà cờ tách-rời vẫn bật vì khung đầu bật
// nó, nên Total() cộng 48.000 lần nữa: 97.200 cho một prompt 49.200 token.
//
// Phép kiểm chéo request_bytes KHÔNG bắt được (2,06 byte/token, ngưỡng 40), nên test
// này là lớp bảo vệ duy nhất.
func TestMixedCacheConventionsNeverDoubleCount(t *testing.T) {
	body := `data: {"message":{"usage":{"input_tokens":1200,"cache_read_input_tokens":48000}},"type":"message_start"}

data: {"usage":{"prompt_tokens":49200,"prompt_tokens_details":{"cached_tokens":48000},"completion_tokens":300}}
`
	got := RecoverInputTokens(body)
	if got.CacheSeparate {
		t.Error("CacheSeparate = true trên thân trộn hai quy ước: khung đã dịch nói" +
			" input ĐÃ GỒM cache, nên cộng cache lần nữa là thu gấp đôi")
	}
	if got.Total() != 49200 {
		t.Errorf("Total = %d, muốn 49200 (không phải 97200)", got.Total())
	}
}

// Thân Anthropic THUẦN (mọi khung tách rời) vẫn phải cộng cả ba khoản: vế chống
// thu-vượt ở trên không được biến thành vế thu-thiếu.
func TestPureSeparateCacheStillSums(t *testing.T) {
	body := `data: {"message":{"usage":{"input_tokens":1200,"cache_read_input_tokens":48000}},"type":"message_start"}

data: {"type":"message_delta","usage":{"cache_creation_input_tokens":900,"output_tokens":300}}
`
	got := RecoverInputTokens(body)
	if !got.CacheSeparate {
		t.Fatal("CacheSeparate = false trên thân Anthropic thuần — mất phần cache")
	}
	if want := int64(1200 + 48000 + 900); got.Total() != want {
		t.Errorf("Total = %d, muốn %d", got.Total(), want)
	}
}
