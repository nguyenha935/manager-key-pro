package tokens

import "testing"

// KHUNG USAGE CUỐI LUỒNG LUÔN ĐỦ, VÀ PHẢI ĐỌC ĐƯỢC HẾT.
//
// Mọi khung dưới đây chép ĐÚNG từ log gốc ngày 2026-09-21, không dựng từ suy
// đoán về tên trường. Mỗi nhà cung cấp đặt một tên khác cho cùng một thứ, nên
// khai thiếu một tên là bỏ mất cả một khoản của cả một họ.

// TestDocKhungMessageDelta dùng đúng khung message_delta của endpoint
// v1-messages.
//
// Trường thinking_tokens gần như có ở MỌI lượt: đo được 59 trong 60 tệp log gần
// nhất. Bộ đọc chỉ khai reasoning_tokens, nên phần suy luận của cả họ này bị bỏ
// mất.
func TestDocKhungMessageDelta(t *testing.T) {
	// KHÔNG có tiền tố data: ở đây, và đó là có chủ ý: Merge nhận MỘT payload
	// đã bóc vỏ, còn việc bóc do tokens.Payloads làm ở chỗ gọi. Bản đầu của bộ
	// kiểm này truyền cả vỏ vào và mọi con số ra 0, tức nó đo sai chỗ.
	khung := `{"type":"message_delta","delta":{"stop_reason":"end_turn",` +
		`"stop_sequence":null},"usage":{"input_tokens":2535,"output_tokens":187,` +
		`"cache_read_input_tokens":88576,"output_tokens_details":{"thinking_tokens":79}}}`

	var u Usage
	u.Merge(khung)

	if u.Input != 2535 {
		t.Errorf("token vào %d, muốn 2535", u.Input)
	}
	if u.Output != 187 {
		t.Errorf("token ra %d, muốn 187", u.Output)
	}
	if u.CacheRead != 88576 {
		t.Errorf("đệm đọc %d, muốn 88576", u.CacheRead)
	}
	if u.Reasoning != 79 {
		t.Errorf("token suy luận %d, muốn 79: thinking_tokens bị bỏ mất", u.Reasoning)
	}
}

// TestDocKhungResponsesUsage dùng đúng khung usage cuối của endpoint
// v1-responses, đọc trên log gốc.
//
// Cùng một tầng output_tokens_details mà họ này gọi là reasoning_tokens, còn họ
// trên gọi là thinking_tokens. Và input_tokens_details mang CẢ cache_write_tokens
// bên cạnh cached_tokens; thiếu nó là bỏ mất phần đệm GHI, thứ đắt hơn giá vào
// thường.
func TestDocKhungResponsesUsage(t *testing.T) {
	khung := `{"usage":{"input_tokens":19028,` +
		`"input_tokens_details":{"cached_tokens":10752,"cache_write_tokens":256},` +
		`"output_tokens":338,"output_tokens_details":{"reasoning_tokens":183},` +
		`"total_tokens":19366}}`

	var u Usage
	u.Merge(khung)

	if u.Input != 19028 || u.Output != 338 || u.Total != 19366 {
		t.Errorf("vào %d ra %d tổng %d; muốn 19028 / 338 / 19366", u.Input, u.Output, u.Total)
	}
	if u.CacheRead != 10752 {
		t.Errorf("đệm đọc %d, muốn 10752", u.CacheRead)
	}
	if u.CacheWrite != 256 {
		t.Errorf("đệm ghi %d, muốn 256: cache_write_tokens bị bỏ mất", u.CacheWrite)
	}
	if u.Reasoning != 183 {
		t.Errorf("token suy luận %d, muốn 183", u.Reasoning)
	}
}

// TestKhungResponsesQuaDuocTrongTai nối hai việc của hôm nay lại.
//
// Khung trên khai đệm NẰM TRONG token vào: 19028 cộng 338 đúng bằng tổng 19366.
// Một credential mang nhãn nhà cung cấp kiểu Anthropic sẽ bị gán quy ước độc
// lập, và quy ước ấy đòi 19028 cộng 11008 cộng 338, tức lệch đúng bằng phần đệm.
// Trọng tài phải nhận ra và đổi, nếu không lượt này mất sạch phân loại.
func TestKhungResponsesQuaDuocTrongTai(t *testing.T) {
	raw := Raw{Input: 19028, Output: 338, Reasoning: 183,
		CacheRead: 10752, CacheWrite: 256, Total: 19366}

	conv, doi := ArbitrateByTotal(raw, ConventionIndependent)
	if !doi || conv != ConventionSubset {
		t.Fatalf("trọng tài không phân xử: đổi=%v quy ước=%q", doi, conv)
	}
	shape := Classify(raw, conv)
	if shape.Quality != QualityComplete || shape.Unclassified != 0 {
		t.Fatalf("chất lượng %q, còn %d token không phân loại", shape.Quality, shape.Unclassified)
	}
	// Vào tươi là 19028 trừ phần đệm 11008, ra là 338 trừ phần suy luận 183.
	if shape.UncachedInput != 8020 || shape.Output != 155 || shape.Reasoning != 183 {
		t.Errorf("khoản sai: vào %d, ra %d, suy luận %d; muốn 8020 / 155 / 183",
			shape.UncachedInput, shape.Output, shape.Reasoning)
	}
}
