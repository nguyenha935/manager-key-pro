package tokens

import "testing"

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
