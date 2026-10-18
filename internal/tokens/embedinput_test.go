package tokens

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"
)

func TestDoChuEmbeddingBoKhungJSON(t *testing.T) {
	cases := []struct {
		ten         string
		body        string
		chars, byts int64
	}{
		// Đúng khuôn lượt c6e12c16: khung chiếm gần hết thân.
		{"một câu", `{"model":"Gemini Embedding 2","input":"xin chào"}`, 8, 9},
		{"nhiều câu", `{"model":"m","input":["xin chào","ạ"]}`, 9, 12},
		{"mảng token", `{"model":"m","input":[101,2023,102]}`, 14, 14},
		// Không đọc được input thì đo cả thân, không trả về 0.
		{"thân hỏng", `{"model":"m","input":`, 21, 21},
		{"thiếu input", `{"model":"m"}`, 13, 13},
	}
	for _, c := range cases {
		got := MeasureEmbeddingInput([]byte(c.body))
		if got.Chars != c.chars || got.Bytes != c.byts {
			t.Errorf("%s: %d ký tự %d byte, muốn %d và %d", c.ten, got.Chars, got.Bytes, c.chars, c.byts)
		}
	}
}

// anhPNG16 là một ảnh PNG 16×16 dạng base64, đủ dài để là tệp ở mọi vị trí.
func anhPNG16(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 37)
	}
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	s := base64.StdEncoding.EncodeToString(buf.Bytes())
	if len(s) < minBase64Run {
		t.Fatalf("ảnh mẫu chỉ %d ký tự base64, cần ít nhất %d", len(s), minBase64Run)
	}
	return s
}

// TestDoChuEmbeddingKhuonChung: chữ là chữ ở mọi khuôn mới, tệp là đính kèm,
// và khung của phần (type, đường dẫn, định dạng) không được tính là chữ.
func TestDoChuEmbeddingKhuonChung(t *testing.T) {
	anh := anhPNG16(t)
	cases := []struct {
		ten           string
		input         string
		chars, byts   int64
		dinhKem, anhs int64
	}{
		{"phần chữ kèm ảnh data URI", `[[{"type":"text","text":"mèo"},{"type":"image_url","image_url":{"url":"data:image/png;base64,` + anh + `"}}]]`,
			3, 4, int64(len("data:image/png;base64,") + len(anh)), 1},
		{"ảnh bằng đường dẫn không phải chữ", `[[{"type":"image_url","image_url":"https://x.test/mot-duong-dan-rat-dai.png"},{"type":"text","text":"ab"}]]`,
			2, 2, 0, 0},
		{"khuôn Jina, base64 trần ở khoá image", `[{"text":"ab"},{"image":"` + anh + `"}]`,
			2, 2, int64(len(anh)), 1},
		{"tài liệu chia đoạn", `[["xin","chào"],["ạ"]]`, 8, 11, 0, 0},
		{"âm thanh base64 trần không có chữ ký ảnh", `[[{"type":"input_audio","input_audio":{"data":"` + strings.Repeat("A", 300) + `","format":"mp3"}}]]`,
			0, 0, 300, 0},
		// Ở chỗ của chữ, chuỗi dài toàn ký tự base64 vẫn là chữ.
		{"chữ trông như base64", `["` + strings.Repeat("a", 400) + `"]`, 400, 400, 0, 0},
	}
	for _, c := range cases {
		got := MeasureEmbeddingInput([]byte(`{"model":"m","input":` + c.input + `}`))
		if got.Chars != c.chars || got.Bytes != c.byts || got.AttachmentChars != c.dinhKem || got.Images != c.anhs {
			t.Errorf("%s: chữ %d ký tự %d byte, đính kèm %d, ảnh %d; muốn %d, %d, %d, %d",
				c.ten, got.Chars, got.Bytes, got.AttachmentChars, got.Images, c.chars, c.byts, c.dinhKem, c.anhs)
		}
		if c.anhs > 0 && got.ImageTokens <= 0 {
			t.Errorf("%s: có ảnh mà không cộng token ảnh", c.ten)
		}
	}
}
