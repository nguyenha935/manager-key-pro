package request

import (
	"strings"
	"testing"
)

// TestTimLuotMoCoiKhongDocCaLichSu: mỗi lần chốt đi tìm lượt gọi mồ côi của cặp key và
// credential. Chỉ mục phải là chỉ mục riêng của lượt mồ côi: dùng chỉ mục của mọi lượt
// thì chốt càng ngày càng chậm, vì bảng ấy không bao giờ được dọn.
func TestTimLuotMoCoiKhongDocCaLichSu(t *testing.T) {
	db := newRatioDB(t)
	rows, err := db.SQL().Query(`EXPLAIN QUERY PLAN `+orphanSQL, "khoa-1", "cre-1", 1_000_000, claimWindow)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var kế []string
	for rows.Next() {
		var id, cha, bỏ int
		var bước string
		if err := rows.Scan(&id, &cha, &bỏ, &bước); err != nil {
			t.Fatal(err)
		}
		kế = append(kế, bước)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(kế, "\n"), "idx_attempt_orphan (key_id=? AND auth_id=?)") {
		t.Errorf("kế hoạch đọc:\n%s", strings.Join(kế, "\n"))
	}
}
