package tokens

import (
	"strings"
	"testing"
)

// PHÉP ĐẾM THÂN PHẢI TÁCH ĐƯỢC PHẦN XIN ĐỆM.
//
// Không có con số này thì đường tự đếm chỉ nói được một cục tổng, nên nó không
// đối chiếu được với lời khai theo TỪNG KHOẢN. Một lời khai cộng đệm hai lần
// lệch đúng bằng phần đệm, nên phép so chỉ dựa trên tổng không chỉ ra được nó.
//
// Bộ kiểm này gọi MeasureBody thật. Bộ kiểm ở duongduphong_test.go truyền thẳng
// số ký tự đệm vào ReconcileInput, nên nó KHÔNG canh phép đếm này: đo bằng đột
// biến, bỏ hẳn phép tách trong MeasureBody mà bộ kiểm kia vẫn xanh.

func TestDemThanTachDuocPhanXinDem(t *testing.T) {
	// Điểm cắt nằm sau khối đầu, nên khối đầu là phần được đệm.
	//
	// Chữ phải có DẤU CÁCH: một chuỗi 300 ký tự a b c liền nhau là 300 ký tự
	// base64 hợp lệ, nên chính phép trừ đính kèm ăn mất nó và bộ kiểm đo ra 23
	// ký tự đệm. Bản đầu của bộ kiểm này dính đúng bẫy ấy.
	truoc := strings.Repeat("xin chao ", 40)
	sau := strings.Repeat("tam biet ", 12)
	body := []byte(`{"system":[{"text":"` + truoc + `","cache_control":{"type":"ephemeral"}}],` +
		`"messages":[{"text":"` + sau + `"}]}`)

	got := MeasureBody(body)
	if !got.HasCacheControl {
		t.Fatal("thân có cache_control mà phép đếm nói không")
	}
	if got.CachedChars < 300 {
		t.Errorf("phần xin đệm %d ký tự, phải từ 300 trở lên", got.CachedChars)
	}
	if got.CachedChars >= got.Chars {
		t.Errorf("phần xin đệm %d không được bằng hoặc hơn cả thân %d",
			got.CachedChars, got.Chars)
	}
}

// TestDemThanKhongXinDemThiKhongBiaRa là vế đối chứng.
func TestDemThanKhongXinDemThiKhongBiaRa(t *testing.T) {
	body := []byte(`{"messages":[{"text":"` + strings.Repeat("a", 400) + `"}]}`)

	got := MeasureBody(body)
	if got.HasCacheControl {
		t.Error("thân không xin đệm mà phép đếm nói có")
	}
	if got.CachedChars != 0 {
		t.Errorf("phần xin đệm %d, muốn 0", got.CachedChars)
	}
}

// TestDemThanLayDiemCatCuoi: nhiều điểm cắt thì phần được đệm là tiền tố DÀI
// NHẤT, vì mỗi điểm cắt mở rộng phần được đệm. Đo được 4 điểm cắt trên mỗi thân
// thật, nên lấy điểm đầu là bỏ mất gần hết phần đệm.
func TestDemThanLayDiemCatCuoi(t *testing.T) {
	khoi := func(n int) string {
		return `{"text":"` + strings.Repeat("a", n) + `","cache_control":{"type":"ephemeral"}}`
	}
	body := []byte(`{"system":[` + khoi(200) + `,` + khoi(200) + `],` +
		`"messages":[{"text":"` + strings.Repeat("b", 50) + `"}]}`)

	got := MeasureBody(body)
	if got.CachedChars < 400 {
		t.Errorf("phần xin đệm %d, phải từ 400 trở lên vì điểm cắt cuối nằm sau cả hai khối",
			got.CachedChars)
	}
}

// TestDemThanTruDinhKemTrongPhanDem: một ảnh dán trước điểm cắt không được biến
// thành hàng vạn token đệm không tồn tại. Cùng lý lẽ đã có cho phần Chars.
func TestDemThanTruDinhKemTrongPhanDem(t *testing.T) {
	anh := strings.Repeat("QUJD", 200) // 800 ký tự base64 liền, dài hơn ngưỡng 256
	body := []byte(`{"system":[{"data":"` + anh + `","cache_control":{"type":"ephemeral"}}],` +
		`"messages":[{"text":"` + strings.Repeat("b", 50) + `"}]}`)

	got := MeasureBody(body)
	if got.AttachmentChars < 800 {
		t.Fatalf("bộ kiểm dựng sai: phép quét chỉ trừ %d ký tự đính kèm", got.AttachmentChars)
	}
	if got.CachedChars > 200 {
		t.Errorf("phần xin đệm %d ký tự, tức phép đếm vẫn tính cả ảnh dán vào phần đệm",
			got.CachedChars)
	}
}
