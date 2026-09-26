package tokens

import (
	"strings"
	"testing"
)

// TestUocLuongChieuVaoCongTokenAnh: số ký tự của thân đã trừ phần ảnh, nên
// phép ước lượng chiều vào phải cộng lại token ảnh, và nói rõ nó gồm bao nhiêu.
func TestUocLuongChieuVaoCongTokenAnh(t *testing.T) {
	r := Reconcile(ReconcileInput{
		ServedChars: 400, RequestChars: 4000, RequestBytes: 4000, ImageTokens: 640,
		SourceFormat: "claude", Ratio: Ratios{Input: 4, Output: 4},
	})
	if r.Source != SourceEstimated {
		t.Fatalf("nguồn = %q, muốn ước lượng", r.Source)
	}
	if r.Shape.UncachedInput != 1000+640 {
		t.Fatalf("vào = %d, muốn 1640 là 4.000 ký tự chia 4 cộng 640 token ảnh", r.Shape.UncachedInput)
	}
	if !strings.Contains(r.Note, "640 token ảnh") {
		t.Fatalf("ghi chú không nói phần token ảnh: %q", r.Note)
	}
}
