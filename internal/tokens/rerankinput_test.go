package tokens

import "testing"

func TestMeasureRerankInputCrossEncoder(t *testing.T) {
	body := []byte(`{"model":"rerank-v3.5","query":"mèo đen","documents":["mèo ngủ","chó chạy",{"text":"cá bơi"}]}`)
	sz, ok := MeasureRerankInput(body)
	if !ok {
		t.Fatalf("MeasureRerankInput trả false")
	}
	// query = "mèo đen" (7 rune), 3 docs: 7 + 8 + 6 = 21 rune; cross-encoder = 3*7 + 21 = 42 rune.
	if sz.Chars != 42 {
		t.Fatalf("Chars = %d, muốn 42", sz.Chars)
	}
	wantBytes := int64(len("mèo đen") + len("mèo ngủ") + len("chó chạy") + len("cá bơi"))
	if sz.Bytes != wantBytes {
		t.Fatalf("Bytes = %d, muốn %d", sz.Bytes, wantBytes)
	}

	// Khuôn TEI (texts)
	tei := []byte(`{"query":"hi","texts":["a","bb"]}`)
	sz2, ok2 := MeasureRerankInput(tei)
	if !ok2 || sz2.Chars != 2*2+3 || sz2.Bytes != 5 {
		t.Fatalf("TEI = (%+v, %v), muốn Chars=7 Bytes=5", sz2, ok2)
	}

	// Mảng rỗng hoặc JSON hỏng phải trả false.
	if _, ok := MeasureRerankInput([]byte(`{"query":"hi","documents":[]}`)); ok {
		t.Fatalf("documents rỗng phải trả false")
	}
	if _, ok := MeasureRerankInput([]byte(`{not-json`)); ok {
		t.Fatalf("JSON hỏng phải trả false")
	}
}
