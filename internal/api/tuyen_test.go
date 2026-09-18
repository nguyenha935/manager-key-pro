package api

import (
	"strings"
	"testing"
)

// duongMayChuGiuRieng là những đường dẫn máy chủ khai tuyến TĨNH của chính nó
// dưới /plugins/:id/, nên plugin KHÔNG được khai tuyến trùng.
//
// Đo trên nguồn máy chủ ở mốc v7.3.7, tệp internal/api/server_management.go:
//
//	mgmt.GET   ("/plugins/:id")            liệt kê một plugin
//	mgmt.PUT   ("/plugins/:id/config")     đọc và ghi cấu hình plugin
//	mgmt.PUT   ("/plugins/:id/enabled")    bật tắt plugin
//	mgmt.GET   ("/plugins/:id/quota")      hạn mức plugin, ĐÒI auth_index
//	mgmt.POST  ("/plugins/:id/quota")
//	mgmt.DELETE("/plugins/:id/quota")
//	mgmt.POST  ("/plugins/:id/quota/reset")
//
// Tuyến tĩnh của máy chủ THẮNG tuyến plugin khai. Một tuyến plugin trùng đường
// dẫn không bao giờ được gọi tới, và nó KHÔNG hỏng ồn ào: máy chủ trả lời bằng
// hàm của chính nó. Đo trên bản chạy thật trước bản này, 12 lần trong 2 giờ:
//
//	400 | GET "/v0/management/plugins/manager-key-pro/quota"
//
// tức câu "auth_index is required" của máy chủ, không phải của plugin. Trên
// màn hình nó thành mọi hàng credential hiện "Không dò được".
//
// PHÉP KIỂM NÀY TỒN TẠI VÌ GATE GIAO DIỆN KHÔNG THẤY ĐƯỢC CHUYỆN ẤY.
// scripts/uicheck chạy trên cmd/mkpdev, và mkpdev phục vụ bảng tuyến của
// plugin trực tiếp, không có máy chủ đứng trước. Va chạm tuyến chỉ tồn tại khi
// có máy chủ, nên gate ấy xanh trong khi bản thật hỏng suốt.
var duongMayChuGiuRieng = []string{
	"/config",
	"/enabled",
	"/quota",
	"/quota/reset",
}

// KHÔNG TUYẾN NÀO CỦA PLUGIN ĐƯỢC ĐỤNG VÀO ĐƯỜNG MÁY CHỦ GIỮ RIÊNG.
//
// Canh cả TIỀN TỐ, không chỉ đường dẫn bằng nhau: máy chủ đã có /quota và
// /quota/reset, nên một tuyến /quota/probe của plugin hôm nay chạy được nhưng
// nằm đúng chỗ máy chủ đang mở rộng. Giữ cả nhánh sạch là cách duy nhất không
// phải dò lại sau mỗi bản mới của máy chủ.
func TestKhongTuyenNaoDungVaoDuongMayChuGiuRieng(t *testing.T) {
	for _, r := range Routes(nil) {
		for _, giu := range duongMayChuGiuRieng {
			nhanh := r.Path == giu || strings.HasPrefix(r.Path, giu+"/")
			if nhanh {
				t.Errorf("tuyến %s %q nằm trên nhánh %q mà máy chủ giữ riêng:"+
					" tuyến tĩnh của máy chủ thắng, nên tuyến này không bao"+
					" giờ được gọi tới và cũng không báo lỗi gì",
					r.Method, r.Path, giu)
			}
		}
	}
}

// Bảng tuyến không được có hai hàng cùng phương thức và cùng đường dẫn.
//
// lookup() dựng map theo "method path", nên hàng sau lặng lẽ ghi đè hàng
// trước: một tuyến biến mất mà không một dòng lỗi nào.
func TestKhongCoTuyenTrungNhau(t *testing.T) {
	thay := map[string]int{}
	for _, r := range Routes(nil) {
		thay[r.Method+" "+r.Path]++
	}
	for khoa, n := range thay {
		if n > 1 {
			t.Errorf("tuyến %q khai %d lần: hàng sau ghi đè hàng trước trong"+
				" bảng tra, nên một trong hai không bao giờ chạy", khoa, n)
		}
	}
}
