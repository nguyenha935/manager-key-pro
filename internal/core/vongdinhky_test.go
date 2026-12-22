package core

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// MỌI VIỆC NỀN CỦA LÕI PHẢI THUỘC MỘT ĐỜI.
//
// Phép kiểm này đọc chính mã nguồn, vì thứ phải canh là một tính chất của cấu
// trúc mã chứ không của một lời gọi. Hai cái giá đã trả cho một `go` trần:
//
//   - máy chủ nạp lại cấu hình là firstRefresh chạy lại, nên vòng bật trần rò
//     thêm một bộ mỗi lần: khoảng 160 vòng dò hạn mức cùng chạy trên máy thật,
//     3.880 lần dò thất bại một giờ trong khi một vòng chỉ cho 12;
//   - việc nền sống lâu hơn cơ sở dữ liệu của nó, và tắt plugin giữa lúc làm tươi
//     làm sập cả tiến trình CPA.
func TestViệcNềnPhảiThuộcMộtĐời(t *testing.T) {
	tệp, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	goTrần := regexp.MustCompile(`(?m)^\s*go .*$`)
	for _, tên := range tệp {
		if strings.HasSuffix(tên, "_test.go") || tên == "doi.go" {
			continue
		}
		mã, err := os.ReadFile(tên)
		if err != nil {
			t.Fatal(err)
		}
		for _, dòng := range goTrần.FindAllString(string(mã), -1) {
			t.Errorf("%s bật việc nền ngoài đời của plugin: %s", tên, strings.TrimSpace(dòng))
		}
	}
	mã, err := os.ReadFile("app.go")
	if err != nil {
		t.Fatal(err)
	}
	hàm := thânHàm(t, string(mã), "mởVòngĐịnhKỳ")
	if !strings.Contains(hàm, "vòng.Do(func()") {
		t.Error("mởVòngĐịnhKỳ không dùng sync.Once, nên gọi lại là bật thêm vòng")
	}
	for _, vòng := range []string{"a.refreshLoop", "a.quotaLoop", "a.staleLoop", "a.modelSourceLoop"} {
		if n := strings.Count(string(mã), vòng+")"); n != 1 || !strings.Contains(hàm, vòng+")") {
			t.Errorf("%s phải được bật đúng một chỗ, trong mởVòngĐịnhKỳ; thấy %d", vòng, n)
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
