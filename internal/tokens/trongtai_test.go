package tokens

import "testing"

// TỔNG NHÀ CUNG CẤP KHAI PHÂN XỬ QUY ƯỚC.
//
// Bộ số trong bộ kiểm này là bộ số THẬT, chép từ năm lượt trên bản đang phục vụ
// đã bị tính thành miễn phí: credential mang nhãn claude:apikey nhưng trỏ vào
// một cổng trả khuôn OpenAI, nên prompt_tokens đã gồm phần đệm mà quy ước độc
// lập lại cộng phần đệm thêm một lần nữa.

// TestTrongTaiSuaCaMienPhiThat: đúng bộ số của lượt 652598c2.
//
// Nhà cung cấp khai tổng 100.256. Quy ước theo tên đòi 195.601, tức lệch đúng
// bằng phần đệm 95.345. Trước khi có trọng tài, bộ số bị coi là tự mâu thuẫn,
// mọi khoản về 0 và lượt ấy không tính được một đồng nào.
func TestTrongTaiSuaCaMienPhiThat(t *testing.T) {
	raw := Raw{Input: 98551, Output: 1705, CacheRead: 95345, Total: 100256}

	conv, doi := ArbitrateByTotal(raw, ConventionIndependent)
	if !doi || conv != ConventionSubset {
		t.Fatalf("trọng tài không phân xử: đổi=%v quy ước=%q", doi, conv)
	}

	shape := Classify(raw, conv)
	if shape.Quality != QualityComplete {
		t.Errorf("chất lượng %q, muốn complete", shape.Quality)
	}
	// Ba con số này khớp ĐÚNG lời khai của máy chủ cho lượt ấy: 3.206 / 1.705.
	if shape.UncachedInput != 3206 {
		t.Errorf("token vào tươi %d, muốn 3206", shape.UncachedInput)
	}
	if shape.CacheRead != 95345 {
		t.Errorf("đệm đọc %d, muốn 95345", shape.CacheRead)
	}
	if shape.Output != 1705 {
		t.Errorf("token ra %d, muốn 1705", shape.Output)
	}
	if shape.Unclassified != 0 {
		t.Errorf("còn %d token không phân loại, tức còn %d token không tính được tiền",
			shape.Unclassified, shape.Unclassified)
	}
	if shape.Total != 100256 {
		t.Errorf("tổng %d, muốn đúng tổng nhà cung cấp khai 100256", shape.Total)
	}
}

// TestTrongTaiSuaCaMienPhiThatLuotNho: lượt 06b62a1f, cùng lớp lỗi, phần đệm
// chỉ 113 token. Giữ cả hai để một bản vá chỉ đúng với phần đệm lớn không lọt.
func TestTrongTaiSuaCaMienPhiThatLuotNho(t *testing.T) {
	raw := Raw{Input: 89946, Output: 1824, CacheRead: 113, Total: 91770}

	conv, doi := ArbitrateByTotal(raw, ConventionIndependent)
	if !doi || conv != ConventionSubset {
		t.Fatalf("trọng tài không phân xử: đổi=%v quy ước=%q", doi, conv)
	}
	shape := Classify(raw, conv)
	if shape.Quality != QualityComplete || shape.Unclassified != 0 {
		t.Fatalf("chất lượng %q, không phân loại %d", shape.Quality, shape.Unclassified)
	}
	if shape.UncachedInput != 89833 || shape.CacheRead != 113 || shape.Output != 1824 {
		t.Errorf("khoản sai: vào %d, đệm %d, ra %d; muốn 89833 / 113 / 1824",
			shape.UncachedInput, shape.CacheRead, shape.Output)
	}
}

// TestTrongTaiIMKhiQuyUocDaKhop là vế ĐỐI CHỨNG, và thiếu nó thì một trọng tài
// đổi quy ước bừa vẫn làm hai bộ kiểm trên xanh.
//
// Đây là nhà cung cấp Anthropic thật: phần đệm nằm NGOÀI token vào, nên tổng
// khai đúng bằng vào cộng đệm cộng ra. Trọng tài phải im.
func TestTrongTaiIMKhiQuyUocDaKhop(t *testing.T) {
	raw := Raw{Input: 1000, Output: 100, CacheRead: 500, Total: 1600}

	conv, doi := ArbitrateByTotal(raw, ConventionIndependent)
	if doi {
		t.Fatalf("trọng tài đổi quy ước sang %q trong khi quy ước cũ đã khớp tổng", conv)
	}
	shape := Classify(raw, conv)
	if shape.UncachedInput != 1000 || shape.CacheRead != 500 {
		t.Errorf("khoản sai: vào %d, đệm %d; muốn 1000 / 500", shape.UncachedInput, shape.CacheRead)
	}
}

// TestTrongTaiIMKhiKHONGKhaiTong: không có tổng thì không có trọng tài.
//
// Đây là khuôn thứ hai đang chạy thật, đo được trên log gốc: input_tokens,
// output_tokens, cached_tokens, cache_write_tokens và KHÔNG có total_tokens.
// Với khuôn ấy đẳng thức của quy ước là câu trả lời duy nhất, nên trọng tài
// phải im thay vì chọn bừa một quy ước.
//
// ĐỘ CHẶT, nói ra để không ai tưởng quá: hành vi này được HAI chỗ bảo đảm, là
// đường tắt đầu hàm và chính vòng lặp, vì không khai tổng thì không ứng viên
// nào khớp con số 0. Đo bằng đột biến: bỏ đường tắt thì bộ kiểm này VẪN XANH.
// Nó canh hành vi, không canh một dòng cụ thể.
func TestTrongTaiIMKhiKHONGKhaiTong(t *testing.T) {
	raw := Raw{Input: 98551, Output: 1705, CacheRead: 95345}

	if _, doi := ArbitrateByTotal(raw, ConventionIndependent); doi {
		t.Fatal("trọng tài phân xử trong khi nhà cung cấp không khai tổng nào")
	}
}

// TestTrongTaiIMKhiHaiUngVienKHACHinhDang: hai quy ước cùng khớp tổng mà cho
// HAI hình dạng khác nhau thì giữ nguyên quy ước theo nhà cung cấp.
//
// Bộ số dựng đúng vào ranh giới: phần đệm bằng phần suy luận, nên quy ước độc
// lập và quy ước suy luận tách rời đòi cùng một tổng 1.150, trong khi quy ước
// đang giữ đòi 1.100 nên trọng tài có quyền lên tiếng. Nhưng hai ứng viên chia
// khoản khác nhau: một cái để 1.000 token vào tươi, cái kia để 950. Chọn bừa
// một trong hai là đổi số tiền của lượt ấy mà không có gì chứng minh.
//
// Vế đối chứng này đắt hơn nó trông: bản đầu của trọng tài đếm SỐ TÊN khớp, và
// nếu chỉ sửa thành "cứ nhận ứng viên đầu tiên" thì hai bộ kiểm dùng số thật ở
// trên vẫn xanh.
func TestTrongTaiIMKhiHaiUngVienKHACHinhDang(t *testing.T) {
	raw := Raw{Input: 1000, Output: 100, CacheRead: 50, Reasoning: 50, Total: 1150}

	a, _ := expectedTotal(raw, ConventionIndependent)
	b, _ := expectedTotal(raw, ConventionSeparateReasoning)
	if a != raw.Total || b != raw.Total {
		t.Fatalf("bộ kiểm dựng sai: hai ứng viên đòi %d và %d, muốn cả hai bằng %d",
			a, b, raw.Total)
	}
	if cungKhoan(Classify(raw, ConventionIndependent), Classify(raw, ConventionSeparateReasoning)) {
		t.Fatal("bộ kiểm dựng sai: hai ứng viên lại cho cùng hình dạng")
	}

	if conv, doi := ArbitrateByTotal(raw, ConventionSubset); doi {
		t.Fatalf("trọng tài chọn %q trong khi hai ứng viên chia khoản khác nhau", conv)
	}
}
