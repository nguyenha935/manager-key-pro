package core

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestMotLoatXinChiChayThemMotLuot: CPA nạp lại cấu hình từng loạt. Các lời xin tới giữa một
// lượt đang chạy gộp thành đúng một lượt nữa, chạy sau lời xin cuối và không chồng lên nhau.
func TestMotLoatXinChiChayThemMotLuot(t *testing.T) {
	d := đờiMới()
	defer d.đóng(closeWait)
	var đangChạy, chồng, lượt, cấuHình, thấy atomic.Int64
	vào, đi := make(chan struct{}), make(chan struct{})
	việc := func(context.Context) {
		if đangChạy.Add(1) > 1 {
			chồng.Add(1)
		}
		thấy.Store(cấuHình.Load())
		if lượt.Add(1) == 1 {
			close(vào)
			<-đi
		}
		đangChạy.Add(-1)
	}
	d.chạyGộp("làm tươi", việc)
	<-vào
	for i := range 5 {
		cấuHình.Store(int64(i + 1))
		d.chạyGộp("làm tươi", việc)
	}
	// Việc tên khác không phải chờ.
	khác := make(chan struct{})
	d.chạyGộp("việc khác", func(context.Context) { close(khác) })
	<-khác
	close(đi)
	d.việc.Wait()
	if n := lượt.Load(); n != 2 || chồng.Load() != 0 {
		t.Errorf("năm lời xin giữa một lượt thành %d lượt, %d lần chồng nhau; muốn 2 và 0", n, chồng.Load())
	}
	if thấy.Load() != 5 {
		t.Errorf("lượt cuối đọc bản cấu hình %d, muốn bản 5", thấy.Load())
	}
	// Nhả tên khi xong: lời xin sau đó vẫn chạy.
	d.chạyGộp("làm tươi", việc)
	d.việc.Wait()
	if lượt.Load() != 3 {
		t.Error("lời xin sau khi việc đã xong không chạy")
	}
}

// TestViecGopHoangLoanVanNhaTen: một lượt hoảng loạn không khoá tên việc mãi mãi.
func TestViecGopHoangLoanVanNhaTen(t *testing.T) {
	d := đờiMới()
	defer d.đóng(closeWait)
	d.chạyGộp("hỏng", func(context.Context) { panic("thử") })
	d.việc.Wait()
	xong := make(chan struct{})
	d.chạyGộp("hỏng", func(context.Context) { close(xong) })
	select {
	case <-xong:
	case <-time.After(5 * time.Second):
		t.Fatal("việc không bao giờ chạy lại được sau một lần hoảng loạn")
	}
}

// TestNapLaiCauHinhKhongDoTyLe đọc mã nguồn, vì chạy thật thì lượt làm tươi gọi ra mạng: mọi
// lời nạp lại phải đi qua lối gộp, và phép đo tỷ lệ token (đọc cả sổ chốt) chỉ có ở vòng
// làm tươi, thứ mỗi đời chỉ bật một lần.
func TestNapLaiCauHinhKhongDoTyLe(t *testing.T) {
	đọc := func(tệp string) string {
		mã, err := os.ReadFile(tệp)
		if err != nil {
			t.Fatal(err)
		}
		return string(mã)
	}
	app, cổng := đọc("app.go"), đọc("handlers.go")
	if !strings.Contains(thânHàm(t, cổng, "Reconfigure"), "làmTươi(") || strings.Count(app+cổng, "a.firstRefresh") != 1 ||
		!strings.Contains(thânHàm(t, app, "làmTươi"), "chạyGộp(") {
		t.Error("có lượt làm tươi không đi qua chạyGộp")
	}
	if vòng := thânHàm(t, app, "refreshLoop"); strings.Count(vòng, "a.measureRatios()") != strings.Count(app, "a.measureRatios()") {
		t.Error("phép đo tỷ lệ token chạy ngoài vòng làm tươi")
	}
}
