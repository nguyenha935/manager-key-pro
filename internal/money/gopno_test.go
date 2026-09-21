package money

import "testing"

// HAI NGHĨA CÙNG VÀO MỘT CỘT THÌ PHẢI CỘNG, KHÔNG ĐƯỢC GHI ĐÈ.
//
// uncovered_micro mang hai chuyện khác nhau: phần tính được giá mà hạn mức hay
// ví không đủ, và phần không quy được về khoản nào nên chưa tính được giá. Ghi
// đè một trong hai là làm mất nửa số nợ, và số nợ là thứ duy nhất cho thấy tiền
// đã đi đâu.

func TestGopNoCongChuKhongGhiDe(t *testing.T) {
	no, lyDo := gopNo(500, "hạn mức không đủ và ví cũng không đủ", 300)
	if no != 800 {
		t.Errorf("nợ %d, muốn 800: hai phần nợ phải cộng lại", no)
	}
	if lyDo == ReasonUnclassified {
		t.Error("lý do cũ bị ghi đè, nên không ai biết còn một phần nợ nữa")
	}
	if lyDo != "hạn mức không đủ và ví cũng không đủ; "+ReasonUnclassified {
		t.Errorf("lý do %q, muốn nối cả hai", lyDo)
	}
}

func TestGopNoKhiChuaCoLyDoNao(t *testing.T) {
	no, lyDo := gopNo(0, "", 300)
	if no != 300 || lyDo != ReasonUnclassified {
		t.Errorf("nợ %d lý do %q, muốn 300 và đúng một lý do", no, lyDo)
	}
}

// TestGopNoKhongGhiBuaKhiKhongCoPhanDu là vế đối chứng: thiếu nó thì một hàm
// luôn nối thêm lý do vẫn làm hai bộ kiểm trên xanh, và mọi dòng chốt sẽ mang
// một lý do nợ trong khi không nợ đồng nào.
func TestGopNoKhongGhiBuaKhiKhongCoPhanDu(t *testing.T) {
	no, lyDo := gopNo(500, "hạn mức không đủ và ví cũng không đủ", 0)
	if no != 500 || lyDo != "hạn mức không đủ và ví cũng không đủ" {
		t.Errorf("nợ %d lý do %q, muốn giữ nguyên", no, lyDo)
	}
	if no, lyDo := gopNo(0, "", 0); no != 0 || lyDo != "" {
		t.Errorf("nợ %d lý do %q, muốn cả hai rỗng", no, lyDo)
	}
}
