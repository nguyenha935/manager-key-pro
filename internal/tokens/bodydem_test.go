package tokens

import (
	"strings"
	"testing"
)

// PHÉP ĐẾM THÂN CHỈ TRẢ LỜI "THÂN CÓ XIN ĐỆM HAY KHÔNG", không trả lời "phần
// đệm bằng bao nhiêu".
//
// Bản trước của đợt này còn cắt thân theo VỊ TRÍ điểm cắt đệm để đoán ra phần
// đệm. Con số ấy đã bị bỏ: điểm cắt cuối nằm ở 84 tới 87 phần trăm thân, nên nó
// đọc ra "gần hết thân là đệm" trong khi lời khai của nhà cung cấp nói khác
// hẳn, và nó không phải một phép đo mà là một phép đoán theo vị trí.
//
// Thứ đo được thật nằm ở khung usage, và bộ đọc usage giờ nhận đủ mọi tên đã
// quét thấy trên toàn bộ log.
func TestDemThanBaoDungCoXinDemHayKhong(t *testing.T) {
	co := []byte(`{"system":[{"text":"xin chao","cache_control":{"type":"ephemeral"}}]}`)
	if got := MeasureBody(co); !got.HasCacheControl {
		t.Error("thân có cache_control mà phép đếm nói không")
	}
	gemini := []byte(`{"cachedContent":"abc"}`)
	if got := MeasureBody(gemini); !got.HasCacheControl {
		t.Error("thân Gemini có cachedContent mà phép đếm nói không")
	}
	khong := []byte(`{"messages":[{"text":"` + strings.Repeat("a b ", 50) + `"}]}`)
	if got := MeasureBody(khong); got.HasCacheControl {
		t.Error("thân không xin đệm mà phép đếm nói có")
	}
}

// TestDemThanVanTruDinhKem: phần đính kèm dán base64 vẫn phải bị trừ khỏi số ký
// tự chữ. Đây là hành vi có từ trước và không được mất theo lần dọn này.
func TestDemThanVanTruDinhKem(t *testing.T) {
	anh := strings.Repeat("QUJD", 200)
	body := []byte(`{"data":"` + anh + `","text":"xin chao"}`)

	got := MeasureBody(body)
	if got.AttachmentChars < 800 {
		t.Errorf("chỉ trừ %d ký tự đính kèm, muốn từ 800", got.AttachmentChars)
	}
	if got.Chars > 60 {
		t.Errorf("còn %d ký tự chữ, tức ảnh dán vẫn bị tính là chữ", got.Chars)
	}
}
