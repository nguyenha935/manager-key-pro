package core

import (
	"fmt"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// setHoldDefault đặt hệ số hold mặc định như người vận hành đặt trên trang
// Bảng giá. Model nào không đặt riêng thì đi theo con số này.
func (h *harness) setHoldDefault(raw string) {
	h.t.Helper()
	if _, err := h.db.SQL().Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		pricing.SettingHoldDefault, raw); err != nil {
		h.t.Fatalf("đặt hệ số hold mặc định: %v", err)
	}
}

// topUp nạp tiền vào ví để request đi đường ví thay vì đường gói.
func (h *harness) topUp(micro int64) {
	h.t.Helper()
	if _, err := h.db.SQL().Exec(
		`UPDATE users SET balance = ? WHERE id = ?`, micro, h.userID); err != nil {
		h.t.Fatalf("nạp ví: %v", err)
	}
}

// allowOverflow cho phép key tính tiếp vào ví khi không gói nào còn chỗ, tức
// đẩy đường hold sang ví thay vì sang hạn mức.
func (h *harness) allowOverflow() {
	h.t.Helper()
	if _, err := h.db.SQL().Exec(
		`UPDATE keys SET overflow_to_wallet = 1 WHERE id = ?`, h.keyID); err != nil {
		h.t.Fatalf("bật tràn sang ví: %v", err)
	}
}

func (h *harness) heldWallet(requestID string) int64 {
	h.t.Helper()
	var micro int64
	if err := h.db.SQL().QueryRow(
		`SELECT wallet_micro FROM holds WHERE request_id = ?`, requestID).Scan(&micro); err != nil {
		h.t.Fatalf("đọc phần hold của %s: %v", requestID, err)
	}
	return micro
}

// TestHoldBangKhongThiKhongChamVaoVi canh đúng điều người vận hành mong đợi khi
// đặt hệ số hold về 0: không thu trước một đồng nào.
func TestHoldBangKhongThiKhongChamVaoVi(t *testing.T) {
	h := newHarness(t)
	h.setHoldDefault("0")
	h.topUp(10_000_000)
	truoc := h.balance()

	// Không gắn gói nào, và key cho phép tràn sang ví, nên đường hold đi qua ví.
	h.allowOverflow()
	if raw := h.admit("r70", true, `{}`); string(raw) != "{}" {
		t.Fatalf("tắt hold mà request bị chặn: %s", raw)
	}

	if got := h.heldWallet("r70"); got != 0 {
		t.Fatalf("hàng hold ghi %d micro, muốn 0", got)
	}
	if sau := h.balance(); sau != truoc {
		t.Fatalf("số dư ví đổi từ %d thành %d trong khi hold đã tắt", truoc, sau)
	}

	// Và sổ ví KHÔNG được có dòng hold nào: một dòng nói về khoản không có sẽ
	// làm phép kiểm bất biến đối chiếu số dư với sổ báo lệch.
	var dong int64
	if err := h.db.SQL().QueryRow(
		`SELECT count(*) FROM credit_ledger WHERE ref_id = ? AND reason = 'hold'`,
		"r70").Scan(&dong); err != nil {
		t.Fatalf("đếm dòng sổ ví: %v", err)
	}
	if dong != 0 {
		t.Fatalf("sổ ví có %d dòng hold trong khi hold đã tắt", dong)
	}
}

// TestHoldTheoHeSoNguoiVanHanhDat canh cái núm thật sự xoay.
func TestHoldTheoHeSoNguoiVanHanhDat(t *testing.T) {
	nen := newHarness(t)
	nen.topUp(1_000_000_000)
	nen.allowOverflow()
	nen.admit("r71", true, `{}`)
	mocNen := nen.heldWallet("r71")
	if mocNen <= 0 {
		t.Fatalf("mốc nền hold = %d, phép kiểm cần một con số dương", mocNen)
	}

	// Gấp đôi MẶC ĐỊNH, chứ không phải một con số nhân chồng lên mặc định: mốc
	// nền đã mang chính hệ số mặc định trong nó.
	gap := newHarness(t)
	gap.setHoldDefault(fmt.Sprintf("%g", 2*pricing.DefaultHoldMultiplier))
	gap.topUp(1_000_000_000)
	gap.allowOverflow()
	gap.admit("r72", true, `{}`)

	if got := gap.heldWallet("r72"); got != mocNen*2 {
		t.Fatalf("hệ số gấp đôi mặc định hold %d micro, muốn %d", got, mocNen*2)
	}
}

// TestChuaDatHeSoThiGiuNguyenHanhViCu: một bản nâng cấp không được lặng lẽ đổi
// số tiền thu trước của một hệ đang chạy.
func TestChuaDatHeSoThiGiuNguyenHanhViCu(t *testing.T) {
	h := newHarness(t)
	h.topUp(1_000_000_000)
	h.allowOverflow()
	h.admit("r73", true, `{}`)

	// 0,5 credit nhân hệ số hold của model, đúng công thức trước đợt này.
	if got := h.heldWallet("r73"); got != 750_000 {
		t.Fatalf("chưa đặt hệ số mà hold %d micro, muốn 750000", got)
	}
}

// TestTatHoldKhongLamMatPhepCanhHanMuc là vế an toàn.
//
// Bỏ thu trước KHÔNG được bỏ luôn phép canh gói: một gói đã cạn vẫn phải chặn,
// vì phép lọc nhóm chạy trước bước hold chứ không nằm trong nó.
func TestTatHoldKhongLamMatPhepCanhHanMuc(t *testing.T) {
	h := newHarness(t)
	h.setHoldDefault("0")
	id := h.attachRolling(1_000, 1)
	if _, err := h.db.SQL().Exec(`
		UPDATE key_packages SET used_amount = total_amount, used_cycle = ? WHERE id = ?`,
		store.Now(), id); err != nil {
		t.Fatalf("đẩy gói về trạng thái cạn: %v", err)
	}

	if raw := h.admit("r74", true, `{}`); string(raw) == "{}" {
		t.Fatal("tắt hold làm mất luôn phép canh gói đã cạn")
	}
}
