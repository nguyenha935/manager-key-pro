package tokens

import (
	"bytes"
	"unicode/utf8"
)

// minBase64Run là độ dài tối thiểu của một chuỗi liền kiểu base64 để coi nó là
// TỆP ĐÍNH KÈM chứ không phải chữ.
//
// 256 ký tự base64 là 192 byte nhị phân, nhỏ hơn mọi ảnh thật, và không có câu
// chữ tự nhiên nào cho ra 256 ký tự liền chỉ gồm A-Z a-z 0-9 + / =. Số này đo
// trên log gốc của máy chủ chứ không chọn bằng cảm giác: trên năm thân request
// thật mang ảnh PNG, phép quét trả về ĐÚNG 436.372 ký tự ở cả bốn ngưỡng 200,
// 500, 1.000 và 2.000, khớp từng ký tự với tổng độ dài các trường "data" mà
// phép phân tích JSON đọc ra; trên các thân không ảnh nó trả về 0 ở mọi ngưỡng.
//
// ĐO LẠI 2026-09-21 trên 1.201 tệp log, và tiền đề trên đứng vững: 58 thân có
// trường "data", tổng 25.309.576 ký tự, và phép quét trả về ĐÚNG con số ấy ở
// cả bảy ngưỡng 128, 200, 256, 500, 512, 1.000 và 2.000, khớp trong 8 ký tự ở
// 58 trên 58 thân.
//
// ĐỪNG MỞ BỘ CHỮ SANG BASE64URL. Nghe thì hợp lý vì có khối dùng - và _, nhưng
// đo được: thêm hai ký tự ấy trừ thêm 35,3 triệu ký tự nữa (4,09% thân thay vì
// 1,72%), và chúng KHÔNG phải ảnh mà là chữ ký của khối suy luận gửi lại. Nhà
// cung cấp CÓ tính chúng vào token vào: chia thân thành nhóm ít khối và nhóm
// nhiều khối, không trừ gì thì hai nhóm lệch +9,5%, trừ theo bộ chữ hiện tại
// lệch -22,5%, trừ theo base64url lệch -26,2%. Mở bộ chữ là làm hỏng thêm.
//
// CÁI GIÁ CÒN LẠI: thân có ảnh đọc ra 2,028 ký tự một token sau khi trừ, so với
// 2,660 của thân không ảnh, tức thấp 24%. Lý do là ảnh vẫn tốn token của chính
// nó. Không trừ gì thì lệch +61%, nên trừ vẫn là bên đúng hơn; phần token của
// ảnh được cộng lại riêng, xem ImageTokens.
const minBase64Run = 256

// BodySize là số đo của một thân request, ĐÃ TRỪ phần đính kèm.
//
// VÌ SAO PHẢI TRỪ. Phép ước lượng token chia số ký tự cho một tỷ lệ, và tỷ lệ
// ấy là tỷ lệ của CHỮ. Một ảnh dán base64 không được nhà cung cấp tính theo ký
// tự: họ tính nó thành một nhúm token ảnh. Đo trên log gốc, một cuộc trò chuyện
// mang cùng một ảnh PNG 436.372 ký tự trong mọi lượt, và bộ đếm chia con số ấy
// cho 4 rồi bịa ra khoảng 109.000 token không tồn tại - lượt lệch nhất là
// +256%. Trừ phần đính kèm ra thì tỷ lệ về đúng 3,72 tới 4,29 ký tự một token
// trên chính những lượt đó, tức đúng dải đã đo cho cặp model này.
//
// Cái giá đã biết: một chuỗi base64 người dùng dán vào như CHỮ cũng bị trừ, và
// khi đó phép ước lượng thấp hơn thực tế. Đó là chiều an toàn - số ước lượng
// chỉ là phép canh khai láo chứ không phải tiền (30 trong 7.681 dòng chốt dùng
// nó, 3,68 trong 4.104 đô) - và đoán ra một con số token cho ảnh thì tệ hơn.
type BodySize struct {
	// Chars và Bytes là số ký tự và số byte của phần CHỮ.
	Chars int64
	Bytes int64
	// AttachmentChars là số ký tự đã trừ ra, để người vận hành thấy được.
	AttachmentChars int64
	// Images là số khối đính kèm đọc được kích thước ảnh, và ImageTokens là
	// token ước lượng của chúng theo imageTokens. Khối đính kèm không phải ảnh
	// (PDF chẳng hạn) không có công thức nào, nên không được cộng.
	Images      int64
	ImageTokens int64
	// HasCacheControl báo thân có xin dùng đệm hay không.
	//
	// Trả ở đây chứ không hỏi riêng: phép hỏi cũ dựng hai bản chép của TOÀN BỘ
	// thân bằng string(body) rồi tìm chuỗi trong đó, trên thân thật gần 1 MB,
	// ở đường nóng của mỗi request. Phép quét này vốn đã đi qua từng byte.
	HasCacheControl bool
}

// MeasureBody đo một thân request trong MỘT lượt quét, không cấp phát.
//
// Chỉ trừ khi chuỗi base64 là CẢ GIÁ TRỊ của một chuỗi JSON, hoặc là phần dữ
// liệu của một URI data chiếm cả giá trị ấy, xem laDinhKem. Luật lỏng hơn - chỉ
// cần một chuỗi liền đủ dài - đã trừ oan trên dữ liệu thật: một mã ngẫu nhiên
// nằm giữa câu chữ có dấu gạch dưới bị cắt thành mảnh 262 ký tự thuần base64,
// và phép quét ăn mất 262 trong 218.245 ký tự chữ của lượt đó. Phép phân tích
// JSON cùng thân ấy đọc ra 0 chuỗi base64 nào, nên đó là lỗi của phép quét chứ
// không phải dữ liệu lạ.
func MeasureBody(body []byte) BodySize {
	xinDem := bytes.Contains(body, []byte(`"cache_control"`)) ||
		bytes.Contains(body, []byte(`"cachedContent"`))
	var runes, dinhKem, chay, anh, tokenAnh int64
	nhan := func(dau, cuoi int64) {
		dinhKem += cuoi - dau
		if w, h, ok := imageSize(body[dau:cuoi]); ok {
			anh++
			tokenAnh += imageTokens(w, h)
		}
	}
	for i, b := range body {
		if isBase64Byte(b) {
			chay++
		} else {
			if chay >= minBase64Run && laDinhKem(body, int64(i)-chay, int64(i)) {
				nhan(int64(i)-chay, int64(i))
			}
			chay = 0
		}
		// Byte tiếp nối của UTF-8 không mở đầu một ký tự nào.
		if b&0xC0 != 0x80 {
			runes++
		}
	}
	if chay >= minBase64Run &&
		laDinhKem(body, int64(len(body))-chay, int64(len(body))) {
		nhan(int64(len(body))-chay, int64(len(body)))
	}
	// Chuỗi base64 toàn ASCII nên số ký tự của nó bằng số byte.
	bytesChu := int64(len(body)) - dinhKem
	runes -= dinhKem
	// Tệp gửi trong thân multipart là byte THÔ, không phải chuỗi base64, nên phép
	// quét trên không thấy nó. Trừ nguyên phần tệp.
	for _, tep := range multipartFiles(body) {
		var r int64
		for _, b := range tep {
			if b&0xC0 != 0x80 {
				r++
			}
		}
		runes -= r
		bytesChu -= int64(len(tep))
		dinhKem += int64(len(tep))
		if w, h, ok := imageSizeRaw(tep); ok {
			anh++
			tokenAnh += imageTokens(w, h)
		}
	}
	return BodySize{
		Chars:           runes,
		Bytes:           bytesChu,
		AttachmentChars: dinhKem,
		Images:          anh,
		ImageTokens:     tokenAnh,
		HasCacheControl: xinDem,
	}
}

// multipartFiles trả nội dung mọi phần TỆP (phần có filename=) của một thân
// multipart/form-data, nil khi thân không phải multipart.
//
// Đây là cách /v1/images/edits gửi ảnh gốc. Bản trước đếm cả ảnh PNG nhị phân
// như chữ: một lượt 718.333 byte thành 544.350 "ký tự", lớp kiểm chéo chia số ấy
// cho lời khai 2.025 token vào, coi là gian và thay bằng 145.500.
func multipartFiles(body []byte) [][]byte {
	eol := bytes.Index(body, []byte("\r\n"))
	if !bytes.HasPrefix(body, []byte("--")) || eol < 3 || eol > 200 {
		return nil
	}
	rest := body[eol+2:]
	probeLen := len(rest)
	if probeLen > 40 {
		probeLen = 40
	}
	firstLow := bytes.ToLower(rest[:probeLen])
	if !bytes.HasPrefix(firstLow, []byte("content-disposition: form-data")) &&
		!bytes.HasPrefix(firstLow, []byte("content-type:")) {
		return nil
	}
	delim := append([]byte("\r\n"), body[:eol]...)
	var out [][]byte
	for {
		end := bytes.Index(rest, delim)
		if end < 0 {
			return out
		}
		part := rest[:end]
		if h := bytes.Index(part, []byte("\r\n\r\n")); h >= 0 {
			hdrLow := bytes.ToLower(part[:h])
			if bytes.Contains(hdrLow, []byte("filename=")) ||
				bytes.Contains(hdrLow, []byte("content-type: image/")) {
				out = append(out, part[h+4:])
			}
		}
		rest = rest[end+len(delim):]
		if bytes.HasPrefix(rest, []byte("--")) {
			return out
		}
		rest = bytes.TrimPrefix(rest, []byte("\r\n"))
	}
}

func isBase64Byte(b byte) bool {
	switch {
	case b >= 'A' && b <= 'Z', b >= 'a' && b <= 'z', b >= '0' && b <= '9':
		return true
	case b == '+', b == '/', b == '=':
		return true
	}
	return false
}

// bodyRunes chỉ để phép kiểm đối chiếu phép đếm một lượt với thư viện chuẩn.
func bodyRunes(body []byte) int64 { return int64(utf8.RuneCount(body)) }

// laDinhKem nói chuỗi [dau, cuoi) có phải dữ liệu của một tệp đính kèm: ngay
// sau nó là dấu ngoặc kép đóng chuỗi JSON, và ngay trước nó là dấu ngoặc kép mở
// chuỗi hoặc phần đầu của một URI data ("data:image/png;base64,<dữ liệu>").
//
// URI data là cách Chat Completions (image_url), Responses API (input_image,
// file_data) và nhiều trình khách gửi tệp. Bản trước chỉ nhận dạng giá trị
// thuần base64 nên đếm URI data như chữ. Đo ngày 2026-09-30 trên 4.274 thân
// trong log gốc: đính kèm thật 444.842.988 ký tự, phép quét chỉ trừ được
// 353.217.724, và cả phần thiếu là URI data. Một lượt gpt-6-astra qua codex
// mang 7 ảnh PNG, 9.050.662 ký tự: đếm như chữ thì chiều vào thành 172 byte một
// token, lớp kiểm chéo coi lời khai 53.691 token là gian và thay bằng 1.838.932.
func laDinhKem(body []byte, dau, cuoi int64) bool {
	if dau <= 0 || cuoi >= int64(len(body)) || body[cuoi] != '"' {
		return false
	}
	return body[dau-1] == '"' || dauURIData(body, dau)
}

// dauURIData nói ngay trước vị trí dau là phần đầu `"data:<kiểu>;base64,` của
// một URI data mở một chuỗi JSON. Kiểu MIME ngắn, nên chỉ lùi tối đa 128 byte;
// gặp dấu gạch chéo ngược là thôi, vì đó không còn là đầu một chuỗi đơn giản.
func dauURIData(body []byte, dau int64) bool {
	const duoi = ";base64,"
	k := dau - int64(len(duoi))
	if k <= 0 || string(body[k:dau]) != duoi {
		return false
	}
	for k--; k >= 0 && k >= dau-128; k-- {
		switch body[k] {
		case '"':
			// Dấu ngoặc kép đã thoát (\") nằm giữa chuỗi, không mở chuỗi nào.
			return (k == 0 || body[k-1] != '\\') && bytes.HasPrefix(body[k+1:], []byte("data:"))
		case '\\':
			return false
		}
	}
	return false
}
