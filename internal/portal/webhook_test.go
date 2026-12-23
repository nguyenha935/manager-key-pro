package portal

import (
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/account"
)

// TestWebhookNapViKhongGhiHaiLanVaCoTraHoaHong canh hai điều cùng lúc, vì
// chúng nằm trên cùng một đường và bản trước sai cả hai:
//
//   - Bot gửi lại cùng một mã giao dịch thì tiền KHÔNG cộng lần nữa.
//   - Khoản nạp có sinh hoa hồng cho người giới thiệu. Bản trước gọi thẳng
//     AdjustBalance ở đây thay vì Recharge, nên mọi khoản nạp qua Telegram đều
//     lặng lẽ không trả hoa hồng.
func TestWebhookNapViKhongGhiHaiLanVaCoTraHoaHong(t *testing.T) {
	h := newHarness(t)
	h.set(settingTelegramWebhookSecret, "bi-mat-cua-bot")
	h.set(settingReferralMode, account.ReferralPercent)
	h.set(settingReferralTiers, "[10]")

	referrer, errRef := account.Create(h.db, account.CreateUserInput{Username: "nguoigioithieu"})
	if errRef != nil {
		t.Fatalf("tạo người giới thiệu: %v", errRef)
	}
	buyer, errBuyer := account.Create(h.db, account.CreateUserInput{
		Username: "tuyenduoi", ReferredBy: referrer.ID,
	})
	if errBuyer != nil {
		t.Fatalf("tạo tuyến dưới: %v", errBuyer)
	}

	const amount int64 = 10_000_000
	body := map[string]any{"user_id": buyer.ID, "amount": amount, "tx_id": "txn-001"}
	header := map[string]string{"X-Webhook-Secret": "bi-mat-cua-bot"}

	status, first := h.call(h.client(), "POST", "/webhook/recharge", body, header)
	if status != http.StatusOK {
		t.Fatalf("lần nạp đầu trả %d: %v", status, first)
	}
	if balance, _ := first["balance"].(float64); int64(balance) != amount {
		t.Fatalf("số dư sau lần nạp đầu là %v, muốn %d", first["balance"], amount)
	}

	// Đúng cùng một mã giao dịch, gửi lại.
	status, second := h.call(h.client(), "POST", "/webhook/recharge", body, header)
	if status != http.StatusOK {
		t.Fatalf("gửi lại cùng mã giao dịch trả %d, phải là 200 kèm dấu đã ghi", status)
	}
	if second["duplicate"] != true {
		t.Fatalf("gửi lại không được đánh dấu là bản lặp: %v", second)
	}

	user, errRead := account.ByID(h.db, buyer.ID)
	if errRead != nil {
		t.Fatalf("đọc lại tài khoản: %v", errRead)
	}
	if user.Balance != amount {
		t.Fatalf("số dư là %d sau HAI lần gửi cùng mã giao dịch, muốn %d", user.Balance, amount)
	}
	// Bất biến trung tâm của ví vẫn phải đúng sau lần ghi bị chặn.
	sum, errSum := account.LedgerSum(h.db, buyer.ID)
	if errSum != nil {
		t.Fatalf("cộng sổ cái: %v", errSum)
	}
	if sum != user.Balance {
		t.Fatalf("số dư %d khác tổng sổ cái %d", user.Balance, sum)
	}

	var rows, reward int64
	if err := h.db.SQL().QueryRow(`
		SELECT COUNT(*), COALESCE(SUM(reward), 0) FROM referral_earnings WHERE user_id = ?`,
		referrer.ID).Scan(&rows, &reward); err != nil {
		t.Fatalf("đọc hoa hồng: %v", err)
	}
	if rows != 1 {
		t.Fatalf("có %d dòng hoa hồng, muốn đúng 1; đường Telegram phải gọi OnRecharge", rows)
	}
	if reward != amount/10 {
		t.Fatalf("hoa hồng %d, muốn %d (10%% của khoản nạp)", reward, amount/10)
	}
}

func TestWebhookTuChoiBiMatSaiVaThieuMaGiaoDich(t *testing.T) {
	h := newHarness(t)
	h.set(settingTelegramWebhookSecret, "bi-mat-cua-bot")
	user, errUser := account.Create(h.db, account.CreateUserInput{Username: "nguoidung"})
	if errUser != nil {
		t.Fatalf("tạo tài khoản: %v", errUser)
	}

	cases := []struct {
		name   string
		body   map[string]any
		header map[string]string
		want   int
	}{
		{"không có bí mật", map[string]any{"user_id": user.ID, "amount": 1, "tx_id": "a"},
			nil, http.StatusUnauthorized},
		{"bí mật sai", map[string]any{"user_id": user.ID, "amount": 1, "tx_id": "a"},
			map[string]string{"X-Webhook-Secret": "doan-bua"}, http.StatusUnauthorized},
		{"thiếu mã giao dịch", map[string]any{"user_id": user.ID, "amount": 1},
			map[string]string{"X-Webhook-Secret": "bi-mat-cua-bot"}, http.StatusBadRequest},
		{"số tiền âm", map[string]any{"user_id": user.ID, "amount": -5, "tx_id": "b"},
			map[string]string{"X-Webhook-Secret": "bi-mat-cua-bot"}, http.StatusBadRequest},
		{"không nói nạp cho ai", map[string]any{"amount": 5, "tx_id": "c"},
			map[string]string{"X-Webhook-Secret": "bi-mat-cua-bot"}, http.StatusBadRequest},
	}
	for _, c := range cases {
		if status, body := h.call(h.client(), "POST", "/webhook/recharge", c.body, c.header); status != c.want {
			t.Errorf("%s: trả %d, muốn %d (%v)", c.name, status, c.want, body)
		}
	}

	// Không lần nào trong số đó được chạm vào ví.
	after, errRead := account.ByID(h.db, user.ID)
	if errRead != nil {
		t.Fatalf("đọc lại tài khoản: %v", errRead)
	}
	if after.Balance != 0 {
		t.Fatalf("ví đổi thành %d sau toàn những lần bị từ chối", after.Balance)
	}
}

func TestWebhookTatKhiChuaDatBiMat(t *testing.T) {
	h := newHarness(t)
	status, _ := h.call(h.client(), "POST", "/webhook/recharge",
		map[string]any{"user_id": "u_x", "amount": 1, "tx_id": "a"},
		map[string]string{"X-Webhook-Secret": ""})
	if status != http.StatusServiceUnavailable {
		t.Fatalf("chưa đặt bí mật mà webhook trả %d, muốn 503", status)
	}

	// Trang Cài đặt tắt tuyến bằng cách lưu chuỗi rỗng: bí mật cũ phải hết tác dụng ngay.
	user, errUser := account.Create(h.db, account.CreateUserInput{Username: "nguoidung"})
	if errUser != nil {
		t.Fatalf("tạo tài khoản: %v", errUser)
	}
	nạp := func(mã string) int {
		status, _ := h.call(h.client(), "POST", "/webhook/recharge",
			map[string]any{"user_id": user.ID, "amount": 1, "tx_id": mã},
			map[string]string{"X-Webhook-Secret": "bi-mat-cu"})
		return status
	}
	h.set(settingTelegramWebhookSecret, "bi-mat-cu")
	if status := nạp("a"); status != http.StatusOK {
		t.Fatalf("tuyến đang mở mà trả %d", status)
	}
	h.set(settingTelegramWebhookSecret, "")
	if status := nạp("b"); status != http.StatusServiceUnavailable {
		t.Fatalf("đã tắt tuyến mà bí mật cũ vẫn được trả lời %d, muốn 503", status)
	}
}
