package tokens

import "testing"

// TestKhongTronConSoCuaHaiKhung là phép kiểm mà đợt này tồn tại vì nó.
//
// Ba hình dạng lấy NGUYÊN VĂN từ log gốc của máy chủ ngày 2026-09-19. Phép gộp
// cũ lấy lớn nhất theo TỪNG TRƯỜNG, nên nó ghép token vào của khung mở đầu với
// phần đệm của khung cuối: một lượt gpt-5.6-terra bị chốt 340.162 token vào
// trong khi lời khai thật là 179.184.
func TestKhongTronConSoCuaHaiKhung(t *testing.T) {
	for _, ca := range []struct {
		tên     string
		khung   []string
		vào     int64
		đệmĐọc  int64
		tổngVào int64
	}{
		{
			// Luồng đã dịch: khung cuối TỰ khai token vào kèm phần đệm, nên nó
			// nói trọn câu và phải thay khung mở đầu.
			tên: "codex qua bản dịch",
			khung: []string{
				`{"usage":{"input_tokens":169666,"output_tokens":0}}`,
				`{"usage":{"cache_read_input_tokens":170496,"input_tokens":8688,"output_tokens":409}}`,
			},
			vào: 8688, đệmĐọc: 170496, tổngVào: 179184,
		},
		{
			tên: "deepseek qua bản dịch",
			khung: []string{
				`{"usage":{"input_tokens":182402,"output_tokens":0}}`,
				`{"usage":{"cache_read_input_tokens":132096,"input_tokens":3073,"output_tokens":84}}`,
			},
			// 3.073 + 132.096 = 135.169, khớp ĐÚNG prompt_tokens mà upstream
			// khai ở đoạn API RESPONSE của cùng file log.
			vào: 3073, đệmĐọc: 132096, tổngVào: 135169,
		},
		{
			// Lối Anthropic THẬT: hai khung bổ sung nhau, khung sau KHÔNG nhắc
			// input_tokens. Đây là ca mà phép gộp cũ tồn tại vì nó, và luật mới
			// phải giữ nguyên kết quả.
			tên: "claude thật, hai khung bổ sung nhau",
			khung: []string{
				`{"usage":{"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"input_tokens":56217,"output_tokens":0}}`,
				`{"usage":{"cache_creation_input_tokens":0,"cache_read_input_tokens":47104,"output_tokens":2294}}`,
			},
			vào: 56217, đệmĐọc: 47104, tổngVào: 103321,
		},
	} {
		var u Usage
		for _, k := range ca.khung {
			u.Merge(k)
		}
		if u.Input != ca.vào {
			t.Errorf("%s: token vào = %d, muốn %d", ca.tên, u.Input, ca.vào)
		}
		if u.CacheRead != ca.đệmĐọc {
			t.Errorf("%s: đệm đọc = %d, muốn %d", ca.tên, u.CacheRead, ca.đệmĐọc)
		}
		if tổng := u.Input + u.CacheRead + u.CacheWrite; tổng != ca.tổngVào {
			t.Errorf("%s: tổng chiều vào = %d, muốn %d", ca.tên, tổng, ca.tổngVào)
		}
	}
}

// TestKhungGiuChoKhongXoaSoThat: một khung khai toàn số 0 không được ghi đè lên
// ảnh chụp đang giữ.
func TestKhungGiuChoKhongXoaSoThat(t *testing.T) {
	var u Usage
	u.Merge(`{"usage":{"input_tokens":1000,"cache_read_input_tokens":200,"output_tokens":0}}`)
	u.Merge(`{"usage":{"input_tokens":0,"cache_read_input_tokens":0,"output_tokens":7}}`)
	if u.Input != 1000 || u.CacheRead != 200 {
		t.Errorf("khung giữ chỗ xoá số thật: vào %d, đệm %d", u.Input, u.CacheRead)
	}
	if u.Output != 7 {
		t.Errorf("token ra = %d, muốn 7", u.Output)
	}
}
