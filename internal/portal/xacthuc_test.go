package portal

import (
	"fmt"
	"testing"
)

// BA TUYẾN XÁC THỰC PHẢI BỊ ĐẾM LƯỢT.
//
// Trước bản này /auth/login, /auth/register và /auth/telegram không có trần
// nào, trong khi mỗi lượt đăng nhập chạy Argon2id m=64MiB. Đó là đường làm cạn
// bộ nhớ, không chỉ là đường dò mật khẩu.
func TestTuyenXacThucBiDemLuot(t *testing.T) {
	h := newHarness(t)
	h.set(settingPublicAuthRPM, "3")

	đếm := map[int]int{}
	for i := 0; i < 6; i++ {
		status, _ := h.call(h.client(), "POST", "/auth/login",
			map[string]string{"username": "khong-ton-tai", "password": "sai-mat-khau-dai"}, nil)
		đếm[status]++
	}
	if đếm[429] != 3 {
		t.Fatalf("bị chặn %d lượt, muốn 3: %v", đếm[429], đếm)
	}
	if đếm[401] != 3 {
		t.Errorf("có %d lượt tới được phép xác thực, muốn 3: %v", đếm[401], đếm)
	}
}

// Trần mặc định phải là một con số, không phải "không chặn".
func TestChuaDatGiThiVanChanTheoTranMacDinh(t *testing.T) {
	h := newHarness(t)
	bị := 0
	for i := 0; i < DefaultPublicAuthRPM+3; i++ {
		if status, _ := h.call(h.client(), "POST", "/auth/login",
			map[string]string{"username": "khong-ton-tai", "password": "sai-mat-khau-dai"},
			nil); status == 429 {
			bị++
		}
	}
	if bị != 3 {
		t.Errorf("chặn %d lượt, muốn 3 (trần mặc định %d)", bị, DefaultPublicAuthRPM)
	}
}

// XÔ ĐẾM RIÊNG: người dán key kiểm tra nhiều lượt không được tự khoá đường
// đăng nhập của chính mình.
func TestXoDemXacThucTachKhoiKiemKey(t *testing.T) {
	h := newHarness(t)
	h.set(settingPublicRPM, "1")
	h.set(settingPublicAuthRPM, "1")

	if status, _ := h.call(h.client(), "GET", "/v1/key/check?key=sk-x", nil, nil); status == 429 {
		t.Fatal("lượt kiểm key đầu tiên đã bị chặn")
	}
	if status, _ := h.call(h.client(), "GET", "/v1/key/check?key=sk-x", nil, nil); status != 429 {
		t.Fatalf("lượt kiểm key thứ hai trả %d, muốn 429", status)
	}
	status, _ := h.call(h.client(), "POST", "/auth/login",
		map[string]string{"username": "khong-ton-tai", "password": "sai-mat-khau-dai"}, nil)
	if status == 429 {
		t.Error("chạm trần nhóm kiểm key mà đường đăng nhập cũng bị chặn:" +
			" hai nhóm đang dùng chung một xô đếm")
	}
}

// KHÔNG TIN GIÁ TRỊ ĐẦU của chuỗi chuyển tiếp.
//
// Proxy tin cậy NỐI THÊM địa chỉ thật vào SAU những gì client gửi, nên giá trị
// đầu là giá trị kẻ dò tự đặt. Tin nó thì đổi giá trị ấy mỗi lượt là không bao
// giờ chạm trần - trần tần suất thành đồ trang trí.
func TestKhongTinGiaTriDauCuaChuoiChuyenTiep(t *testing.T) {
	h := newHarness(t)
	h.set(SettingTrustedIPHeader, "X-Forwarded-For")
	h.set(settingPublicAuthRPM, "2")

	đếm := map[int]int{}
	for i := 0; i < 5; i++ {
		status, _ := h.call(h.client(), "POST", "/auth/login",
			map[string]string{"username": "khong-ton-tai", "password": "sai-mat-khau-dai"},
			map[string]string{"X-Forwarded-For": fmt.Sprintf("10.0.0.%d, 203.0.113.9", i)})
		đếm[status]++
	}
	if đếm[429] != 3 {
		t.Fatalf("bị chặn %d lượt, muốn 3: bộ đếm đang tin giá trị ĐẦU của"+
			" X-Forwarded-For, tức giá trị do người gọi tự đặt: %v", đếm[429], đếm)
	}
}

// Chưa khai tiêu đề nào thì KHÔNG tiêu đề nào được tin, kể cả X-Forwarded-For.
func TestChuaKhaiTieuDeThiKhongTinTieuDeNao(t *testing.T) {
	h := newHarness(t)
	h.set(settingPublicAuthRPM, "2")

	đếm := map[int]int{}
	for i := 0; i < 5; i++ {
		status, _ := h.call(h.client(), "POST", "/auth/login",
			map[string]string{"username": "khong-ton-tai", "password": "sai-mat-khau-dai"},
			map[string]string{"X-Forwarded-For": fmt.Sprintf("10.0.0.%d", i)})
		đếm[status]++
	}
	if đếm[429] != 3 {
		t.Fatalf("bị chặn %d lượt, muốn 3: tiêu đề chưa khai vẫn đang được"+
			" tin, nên ai cũng tự chọn được xô đếm của mình: %v", đếm[429], đếm)
	}
}
