package core

import (
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// TestLuotNgatThieuTokenVaoVanThuChieuVao: một lượt KHÁC, trên credential
// khác, đã trả chữ rồi hỏng, và bản ghi của máy chủ chỉ khai token ra. Dòng
// chốt interrupted phải đi qua cùng pipeline với đường phản hồi: chiều vào ước
// lượng từ thân request, và dòng ấy ghi rõ là ước lượng.
//
// Bản gọi thẳng Classify chốt dòng này với 0 token vào và nguồn upstream.
func TestLuotNgatThieuTokenVaoVanThuChieuVao(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)

	// Văn bản có dấu cách: một dải chữ liền không cách trông như tệp base64
	// và tokens.MeasureBody cố ý loại nó khỏi số ký tự.
	body := `{"messages":[{"role":"user","content":"` + strings.Repeat("xin chào thế giới ", 450) + `"}]}`
	h.admit("r20", true, body)
	h.picked("r20", "claude:oauth:B")
	h.chunk("r20", 0, frameStart(100, 0))
	h.chunk("r20", 1, frameDelta(20))
	h.chunk("r20", 2, frameStop)

	h.usage("claude:oauth:A", true, 0, 60, "")

	var uncached, output int64
	var source, note string
	if err := h.db.SQL().QueryRow(`
		SELECT uncached_input, output, token_source, token_note
		  FROM settlements WHERE request_id = 'r20' AND kind = ?`, money.KindInterrupted).
		Scan(&uncached, &output, &source, &note); err != nil {
		t.Fatalf("đọc dòng chốt của lượt bị ngắt: %v", err)
	}
	if uncached < 500 {
		t.Fatalf("vào tươi = %d: thân khoảng 8.000 ký tự mà chiều vào gần như không", uncached)
	}
	if output != 60 {
		t.Fatalf("ra = %d, muốn 60", output)
	}
	if source != string(tokens.SourceEstimated) || !strings.Contains(note, tokens.NoteInputVang) {
		t.Fatalf("nguồn %q, ghi chú %q: phải là ước lượng và ghi rõ vì sao", source, note)
	}
}
