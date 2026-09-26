package tokens

import (
	"strings"
	"testing"
)

// TestTongVaoBangKhongThiUocLuong: lời khai chỉ có token ra, thân request có
// chữ. Tổng chiều vào bằng 0 là thiếu lời khai, không phải một lời khai, nên
// chiều vào phải được ước lượng từ thân.
func TestTongVaoBangKhongThiUocLuong(t *testing.T) {
	var u Usage
	u.Merge(`{"usage":{"completion_tokens":800}}`)
	tỷLệ := Ratios{Input: 4, Output: 4}

	r := Reconcile(ReconcileInput{
		Usage: u, RequestChars: 40000, RequestBytes: 40000, ServedChars: 3000,
		SourceFormat: "openai", Ratio: tỷLệ,
	})
	if r.Shape.UncachedInput != 10000 {
		t.Fatalf("vào tươi = %d, muốn 10000 là 40.000 ký tự chia 4", r.Shape.UncachedInput)
	}
	if r.Shape.Output != 800 {
		t.Fatalf("ra = %d, muốn 800: lời khai chiều ra giữ nguyên", r.Shape.Output)
	}
	if r.Source != SourceEstimated || !strings.Contains(r.Note, NoteInputVang) {
		t.Fatalf("nguồn %q, ghi chú %q: phải là ước lượng và ghi rõ vì sao", r.Source, r.Note)
	}

	// Không có thước thì không bịa: thân rỗng thì giữ nguyên lời khai.
	r = Reconcile(ReconcileInput{Usage: u, ServedChars: 3000, SourceFormat: "openai", Ratio: tỷLệ})
	if r.Shape.UncachedInput != 0 || r.Source != SourceUpstream {
		t.Fatalf("thân rỗng mà vẫn ước lượng: vào %d, nguồn %q", r.Shape.UncachedInput, r.Source)
	}
}

// TestDocToanDemKhongPhaiThieuLoiKhai: mọi token vào đều đọc từ đệm thì phần
// tươi bằng 0 nhưng TỔNG chiều vào không bằng 0. Vá thiếu lời khai không được
// bắn ở đây, nếu không nó thay một lời khai đúng bằng số ước lượng.
func TestDocToanDemKhongPhaiThieuLoiKhai(t *testing.T) {
	var u Usage
	u.Merge(`{"usage":{"input_tokens":0,"cache_read_input_tokens":647360,"output_tokens":400}}`)

	r := Reconcile(ReconcileInput{
		Usage: u, RequestChars: 2500000, RequestBytes: 2500000, ServedChars: 1200,
		SourceFormat: "claude", Ratio: Ratios{Input: 4, Output: 4},
	})
	if r.Shape.CacheRead != 647360 || r.Shape.UncachedInput != 0 {
		t.Fatalf("vào tươi %d, đệm đọc %d; muốn 0 và 647360", r.Shape.UncachedInput, r.Shape.CacheRead)
	}
	if strings.Contains(r.Note, NoteInputVang) {
		t.Fatalf("vá thiếu lời khai bắn trên lượt đọc toàn đệm: %q", r.Note)
	}
}
