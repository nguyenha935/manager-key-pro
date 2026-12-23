package tokens

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"unicode/utf8"
)

// ContentChars đếm số KÝ TỰ nội dung mà nhà cung cấp thật sự sinh ra trong một
// đoạn khung, bỏ phần vỏ giao thức.
//
// Đây là phép đo ĐỘC LẬP với số token mà nhà cung cấp khai, và đó là toàn bộ
// giá trị của nó. Có ba việc chỉ nó làm được:
//
//   - trả lời "luồng này đã phục vụ gì chưa" khi nhà cung cấp chưa khai số nào;
//   - bắt lời khai hụt: khai ra vài token trong khi đã gửi hàng nghìn ký tự;
//   - ước lượng khi nhà cung cấp không bao giờ khai số liệu.
//
// Đếm ký tự chứ không đếm byte: một chữ tiếng Việt là một ký tự nhưng ba byte,
// nên đếm byte thổi phồng gần gấp ba cho mọi lời nhắc tiếng Việt.
//
// Nội dung của lệnh gọi công cụ CÓ tính: tên hàm và phần tham số là chữ model
// sinh ra, và nhà cung cấp tính tiền chúng. Bỏ chúng là đọc thành miễn phí cả
// một lớp lượt gọi.
func ContentChars(raw string) int64 {
	var total int64
	for _, payload := range Payloads(raw) {
		total += contentCharsOf(payload)
	}
	return total
}

// HasMedia nói khung JSON này có mang ẢNH đã xong không: data[].url hoặc
// data[].b64_json của các đường /v1/images, và b64_json ở cấp cao nhất của khung
// ảnh dạng luồng.
//
// Khung xem trước (partial_image) không tính: khách bỏ giữa chừng lúc mới có ảnh
// nháp thì chưa nhận được ảnh.
//
// VIDEO KHÔNG NẰM Ở ĐÂY, và đó là cố ý. CPA trả video.url cho MỖI lần khách hỏi
// "xong chưa" và mỗi lần tải tệp (openai_videos_handlers.go của 8.1.2), nên nhận
// khuôn ấy là thu tiền một video nhiều lần.
func HasMedia(payload string) bool {
	if !strings.Contains(payload, `"b64_json"`) && !strings.Contains(payload, `"url"`) {
		return false
	}
	type tệp struct {
		URL string `json:"url"`
		B64 string `json:"b64_json"`
	}
	var f struct {
		Type string `json:"type"`
		B64  string `json:"b64_json"`
		Data []tệp  `json:"data"`
	}
	if json.Unmarshal([]byte(payload), &f) != nil || strings.HasSuffix(f.Type, "partial_image") {
		return false
	}
	return f.B64 != "" || slices.ContainsFunc(f.Data, func(t tệp) bool { return t.URL != "" || t.B64 != "" })
}

func contentCharsOf(payload string) int64 {
	var f struct {
		// Anthropic dạng luồng: phần chữ nằm ở delta.
		Delta *struct {
			Text        string `json:"text"`
			Thinking    string `json:"thinking"`
			PartialJSON string `json:"partial_json"`
		} `json:"delta"`
		// Anthropic dạng luồng: khung mở một khối mang tên công cụ.
		ContentBlock *struct {
			Name string `json:"name"`
			Text string `json:"text"`
		} `json:"content_block"`
		// Anthropic KHÔNG luồng: mảng nội dung nằm ở cấp cao nhất. Thiếu nhánh
		// này là đếm 0 ký tự cho mọi lượt không luồng, và hàng nào nhà cung cấp
		// im lặng thì phần trả lời của nó thành miễn phí.
		//
		// THINKING NẰM Ở TRƯỜNG RIÊNG, không nằm ở text. Một khối suy luận
		// không luồng có hình dạng {"type":"thinking","thinking":"…",
		// "signature":"…"}, nên khuôn chỉ khai text đọc ra 0 ký tự cho trọn
		// khối. Đo trên log gốc: 379 phản hồi không luồng, 55 khối thinking,
		// 33.745 ký tự suy luận không ai đếm; một lượt claude-opus-5 khai 573
		// token ra mà bộ đếm chỉ thấy 18 ký tự.
		//
		// SIGNATURE KHÔNG ĐẾM, và đó là một lựa chọn có số đo: nó là chữ ký
		// nhị phân dán base64, dài 83.104 ký tự trên chính 55 khối ấy, tức gấp
		// 2,5 lần phần chữ thật. Đếm nó là thổi phồng ngay chỗ vừa vá.
		Content []struct {
			Text     string          `json:"text"`
			Thinking string          `json:"thinking"`
			Name     string          `json:"name"`
			Input    json.RawMessage `json:"input"`
		} `json:"content"`
		// Gemini. thoughtSignature của một phần không đếm, cùng lý do với signature
		// của Anthropic ở trên.
		Candidates []struct {
			Content *struct {
				Parts []struct {
					Text         string `json:"text"`
					FunctionCall *struct {
						Name string          `json:"name"`
						Args json.RawMessage `json:"args"`
					} `json:"functionCall"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		// OpenAI: dạng luồng ở delta, dạng không luồng ở message.
		Choices []struct {
			Delta   *openAIContent `json:"delta"`
			Message *openAIContent `json:"message"`
		} `json:"choices"`
		// OpenAI Responses, KHÔNG luồng: chữ nằm trong mảng output, mỗi phần
		// tử mang content cho câu trả lời, summary cho phần suy luận, và name kèm
		// arguments (function_call) hoặc input (custom_tool_call) cho lệnh gọi hàm.
		//
		// Bản trước khai một trường "output_text" ở cấp cao nhất và nó KHÔNG
		// BAO GIỜ khớp: đo trên log gốc của chính endpoint ấy, output_text là
		// GIÁ TRỊ của trường type, còn chữ nằm ở text. Cùng chỗ ấy có 42 tới 49
		// khung summary_text mà không nhánh nào đọc.
		Output []struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			Summary []struct {
				Text string `json:"text"`
			} `json:"summary"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Input     json.RawMessage `json:"input"`
		} `json:"output"`
		Part *struct {
			Text string `json:"text"`
		} `json:"part"`
		// Text đứng một mình: khung {"type":"output_text","text":"..."} và
		// {"type":"summary_text","text":"..."} của Responses API dạng luồng.
		Text string `json:"text"`
		// Type để nhận ra khung TỔNG HỢP. Xem khungTongHop.
		Type string `json:"type"`
	}
	if json.Unmarshal([]byte(payload), &f) != nil {
		// MỘT TRƯỜNG SAI KIỂU KHÔNG ĐƯỢC LÀM MẤT CẢ KHUNG.
		//
		// Đây là lỗi đắt nhất của bộ đếm này. Responses API dạng luồng gửi
		// "delta" là một CHUỖI, còn Anthropic gửi "delta" là một OBJECT. Khai
		// một kiểu rồi trả 0 khi unmarshal lỗi nghĩa là mất TOÀN BỘ chữ của
		// khung ấy. Đo trên bản đang phục vụ: 104 trong 402 lượt của định dạng
		// openai-response có số ký tự bằng 0 trong khi nhà cung cấp khai 15.183
		// token ra, và tỷ lệ ký tự trên token ra học được thành 0,29 — dưới sàn
		// vật lý, vì một token không thể ngắn hơn một ký tự.
		//
		// Nên khi khuôn chặt không đọc được, đọc lại bằng khuôn LỎNG chỉ gồm
		// các trường chữ dạng chuỗi.
		return charsLoose(payload)
	}

	if khungTongHop(f.Type) {
		return 0
	}

	var total int64
	if d := f.Delta; d != nil {
		total += runes(d.Text) + runes(d.Thinking) + runes(d.PartialJSON)
	}
	if b := f.ContentBlock; b != nil {
		total += runes(b.Name) + runes(b.Text)
	}
	for i := range f.Content {
		total += runes(f.Content[i].Text) + runes(f.Content[i].Thinking) +
			runes(f.Content[i].Name) + runes(string(f.Content[i].Input))
	}
	for i := range f.Candidates {
		if c := f.Candidates[i].Content; c != nil {
			for j := range c.Parts {
				total += runes(c.Parts[j].Text)
				if fn := c.Parts[j].FunctionCall; fn != nil {
					total += runes(fn.Name) + argChars(fn.Args)
				}
			}
		}
	}
	for i := range f.Choices {
		total += f.Choices[i].Delta.chars()
		total += f.Choices[i].Message.chars()
	}
	for i := range f.Output {
		for j := range f.Output[i].Content {
			total += runes(f.Output[i].Content[j].Text)
		}
		for j := range f.Output[i].Summary {
			total += runes(f.Output[i].Summary[j].Text)
		}
		total += runes(f.Output[i].Name) + argChars(f.Output[i].Arguments) + argChars(f.Output[i].Input)
	}
	if f.Part != nil {
		total += runes(f.Part.Text)
	}
	// Chỉ lấy text cấp cao nhất khi KHÔNG chỗ nào khác có chữ: khung Anthropic
	// mang cả content và text ở hai tầng, nên cộng cả hai là đếm hai lần.
	if total == 0 {
		total += runes(f.Text)
	}
	return total
}

// charsLoose đọc chữ bằng khuôn LỎNG, cho khung mà khuôn chặt không nhận.
//
// Chỉ nhận các trường chữ dạng CHUỖI, và chỉ khi giá trị là chuỗi thật: mục
// đích là cứu chữ của một khung lạ, không phải đoán ra chữ từ một khung không
// có chữ. Khung nào khuôn chặt đọc được thì không bao giờ đi qua đây.
func charsLoose(payload string) int64 {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(payload), &m) != nil {
		return 0
	}
	var kieu string
	if raw, có := m["type"]; có {
		_ = json.Unmarshal(raw, &kieu)
	}
	if khungTongHop(kieu) {
		return 0
	}
	var total int64
	// HAI LỚP GÁC DƯ THỪA CHO NHAU, và nói ra vì nó đổi cách đọc phép kiểm.
	//
	// Phép kiểm ký tự mở đầu chặn mọi giá trị không phải chuỗi, và json.Unmarshal
	// vào một chuỗi cũng chặn đúng nhóm ấy. Đo bằng đột biến: bỏ RIÊNG một lớp
	// thì bộ kiểm vẫn xanh, vì lớp còn lại gánh; chỉ khi bỏ CẢ HAI nó mới đỏ.
	// Nên đừng đọc một lần đột biến xanh ở đây thành "phép kiểm mù".
	for _, khoa := range []string{"delta", "text", "output_text", "summary_text", "partial_json", "arguments"} {
		raw, có := m[khoa]
		if !có || len(raw) == 0 || raw[0] != '"' {
			continue
		}
		var v string
		if json.Unmarshal(raw, &v) == nil {
			total += runes(v)
		}
	}
	return total
}

// khungTongHop báo một khung của Responses API là bản TỔNG HỢP, tức nó nhắc
// lại đoạn chữ mà các khung .delta đã mang, nên đếm nó là đếm lần thứ hai.
//
// ĐO TRÊN TOÀN BỘ LOG GỐC, chia theo từng loại khung, so số bộ đếm đọc ra với
// số ký tự thật có trong khung. Một đoạn chữ của Responses API đi qua ĐÚNG BA
// khung, và bản trước đếm cả ba:
//
//	chữ ra : output_text.delta 98.107 + output_text.done 98.045
//	         + content_part.done 98.045 = 294.197 cho 98.107 ký tự thật
//	tóm lược suy luận : reasoning_summary_text.delta 17.690
//	         + reasoning_summary_text.done 17.690
//	         + reasoning_summary_part.done 17.690 = 53.070 cho 17.690
//
// Trong khi input của custom_tool_call chỉ đếm MỘT lần (231.421 ký tự, vì khung
// .done mang chữ ở trường input mà khuôn không khai). Nên định dạng ấy trộn hệ
// số 1 với hệ số 3, và đó là lý do bộ tỷ lệ của nó tản 5,96 lần rồi bị trần độ
// tản từ chối, rơi xuống bậc định dạng.
//
// LUẬT LẤY TỪ CHÍNH GIAO THỨC, không phải danh sách chặn theo tên: .delta là
// kênh tăng dần, mọi khung response.* khác là bản tổng hợp. Phản hồi KHÔNG
// luồng không mang trường type dạng response.*, nên nó không rơi vào đây - đo
// được 416 khung không có type đọc ra 13.981 trên 14.010 ký tự thật.
//
// CÁI GIÁ ĐÃ BIẾT: nhà cung cấp nào chỉ gửi khung tổng hợp mà không gửi .delta
// thì mất trắng chiều ra. Không có nhà cung cấp nào như vậy trong log: mọi loại
// nội dung đo được đều có .delta với TỔNG BẰNG ĐÚNG khung tổng hợp của nó. Nếu
// xuất hiện thì kiểm chéo chiều ra bắt được, vì lượt ấy sẽ có 0 ký tự trong khi
// khai token ra.
func khungTongHop(kieu string) bool {
	return strings.HasPrefix(kieu, "response.") && !strings.HasSuffix(kieu, ".delta")
}

type openAIContent struct {
	Content          string `json:"content"`
	ReasoningContent string `json:"reasoning_content"`
	Reasoning        string `json:"reasoning"`
	ToolCalls        []struct {
		Function *struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	} `json:"tool_calls"`
}

func (c *openAIContent) chars() int64 {
	if c == nil {
		return 0
	}
	total := runes(c.Content) + runes(c.ReasoningContent) + runes(c.Reasoning)
	for i := range c.ToolCalls {
		if fn := c.ToolCalls[i].Function; fn != nil {
			total += runes(fn.Name) + runes(fn.Arguments)
		}
	}
	return total
}

// argChars đếm chữ trong đối số của một lệnh gọi hàm. Responses gửi đối số là một
// chuỗi; Gemini gửi một object, và thân không luồng của nó in đẹp nên khoảng trắng
// dàn trang phải bỏ. Đọc bằng RawMessage để kiểu lạ không làm mất cả khung.
func argChars(raw json.RawMessage) int64 {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return runes(s)
	}
	var b bytes.Buffer
	if json.Compact(&b, raw) != nil {
		return 0
	}
	return int64(utf8.RuneCount(b.Bytes()))
}

func runes(s string) int64 { return int64(utf8.RuneCountInString(s)) }
