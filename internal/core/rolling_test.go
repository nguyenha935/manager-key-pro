package core

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// attachRolling gắn một gói chu kỳ, đúng hình dạng gói đã 429 oan trên máy thật:
// một tỷ credit, cửa sổ một giờ.
func (h *harness) attachRolling(total, windowHours int64) string {
	h.t.Helper()
	out, err := plans.Attach(h.db, plans.AttachInput{
		KeyID: h.keyID, UserID: h.userID, QuotaMode: plans.ModeRolling,
		Lines:     []plans.Line{{Dimension: plans.DimensionCredit, TotalAmount: &total, WindowHours: windowHours}},
		CreatedBy: "thu",
	})
	if err != nil {
		h.t.Fatalf("gắn gói chu kỳ: %v", err)
	}
	if len(out.Members) != 1 {
		h.t.Fatalf("gắn ra %d dòng, muốn 1", len(out.Members))
	}
	return out.Members[0].ID
}

// expireCycle dựng lại đúng khoảnh khắc một gói VỪA đi qua ranh giới chu kỳ mà
// chưa ai làm mới nó.
//
// Quá hạn một phút chứ không quá hạn trọn một cửa sổ: quá trọn một cửa sổ thì
// phép làm mới phải đẩy bù hai nhịp, và đó là một tình huống khác.
func (h *harness) expireCycle(keyPackageID string, window int64) {
	h.t.Helper()
	now := store.Now()
	start := now - window - 60_000
	end := now - 60_000
	if _, err := h.db.SQL().Exec(
		`UPDATE key_packages SET cycle_start = ?, cycle_end = ? WHERE id = ?`,
		start, end, keyPackageID); err != nil {
		h.t.Fatalf("đẩy chu kỳ về quá khứ: %v", err)
	}
}

func (h *harness) cycleEnd(keyPackageID string) int64 {
	h.t.Helper()
	var end int64
	if err := h.db.SQL().QueryRow(
		`SELECT cycle_end FROM key_packages WHERE id = ?`, keyPackageID).Scan(&end); err != nil {
		h.t.Fatalf("đọc mốc hết chu kỳ: %v", err)
	}
	return end
}

// TestGoiChuKyHetHanTuLamMoiNgayTaiCongVao dựng lại đúng sự cố đã đo trên máy
// thật ngày 14 và 15 tháng 9.
//
// Một key có gói chu kỳ một giờ, hạn mức một tỷ credit, dùng chưa tới sáu triệu.
// Ngay khi đồng hồ đi qua ranh giới chu kỳ, BỐN request liền bị trả 429
// quota_exhausted, rồi có người mở trang quản trị và request kế lại chạy được.
//
// Nguyên nhân: EligibleChain loại một dòng rolling khi cycle_end <= now, và chú
// thích của chính nó dặn người gọi phải chạy RenewDue trước. Đường quản trị có
// làm (BuildView gọi RenewDue), đường request thì không. Nên một gói còn
// nguyên 99,4% hạn mức vẫn bị coi là hết.
//
// Phép kiểm này canh cổng vào TỰ làm mới. Nó phải ĐỎ trên bản chưa sửa.
func TestGoiChuKyHetHanTuLamMoiNgayTaiCongVao(t *testing.T) {
	h := newHarness(t)
	const window = int64(3600_000)
	id := h.attachRolling(1_000_000_000, 1)
	h.expireCycle(id, window)

	endBefore := h.cycleEnd(id)
	if endBefore > store.Now() {
		t.Fatal("tiền đề sai: chu kỳ chưa hết hạn")
	}

	raw := h.admit("r40", true, `{}`)
	if đãChặn(raw) {
		t.Fatalf("gói còn nguyên hạn mức mà request bị chặn ở cổng: %s", raw)
	}

	row := h.requestRow("r40")
	if row.ErrorCode == string(outcome.CodeQuotaExhausted) {
		t.Fatal("cổng vào trả quota_exhausted cho một gói chỉ vừa đi qua ranh giới chu kỳ")
	}
	if endAfter := h.cycleEnd(id); endAfter <= endBefore {
		t.Fatalf("chu kỳ không được đẩy tới: %d vẫn <= %d", endAfter, endBefore)
	}
}

// TestGoiChuKyConHanMaCanHanMucThiVanChan canh chiều ngược lại, để phép sửa không
// biến thành một lỗ hổng.
//
// Làm mới chu kỳ KHÔNG được biến một gói đã dùng hết thành gói còn chỗ trong
// cùng một chu kỳ. Ở đây chu kỳ vẫn đang chạy và hạn mức đã cạn, nên request
// phải bị chặn đúng như cũ.
func TestGoiChuKyConHanMaCanHanMucThiVanChan(t *testing.T) {
	h := newHarness(t)
	id := h.attachRolling(1, 1)

	// Chu kỳ còn hiệu lực, nhưng hạn mức đã dùng hết TRONG CHÍNH chu kỳ ấy.
	//
	// used_cycle phải mang mốc của chu kỳ đang chạy. Bản trước chỉ đặt
	// used_amount, nên phần đã dùng thuộc về "chu kỳ 0" và tính ra 0 ở chu kỳ
	// hiện tại; phép kiểm chỉ xanh vì con số giữ trước lớn hơn phần còn lại.
	if _, err := h.db.SQL().Exec(
		`UPDATE key_packages SET used_amount = total_amount, used_cycle = cycle_start WHERE id = ?`, id); err != nil {
		t.Fatalf("đẩy dòng về trạng thái cạn: %v", err)
	}

	raw := h.admit("r41", true, `{}`)
	if !đãChặn(raw) {
		t.Fatal("gói đã cạn trong chu kỳ đang chạy mà request vẫn được cho qua")
	}
	if row := h.requestRow("r41"); row.ErrorCode != string(outcome.CodeQuotaExhausted) {
		t.Fatalf("mã lỗi = %q, muốn %q", row.ErrorCode, outcome.CodeQuotaExhausted)
	}
}

// TestLamMoiChuKyChiGhiMotDauMocDuNhieuRequest canh rằng phép làm mới ở cổng vào ghi
// đúng một dòng mốc vào sổ, không nhiều hơn.
//
// Bốn request cùng lúc đi qua một ranh giới chu kỳ thì chỉ MỘT lượt làm mới
// được ghi: RenewCAS là phép so-sánh-rồi-đổi, và đó là thứ giữ cho sổ không
// sinh ra bốn chu kỳ ma.
func TestLamMoiChuKyChiGhiMotDauMocDuNhieuRequest(t *testing.T) {
	h := newHarness(t)
	const window = int64(3600_000)
	id := h.attachRolling(1_000_000_000, 1)
	h.expireCycle(id, window)

	for _, rid := range []string{"r42", "r43", "r44", "r45"} {
		if raw := h.admit(rid, true, `{}`); đãChặn(raw) {
			t.Fatalf("%s bị chặn: %s", rid, raw)
		}
	}

	var marks int
	if err := h.db.SQL().QueryRow(
		`SELECT count(*) FROM quota_ledger WHERE key_package_id = ? AND action = ?`,
		id, plans.ActionCycle).Scan(&marks); err != nil {
		t.Fatalf("đếm dấu mốc chu kỳ: %v", err)
	}
	if marks != 1 {
		t.Fatalf("sổ có %d dấu mốc chu kỳ, muốn đúng 1", marks)
	}
}
