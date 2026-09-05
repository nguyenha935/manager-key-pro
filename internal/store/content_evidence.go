package store

import "strings"

// BẰNG CHỨNG "THÂN PHẢN HỒI ĐÃ CÓ NỘI DUNG" — MỘT ĐỊNH NGHĨA DUY NHẤT.
//
// Vì sao phải gom về đây: cùng một luật trước đây có HAI bản — một bản Go
// (logging.ResponseHasRealContent) và một khối LIKE viết tay trong
// RelabelCandidates. Chú thích của chính hai chỗ đó đã ghi lại hậu quả của việc
// hai bản lệch nhau: thiếu '"content":""' ở bản SQL làm 6 hàng được SQL gán "có
// nội dung" trong khi hàm Go gán "im lặng", nên nhãn nhảy tuỳ theo đường nào
// chạy sau. Một luật ở hai chỗ thì sớm muộn cũng lệch; giờ chỉ còn một danh sách
// và cả hai đường đọc chính nó.
//
// Danh sách nằm ở store (không ở logging) vì store KHÔNG được import logging —
// chiều import là logging → store. Bản SQL được SINH RA từ đúng danh sách này,
// nên không thể có phiên bản thứ hai.

// contentFrameMarkers là các dấu hiệu NỘI DUNG THẬT trong thân phản hồi.
//
// Nhận diện theo FRAME, không theo chuỗi con — hai bản trước sai vì đoán:
//
//  1. Chỉ kiểm `"content":` — nhưng message_start của Claude LUÔN mang
//     `"content":[]` (mảng rỗng, nội dung thật đến sau), nên một stream vừa mở
//     rồi upstream im lặng cũng bị coi là đã trả nội dung. Hậu quả: 30 hàng mang
//     nhãn usage_missing trong khi nhãn đúng là upstream_no_reply.
//
//  2. Thay bằng `"text":"` kèm điều kiện KHÔNG chứa `"text":""` — sai nặng hơn:
//     thân có NHIỀU frame, chỉ cần một frame kết thúc mang `"text":""` là cả thân
//     bị phủ định, và phản hồi tool_use không có `"text":` nào cả (nội dung nằm
//     trong partial_json). Hậu quả đo được ngay sau deploy: hàng 39806/39797/39776
//     có attempt succeeded, in 284k-294k, out 168-279, mà log vẫn nói "upstream
//     không trả lời".
//
// Ba dấu hiệu đầu là frame của Claude; phần sau là stream kiểu OpenAI, nơi nội
// dung nằm trong delta chứ không có frame content_block_* nào (đo được 287 hàng
// dạng này thật sự có token ra hoặc usage record). reasoning_content có mặt vì
// model suy luận đưa chữ về qua khoá đó; tool_calls vì phản hồi gọi công cụ
// không có chữ nào.
var contentFrameMarkers = []string{
	"content_block_start", // mở một khối nội dung (text hoặc tool_use)
	"content_block_delta", // nội dung đang chảy về
	"message_stop",        // upstream đã kết thúc lượt gọi tử tế
	`"delta":{"content"`, `"delta": {"content"`,
	`"reasoning_content":"`, `"tool_calls"`,
	`"finish_reason":"stop"`, `"finish_reason":"tool_calls"`,
	`"finish_reason":"length"`,
}

// emptyContentForms là bốn dạng `content` RỖNG phải bị gỡ trước khi hỏi thân có
// `"content":` hay không. Thiếu một dạng nào ở đây là gán "có nội dung" cho một
// stream chỉ vừa mở rồi im lặng.
var emptyContentForms = []string{
	`"content":[]`, `"content": []`, `"content":""`, `"content": ""`,
}

// HasContentEvidence là BẢN GỐC của luật, chạy trong Go. Thiếu thân thì trả false
// chứ không đoán.
func HasContentEvidence(body string) bool {
	if body == "" {
		return false
	}
	// Remove empty content forms before checking frame markers. Otherwise the
	// generic OpenAI marker `delta.content` matches a placeholder frame such as
	// `{"delta":{"content":""}}` and falsely proves that upstream served output.
	normalized := body
	for _, empty := range emptyContentForms {
		normalized = strings.ReplaceAll(normalized, empty, "")
	}
	for _, marker := range contentFrameMarkers {
		if strings.Contains(normalized, marker) {
			return true
		}
	}
	// Phản hồi KHÔNG phải stream (JSON một cục): lúc đó "content" có giá trị thật
	// chứ không phải mảng rỗng của message_start.
	return strings.Contains(normalized, `"content":`)
}

// contentEvidenceSQL sinh biểu thức SQL tương đương HasContentEvidence cho một
// cột thân phản hồi, để câu đọc bằng chứng theo lô không phải tải 64KB × 200 hàng
// về Go chỉ để trả lời một câu hỏi boolean.
//
// SINH RA từ contentFrameMarkers/emptyContentForms, không viết tay: đó chính là
// vế khiến hai đường không thể lệch nhau nữa.
//
// col do CHÍNH mã nguồn cấp (tên cột), không bao giờ đến từ người dùng. Các mẫu
// LIKE được nối bằng dấu nháy đôi trong JSON nên không có nháy đơn nào cần thoát;
// escapeSQLLiteral vẫn chặn phòng khi danh sách được thêm mẫu có nháy đơn.
func contentEvidenceSQL(col string) string {
	normalized := "COALESCE(" + col + ",'')"
	for _, empty := range emptyContentForms {
		normalized = "REPLACE(" + normalized + ", '" + escapeSQLLiteral(empty) + "', '')"
	}
	var b strings.Builder
	b.WriteString("CASE WHEN ")
	for i, marker := range contentFrameMarkers {
		if i > 0 {
			b.WriteString("\n     OR ")
		}
		b.WriteString(normalized)
		b.WriteString(" LIKE '%")
		b.WriteString(escapeSQLLiteral(marker))
		b.WriteString("%'")
	}
	// Bốn dạng rỗng bị gỡ hết trước khi hỏi `"content":`, giống hệt bản Go.
	b.WriteString("\n     OR ")
	b.WriteString(normalized)
	b.WriteString(" LIKE '%\"content\":%'")
	b.WriteString("\n   THEN 1 ELSE 0 END")
	return b.String()
}

// escapeSQLLiteral nhân đôi dấu nháy đơn — phép thoát duy nhất SQLite cần trong
// một chuỗi hằng.
func escapeSQLLiteral(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}
