package plans

import (
	"errors"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Bộ kiểm này canh chiều TRỪ của trần hạn mức.
//
// Hệ không có chức năng trừ nào khác: trước đợt này, một lần nạp nhầm là một
// con số sai vĩnh viễn, vì cả bốn lớp trên đường nạp đều chặn số không dương.
// Ba điều phải đúng cùng lúc: trừ được, trừ quá tay bị từ chối, và trạng thái
// dòng đi theo trần mới theo CẢ HAI chiều.

// truTran là một lần dịch trần, đúng đường mà màn hình quản trị đi.
func truTran(t *testing.T, db *store.DB, lineID string, delta int64) error {
	t.Helper()
	return Replenish(db, lineID, delta, "admin")
}

// TestTruBotTranBangSoAm canh việc sửa một lần nạp nhầm.
func TestTruBotTranBangSoAm(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_tru")
	group := attachGroup(t, db, "key_tru", userID, ModeLifetime, 1,
		Line{Dimension: DimensionCredit, TotalAmount: amount(1000)})
	line := lineOf(t, group, DimensionCredit)

	if errAdd := truTran(t, db, line.ID, 5000); errAdd != nil {
		t.Fatalf("nạp nhầm 5000: %v", errAdd)
	}
	if errBack := truTran(t, db, line.ID, -5000); errBack != nil {
		t.Fatalf("trừ lại 5000: %v", errBack)
	}

	after := mustLoad(t, db, line.ID)
	if after.TotalAmount == nil || *after.TotalAmount != 1000 {
		t.Fatalf("trần sau khi trừ lại: %v, mong về đúng 1000", after.TotalAmount)
	}

	// Cả hai lần dịch đều để lại dòng sổ: một lần sửa số không được là một
	// thao tác vô hình.
	entries, errLedger := Ledger(db, line.ID, 0)
	if errLedger != nil {
		t.Fatalf("đọc sổ: %v", errLedger)
	}
	if len(entries) != 2 {
		t.Fatalf("sổ có %d dòng, mong 2", len(entries))
	}
	if entries[0].Delta != -5000 {
		t.Fatalf("dòng sổ mới nhất ghi delta %d, mong -5000", entries[0].Delta)
	}
}

// TestKhongHaTranXuongDuoiPhanDaDung là vế an toàn.
//
// Trừ bớt trần là sửa một con số. Hạ trần xuống dưới phần khách ĐÃ TIÊU thì
// không còn là sửa, nó là xoá một khoản đã phục vụ và làm hỏng bất biến "tổng
// delta của trục đã dùng bằng used_amount".
func TestKhongHaTranXuongDuoiPhanDaDung(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_tru_qua")
	group := attachGroup(t, db, "key_tru_qua", userID, ModeLifetime, 1,
		Line{Dimension: DimensionCredit, TotalAmount: amount(1000)})
	line := lineOf(t, group, DimensionCredit)

	if taken := mustConsume(t, db, line.ID, 800); taken != 800 {
		t.Fatalf("trừ được %d, mong 800", taken)
	}

	errTru := truTran(t, db, line.ID, -500)
	if errTru == nil {
		t.Fatal("hạ trần xuống 500 trong khi đã dùng 800 mà không bị chặn")
	}
	if !errors.Is(errTru, ErrTotalBelowUsed) {
		t.Fatalf("lỗi trả về %v, mong ErrTotalBelowUsed để màn hình nói đúng lý do", errTru)
	}

	after := mustLoad(t, db, line.ID)
	if after.TotalAmount == nil || *after.TotalAmount != 1000 {
		t.Fatalf("trần đổi thành %v sau một lần dịch đã bị từ chối", after.TotalAmount)
	}

	// Hạ đúng tới mức đã dùng thì hợp lệ: không đồng nào đã phục vụ bị xoá.
	if errVua := truTran(t, db, line.ID, -200); errVua != nil {
		t.Fatalf("hạ trần đúng tới phần đã dùng: %v", errVua)
	}
	if after = mustLoad(t, db, line.ID); *after.TotalAmount != 800 {
		t.Fatalf("trần %d, mong 800", *after.TotalAmount)
	}
}

// TestTranGiamToiMucDaDungThiDongCan canh vế status đi chiều ngược.
//
// Bản trước chỉ biết hồi sinh một dòng đã cạn khi trần TĂNG, vì lúc đó số nạp
// luôn dương. Trần giảm tới mức đã dùng mà trạng thái vẫn 'active' thì màn hình
// nói một đằng còn cổng chặn làm một nẻo.
func TestTranGiamToiMucDaDungThiDongCan(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_tru_can")
	group := attachGroup(t, db, "key_tru_can", userID, ModeLifetime, 1,
		Line{Dimension: DimensionCredit, TotalAmount: amount(1000)})
	line := lineOf(t, group, DimensionCredit)

	if taken := mustConsume(t, db, line.ID, 600); taken != 600 {
		t.Fatalf("trừ được %d, mong 600", taken)
	}
	if got := mustLoad(t, db, line.ID); got.Status != StatusActive {
		t.Fatalf("dòng đang ở %q trước khi hạ trần, mong active", got.Status)
	}

	if errTru := truTran(t, db, line.ID, -400); errTru != nil {
		t.Fatalf("hạ trần về đúng phần đã dùng: %v", errTru)
	}
	if got := mustLoad(t, db, line.ID); got.Status != StatusExhausted {
		t.Fatalf("hạ trần về đúng phần đã dùng mà dòng vẫn ở %q", got.Status)
	}

	// Và nạp lại phải mở nó ra, tức vế cũ không bị vế mới nuốt mất.
	if errNap := truTran(t, db, line.ID, 400); errNap != nil {
		t.Fatalf("nạp lại: %v", errNap)
	}
	if got := mustLoad(t, db, line.ID); got.Status != StatusActive {
		t.Fatalf("nạp lại rồi mà dòng vẫn ở %q", got.Status)
	}
}

// TestSoKhongVanBiChan: bỏ chặn số âm không được biến thành bỏ chặn tất cả.
func TestSoKhongVanBiChan(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_tru_khong")
	group := attachGroup(t, db, "key_tru_khong", userID, ModeLifetime, 1,
		Line{Dimension: DimensionCredit, TotalAmount: amount(1000)})
	line := lineOf(t, group, DimensionCredit)

	if errZero := truTran(t, db, line.ID, 0); errZero == nil {
		t.Fatal("dịch trần 0 đơn vị mà không bị chặn, sổ sẽ có một dòng rỗng")
	}
	entries, errLedger := Ledger(db, line.ID, 0)
	if errLedger != nil {
		t.Fatalf("đọc sổ: %v", errLedger)
	}
	if len(entries) != 0 {
		t.Fatalf("sổ có %d dòng sau một lần dịch đã bị chặn", len(entries))
	}
}
