package tokens

import "testing"

// KHÔNG TÍNH ĐƯỢC Ở ĐƯỜNG NÀY THÌ PHẢI SANG ĐƯỜNG KHÁC.
//
// Ba đường đếm cùng tồn tại, nhưng trước đợt này chỉ đường lời khai được dùng
// để tính tiền; hai đường còn lại chỉ để so sánh. Nên một lời khai tự mâu thuẫn
// làm lượt ấy miễn phí, dù thân request và số chữ đã gửi vẫn đo được.

// TestLoiKhaiTuMauThuanThiSangDuongTuDem dựng đúng hình dạng đã gặp thật: nhà
// cung cấp khai một con số tổng mà không khai khoản nào.
func TestLoiKhaiTuMauThuanThiSangDuongTuDem(t *testing.T) {
	// BỘ SỐ DỰNG ĐÚNG VÀO NHÁNH TRỌNG TÀI KHÔNG CỨU ĐƯỢC.
	//
	// Tổng khai 1.000 nhỏ hơn mọi đẳng thức: tập con đòi 1.100, độc lập đòi
	// 1.600, suy luận tách rời đòi 1.100. Không quy ước nào khớp nên trọng tài
	// im, và Classify dồn cả tổng vào khoản không phân loại. Đó là lúc cần
	// đường dự phòng.
	//
	// ServedChars phải NHỎ so với token ra đã khai, nếu không phép kiểm chéo
	// chiều ra ước lượng lại rồi XOÁ raw.Total, và bộ số hoá ra hợp lệ. Bản đầu
	// của bộ kiểm này đặt 6.000 chữ cho 100 token ra nên nó đo một ca khác hẳn
	// ca nó nói, và đó là cách nó tự bắt lỗi.
	in := ReconcileInput{
		Usage: Usage{
			HaveInput: true, HaveOutput: true,
			Input: 1000, Output: 100, CacheRead: 500, Total: 1000,
		},
		RequestChars: 350000,
		ServedChars:  1000,
		Provider:     "claude",
	}

	raw := Raw{Input: 1000, Output: 100, CacheRead: 500, Total: 1000}
	truoc := Classify(raw, ConventionIndependent)
	if truoc.Quality != QualityInconsistent || truoc.Unclassified != 1600 {
		t.Fatalf("bộ kiểm dựng sai: chất lượng %q, không phân loại %d",
			truoc.Quality, truoc.Unclassified)
	}
	if truoc.UncachedInput+truoc.CacheRead+truoc.Output != 0 {
		t.Fatalf("bộ kiểm dựng sai: lời khai vẫn phân loại được khoản")
	}
	if _, doi := ArbitrateByTotal(raw, ConventionIndependent); doi {
		t.Fatalf("bộ kiểm dựng sai: trọng tài cứu được ca này nên nó chưa cần đường dự phòng")
	}

	got := Reconcile(in)
	if got.Source != SourceEstimated {
		t.Errorf("nguồn %q, muốn estimated: lời khai không dùng được thì phải sang đường tự đếm",
			got.Source)
	}
	if got.Shape.Unclassified != 0 {
		t.Errorf("còn %d token không phân loại, tức còn ngần ấy token không tính được tiền",
			got.Shape.Unclassified)
	}
	if got.Shape.UncachedInput <= 0 || got.Shape.Output <= 0 {
		t.Errorf("đường tự đếm trả vào %d ra %d, cả hai phải lớn hơn 0",
			got.Shape.UncachedInput, got.Shape.Output)
	}
	if got.Note == "" {
		t.Error("đổi đường mà không ghi lý do thì người vận hành không biết con số đến từ đâu")
	}
}

// TestKhaiTongLonHonThiGiuLoiKhai là vế ĐỐI CHỨNG, và thiếu nó thì một bản vá
// "cứ inconsistent là ước lượng lại" vẫn làm bộ kiểm trên xanh.
//
// Ca này khác hẳn: nhà cung cấp khai đủ khoản, chỉ khai thêm một phần dư không
// nói thuộc khoản nào. Các khoản ấy là số THẬT, và vứt chúng đi để lấy một con
// số ước lượng là đổi số đúng thành số đoán.
func TestKhaiTongLonHonThiGiuLoiKhai(t *testing.T) {
	in := ReconcileInput{
		Usage: Usage{
			HaveInput: true, HaveOutput: true,
			Input: 1000, Output: 100, Total: 1300,
		},
		RequestChars: 350000,
		// Giữ NHỎ so với 100 token ra đã khai, để phép kiểm chéo chiều ra không
		// ước lượng lại: nó sẽ xoá raw.Total và biến ca này thành ca khác.
		ServedChars: 1000,
		Provider:    "claude",
	}

	got := Reconcile(in)
	if got.Shape.UncachedInput != 1000 || got.Shape.Output != 100 {
		t.Errorf("khoản bị thay: vào %d ra %d, muốn giữ đúng lời khai 1000 / 100",
			got.Shape.UncachedInput, got.Shape.Output)
	}
	if got.Shape.Unclassified != 200 {
		t.Errorf("phần dư %d, muốn 200: nó là token thật mà chưa biết thuộc khoản nào",
			got.Shape.Unclassified)
	}
	if got.Source != SourceUpstream {
		t.Errorf("nguồn %q, muốn upstream: không con số nào bị thay", got.Source)
	}
}
