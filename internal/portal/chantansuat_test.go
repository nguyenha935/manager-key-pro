package portal

import (
	"fmt"
	"testing"
)

// TUYẾN NẠP VÍ CŨNG PHẢI BỊ ĐẾM LƯỢT.
//
// Nó là tuyến công khai duy nhất CỘNG TIỀN. Bí mật của nó so bằng hmac.Equal
// nên không rò theo thời gian, nhưng số lần thử thì trước bản này không có
// trần nào: một vòng dò được thử bao nhiêu lần cũng được, ở tốc độ mạng.
func TestTuyenNapViBiDemLuot(t *testing.T) {
	h := newHarness(t)
	h.set(settingPublicRPM, "2")
	h.set(settingTelegramWebhookSecret, "bi-mat-thu")

	đếm := map[int]int{}
	for i := 0; i < 5; i++ {
		status, _ := h.call(h.client(), "POST", "/webhook/recharge",
			map[string]any{"tx_id": "tx1", "amount": 1}, nil)
		đếm[status]++
	}
	// Bí mật sai nên hai lượt đầu là 401, ba lượt sau bị chặn trước khi tới đó.
	if đếm[429] != 3 {
		t.Fatalf("bị chặn %d lượt, muốn 3: %v", đếm[429], đếm)
	}
	if đếm[401] != 2 {
		t.Errorf("có %d lượt tới được phép so bí mật, muốn 2: %v", đếm[401], đếm)
	}
}

// HAI TUYẾN CÔNG KHAI PHẢI BỊ ĐẾM LƯỢT.
//
// Vì sao phép kiểm này quan trọng hơn vẻ ngoài của nó: /v1/key/check và
// /v1/key/logs là mặt công khai DUY NHẤT của cả hệ, không đòi đăng nhập, và
// keyCheck còn gọi plans.BuildView — hàm ấy MỞ GIAO DỊCH GHI để làm mới chu kỳ
// gói. Trước bản này không một dòng nào trong gói portal đếm lượt gọi.
func TestHaiTuyenCongKhaiBiDemLuot(t *testing.T) {
	h := newHarness(t)
	h.set(settingPublicRPM, "3")

	// Chuỗi key sai cũng được: phép chặn phải đứng TRƯỚC phép tra key, nếu
	// không thì một vòng lặp dò key vẫn ăn trọn chi phí tra cứu.
	đếm := map[int]int{}
	for i := 0; i < 6; i++ {
		status, _ := h.call(h.client(), "GET", "/v1/key/check?key=sk-khong-ton-tai", nil, nil)
		đếm[status]++
	}
	if đếm[429] == 0 {
		t.Fatalf("gọi 6 lượt với trần 3 mà không lượt nào bị chặn: %v", đếm)
	}
	if đếm[429] != 3 {
		t.Errorf("bị chặn %d lượt, muốn 3 (ba lượt đầu đi qua): %v", đếm[429], đếm)
	}

	// Tuyến log cũng bị đếm, và ĐẾM CHUNG một cửa sổ: hai tuyến cùng đắt, tách
	// hai cửa sổ là cho phép gấp đôi.
	status, _ := h.call(h.client(), "GET", "/v1/key/logs?key=sk-khong-ton-tai", nil, nil)
	if status != 429 {
		t.Errorf("tuyến log trả %d sau khi đã chạm trần, muốn 429", status)
	}
}

// Trần 0 nghĩa là bỏ chặn, và đó phải là một lựa chọn CÓ Ý chứ không phải mặc
// định: chưa đặt gì thì trần là DefaultPublicRPM.
func TestTranKhongThiBoChanConMacDinhThiChan(t *testing.T) {
	h := newHarness(t)
	h.set(settingPublicRPM, "0")
	for i := 0; i < DefaultPublicRPM+5; i++ {
		if status, _ := h.call(h.client(), "GET", "/v1/key/check?key=sk-x", nil, nil); status == 429 {
			t.Fatalf("trần 0 phải bỏ chặn, mà lượt %d bị chặn", i+1)
		}
	}

	g := newHarness(t)
	bị := 0
	for i := 0; i < DefaultPublicRPM+5; i++ {
		if status, _ := g.call(g.client(), "GET", "/v1/key/check?key=sk-y", nil, nil); status == 429 {
			bị++
		}
	}
	if bị != 5 {
		t.Errorf("chưa đặt gì mà chặn %d lượt, muốn 5 (trần mặc định %d)", bị, DefaultPublicRPM)
	}
}

// Đếm theo ĐỊA CHỈ, không theo chuỗi key: một vòng lặp dò key đổi chuỗi mỗi
// lượt, nên đếm theo key thì nó không bao giờ chạm trần.
func TestDemTheoDiaChiKhongTheoChuoiKey(t *testing.T) {
	h := newHarness(t)
	h.set(settingPublicRPM, "3")
	bị := 0
	for i := 0; i < 6; i++ {
		status, _ := h.call(h.client(), "GET",
			fmt.Sprintf("/v1/key/check?key=sk-doi-moi-lan-%d", i), nil, nil)
		if status == 429 {
			bị++
		}
	}
	if bị != 3 {
		t.Errorf("đổi chuỗi key mỗi lượt mà chỉ chặn %d, muốn 3: bộ đếm đang"+
			" đếm theo key chứ không theo địa chỉ", bị)
	}
}
