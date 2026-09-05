package store

import (
	"testing"
)

// TestBackfillIsBatchedAndResumable khoá bài học đắt nhất của Q49: việc dọn
// dữ liệu cũ KHÔNG được chạy một mạch. Lần deploy đầu đặt nó trong migrate v18,
// nó chặn boot hơn 4 phút, CPA không mở được cổng và cả hệ thống trả 502.
//
// Test này khẳng định ba tính chất giữ cho tai nạn đó không lặp lại:
//  1. một lần gọi chỉ xử lý tối đa `limit` hàng;
//  2. con trỏ tiến độ được ghi lại, nên gọi tiếp là đi tiếp chứ không quét lại;
//  3. BackfillDone() chốt được khi đi hết bảng.
func TestBackfillIsBatchedAndResumable(t *testing.T) {
	db := raTestDB(t)
	const cred = "claude:apikey:batch001"
	base := Now()

	// 12 cặp request: mỗi cặp một usage bị gán sai sang request liền trước.
	const pairs = 12
	for i := 0; i < pairs; i++ {
		wrongRID := "req-w" + itoa(i)
		rightRID := "req-r" + itoa(i)
		seedLog(t, db, wrongRID, "key-bt")
		seedLog(t, db, rightRID, "key-bt")
		// Hai lượt cách nhau 60s để phép ghép theo mốc phân biệt được.
		registerAt(t, db, wrongRID, "key-bt", cred, base+int64(i)*200_000)
		registerAt(t, db, rightRID, "key-bt", cred, base+int64(i)*200_000+60_000)
		if _, errExec := db.SQL().Exec(`
			UPDATE request_attempts SET input_tokens = 100, total_tokens = 100, cost = 200,
				claimed_at = ?, outcome = 'succeeded'
			 WHERE request_id = ? AND attempt_no = 1`,
			base+int64(i)*200_000+61_000, wrongRID); errExec != nil {
			t.Fatalf("seed wrong %d: %v", i, errExec)
		}
		// usage: mốc bắt đầu khớp rightRID, nhưng đang gán vào wrongRID.
		seedUsage(t, db, "key-bt", cred, wrongRID, 1,
			base+int64(i)*200_000+61_000, 1_000, 100, 200)
	}

	if db.BackfillDone() {
		t.Fatal("chưa dọn gì mà đã báo xong")
	}

	// Lô 5: chỉ được xử lý tối đa 5 hàng.
	moved1, errBatch1 := db.BackfillUsageAttribution(5)
	if errBatch1 != nil {
		t.Fatalf("lô 1: %v", errBatch1)
	}
	if moved1 > 5 {
		t.Fatalf("lô giới hạn 5 mà chuyển %d hàng — không theo lô, sẽ chặn boot lại",
			moved1)
	}
	if moved1 == 0 {
		t.Fatal("lô 1 không chuyển hàng nào")
	}
	cursor1 := db.Settings().GetInt(SettingBackfillCursor, 0)
	if cursor1 == 0 {
		t.Fatal("con trỏ tiến độ không được ghi — restart là quét lại từ đầu")
	}
	if db.BackfillDone() {
		t.Fatal("mới một lô mà đã báo xong")
	}

	// Các lô tiếp: con trỏ phải TIẾN, không đứng im (đứng im = vòng lặp vô tận
	// trong janitor).
	total := moved1
	prevCursor := cursor1
	for round := 0; round < 20 && !db.BackfillDone(); round++ {
		moved, errBatch := db.BackfillUsageAttribution(5)
		if errBatch != nil {
			t.Fatalf("lô %d: %v", round+2, errBatch)
		}
		total += moved
		cursor := db.Settings().GetInt(SettingBackfillCursor, 0)
		if cursor <= prevCursor && !db.BackfillDone() {
			t.Fatalf("con trỏ đứng im ở %d — janitor sẽ quét lại mãi", cursor)
		}
		prevCursor = cursor
	}

	if !db.BackfillDone() {
		t.Fatal("sau 20 lô vẫn chưa xong với 12 hàng")
	}
	if total != pairs {
		t.Errorf("tổng chuyển %d hàng, muốn %d", total, pairs)
	}

	// Đã xong thì gọi thêm không làm gì nữa — janitor gọi mỗi 5 phút suốt đời.
	moved, errAfter := db.BackfillUsageAttribution(5)
	if errAfter != nil {
		t.Fatalf("gọi sau khi xong: %v", errAfter)
	}
	if moved != 0 {
		t.Errorf("đã xong mà vẫn chuyển %d hàng", moved)
	}

	// Kết quả cuối phải đúng: mỗi usage về đúng chủ.
	for i := 0; i < pairs; i++ {
		wrongTok, _ := attemptTokens(t, db, "req-w"+itoa(i), 1)
		rightTok, _ := attemptTokens(t, db, "req-r"+itoa(i), 1)
		if wrongTok != 0 {
			t.Errorf("req-w%d vẫn giữ %d token", i, wrongTok)
		}
		if rightTok != 100 {
			t.Errorf("req-r%d nhận %d token, muốn 100", i, rightTok)
		}
	}
}

// itoa tránh import strconv chỉ để ghép tên trong test.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}
