package tokens

import (
	"strings"
	"testing"
)

// b64 dựng một chuỗi kiểu base64 dài n ký tự.
func b64(n int) string {
	return strings.Repeat("iVBORw0KGgoAAAANSUhEUg", n/22+1)[:n]
}

// TestDoThanTruDungPhanDinhKem là phép kiểm mà cả đợt này tồn tại vì nó.
//
// Số đo từ log gốc của máy chủ: một thân 594.443 ký tự mang năm khối ảnh PNG,
// phép phân tích JSON đọc ra tổng các trường "data" là 436.372 ký tự, và phép
// quét phải trả về ĐÚNG con số đó. Sai một ký tự là sai cả phép ước lượng.
func TestDoThanTruDungPhanDinhKem(t *testing.T) {
	anh := b64(87274) // năm khối, tổng 436.370, xấp xỉ ca thật
	than := `{"model":"deepseek-v4.1-flash","messages":[{"role":"user","content":[`
	for i := 0; i < 5; i++ {
		than += `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` +
			anh + `"}},`
	}
	than += `{"type":"text","text":"Xem ảnh này giúp tôi"}]}]}`

	co := MeasureBody([]byte(than))
	muon := int64(len(anh) * 5)
	if co.AttachmentChars != muon {
		t.Errorf("phần đính kèm đo được %d, muốn %d", co.AttachmentChars, muon)
	}
	if co.Chars != bodyRunes([]byte(than))-muon {
		t.Errorf("chữ đo được %d, muốn %d", co.Chars, bodyRunes([]byte(than))-muon)
	}
	if co.Bytes != int64(len(than))-muon {
		t.Errorf("byte đo được %d, muốn %d", co.Bytes, int64(len(than))-muon)
	}
	// Và đây là con số làm nên lỗi: chia cả thân cho 4 thì phình hơn hai lần.
	if tỷ := float64(bodyRunes([]byte(than))) / float64(co.Chars); tỷ < 2 {
		t.Errorf("thân thử phình %.2f lần, chưa dựng lại được ca thật", tỷ)
	}
}

// TestThanChuKhongBiTruOan canh chiều ngược: phép quét KHÔNG được ăn vào chữ.
//
// Trên log gốc, mọi thân không ảnh đều cho 0 ký tự đính kèm ở cả ngưỡng 200,
// nên một phép quét ăn oan là một lỗi mới chứ không phải cái giá phải trả.
func TestThanChuKhongBiTruOan(t *testing.T) {
	for tên, than := range map[string]string{
		"chữ thường":     `{"messages":[{"role":"user","content":"Đọc giúp tôi tệp nguồn"}]}`,
		"mã nguồn":       `{"text":"func main() { fmt.Println(\"xin chào\") }"}`,
		"mã băm sha256":  `{"text":"` + strings.Repeat("a1b2c3d4", 8) + `"}`,
		"tiếng Việt dài": `{"text":"` + strings.Repeat("một hai ba bốn năm ", 200) + `"}`,
	} {
		co := MeasureBody([]byte(than))
		if co.AttachmentChars != 0 {
			t.Errorf("%s: trừ oan %d ký tự", tên, co.AttachmentChars)
		}
		if co.Chars != bodyRunes([]byte(than)) {
			t.Errorf("%s: đếm %d ký tự, thư viện chuẩn đếm %d",
				tên, co.Chars, bodyRunes([]byte(than)))
		}
	}
}

// TestNguongChuoiLien khoá đúng ranh giới, vì đây là chỗ một lần chỉnh tay có
// thể lặng lẽ biến phép quét thành ăn oan hoặc thành vô dụng.
func TestNguongChuoiLien(t *testing.T) {
	for _, ca := range []struct {
		dài  int
		muốn int64
	}{
		{minBase64Run - 1, 0},
		{minBase64Run, minBase64Run},
		{minBase64Run + 1, minBase64Run + 1},
	} {
		than := `{"d":"` + b64(ca.dài) + `"}`
		if co := MeasureBody([]byte(than)); co.AttachmentChars != ca.muốn {
			t.Errorf("chuỗi %d ký tự: trừ %d, muốn %d", ca.dài, co.AttachmentChars, ca.muốn)
		}
	}
}

// TestThanRongVaThanChiCoAnh là hai ca biên của đường tiền: thân rỗng không
// được sinh số âm, và thân chỉ có ảnh phải còn lại đúng phần khung JSON.
func TestThanRongVaThanChiCoAnh(t *testing.T) {
	if co := MeasureBody(nil); co.Chars != 0 || co.Bytes != 0 || co.AttachmentChars != 0 {
		t.Errorf("thân rỗng cho %+v, muốn toàn 0", co)
	}
	khung := `{"data":"`
	than := khung + b64(10000) + `"}`
	co := MeasureBody([]byte(than))
	if co.Chars != int64(len(khung)+2) {
		t.Errorf("thân chỉ có ảnh còn %d ký tự chữ, muốn %d", co.Chars, len(khung)+2)
	}
	if co.Chars < 0 || co.Bytes < 0 {
		t.Errorf("số đo âm: %+v", co)
	}
}

// TestManhBase64GiuaChuKhongBiTru là ca đã trừ oan trên dữ liệu thật.
//
// Một mã ngẫu nhiên kiểu URL-safe nằm giữa câu chữ có dấu gạch dưới, nên phép
// quét cắt nó thành một mảnh thuần base64 dài 262 ký tự và ăn mất 262 trong
// 218.245 ký tự chữ của lượt đó. Mảnh ấy KHÔNG được kẹp giữa hai dấu ngoặc
// kép, và đó chính là dấu hiệu phân biệt nó với một tệp đính kèm thật.
func TestManhBase64GiuaChuKhongBiTru(t *testing.T) {
	manh := b64(300)
	than := `{"text":"token la ` + manh + `_` + manh + ` het"}`
	if co := MeasureBody([]byte(than)); co.AttachmentChars != 0 {
		t.Errorf("trừ oan %d ký tự của một mã nằm giữa chữ", co.AttachmentChars)
	}
	// Và cùng chuỗi ấy khi nó là TRỌN giá trị thì phải bị trừ.
	tron := `{"data":"` + manh + `"}`
	if co := MeasureBody([]byte(tron)); co.AttachmentChars != int64(len(manh)) {
		t.Errorf("chuỗi trọn giá trị trừ %d, muốn %d", co.AttachmentChars, len(manh))
	}
}
