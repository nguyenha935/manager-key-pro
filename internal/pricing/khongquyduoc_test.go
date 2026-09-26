package pricing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// PHẦN KHÔNG QUY ĐƯỢC VỀ KHOẢN NÀO PHẢI CÓ MỘT CON SỐ, dù không ai bị trừ.
//
// Cost cố ý bỏ qua khoản ấy, và điều đó đúng: thu tiền một khoản chưa biết là
// thu bừa. Nhưng bỏ qua rồi im lặng thì tiền biến mất không dấu vết. Đo trên
// bản đang phục vụ: 5 lượt, 574.882 token, giá 0, mà uncovered_micro cũng 0,
// nên sổ trả lời "tiền không thu được: 0" trong khi tiền thật đã mất.

func TestKhongQuyDuocThiCoConSoDeGhiNo(t *testing.T) {
	// Đơn vị của Rate là MICRO-CREDIT cho một triệu token, không phải đô: xem
	// perMtok, nó chia cho 1.000.000 rồi mới nhân hệ số. Bản đầu của bộ kiểm
	// này viết 3 và đòi 3.000.000, tức nó tự khai sai đơn vị chứ không phải mã
	// tính sai.
	rate := Rate{InputPerMtok: 3_000_000, OutputPerMtok: 15_000_000}
	shape := tokens.Shape{Unclassified: 1_000_000, Total: 1_000_000}

	if gia := Cost(shape, rate, 1); gia != 0 {
		t.Errorf("Cost thu %d cho một khoản chưa biết, muốn 0", gia)
	}
	no := UnclassifiedCost(shape, rate, 1)
	if no <= 0 {
		t.Fatal("không có con số nào để ghi nợ, nên tiền mất mà sổ vẫn báo 0")
	}
	// Một triệu token theo giá 3.000.000 micro một triệu token là 3.000.000.
	if no != 3_000_000 {
		t.Errorf("ghi nợ %d micro, muốn 3000000", no)
	}
}

// TestKhongCoPhanDuThiKhongGhiNoBua là vế đối chứng: thiếu nó thì một hàm trả
// bừa một con số dương vẫn làm bộ kiểm trên xanh.
func TestKhongCoPhanDuThiKhongGhiNoBua(t *testing.T) {
	rate := Rate{InputPerMtok: 3_000_000, OutputPerMtok: 15_000_000}
	shape := tokens.Shape{UncachedInput: 1000, Output: 100, Total: 1100}

	if no := UnclassifiedCost(shape, rate, 1); no != 0 {
		t.Errorf("ghi nợ %d micro cho một lượt đã phân loại xong hết", no)
	}
}

// TestModelMienPhiThiKhongGhiNo: gói miễn phí không sinh nợ.
func TestModelMienPhiThiKhongGhiNo(t *testing.T) {
	shape := tokens.Shape{Unclassified: 1_000_000, Total: 1_000_000}

	if no := UnclassifiedCost(shape, Rate{Free: true, InputPerMtok: 3_000_000}, 1); no != 0 {
		t.Errorf("ghi nợ %d micro cho model khai miễn phí", no)
	}
	if no := UnclassifiedCost(shape, Rate{PerCallCredit: 2, InputPerMtok: 3_000_000}, 1); no != 0 {
		t.Errorf("ghi nợ %d micro cho model tính theo lượt gọi, nơi token không định giá", no)
	}
}
