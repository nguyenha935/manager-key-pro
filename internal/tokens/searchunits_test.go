package tokens

import (
	"strings"
	"testing"
)

func TestMeasureImageRaw(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R', 0, 0, 0, 100, 0, 0, 0, 100, 8, 2, 0, 0, 0}
	tok, ok := MeasureImageRaw(png)
	if !ok || tok <= 0 {
		t.Fatalf("MeasureImageRaw(PNG 100x100) = (%d, %v), muốn (>0, true)", tok, ok)
	}
	if tok2, ok2 := MeasureImageRaw([]byte("không phải ảnh")); ok2 || tok2 != 0 {
		t.Fatalf("MeasureImageRaw(text) = (%d, %v), muốn (0, false)", tok2, ok2)
	}
}

func TestMultipartFilesKhongPhanBietHoaThuong(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R', 0, 0, 0, 100, 0, 0, 0, 100, 8, 2, 0, 0, 0}
	var b strings.Builder
	b.WriteString("--bnd123\r\n")
	b.WriteString("content-type: image/png\r\n")
	b.WriteString("content-disposition: form-data; name=\"asset0\"\r\n\r\n")
	b.Write(png)
	b.WriteString("\r\n--bnd123--\r\n")
	sz := MeasureBody([]byte(b.String()))
	if sz.Images != 1 || sz.ImageTokens <= 0 || sz.AttachmentChars != int64(len(png)) {
		t.Fatalf("MeasureBody multipart không filename: %+v", sz)
	}
}

func TestReconcileBaoToanSearchUnits(t *testing.T) {
	res := Reconcile(ReconcileInput{
		Usage:        Usage{SearchUnits: 3},
		RequestChars: 200,
		RequestBytes: 200,
		Delivered:    true,
	})
	if res.Shape.SearchUnits != 3 {
		t.Fatalf("SearchUnits = %d, muốn 3", res.Shape.SearchUnits)
	}
	if !strings.Contains(res.Note, "nhà cung cấp khai 3 search_units, không khai token") {
		t.Fatalf("Note = %q, muốn nhắc rõ 3 search_units", res.Note)
	}
	if res.Shape.UncachedInput <= 0 {
		t.Fatalf("cần ước lượng token vào cho gói token khi hãng không khai token: %+v", res.Shape)
	}
}
