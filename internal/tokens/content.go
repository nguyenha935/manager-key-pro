package tokens

import (
	"encoding/json"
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
		Content []struct {
			Text  string          `json:"text"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
		// Gemini.
		Candidates []struct {
			Content *struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		// OpenAI: dạng luồng ở delta, dạng không luồng ở message.
		Choices []struct {
			Delta   *openAIContent `json:"delta"`
			Message *openAIContent `json:"message"`
		} `json:"choices"`
		// OpenAI Responses: phần chữ đi theo từng sự kiện delta.
		OutputText string `json:"output_text"`
		Part       *struct {
			Text string `json:"text"`
		} `json:"part"`
	}
	if json.Unmarshal([]byte(payload), &f) != nil {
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
		total += runes(f.Content[i].Text) + runes(f.Content[i].Name) +
			runes(string(f.Content[i].Input))
	}
	for i := range f.Candidates {
		if c := f.Candidates[i].Content; c != nil {
			for j := range c.Parts {
				total += runes(c.Parts[j].Text)
			}
		}
	}
	for i := range f.Choices {
		total += f.Choices[i].Delta.chars()
		total += f.Choices[i].Message.chars()
	}
	total += runes(f.OutputText)
	if f.Part != nil {
		total += runes(f.Part.Text)
	}
	return total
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

func runes(s string) int64 { return int64(utf8.RuneCountInString(s)) }
