package request

import (
	"testing"
)

// ServedAttemptID là quy tắc chọn lượt đã phục vụ mà cả đường chốt tiền lẫn
// màn hình log đọc. Bốn ca, mỗi ca một nhánh.
func TestLuotDaPhucVuChiTheoMaGoc(t *testing.T) {
	db := newRatioDB(t)
	dựngRequest(t, db, "r", "khoa-1", "cre-1", 1_000)
	đặt := func(auth string, failed bool, at int64, match string) int64 {
		t.Helper()
		dựngLượt(t, db, "r", auth, failed, at)
		var id int64
		if err := db.SQL().QueryRow(`SELECT id FROM attempts WHERE auth_id = ? AND requested_at = ?`,
			auth, at).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL().Exec(`UPDATE attempts SET match_method = ? WHERE id = ?`, match, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	hỏi := func() (int64, bool, bool) {
		t.Helper()
		id, unique, ok, err := ServedAttemptID(db, "r")
		if err != nil {
			t.Fatal(err)
		}
		return id, unique, ok
	}

	// Chỉ có lượt ghép bằng đường đoán: không có lượt đã phục vụ.
	đặt("cre-1", false, 5_000, "auth_id")
	đặt("cre-2", true, 6_000, matchTraceID)
	if _, _, ok := hỏi(); ok {
		t.Fatal("lượt đoán hoặc lượt hỏng bị coi là lượt đã phục vụ")
	}

	// Lượt theo mã gốc thắng lượt đoán mở SAU nó.
	theoMa := đặt("cre-3", false, 2_000, matchTraceID)
	if id, unique, ok := hỏi(); !ok || id != theoMa || !unique {
		t.Fatalf("được %d (duy nhất %v, có %v), muốn %d duy nhất", id, unique, ok, theoMa)
	}

	// Hai lượt theo mã gốc: lượt mở sau cùng, và không còn duy nhất.
	sauCung := đặt("cre-4", false, 3_000, matchTraceID)
	if id, unique, ok := hỏi(); !ok || id != sauCung || unique {
		t.Fatalf("được %d (duy nhất %v, có %v), muốn %d không duy nhất", id, unique, ok, sauCung)
	}
}
