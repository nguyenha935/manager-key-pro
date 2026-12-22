package tokens

import (
	"encoding/base64"
	"strings"
	"testing"
)

// ngắtDòng chèn sep sau mỗi n ký tự.
func ngắtDòng(s string, n int, sep string) string {
	var b strings.Builder
	for len(s) > n {
		b.WriteString(s[:n] + sep)
		s = s[n:]
	}
	return b.String() + s
}

// TestBase64VietThoatVanLaDinhKem: cùng một ảnh, mỗi thư viện JSON hay base64 viết
// một kiểu. Phần chữ và token ảnh phải ra y như khi viết nguyên.
func TestBase64VietThoatVanLaDinhKem(t *testing.T) {
	raw := make([]byte, 60001)
	for i := range raw {
		raw[i] = byte(i*7 + i/251)
	}
	copy(raw, "\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR\x00\x00\x04\x00\x00\x00\x03\x00")
	ảnh := base64.StdEncoding.EncodeToString(raw)
	if !strings.Contains(ảnh, "/") || !strings.Contains(ảnh, "+") || !strings.HasSuffix(ảnh, "=") {
		t.Fatal("tiền đề sai: ảnh mẫu phải có đủ ba ký tự hay bị viết thoát")
	}
	// JPEG mở đầu bằng "/9j/", tức ký tự viết thoát đứng ngay đầu đoạn.
	jpeg := base64.StdEncoding.EncodeToString(append([]byte("\xff\xd8\xff\xc0\x00\x11\x08\x03\x00\x04\x00"), raw...))
	thoát := func(s string) string { return strings.ReplaceAll(s, "/", `\/`) }
	for tên, ca := range map[string]struct{ mở, ảnh string }{
		"nguyên":                    {`"data:image/png;base64,`, ảnh},
		"gạch chéo thoát":           {`"data:image\/png;base64,`, thoát(ảnh)},
		"gạch chéo thoát, trần":     {`"`, thoát(ảnh)},
		"gạch chéo thoát, JPEG":     {`"`, thoát(jpeg)},
		"cộng và bằng viết mã":      {`"data:image/png;base64,`, strings.NewReplacer("+", `\u002B`, "=", `\u003d`).Replace(ảnh)},
		"xuống dòng 76":             {`"`, ngắtDòng(ảnh, 76, `\n`)},
		"xuống dòng 76 kiểu CRLF":   {`"`, ngắtDòng(ảnh, 76, `\r\n`) + `\r\n`},
		"xuống dòng 64 và thoát":    {`"data:image\/png;base64,`, thoát(ngắtDòng(ảnh, 64, `\n`))},
		"xuống dòng, JPEG và thoát": {`"`, thoát(ngắtDòng(jpeg, 76, `\n`)) + `\n`},
	} {
		đầu := `{"messages":[{"role":"user","content":[{"type":"text","text":"tả ảnh này"},{"x":` + ca.mở
		đuôi := `"}]}]}`
		co := MeasureBody([]byte(đầu + ca.ảnh + đuôi))
		if muốn := bodyRunes([]byte(đầu + đuôi)); co.Chars != muốn || co.AttachmentChars != int64(len(ca.ảnh)) {
			t.Errorf("%s: còn %d ký tự chữ, trừ %d; muốn còn %d, trừ %d",
				tên, co.Chars, co.AttachmentChars, muốn, len(ca.ảnh))
		}
		if co.Images != 1 || co.ImageTokens != imageTokens(1024, 768) {
			t.Errorf("%s: %d ảnh, %d token ảnh; muốn 1 ảnh, %d token",
				tên, co.Images, co.ImageTokens, imageTokens(1024, 768))
		}
	}
}

// TestChuCoXuongDongKhongThanhDinhKem canh chiều ngược của phép đi qua dấu thoát.
func TestChuCoXuongDongKhongThanhDinhKem(t *testing.T) {
	for tên, chữ := range map[string]string{
		"danh sách từ, mỗi dòng một từ": strings.Repeat(`banana\n`, 200),
		"đường dẫn viết thoát":          strings.Repeat(`usr\/local\/bin `, 60),
		"chuỗi JSON lồng trong chuỗi":   `{\"data\":\"` + b64(4000) + `\"}`,
		"dấu gạch chéo ngược thật":      b64(300) + `\\n` + b64(300),
		"mã Unicode":                    strings.Repeat(`\u1ebf`, 300),
	} {
		than := `{"text":"` + chữ + `"}`
		if co := MeasureBody([]byte(than)); co.AttachmentChars != 0 || co.Chars != bodyRunes([]byte(than)) {
			t.Errorf("%s: trừ oan %d ký tự, đếm %d trên %d", tên, co.AttachmentChars, co.Chars, bodyRunes([]byte(than)))
		}
	}
}
