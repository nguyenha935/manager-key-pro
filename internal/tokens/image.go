package tokens

import (
	"bytes"
	"math"
)

// Token của ảnh, ước lượng từ kích thước đọc thẳng trong khối base64.
//
// Đây là đường TỰ ĐẾM, không phải lời khai: nó chỉ cộng vào phép ước lượng
// chiều vào khi nhà cung cấp không khai hoặc khai không tin được. Mỗi nhà cung
// cấp có công thức riêng cho ảnh; công thức dưới đây là của Anthropic, vì đó là
// định dạng trình khách chiếm phần lớn lưu lượng (20.573 trên 22.561 request).

// Anthropic công bố: ảnh có cạnh dài hơn 1.568 điểm ảnh bị thu nhỏ cho vừa,
// số token xấp xỉ rộng nhân cao chia 750, và ảnh quá khoảng 1.600 token cũng
// bị thu nhỏ tới mức ấy.
const (
	anhCanhDaiToiDa = 1568
	anhDiemMoiToken = 750
	anhTokenToiDa   = 1600
)

// imageTokens ước lượng token của một ảnh rộng w, cao h điểm ảnh.
func imageTokens(w, h int64) int64 {
	if w <= 0 || h <= 0 {
		return 0
	}
	fw, fh := float64(w), float64(h)
	if dai := math.Max(fw, fh); dai > anhCanhDaiToiDa {
		k := anhCanhDaiToiDa / dai
		fw, fh = fw*k, fh*k
	}
	n := int64(math.Ceil(fw * fh / anhDiemMoiToken))
	if n > anhTokenToiDa {
		n = anhTokenToiDa
	}
	return n
}

// imageSize đọc kích thước ảnh từ phần đầu của một khối base64, không giải mã
// cả khối và không cấp phát: mỗi byte cần đọc được giải mã tại chỗ từ đúng bốn
// ký tự chứa nó. Khối có ký tự viết thoát (xem chayBase64) thì chép ra dạng
// nguyên trước, vì phép tính vị trí chỉ đúng khi mỗi ký tự là một byte. Nhận
// PNG, GIF, JPEG và WebP; khối khác trả false.
func imageSize(run []byte) (w, h int64, ok bool) {
	if bytes.IndexByte(run, '\\') >= 0 {
		nguyen := make([]byte, 0, len(run))
		for i := 0; i < len(run); {
			c, dai := kyTuBase64(run, i)
			if dai == 0 {
				i += 2 // dấu xuống dòng
				continue
			}
			nguyen = append(nguyen, c)
			i += dai
		}
		run = nguyen
	}
	return imageSizeAt(func(k int64) (int64, bool) { return b64Byte(run, k) })
}

// MeasureImageRaw ước lượng token của một tệp ảnh thô trong O(1), chỉ đọc phần
// đầu tệp để lấy kích thước rộng × cao. Trả false khi không phải PNG/GIF/JPEG/WebP.
func MeasureImageRaw(raw []byte) (int64, bool) {
	w, h, ok := imageSizeRaw(raw)
	if !ok {
		return 0, false
	}
	return imageTokens(w, h), true
}

// imageSizeRaw đọc kích thước ảnh từ byte thô, tức tệp gửi trong thân
// multipart/form-data chứ không dán base64.
func imageSizeRaw(raw []byte) (w, h int64, ok bool) {
	return imageSizeAt(func(k int64) (int64, bool) {
		if k < 0 || k >= int64(len(raw)) {
			return 0, false
		}
		return int64(raw[k]), true
	})
}

// imageSizeAt đọc kích thước ảnh qua hàm lấy byte thứ k của tệp.
func imageSizeAt(at func(int64) (int64, bool)) (w, h int64, ok bool) {
	be16 := func(k int64) (int64, bool) {
		a, ok1 := at(k)
		b, ok2 := at(k + 1)
		return a<<8 | b, ok1 && ok2
	}
	le16 := func(k int64) (int64, bool) {
		a, ok1 := at(k)
		b, ok2 := at(k + 1)
		return b<<8 | a, ok1 && ok2
	}
	match := func(k int64, sig string) bool {
		for i := 0; i < len(sig); i++ {
			c, ok := at(k + int64(i))
			if !ok || c != int64(sig[i]) {
				return false
			}
		}
		return true
	}

	switch {
	case match(0, "\x89PNG\r\n\x1a\n"):
		// IHDR luôn là khối đầu: rộng ở byte 16, cao ở byte 20, bốn byte lớn trước.
		w1, ok1 := be16(16)
		w2, ok2 := be16(18)
		h1, ok3 := be16(20)
		h2, ok4 := be16(22)
		return w1<<16 | w2, h1<<16 | h2, ok1 && ok2 && ok3 && ok4
	case match(0, "GIF8"):
		w, ok1 := le16(6)
		h, ok2 := le16(8)
		return w, h, ok1 && ok2
	case match(0, "\xff\xd8"):
		return jpegSize(at, be16)
	case match(0, "RIFF") && match(8, "WEBP"):
		return webpSize(at, le16, match)
	}
	return 0, 0, false
}

// jpegSize đi qua từng đoạn của JPEG tới đoạn SOF, nơi ghi cao rồi rộng.
func jpegSize(at func(int64) (int64, bool), be16 func(int64) (int64, bool)) (int64, int64, bool) {
	pos := int64(2)
	for doan := 0; doan < 256; doan++ {
		ff, ok := at(pos)
		if !ok || ff != 0xFF {
			return 0, 0, false
		}
		m, ok := at(pos + 1)
		if !ok {
			return 0, 0, false
		}
		if m == 0xFF {
			pos++ // byte đệm
			continue
		}
		dai, ok := be16(pos + 2)
		if !ok || dai < 2 {
			return 0, 0, false
		}
		// SOF0 tới SOF15, trừ DHT (C4), JPG (C8) và DAC (CC).
		if m >= 0xC0 && m <= 0xCF && m != 0xC4 && m != 0xC8 && m != 0xCC {
			h, ok1 := be16(pos + 5)
			w, ok2 := be16(pos + 7)
			return w, h, ok1 && ok2
		}
		pos += 2 + dai
	}
	return 0, 0, false
}

// webpSize đọc ba dạng khối đầu của WebP: VP8 (có mất), VP8L (không mất) và
// VP8X (mở rộng).
func webpSize(at func(int64) (int64, bool), le16 func(int64) (int64, bool),
	match func(int64, string) bool) (int64, int64, bool) {
	le24 := func(k int64) (int64, bool) {
		a, ok1 := le16(k)
		c, ok2 := at(k + 2)
		return a | c<<16, ok1 && ok2
	}
	switch {
	case match(12, "VP8X"):
		w, ok1 := le24(24)
		h, ok2 := le24(27)
		return w + 1, h + 1, ok1 && ok2
	case match(12, "VP8L"):
		b0, ok0 := at(21)
		b1, ok1 := at(22)
		b2, ok2 := at(23)
		b3, ok3 := at(24)
		bits := b0 | b1<<8 | b2<<16 | b3<<24
		return bits&0x3FFF + 1, (bits>>14)&0x3FFF + 1, ok0 && ok1 && ok2 && ok3
	case match(12, "VP8 "):
		w, ok1 := le16(26)
		h, ok2 := le16(28)
		return w & 0x3FFF, h & 0x3FFF, ok1 && ok2
	}
	return 0, 0, false
}

// b64Byte giải mã đúng byte thứ k của một khối base64 chuẩn.
func b64Byte(run []byte, k int64) (int64, bool) {
	if k < 0 {
		return 0, false
	}
	q := k / 3 * 4
	if q+4 > int64(len(run)) {
		return 0, false
	}
	var v int64
	for i := int64(0); i < 4; i++ {
		d, ok := b64Value(run[q+i])
		if !ok {
			return 0, false
		}
		v = v<<6 | d
	}
	return (v >> (16 - 8*(k%3))) & 0xFF, true
}

func b64Value(c byte) (int64, bool) {
	switch {
	case c >= 'A' && c <= 'Z':
		return int64(c - 'A'), true
	case c >= 'a' && c <= 'z':
		return int64(c-'a') + 26, true
	case c >= '0' && c <= '9':
		return int64(c-'0') + 52, true
	case c == '+':
		return 62, true
	case c == '/':
		return 63, true
	case c == '=':
		return 0, true
	}
	return 0, false
}
