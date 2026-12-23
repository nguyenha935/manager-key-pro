package tokens

import (
	"math"
	"strings"
	"testing"
)

// Bộ kiểm này canh ĐỘ CHÍNH XÁC của phép ước lượng, không canh nhánh nào chạy.
//
// Bộ kiểm cũ có ba hàm chạm tới ước lượng và không hàm nào canh con số. Nặng
// nhất là một phép kiểm VÒNG TRÒN: nó khẳng định 4000 ký tự ra 1000 token, tức
// kiểm hằng 4,0 đối chiếu với chính nó. Đổi hằng sang gần sự thật hơn là nó đỏ,
// dù con số đã đúng hơn.
//
// Nguyên liệu để kiểm thật đã nằm sẵn trong kho mã từ đầu: testdata/frames giữ
// khung thật kèm CHÍNH lời khai token của nhà cung cấp trong các khung ấy. Nội
// dung đã thay bằng ký tự giả cùng độ dài, nên phép đếm ký tự vẫn đúng.

// TestKhungMauNoiRoTyLeThatCuaChung ĐO kho mẫu và ghi con số ra, thay cho một
// lời khẳng định không đứng vững.
//
// Bản đầu định canh thẳng "ước lượng phải sát lời khai thật trên kho mẫu". Đo rồi
// thì không canh được: kho này cho 1,29 ký tự một token, còn các dòng chốt
// thật trên hệ đang chạy cho 2,80. Kho không hỏng — bộ trích giữ đúng độ dài
// bằng cách thay từng ký tự thành 'x' — nó chỉ LỆCH: 62 mẫu nghiêng hẳn về các
// phản hồi nhiều lời gọi công cụ, và JSON tham số tokenise dày hơn văn xuôi
// nhiều.
//
// Nới ngưỡng cho vừa kho mẫu sẽ biến phép kiểm thành thứ luôn xanh. Nên phép
// canh độ chính xác THẬT nằm ở scripts/verify-prod, đo liên tục trên dữ liệu
// thật; ở đây chỉ ghi lại con số của kho để một thay đổi lặng lẽ trong bộ trích
// mẫu không trôi qua mà không ai thấy.
func TestKhungMauNoiRoTyLeThatCuaChung(t *testing.T) {
	var chars, tokensThat int64
	eachFixture(t, func(t *testing.T, path, sourceFormat, mode string) {
		played := replayFile(t, path, sourceFormat)
		thatSu := visibleOutput(played)
		if played.servedChars <= 0 || thatSu <= 0 {
			t.Skip("mẫu này không có cả hai vế để đối chiếu")
		}
		chars += played.servedChars
		tokensThat += thatSu
	})
	if tokensThat == 0 {
		t.Skip("không mẫu nào có đủ hai vế")
	}
	thuc := float64(chars) / float64(tokensThat)
	t.Logf("kho mẫu: %d ký tự, %d token ra thật, tỷ lệ %.3f ký tự một token", chars, tokensThat, thuc)
	if !usableRatio(thuc) {
		t.Fatalf("tỷ lệ của kho mẫu là %.3f, nằm ngoài khoảng tin được [%.0f, %.0f]: "+
			"bộ trích mẫu đã đổi cách giữ độ dài", thuc, minCharsPerToken, maxCharsPerToken)
	}
}

// TestUocLuongDungBangSoKyTuChiaTyLe canh cơ chế, và canh được vì nó không dùng
// một hằng số nào của mã sản phẩm làm đáp án.
func TestUocLuongDungBangSoKyTuChiaTyLe(t *testing.T) {
	for _, c := range []struct {
		chars int64
		ratio float64
		muon  int64
	}{
		{chars: 4000, ratio: 2.5, muon: 1600},
		{chars: 4000, ratio: 5.0, muon: 800},
		{chars: 999, ratio: 3.0, muon: 333},
		{chars: 1, ratio: 40, muon: 1},
	} {
		if got := estimateFromChars(c.chars, c.ratio); got != c.muon {
			t.Errorf("%d ký tự chia %.1f ra %d, muốn %d", c.chars, c.ratio, got, c.muon)
		}
	}
}

// TestHaiChieuDungHaiTyLeKhacNhau là lỗi gốc của mục này: bản trước dùng ĐÚNG
// MỘT hằng cho cả hai chiều, trong khi hai chiều lệch nhau gần gấp đôi.
func TestHaiChieuDungHaiTyLeKhacNhau(t *testing.T) {
	got := Reconcile(ReconcileInput{
		ServedChars:  6000,
		RequestChars: 6000,
		SourceFormat: "openai",
		Ratio:        Ratios{Input: 6, Output: 2},
	})
	if got.Shape.UncachedInput == got.Shape.Output {
		t.Fatalf("cùng 6000 ký tự mà hai chiều ra cùng một số %d, tức chỉ một tỷ lệ được dùng",
			got.Shape.Output)
	}
	if got.Shape.UncachedInput != 1000 {
		t.Errorf("token vào = %d, muốn 1000", got.Shape.UncachedInput)
	}
	if got.Shape.Output != 3000 {
		t.Errorf("token ra = %d, muốn 3000", got.Shape.Output)
	}
}

// TestTyLeHongThiRoiVeMacDinh canh vế an toàn: một con số cấu hình hỏng không
// được làm hỏng lượt gọi, nó chỉ mất quyền ảnh hưởng.
func TestTyLeHongThiRoiVeMacDinh(t *testing.T) {
	for _, hong := range []Ratios{
		{Input: 0, Output: 0},
		{Input: -3, Output: 1e9},
		{Input: 0.001, Output: 900},
		{Input: math.NaN(), Output: math.Inf(1)},
	} {
		got := hong.Normalized()
		if got.Input != DefaultInputCharsPerToken || got.Output != DefaultOutputCharsPerToken {
			t.Fatalf("cặp hỏng %+v ra %+v, muốn rơi hẳn về mặc định", hong, got)
		}
		if got.Source != "" {
			t.Fatalf("cặp đã rơi về mặc định mà vẫn khai xuất xứ %q", got.Source)
		}
	}
}

// TestTyLeDungDuocThiGiuNguyen: vế ngược, để phép canh trên không nuốt số đúng.
func TestTyLeDungDuocThiGiuNguyen(t *testing.T) {
	in := Ratios{Input: 4.95, Output: 2.79, Source: "đo trên claude"}
	got := in.Normalized()
	if got != in {
		t.Fatalf("cặp dùng được %+v bị đổi thành %+v", in, got)
	}
}

// TestLyDoUocLuongNoiRoTyLeDaDung: một dòng đã ước lượng phải dựng lại được
// phép tính của chính nó.
func TestLyDoUocLuongNoiRoTyLeDaDung(t *testing.T) {
	got := Reconcile(ReconcileInput{
		ServedChars:  4000,
		RequestChars: 8000,
		SourceFormat: "openai",
		Ratio:        Ratios{Input: 5, Output: 2.5, Source: "đo trên openai"},
	})
	if got.Source != SourceEstimated {
		t.Fatalf("nguồn = %q, muốn estimated", got.Source)
	}
	if got.Shape.Output != 1600 {
		t.Fatalf("token ra = %d, muốn 1600 (4000 chia 2,5)", got.Shape.Output)
	}
	for _, phai := range []string{"2.50", "5.00", "đo trên openai"} {
		if !strings.Contains(got.Note, phai) {
			t.Fatalf("lý do %q thiếu %q, tức không dựng lại được phép tính", got.Note, phai)
		}
	}
}

// TestChatLuongNoiCungMotChuyenVoiNguon canh hai cột thôi nói ngược nhau.
func TestChatLuongNoiCungMotChuyenVoiNguon(t *testing.T) {
	var u Usage
	u.Merge(`{"usage":{"prompt_tokens":20,"completion_tokens":5}}`)
	got := Reconcile(ReconcileInput{
		Usage:        u,
		RequestBytes: 500312,
		RequestChars: 500312,
		ServedChars:  40,
		SourceFormat: "openai",
	})
	if got.Source != SourceEstimated {
		t.Fatalf("nguồn = %q, muốn estimated", got.Source)
	}
	if got.Shape.Quality == QualityComplete {
		t.Fatal("nguồn nói là ước lượng mà chất lượng vẫn nói hoàn chỉnh, đúng cái lỗi vừa sửa")
	}
	if got.Shape.Quality != QualityEstimated {
		t.Fatalf("chất lượng = %q, muốn estimated", got.Shape.Quality)
	}
}

// visibleOutput là số token ra NHÌN THẤY ĐƯỢC của một mẫu, tức đúng đại lượng
// mà phép ước lượng từ số ký tự thay thế.
//
// Phải trừ phần suy luận. Họ Anthropic gộp token suy luận vào output_tokens,
// còn phần chữ suy luận KHÔNG đi ra như nội dung nên ContentChars không đếm nó.
// So thẳng số ký tự đã phục vụ với output_tokens là so hai đại lượng khác nhau,
// và trên kho mẫu này nó cho tỷ lệ 1,43 ký tự một token, thấp một cách vô lý.
// Đường chốt tiền thật không mắc lỗi ấy: Classify tách phần suy luận ra trước.
func visibleOutput(played replayResult) int64 {
	shape := Classify(Raw{
		Input:      played.usage.Input,
		Output:     played.usage.Output,
		Reasoning:  played.usage.Reasoning,
		CacheRead:  played.usage.CacheRead,
		CacheWrite: played.usage.CacheWrite,
		Total:      played.usage.Total,
	}, ConventionOf(played.usage, "", ""))
	return shape.Output
}
