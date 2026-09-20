package plans

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ĐƯỜNG ĐỌC KHÔNG ĐƯỢC GHI, VÀ NHÃN VẪN PHẢI ĐÚNG.
//
// Hai khẳng định này đi cùng nhau, và đó là lý do bộ kiểm nằm trong một tệp.
// Bỏ lượt ghi mà vẫn đọc cột trạng thái dẫn xuất thì nhãn bắt đầu nói dối đúng
// vào lúc chưa có lượt dọn nào chạy; giữ lượt ghi để nhãn đúng thì một trang
// chỉ để xem mở hai giao dịch ghi mỗi key.

// ảnhDòng là mọi cột mà RenewDue hoặc MarkStates có thể chạm tới.
type ảnhDòng struct {
	status                             string
	usedAmount, usedCycle              int64
	cycleStart, cycleEnd, updatedAtSau int64
}

func chụpDòng(t *testing.T, db *store.DB, keyID string) map[string]ảnhDòng {
	t.Helper()
	rows, err := db.SQL().Query(`
		SELECT id, status, used_amount, used_cycle, cycle_start, cycle_end, updated_at
		  FROM key_packages WHERE key_id = ? ORDER BY id`, keyID)
	if err != nil {
		t.Fatalf("chụp dòng hạn mức: %v", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]ảnhDòng{}
	for rows.Next() {
		var id string
		var a ảnhDòng
		if errScan := rows.Scan(&id, &a.status, &a.usedAmount, &a.usedCycle,
			&a.cycleStart, &a.cycleEnd, &a.updatedAtSau); errScan != nil {
			t.Fatalf("đọc hàng ảnh chụp: %v", errScan)
		}
		out[id] = a
	}
	if errRows := rows.Err(); errRows != nil {
		t.Fatalf("duyệt ảnh chụp: %v", errRows)
	}
	return out
}

// dòngQuaCửaSổ dựng đúng ca mà lượt dọn tồn tại để xử: một dòng hồi theo chu kỳ
// đã cạn ở cửa sổ TRƯỚC, mang sẵn dấu 'exhausted', và cửa sổ của nó đã đóng.
//
// Đây là trạng thái thật trên đĩa giữa hai lần dọn, không phải một ca dựng cho
// vui: mọi dòng rolling đều đi qua nó mỗi lần cửa sổ lật.
func dòngQuaCửaSổ(t *testing.T, db *store.DB) (keyID string, now int64) {
	t.Helper()
	keyID = "k-doc"
	userID := seedKey(t, db, keyID)
	now = store.Now()
	// Cửa sổ 1 giờ, mốc neo 3 giờ trước: cửa sổ đang chạy đã lật hai lần.
	group, errAttach := Attach(db, AttachInput{
		KeyID: keyID, UserID: userID, QuotaMode: ModeRolling,
		Lines: []Line{{Dimension: DimensionToken, TotalAmount: amount(1000), WindowHours: 1}},
	})
	if errAttach != nil {
		t.Fatalf("gắn gói: %v", errAttach)
	}
	neo := now - 3*3600*1000
	if _, err := db.SQL().Exec(`
		UPDATE key_packages
		   SET status = 'exhausted', used_amount = 1000, used_cycle = ?,
		       cycle_start = ?, cycle_end = ?, updated_at = ?
		 WHERE group_id = ?`,
		neo, neo, neo+3600*1000, neo, group.ID); err != nil {
		t.Fatalf("dựng dòng đã qua cửa sổ: %v", err)
	}
	return keyID, now
}

// TestDuongDocDanhSachKhongGhiHangNao là phép đo, không phải lập luận: nó chụp
// mọi cột mà lượt dọn có thể chạm, gọi đường đọc, rồi so từng cột.
func TestDuongDocDanhSachKhongGhiHangNao(t *testing.T) {
	db := newTestDB(t)
	keyID, now := dòngQuaCửaSổ(t, db)

	trước := chụpDòng(t, db, keyID)
	if len(trước) == 0 {
		t.Fatalf("không gieo được dòng nào, phép kiểm không đo được gì")
	}

	if _, err := ReadViews(db, []KeyFacts{{ID: keyID, Status: "active", ExpiresAt: -1}}, now); err != nil {
		t.Fatalf("đọc view danh sách: %v", err)
	}

	sau := chụpDòng(t, db, keyID)
	for id, a := range trước {
		b, có := sau[id]
		if !có {
			t.Fatalf("dòng %s biến mất sau một lượt ĐỌC", id)
		}
		if a != b {
			t.Fatalf("dòng %s bị GHI trong một lượt đọc:\n  trước %+v\n  sau   %+v", id, a, b)
		}
	}
}

// TestNhanDungKhiChuaAiDon là nửa còn lại. Dòng đã lật sang cửa sổ mới còn
// mang dấu 'exhausted' trên đĩa; cổng vào cho nó qua ngay request đầu, nên nhãn
// phải nói "đang phục vụ", không phải "hết hạn mức".
func TestNhanDungKhiChuaAiDon(t *testing.T) {
	db := newTestDB(t)
	keyID, now := dòngQuaCửaSổ(t, db)

	views, err := ReadViews(db, []KeyFacts{{ID: keyID, Status: "active", ExpiresAt: -1}}, now)
	if err != nil {
		t.Fatalf("đọc view danh sách: %v", err)
	}
	view := views[keyID]
	if len(view.Plans) != 1 {
		t.Fatalf("đọc được %d gói, muốn 1", len(view.Plans))
	}
	if view.Plans[0].State != PlanServing {
		t.Fatalf("nhãn gói = %q, muốn %q: đường đọc đang tin cột trạng thái dẫn xuất",
			view.Plans[0].State, PlanServing)
	}
	if view.ServingPlan == "" {
		t.Fatalf("không gói nào được khai là đang phục vụ")
	}
}

// TestKeyKhongCoDongNaoVanCoMatTrongMap: màn hình cần phân biệt "chưa có gói"
// với "không đọc được", và một mã thiếu trong map là ca thứ hai.
func TestKeyKhongCoDongNaoVanCoMatTrongMap(t *testing.T) {
	db := newTestDB(t)
	keyID := "k-trang"
	seedKey(t, db, keyID)

	views, err := ReadViews(db, []KeyFacts{{ID: keyID, Status: "active", ExpiresAt: -1}}, store.Now())
	if err != nil {
		t.Fatalf("đọc view danh sách: %v", err)
	}
	view, có := views[keyID]
	if !có {
		t.Fatalf("key không có dòng hạn mức nào bị thiếu khỏi map")
	}
	if len(view.Plans) != 0 {
		t.Fatalf("key trắng mà đọc ra %d gói", len(view.Plans))
	}
}

// TestDocNhieuKeyKhongTronDongCuaNhau: một câu đọc cho nhiều key thì phép gom
// theo key_id là chỗ dễ trộn nhất.
func TestDocNhieuKeyKhongTronDongCuaNhau(t *testing.T) {
	db := newTestDB(t)
	now := store.Now()
	facts := make([]KeyFacts, 0, 3)
	for _, tên := range []string{"k-a", "k-b", "k-c"} {
		userID := seedKey(t, db, tên)
		if _, err := Attach(db, AttachInput{
			KeyID: tên, UserID: userID, QuotaMode: ModeLifetime,
			Lines: []Line{{Dimension: DimensionToken, TotalAmount: amount(100)}},
		}); err != nil {
			t.Fatalf("gắn gói cho %s: %v", tên, err)
		}
		facts = append(facts, KeyFacts{ID: tên, Status: "active", ExpiresAt: -1})
	}

	views, err := ReadViews(db, facts, now)
	if err != nil {
		t.Fatalf("đọc view danh sách: %v", err)
	}
	if len(views) != 3 {
		t.Fatalf("đọc được %d view, muốn 3", len(views))
	}
	for _, f := range facts {
		v := views[f.ID]
		if len(v.Plans) != 1 {
			t.Fatalf("key %s có %d gói, muốn đúng 1: dòng của các key đang trộn vào nhau",
				f.ID, len(v.Plans))
		}
		if v.KeyID != f.ID {
			t.Fatalf("view mang mã key %q dưới khoá %q", v.KeyID, f.ID)
		}
	}
}
