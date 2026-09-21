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
	// CachedChars là số ký tự CHỮ nằm trước điểm cắt đệm cuối cùng, tức phần
	// thân mà trình khách xin được đệm.
	//
	// VÌ SAO ĐO ĐƯỢC. cache_control không mô tả riêng khối nó nằm trong: nó là
	// một ĐIỂM CẮT, và phần được đệm là toàn bộ tiền tố tới điểm ấy. Nên vị trí
	// của điểm cắt cuối cùng chia thân làm hai phần đo được. Đo trên log gốc
	// 2026-09-21: 60 trong 60 thân gần nhất có cache_control, mỗi thân có 4
	// điểm cắt, điểm đầu ở 38 tới 49 phần trăm tệp.
	//
	// Bằng con số này, đường tự đếm nói được phần đệm là bao nhiêu thay vì chỉ
	// nói một cục tổng. Trước đó nó không có khoản đệm nào, nên nó không đối
	// chiếu được với lời khai theo từng khoản, và đó là lý do một lời khai cộng
	// đệm hai lần đi thẳng vào sổ mà không ai chặn.
	CachedChars int64
	// HasCacheControl báo thân có xin dùng đệm hay không.
	//
	// Trả ở đây chứ không hỏi riêng: phép hỏi cũ dựng hai bản chép của TOÀN BỘ
	// thân bằng string(body) rồi tìm chuỗi trong đó, trên thân thật gần 1 MB,
	// ở đường nóng của mỗi request. Phép quét này vốn đã đi qua từng byte.
	HasCacheControl bool
}

// MeasureBody đo một thân request trong MỘT lượt quét, không cấp phát.
//
// Chỉ trừ khi CẢ GIÁ TRỊ của một chuỗi JSON là base64, tức chuỗi dài ấy phải
// được kẹp giữa hai dấu ngoặc kép. Luật lỏng hơn - chỉ cần một chuỗi liền đủ
// dài - đã trừ oan trên dữ liệu thật: một mã ngẫu nhiên nằm giữa câu chữ có
// dấu gạch dưới bị cắt thành mảnh 262 ký tự thuần base64, và phép quét ăn mất
// 262 trong 218.245 ký tự chữ của lượt đó. Phép phân tích JSON cùng thân ấy
// đọc ra 0 chuỗi base64 nào, nên đó là lỗi của phép quét chứ không phải dữ
// liệu lạ.
func MeasureBody(body []byte) BodySize {
	moc := diemCatDem(body)
	var runes, dinhKem, chay int64
	var runesTruoc, dinhKemTruoc int64
	for i, b := range body {
		if isBase64Byte(b) {
			chay++
		} else {
			if chay >= minBase64Run && trongNgoacKep(body, int64(i)-chay, int64(i)) {
				dinhKem += chay
				// Phần đính kèm nằm trong tiền tố cũng phải trừ khỏi tiền tố,
				// nếu không thì một ảnh dán trước điểm cắt biến thành hàng vạn
				// token đệm không tồn tại.
				if moc >= 0 && int64(i) <= moc {
					dinhKemTruoc += chay
				}
			}
			chay = 0
		}
		// Byte tiếp nối của UTF-8 không mở đầu một ký tự nào.
		if b&0xC0 != 0x80 {
			runes++
			if moc >= 0 && int64(i) <= moc {
				runesTruoc++
			}
		}
	}
	if chay >= minBase64Run &&
		trongNgoacKep(body, int64(len(body))-chay, int64(len(body))) {
		dinhKem += chay
	}
	// Chuỗi base64 toàn ASCII nên số ký tự của nó bằng số byte.
	out := BodySize{
		Chars:           runes - dinhKem,
		Bytes:           int64(len(body)) - dinhKem,
		AttachmentChars: dinhKem,
		HasCacheControl: moc >= 0,
	}
	if moc >= 0 {
		out.CachedChars = runesTruoc - dinhKemTruoc
	}
	return out
}

// diemCatDem trả vị trí byte của điểm cắt đệm CUỐI CÙNG, hoặc -1 khi thân
// không xin đệm.
//
// Lấy điểm cuối chứ không phải điểm đầu: mỗi điểm cắt mở rộng phần được đệm,
// nên tiền tố dài nhất là phần thật sự được đệm. Đo được 4 điểm cắt trên mỗi
// thân thật.
//
// Hai tên cho cùng một việc: cache_control là lối Anthropic và mọi cổng dịch
// theo nó, cachedContent là lối Gemini.
func diemCatDem(body []byte) int64 {
	i := bytes.LastIndex(body, []byte(`"cache_control"`))
	if j := bytes.LastIndex(body, []byte(`"cachedContent"`)); j > i {
		i = j
	}
	return int64(i)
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

// trongNgoacKep nói chuỗi [dau, cuoi) có phải TRỌN giá trị của một chuỗi JSON,
// tức ngay trước nó và ngay sau nó đều là dấu ngoặc kép.
func trongNgoacKep(body []byte, dau, cuoi int64) bool {
	if dau <= 0 || cuoi >= int64(len(body)) {
		return false
	}
	return body[dau-1] == '"' && body[cuoi] == '"'
}
