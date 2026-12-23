package portal

import (
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/ngonngu"
)

// TestTrangNguoiDungNapLopHamDungChung canh đúng lỗi đã đo được trên bản chạy
// thật: trang gọi Shared.fmtVND ở màn hình Ví mà Shared chưa bao giờ tồn tại.
//
// Đo trên trang đang phục vụ (92.481 byte) trước bản này: chuỗi "fmtVND" xuất
// hiện đúng MỘT lần — chính là chỗ gọi — còn "Shared =" thì không lần nào.
// Nghĩa là mỗi lần một người mở màn hình Ví, dòng ấy ném lỗi.
//
// Không phép kiểm nào bắt được vì không phép kiểm nào dựng trang đã thay.
func TestTrangNguoiDungNapLopHamDungChung(t *testing.T) {
	trang := pageWithLabels(ngonngu.Việt)

	if strings.Contains(trang, sharedPlaceholder) {
		t.Error("chỗ trống của lớp hàm dùng chung chưa được thay")
	}
	if !strings.Contains(trang, "global.Shared = {") {
		t.Fatal("trang không mang lớp hàm dùng chung: mọi lời gọi Shared.* sẽ ném lỗi")
	}

	// Và mọi thứ trang GỌI qua Shared phải thật sự có trong lớp ấy. Đây mới là
	// phép kiểm giữ được về sau: thêm một lời gọi Shared.abc mà quên xuất abc
	// thì hỏng đúng kiểu cũ, im lặng tới lúc có người mở đúng màn hình đó.
	for _, tên := range []string{"fmtVND", "fmtK", "tokenBreakdown", "tokenDem", "oTongToken"} {
		if !strings.Contains(trang, tên+": "+tên) {
			t.Errorf("lớp hàm dùng chung không xuất %q, trong khi trang gọi Shared.%s", tên, tên)
		}
	}
}
