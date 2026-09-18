package core

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// VÒNG ĐỊNH KỲ CHỈ ĐƯỢC BẬT MỘT LẦN, VÀ CHỈ Ở MỘT CHỖ.
//
// Phép kiểm này đọc chính mã nguồn, vì thứ phải canh là một tính chất của cấu
// trúc mã chứ không của một lời gọi: Handlers.Reconfigure gọi
// `go h.App.firstRefresh()` mỗi lần máy chủ nạp lại cấu hình, nên một lời gọi
// `go a.xxxLoop()` nằm trần trong firstRefresh là rò một vòng mỗi lần nạp lại.
//
// Cái giá đã trả cho việc không có chốt này: khoảng 160 vòng dò hạn mức cùng
// chạy trên máy thật, 194 lần dò thất bại trong 180 giây trên đúng hai
// credential, tức 3.880 một giờ, trong khi một vòng năm phút chỉ cho 12. Vòng
// sáu giờ đã rò y như vậy từ lâu hơn nữa và không ai thấy, vì mọi việc nó làm
// đều có khoảng nghỉ riêng che mất.
func TestVòngĐịnhKỳChỉBậtMộtLầnVàChỉỞMộtChỗ(t *testing.T) {
	thân, err := os.ReadFile("app.go")
	if err != nil {
		t.Fatalf("đọc app.go: %v", err)
	}
	mã := string(thân)

	for _, vòng := range []string{"go a.refreshLoop()", "go a.quotaLoop()"} {
		if n := strings.Count(mã, vòng); n != 1 {
			t.Errorf("%q xuất hiện %d lần, muốn đúng 1: mỗi vòng phải có đúng"+
				" một chỗ bật", vòng, n)
		}
	}

	hàm := thânHàm(t, mã, "mởVòngĐịnhKỳ")
	if !strings.Contains(hàm, "sync.Once") && !strings.Contains(hàm, "Do(func()") {
		t.Error("mởVòngĐịnhKỳ không dùng sync.Once, nên gọi lại là bật thêm vòng")
	}
	for _, vòng := range []string{"go a.refreshLoop()", "go a.quotaLoop()"} {
		if !strings.Contains(hàm, vòng) {
			t.Errorf("%q không nằm trong mởVòngĐịnhKỳ, tức nó nằm ở một chỗ"+
				" có thể bị gọi lại", vòng)
		}
	}
}

// thânHàm cắt lấy thân một hàm cấp cao nhất, từ dòng khai tới dấu ngoặc đóng ở
// cột không.
func thânHàm(t *testing.T, mã, tên string) string {
	t.Helper()
	re := regexp.MustCompile(`(?m)^func \([^)]*\) ` + regexp.QuoteMeta(tên) + `\(`)
	loc := re.FindStringIndex(mã)
	if loc == nil {
		t.Fatalf("không tìm thấy hàm %s trong app.go", tên)
	}
	còn := mã[loc[0]:]
	if hết := strings.Index(còn, "\n}\n"); hết >= 0 {
		return còn[:hết]
	}
	return còn
}
