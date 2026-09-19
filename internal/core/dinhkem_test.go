package core

import (
	"strings"
	"testing"
)

// TestSoKyTuThanTruTepDinhKem đi TRỌN đường: payload có ảnh dán base64 vào
// cổng vào thật, rồi đọc lại cột request_chars trong cơ sở dữ liệu.
//
// tokens.MeasureBody đã có phép kiểm riêng, nhưng nó không nói được rằng cổng
// vào dùng hàm ấy. Bản trước ghi utf8.RuneCount của CẢ thân, và đo trên log
// gốc của máy chủ thì chính con số đó làm một cuộc trò chuyện mang ảnh PNG
// 436.372 ký tự bị ước lượng lệch +256%.
func TestSoKyTuThanTruTepDinhKem(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000_000_000)

	ảnh := strings.Repeat("iVBORw0KGgoAAAANSUhEUg", 5000) // 110.000 ký tự
	thân := `{"model":"` + testModel + `","messages":[{"role":"user","content":[` +
		`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` +
		ảnh + `"}},{"type":"text","text":"` + strings.Repeat("xin chào ", 100) + `"}]}]}`
	h.admit("r_co_anh", false, thân)

	var chars, byteĐọc int64
	if err := h.db.SQL().QueryRow(
		`SELECT request_chars, request_bytes FROM requests WHERE request_id = ?`,
		"r_co_anh").Scan(&chars, &byteĐọc); err != nil {
		t.Fatalf("đọc hàng request: %v", err)
	}

	muốnChars := int64(len([]rune(thân)) - len(ảnh))
	if chars != muốnChars {
		t.Errorf("request_chars = %d, muốn %d: cổng vào vẫn đếm cả tệp đính kèm",
			chars, muốnChars)
	}
	if muốnByte := int64(len(thân) - len(ảnh)); byteĐọc != muốnByte {
		t.Errorf("request_bytes = %d, muốn %d", byteĐọc, muốnByte)
	}
	// Và số cũ phải khác hẳn số mới, nếu không phép kiểm chẳng canh gì.
	if cũ := int64(len([]rune(thân))); cũ-chars < 100_000 {
		t.Errorf("thân thử chỉ chênh %d ký tự, chưa dựng lại được ca thật", cũ-chars)
	}

	// Và thân CHỈ CÓ CHỮ thì không được trừ một ký tự nào.
	thânChữ := `{"model":"` + testModel + `","messages":[{"role":"user",` +
		`"content":"` + strings.Repeat("một hai ba bốn ", 300) + `"}]}`
	h.admit("r_chi_chu", false, thânChữ)
	if err := h.db.SQL().QueryRow(
		`SELECT request_chars FROM requests WHERE request_id = ?`,
		"r_chi_chu").Scan(&chars); err != nil {
		t.Fatalf("đọc hàng request chữ: %v", err)
	}
	if chars != int64(len([]rune(thânChữ))) {
		t.Errorf("thân chỉ có chữ: request_chars = %d, muốn %d - trừ oan %d ký tự",
			chars, len([]rune(thânChữ)), int64(len([]rune(thânChữ)))-chars)
	}
}
