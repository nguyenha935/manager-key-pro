package plans

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestGopSoGoiHoiTheoThoiGian: phần của chu kỳ đã đóng xoá hẳn, phần sau dấu mốc chu kỳ
// cuối ở lại thành một dòng, dòng của người vận hành và dấu mốc không đụng tới.
func TestGopSoGoiHoiTheoThoiGian(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_gop")
	if _, err := Attach(db, AttachInput{
		KeyID: "key_gop", UserID: userID, QuotaMode: ModeRolling,
		Lines: []Line{{Dimension: DimensionToken, TotalAmount: amount(1_000_000), WindowHours: 24 * 300}},
	}); err != nil {
		t.Fatal(err)
	}
	var gói string
	if err := db.SQL().QueryRow(`SELECT id FROM key_packages`).Scan(&gói); err != nil {
		t.Fatal(err)
	}
	const ngày = int64(24 * 3600_000)
	now := store.Now()
	mở := now - 200*ngày
	if _, err := db.SQL().Exec(`UPDATE key_packages SET cycle_start = ?, cycle_end = ?, used_cycle = ?, used_amount = 80`,
		mở, mở+300*ngày, mở); err != nil {
		t.Fatal(err)
	}
	for _, d := range []struct {
		lúc     int64
		request string
		action  string
		delta   int64
	}{
		{now - 260*ngày, "a", ActionUsage, 40}, {now - 250*ngày, "", ActionAdminReset, -40},
		// Lượt b2 chạy sau ranh giới nhưng trước lần làm mới thật: nó đứng trước dấu mốc, và
		// phần của nó nằm trong used_after của dấu mốc.
		{now - 240*ngày, "b", ActionUsage, 11}, {mở + ngày, "b2", ActionUsage, 5}, {mở, "", ActionCycle, -11},
		{now - 150*ngày, "c", ActionHold, 30}, {now - 150*ngày, "c", ActionRefund, -10},
		{now - 140*ngày, "", ActionAdminReplenish, 500},
		{now - 120*ngày, "d", ActionUsage, 25}, {now - 5*ngày, "e", ActionUsage, 30},
	} {
		if _, err := db.SQL().Exec(`INSERT INTO quota_ledger (key_package_id, key_id, request_id, action, delta, used_after, created_at)
			VALUES (?, 'key_gop', ?, ?, ?, CASE WHEN ?3 = 'cycle' THEN 5 ELSE 0 END, ?5)`, gói, d.request, d.action, d.delta, d.lúc); err != nil {
			t.Fatal(err)
		}
	}
	// Request d còn hàng: dòng sổ của nó phải chờ request bị xoá trước.
	if _, err := db.SQL().Exec(`INSERT INTO requests (request_id, key_id, user_id, started_at) VALUES ('d', 'key_gop', ?, 1)`, userID); err != nil {
		t.Fatal(err)
	}

	gộp := func(muốnXoá int64, muốn ...string) {
		t.Helper()
		var xoá int64
		for {
			n, err := FoldLedger(db, now-90*ngày)
			if err != nil {
				t.Fatal(err)
			}
			if n == 0 {
				break
			}
			xoá += n
		}
		if xoá != muốnXoá {
			t.Errorf("xoá %d dòng, muốn %d", xoá, muốnXoá)
		}
		dòng, err := Ledger(db, gói, 0)
		if err != nil {
			t.Fatal(err)
		}
		var có []string
		var tổng int64
		for i := len(dòng) - 1; i >= 0; i-- {
			có = append(có, dòng[i].Action+dòng[i].RequestID)
			if dòng[i].Action == ActionCycle {
				tổng = dòng[i].UsedAfter
			} else if AffectsUsed(dòng[i].Action) {
				tổng += dòng[i].Delta
			}
		}
		if len(có) != len(muốn) {
			t.Fatalf("sổ còn %v, muốn %v", có, muốn)
		}
		for i := range có {
			if có[i] != muốn[i] {
				t.Fatalf("sổ còn %v, muốn %v", có, muốn)
			}
		}
		if tổng != 80 {
			t.Errorf("tổng sổ của chu kỳ đang chạy là %d, phần đã dùng là 80", tổng)
		}
	}
	gộp(5, "admin_reset", "cycle", "archive", "admin_replenish", "usaged", "usagee")
	if _, err := db.SQL().Exec(`DELETE FROM requests`); err != nil {
		t.Fatal(err)
	}
	gộp(1, "admin_reset", "cycle", "admin_replenish", "archive", "usagee")
}

// TestGopSoCuaSoDaSangMaChuaCoDauMoc: gói ngủ qua ranh giới thì chưa ai ghi dấu mốc. Phần
// của cửa sổ cũ không được lẫn vào dòng archive của cửa sổ đang chạy.
func TestGopSoCuaSoDaSangMaChuaCoDauMoc(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key_ngu")
	if _, err := Attach(db, AttachInput{
		KeyID: "key_ngu", UserID: userID, QuotaMode: ModeRolling,
		Lines: []Line{{Dimension: DimensionToken, TotalAmount: amount(1_000_000), WindowHours: 24 * 200}},
	}); err != nil {
		t.Fatal(err)
	}
	const ngày = int64(24 * 3600_000)
	now := store.Now()
	if _, err := db.SQL().Exec(`UPDATE key_packages SET cycle_start = ?`, now-300*ngày); err != nil {
		t.Fatal(err)
	}
	for request, d := range map[string][2]int64{"cu": {250, 40}, "nay": {95, 7}} {
		if _, err := db.SQL().Exec(`INSERT INTO quota_ledger (key_package_id, key_id, request_id, action, delta, used_after, created_at)
			SELECT id, key_id, ?, 'usage', ?, 0, ? FROM key_packages`, request, d[1], now-d[0]*ngày); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := FoldLedger(db, now-90*ngày); err != nil || n != 2 {
		t.Fatalf("gộp %d dòng, %v", n, err)
	}
	var tổng, dòng int64
	if err := db.SQL().QueryRow(`SELECT SUM(delta), COUNT(*) FROM quota_ledger WHERE created_at >= ?`, now-100*ngày-1000).
		Scan(&tổng, &dòng); err != nil {
		t.Fatal(err)
	}
	if tổng != 7 || dòng != 1 {
		t.Errorf("cửa sổ đang chạy có %d dòng, tổng %d; muốn 1 dòng, tổng 7", dòng, tổng)
	}
}
