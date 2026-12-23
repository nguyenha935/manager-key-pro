package tokens

import (
	"strings"
	"testing"
)

// PHÉP ĐẾM CHỮ PHẢI ĐỌC ĐƯỢC KHUÔN CỦA RESPONSES API.
//
// Mọi khung trong bộ kiểm này chép đúng hình dạng đã đo trên log gốc của
// endpoint v1-responses ngày 2026-09-21. Hậu quả của việc không đọc được: 104
// trong 402 lượt của định dạng ấy có số ký tự bằng 0 trong khi nhà cung cấp
// khai 15.183 token ra, và tỷ lệ ký tự trên token ra học được thành 0,29 — dưới
// sàn vật lý, vì một token không thể ngắn hơn một ký tự.

// TestDemChuDeltaLaChuoi là chốt đắt nhất: Responses API gửi delta là một
// CHUỖI, Anthropic gửi delta là một OBJECT.
//
// Khai một kiểu rồi trả 0 khi unmarshal lỗi nghĩa là mất TOÀN BỘ chữ của khung.
// Đo được 290 khung delta dạng chuỗi trong MỘT tệp log.
func TestDemChuDeltaLaChuoi(t *testing.T) {
	khung := `data: {"type":"response.custom_tool_call_input.delta","delta":"mot hai ba bon"}`

	if got := ContentChars(khung); got != 14 {
		t.Errorf("đếm %d ký tự, muốn 14: delta dạng chuỗi bị bỏ mất cả khung", got)
	}
}

// TestDemChuDeltaLaObjectVanDung là vế ĐỐI CHỨNG. Thiếu nó thì một bản vá chỉ
// đọc chuỗi sẽ làm hỏng toàn bộ đường Anthropic, tức đổi một lỗ thành một lỗ
// lớn hơn.
func TestDemChuDeltaLaObjectVanDung(t *testing.T) {
	khung := `data: {"type":"content_block_delta","delta":{"text":"mot hai ba"}}`

	if got := ContentChars(khung); got != 10 {
		t.Errorf("đếm %d ký tự, muốn 10: khung Anthropic bị bản vá làm hỏng", got)
	}
}

// TestDemChuMangOutput: khuôn KHÔNG luồng của Responses API.
//
// Chữ nằm ở output[].content[].text cho câu trả lời và output[].summary[].text
// cho phần suy luận. Bản trước khai một trường output_text ở cấp cao nhất, và
// nó không bao giờ khớp: output_text là GIÁ TRỊ của trường type.
func TestDemChuMangOutput(t *testing.T) {
	khung := `{"output":[` +
		`{"type":"message","content":[{"type":"output_text","text":"abcde"}]},` +
		`{"type":"reasoning","summary":[{"type":"summary_text","text":"fgh"}]}` +
		`]}`

	if got := ContentChars(khung); got != 8 {
		t.Errorf("đếm %d ký tự, muốn 8 (5 câu trả lời cộng 3 suy luận)", got)
	}
}

// TestDemLenhGoiHam: tên hàm và đối số là chữ model sinh ra. Chữ ký, khoảng trắng dàn
// trang và cách viết mã thoát của JSON thì không phải.
func TestDemLenhGoiHam(t *testing.T) {
	const đốiSố = int64(len(`{"q":"pho bo"}`))
	for tên, ca := range map[string]struct {
		khung string
		muốn  int64
	}{
		"Gemini": {`data: {"candidates":[{"content":{"parts":[{"functionCall":{"name":"tim_mon","args":{"q":"pho bo"}},"thoughtSignature":"QUJDREVGR0g="}]}}]}`,
			7 + đốiSố},
		"Gemini in đẹp": {"{\n  \"candidates\": [{\"content\": {\"parts\": [{\"functionCall\": {\n    \"name\": \"tim_mon\",\n    \"args\": {\n      \"q\": \"pho bo\"\n    }\n  }}]}}]\n}",
			7 + đốiSố},
		"Gemini chữ kèm hai lệnh gọi": {`{"candidates":[{"content":{"parts":[{"text":"abc"},{"functionCall":{"name":"a","args":{"q":"pho bo"}}},{"functionCall":{"name":"b"}}]}}]}`,
			3 + 1 + đốiSố + 1},
		// Cùng một chữ viết thẳng hay viết bằng mã thoát thì dài như nhau.
		"Gemini viết bằng mã thoát": {`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"tim_mon","args":{"q":"ph\u1edf b\u00f2"}}}]}}]}`,
			7 + đốiSố},
		"Gemini mã thoát HTML": {`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"a","args":{"q":"\u003cb\u003e \u0026"}}}]}}]}`,
			1 + int64(len(`{"q":"<b> &"}`))},
		// Responses không luồng chỉ có lệnh gọi hàm thì CHƯA đếm. Đếm nó là thu tiền những lượt
		// đang miễn phí, tức một quyết định về giá.
		"Responses không luồng": {`{"output":[{"type":"function_call","name":"tim_mon","arguments":"{}"}]}`, 0},
		// Khung tổng hợp của luồng nhắc lại đối số mà các khung .delta đã mang.
		"khung tổng hợp":     {`data: {"type":"response.output_item.done","item":{"type":"function_call","name":"tim_mon","arguments":"{}"}}`, 0},
		"response.completed": {`data: {"type":"response.completed","response":{"output":[{"type":"function_call","name":"tim_mon","arguments":"{}"}]}}`, 0},
	} {
		if got := ContentChars(ca.khung); got != ca.muốn {
			t.Errorf("%s: đếm %d ký tự, muốn %d", tên, got, ca.muốn)
		}
	}
}

// TestDemChuKhongDemHaiLan: khung Anthropic mang chữ ở hai tầng, và trường text
// cấp cao nhất chỉ được lấy khi không tầng nào khác có chữ.
func TestDemChuKhongDemHaiLan(t *testing.T) {
	khung := `{"content":[{"type":"text","text":"abcde"}],"text":"abcde"}`

	if got := ContentChars(khung); got != 5 {
		t.Errorf("đếm %d ký tự, muốn 5: cùng một câu bị đếm hai lần", got)
	}
}

// TestDemChuKhungLaKhongBiaRaChu: khuôn lỏng chỉ cứu chữ, không đoán ra chữ.
//
// BA KHUNG ĐẦU KHÔNG ĐO ĐƯỢC KHUÔN LỎNG, và bản đầu của bộ kiểm chỉ có chúng.
// Khuôn lỏng chỉ chạy khi khuôn CHẶT unmarshal lỗi, còn một object hợp lệ mà
// chỉ không khớp tên trường thì khuôn chặt đọc xong và trả 0 — nó không bao giờ
// rơi xuống khuôn lỏng. Đo bằng đột biến: bắt khuôn lỏng cộng độ dài thô, ba
// khung ấy vẫn xanh.
//
// Hai khung cuối mới chạm tới nó: chúng bắt khuôn chặt lỗi vì delta không phải
// object, mà vẫn không mang chữ nào.
func TestDemChuKhungLaKhongBiaRaChu(t *testing.T) {
	for _, khung := range []string{
		`{"type":"response.completed","sequence_number":42}`,
		`{"delta":{"khong_phai_chu":1}}`,
		`{"usage":{"input_tokens":100,"output_tokens":5}}`,
		`{"delta":123}`,
		`{"delta":[1,2,3],"text":456}`,
	} {
		if got := ContentChars(khung); got != 0 {
			t.Errorf("khung %q không có chữ nào mà đếm ra %d", khung, got)
		}
	}
}

// TestDemChuMotLuotResponsesDayDu đo trên một chuỗi khung như luồng thật gửi.
//
// BẢN ĐẦU CỦA PHÉP KIỂM NÀY KHOÁ ĐÚNG CÁI SAI: nó viết "mười khung delta cộng
// khung done" và đòi 110, tức đóng đinh phép đếm hai lần thành kỳ vọng. Khung
// .done KHÔNG mang chữ mới, nó nhắc lại đoạn mà .delta đã gửi, nên con số đúng
// là 100. Xem khungTongHop trong content.go để biết số đo của cả ba tầng nhắc
// lại.
func TestDemChuMotLuotResponsesDayDu(t *testing.T) {
	var b strings.Builder
	b.WriteString("event: response.created@")
	b.WriteString(`data: {"type":"response.created","response":{"id":"x"}}` + "@")
	for i := 0; i < 10; i++ {
		b.WriteString(`data: {"type":"response.output_text.delta","delta":"0123456789"}` + "@")
	}
	b.WriteString(`data: {"type":"response.output_text.done","text":"0123456789"}` + "@")
	b.WriteString(`data: {"type":"response.content_part.done","part":{"text":"0123456789"}}` + "@")

	// Mười khung delta mười ký tự. Hai khung tổng hợp phía sau không cộng gì.
	if got := ContentChars(strings.ReplaceAll(b.String(), "@", "\n")); got != 100 {
		t.Errorf("đếm %d ký tự, muốn 100", got)
	}
}
