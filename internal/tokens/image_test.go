package tokens

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

// thânCóẢnh nhúng một tệp ảnh base64 vào đúng hình dạng khối ảnh của Anthropic.
func thânCóẢnh(tệp []byte) []byte {
	return []byte(`{"messages":[{"role":"user","content":[{"type":"text","text":"xem ảnh này"},` +
		`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` +
		base64.StdEncoding.EncodeToString(tệp) + `"}}]}]}`)
}

func mãHoá(t *testing.T, w, h int, enc func(*bytes.Buffer, image.Image) error) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := enc(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestDocKichThuocAnhTrongThan: kích thước đọc thẳng trong khối base64 phải
// đúng từng điểm ảnh, và token ước lượng theo đúng công thức đã khai.
func TestDocKichThuocAnhTrongThan(t *testing.T) {
	// Đầu WebP VP8X dựng tay: canvas 1024 x 768, ghi dưới dạng rộng-1, cao-1.
	webp := []byte("RIFF\x00\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x00\x00\x00\x00\xff\x03\x00\xff\x02\x00")
	webp = append(webp, make([]byte, 64)...)

	for _, c := range []struct {
		tên       string
		tệp       []byte
		rộng, cao int64
		token     int64
	}{
		{"png 800x600", mãHoá(t, 800, 600, func(b *bytes.Buffer, m image.Image) error { return png.Encode(b, m) }), 800, 600, 640},
		{"jpeg 2000x1000 bị thu về 1568", mãHoá(t, 2000, 1000, func(b *bytes.Buffer, m image.Image) error { return jpeg.Encode(b, m, nil) }), 2000, 1000, 1600},
		// Cạnh dài 3.000 thu về 1.568, chưa chạm trần: 1.568 x 156,8 / 750.
		{"png 3000x300 bị thu theo cạnh dài", mãHoá(t, 3000, 300, func(b *bytes.Buffer, m image.Image) error { return png.Encode(b, m) }), 3000, 300, 328},
		{"gif 300x200", mãHoá(t, 300, 200, func(b *bytes.Buffer, m image.Image) error { return gif.Encode(b, m, nil) }), 300, 200, 80},
		{"webp vp8x 1024x768", webp, 1024, 768, 1049},
	} {
		run := []byte(base64.StdEncoding.EncodeToString(c.tệp))
		w, h, ok := imageSize(run)
		if !ok || w != c.rộng || h != c.cao {
			t.Errorf("%s: đọc ra %dx%d (%v), muốn %dx%d", c.tên, w, h, ok, c.rộng, c.cao)
			continue
		}
		if got := imageTokens(w, h); got != c.token {
			t.Errorf("%s: %d token, muốn %d", c.tên, got, c.token)
		}
		if c.tên == "webp vp8x 1024x768" {
			continue // đầu dựng tay ngắn hơn ngưỡng khối đính kèm
		}
		bs := MeasureBody(thânCóẢnh(c.tệp))
		if bs.Images != 1 || bs.ImageTokens != c.token {
			t.Errorf("%s: MeasureBody đếm %d ảnh, %d token; muốn 1 ảnh, %d token",
				c.tên, bs.Images, bs.ImageTokens, c.token)
		}
	}
}

// TestKhoiKhongPhaiAnhKhongDuocCong: khối base64 dài mà không phải ảnh (PDF,
// hay chữ ký của khối suy luận) vẫn bị trừ khỏi số ký tự như trước, nhưng
// không được bịa ra token ảnh nào.
func TestKhoiKhongPhaiAnhKhongDuocCong(t *testing.T) {
	pdf := append([]byte("%PDF-1.7\n"), bytes.Repeat([]byte("noi dung "), 200)...)
	bs := MeasureBody(thânCóẢnh(pdf))
	if bs.AttachmentChars == 0 {
		t.Fatal("khối base64 dài không bị trừ khỏi số ký tự")
	}
	if bs.Images != 0 || bs.ImageTokens != 0 {
		t.Fatalf("khối PDF bị đếm thành %d ảnh, %d token", bs.Images, bs.ImageTokens)
	}
}
