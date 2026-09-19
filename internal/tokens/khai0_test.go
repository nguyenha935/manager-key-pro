package tokens

import "testing"

// TestKhaiRaBangKhongVanBiKiemCheo: "khai 0" là khai hụt tệ nhất, không phải
// ngoại lệ.
//
// Vế gác cũ đòi raw.Output > 0, nên một nhà cung cấp khai output_tokens: 0 sau
// khi đã gửi hàng nghìn ký tự thì toàn bộ nhánh kiểm chéo không chạy và chiều
// ra MIỄN PHÍ. Đo trên dữ liệu thật: 20 dòng chốt có khai ra 0 trong khi đã
// phục vụ hơn 500 ký tự, tổng 250.719 ký tự.
func TestKhaiRaBangKhongVanBiKiemCheo(t *testing.T) {
	ra := Ratios{Input: 4, Output: 2}
	kq := Reconcile(ReconcileInput{
		Usage: Usage{
			Input: 1000, Output: 0,
			HaveInput: true, HaveOutput: true,
		},
		ServedChars:  5000,
		RequestChars: 4000,
		RequestBytes: 4000,
		SourceFormat: "claude",
		Provider:     "claude",
		Ratio:        ra,
	})
	if kq.Shape.Output <= 0 {
		t.Errorf("khai ra 0 với 5.000 ký tự đã phục vụ: Shape.Output = %d, phải lớn hơn 0",
			kq.Shape.Output)
	}
	// 5.000 ký tự chia 2 là 2.500 token; cho phép sai số của phép chia nguyên.
	if kq.Shape.Output < 2000 || kq.Shape.Output > 3000 {
		t.Errorf("Shape.Output = %d, muốn quanh 2.500", kq.Shape.Output)
	}
	if kq.Note == "" {
		t.Error("thay số liệu mà không để lại ghi chú")
	}
}

// TestChuVaiKyTuThiKhongUocLuong: dưới ngưỡng một token thì không đoán.
//
// Luồng đứt ngay sau khung mở đầu để lại vài ký tự, và ở đó không có gì chứng
// minh được một token nào. Đo trên dữ liệu thật: 948 dòng có 1-11 ký tự.
func TestChuVaiKyTuThiKhongUocLuong(t *testing.T) {
	kq := Reconcile(ReconcileInput{
		Usage:        Usage{Input: 100, Output: 0, HaveInput: true, HaveOutput: true},
		ServedChars:  9,
		RequestChars: 400,
		RequestBytes: 400,
		SourceFormat: "claude",
		Provider:     "claude",
		Ratio:        Ratios{Input: 4, Output: 2},
	})
	if kq.Shape.Output != 0 {
		t.Errorf("9 ký tự mà vẫn ước lượng %d token ra", kq.Shape.Output)
	}
}
