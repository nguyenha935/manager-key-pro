package tokens

import (
	"encoding/json"
	"strings"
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
	var mot string
	var nhieu []string
	switch {
	case json.Unmarshal(than.Input, &mot) == nil:
		return MeasureBody([]byte(mot))
	case json.Unmarshal(than.Input, &nhieu) == nil:
		return MeasureBody([]byte(strings.Join(nhieu, "")))
	}
	return MeasureBody(than.Input)
}
