package tokens

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// MeasureEmbeddingInput đo phần CHỮ khách gửi để nhúng, tức trường input của
// thân /v1/embeddings, không đo khung JSON quanh nó.
//
// VÌ SAO KHÔNG DÙNG MeasureBody. Thân chat dài cả nghìn ký tự nên khung
// {"model":…,"messages":…} chẳng đáng kể, còn embeddings thường là những câu
// ngắn và khung chiếm gần hết thân. Lượt thật đầu tiên 2026-10-16 (c6e12c16):
// thân 65 byte, Google khai 1 token, phép kiểm chéo MaxBytesPerToken đọc ra 65
// byte một token, bác lời khai đúng, rồi ước lượng 17 token từ chính 65 byte
// ấy. Đo trên phần chữ thì lời khai thật qua được, còn một lời khai gian (1
// token cho 2.000 ký tự) vẫn bị bác như cũ.
//
// CHỮ LÀ GÌ. input có thể là chuỗi, mảng chuỗi, tài liệu chia đoạn (mảng lồng
// chuỗi), hay mục nội dung gồm phần chữ và phần tệp. Một chuỗi là chữ khi nó
// đứng trong một mảng (hoặc chính là input) hay là giá trị của khoá "text".
// Mọi chuỗi khác là khung: tên loại phần ("type"), đường dẫn ảnh, định dạng âm
// thanh. Tệp là đính kèm: trừ khỏi phần chữ và cộng token ảnh ước lượng như
// MeasureBody, vì nhà cung cấp tính ảnh theo kích thước chứ không theo ký tự.
// Ở chỗ của chữ, chỉ URI data mới là tệp: một chuỗi chữ dài toàn ký tự base64
// vẫn là chữ (2.000 chữ "a" phải được đo là 2.000 ký tự, nếu không lời khai
// gian 1 token lọt qua lớp kiểm chéo); ở chỗ khác, base64 trần đủ dài cũng là
// tệp, vì đó là cách Voyage và Jina gửi ảnh.
//
// Mảng token số không có chữ, nên đo nguyên giá trị JSON của input: vẫn bỏ
// được khung, và số chữ số mỗi token nằm xa ngưỡng 40. Không đọc được input
// thì đo cả thân như MeasureBody, để hàm chốt vẫn còn một cây thước.
func MeasureEmbeddingInput(body []byte) BodySize {
	var than struct {
		Input json.RawMessage `json:"input"`
	}
	if json.Unmarshal(body, &than) != nil || len(than.Input) == 0 {
		return MeasureBody(body)
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(than.Input))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return MeasureBody(than.Input)
	}
	var d doInput
	d.walk(v, true)
	if !d.coChuoi {
		return MeasureBody(than.Input)
	}
	return d.out
}

type doInput struct {
	out     BodySize
	coChuoi bool
}

func (d *doInput) walk(v any, laChu bool) {
	switch x := v.(type) {
	case string:
		d.coChuoi = true
		if d.dinhKem(x, !laChu) || !laChu {
			return
		}
		d.out.Chars += int64(utf8.RuneCountInString(x))
		d.out.Bytes += int64(len(x))
	case []any:
		for _, e := range x {
			d.walk(e, true)
		}
	case map[string]any:
		for k, e := range x {
			d.walk(e, k == "text")
		}
	}
}

// dinhKem nhận một chuỗi là tệp dán base64: URI data, hoặc (khi tran) một
// chuỗi liền ít nhất minBase64Run ký tự toàn bộ chữ base64.
func (d *doInput) dinhKem(s string, tran bool) bool {
	data := s
	if rest, ok := strings.CutPrefix(s, "data:"); ok {
		_, b64, found := strings.Cut(rest, ";base64,")
		if !found {
			return false
		}
		data = b64
	} else if !tran || len(s) < minBase64Run || !toanBase64(s) {
		return false
	}
	d.out.AttachmentChars += int64(len(s))
	if w, h, ok := imageSize([]byte(data)); ok {
		d.out.Images++
		d.out.ImageTokens += imageTokens(w, h)
	}
	return true
}

func toanBase64(s string) bool {
	for i := 0; i < len(s); i++ {
		if !isBase64Byte(s[i]) {
			return false
		}
	}
	return true
}
