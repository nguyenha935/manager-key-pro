package tokens

import "testing"

// Hình dạng thật của một đoạn chữ trên Responses API: nó đi qua ĐÚNG BA khung.
// Rút từ log gốc, chữ thay bằng chuỗi ngắn để đếm bằng mắt được.
const luongResponses = `event: response.output_text.delta
data: {"type":"response.output_text.delta","sequence_number":7,"delta":"Xin chao"}

event: response.output_text.done
data: {"type":"response.output_text.done","sequence_number":8,"text":"Xin chao"}

event: response.content_part.done
data: {"type":"response.content_part.done","sequence_number":9,"part":{"type":"output_text","text":"Xin chao"}}

event: response.completed
data: {"type":"response.completed","sequence_number":10,"response":{"output":[{"type":"message","content":[{"type":"output_text","text":"Xin chao"}]}]}}
`

func TestResponsesDemMotLan(t *testing.T) {
	// "Xin chao" = 8 ký tự, và chỉ khung .delta được tính.
	if got := ContentChars(luongResponses); got != 8 {
		t.Fatalf("đếm ra %d ký tự, mong 8; lớn hơn nghĩa là khung tổng hợp bị đếm lại", got)
	}
}

// Tóm lược suy luận cũng đi qua ba khung, và chỉ .delta được tính.
const luongSuyLuan = `data: {"type":"response.reasoning_summary_text.delta","delta":"Nghi mot chut"}

data: {"type":"response.reasoning_summary_text.done","text":"Nghi mot chut"}

data: {"type":"response.reasoning_summary_part.done","part":{"type":"summary_text","text":"Nghi mot chut"}}
`

func TestResponsesSuyLuanDemMotLan(t *testing.T) {
	if got := ContentChars(luongSuyLuan); got != 13 {
		t.Fatalf("đếm ra %d ký tự, mong 13; lớn hơn nghĩa là khung tổng hợp bị đếm lại", got)
	}
}

// Phản hồi KHÔNG luồng của Responses API không mang type dạng response.*, nên
// luật bỏ khung tổng hợp không được chạm tới nó.
const responsesKhongLuong = `{"id":"resp_02ae","object":"response","status":"completed",` +
	`"model":"gpt-6-astra","output":[{"type":"message","content":[` +
	`{"type":"output_text","text":"Mot hai ba"}]}],` +
	`"usage":{"input_tokens":900,"output_tokens":300}}`

func TestResponsesKhongLuongVanDem(t *testing.T) {
	if got := ContentChars(responsesKhongLuong); got != 10 {
		t.Fatalf("đếm ra %d ký tự, mong 10; bằng 0 nghĩa là luật bỏ khung tổng hợp đã ăn cả phản hồi không luồng", got)
	}
}
