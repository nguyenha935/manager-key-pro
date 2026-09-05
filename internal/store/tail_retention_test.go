package store

import (
	"path/filepath"
	"testing"
)

// Đuôi api-key là thứ DUY NHẤT nhận diện credential trong log đã ghi: id là băm
// nên admin không đối chiếu được với gì cả. Xoá hàng catalog thì được — credential
// đó thật sự không route được nữa — nhưng xoá đuôi thì làm mù lịch sử.
//
// Đo được trên DB thật 2026-09-03: 82 credential từng phục vụ, chỉ 25 còn tra ra
// được; 23.689/33.418 lượt trong 7 ngày (71%) hiện "không đọc được nhận diện".
func TestPruneKeepsTailWhileLogsStillReferenceIt(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "tail.db"))
	seedKeyForLog(t, db, "k_tail", "u_tail")

	const usedID = "openai-compatibility:bddevlab:a1c8233fa473"
	const unusedID = "openai-compatibility:ghost:000000000000"
	const keptID = "claude:apikey:fd74e9378020"

	for _, id := range []string{usedID, unusedID, keptID} {
		if _, errExec := db.SQL().Exec(`INSERT INTO upstream_accounts
			(id, provider, source, status, first_seen, last_seen)
			VALUES (?, 'x', 'config', 'active', 1, 1)`, id); errExec != nil {
			t.Fatalf("seed catalog %s: %v", id, errExec)
		}
		if errSet := db.Settings().Set("upstream_tail."+id, "22"); errSet != nil {
			t.Fatalf("seed tail %s: %v", id, errSet)
		}
	}
	// Chỉ usedID có lịch sử.
	if _, errExec := db.SQL().Exec(`INSERT INTO usage_records
		(key_id, user_id, upstream_account, status, billed, created_at, ref_id)
		VALUES ('k_tail', 'u_tail', ?, 'ok', 1, 1, 'usage:r1:1')`, usedID); errExec != nil {
		t.Fatalf("seed usage: %v", errExec)
	}

	// Import mới chỉ còn thấy keptID: hai cái kia rời config.
	removed, stale, errPrune := db.UpstreamAccounts().DeleteSynthesizedNotIn(
		map[string]bool{keptID: true})
	if errPrune != nil {
		t.Fatalf("prune: %v", errPrune)
	}
	if removed != 2 {
		t.Errorf("xoá %d hàng catalog, muốn 2 (%v)", removed, stale)
	}

	// Hàng catalog: cả hai đi.
	for _, id := range []string{usedID, unusedID} {
		var n int
		if errRow := db.SQL().QueryRow(
			`SELECT COUNT(*) FROM upstream_accounts WHERE id = ?`, id).Scan(&n); errRow != nil {
			t.Fatalf("đếm catalog: %v", errRow)
		}
		if n != 0 {
			t.Errorf("hàng catalog %s vẫn còn", id)
		}
	}

	// Đuôi: cái CÒN LỊCH SỬ phải ở lại, cái không ai nhắc mới bị xoá.
	if tail := db.Settings().Get("upstream_tail." + usedID); tail != "22" {
		t.Errorf("đuôi của credential CÒN lịch sử bị xoá: %q — 71%% log mù chính từ đây", tail)
	}
	if tail := db.Settings().Get("upstream_tail." + unusedID); tail != "" {
		t.Errorf("đuôi của credential KHÔNG ai nhắc vẫn còn: %q", tail)
	}
	if tail := db.Settings().Get("upstream_tail." + keptID); tail != "22" {
		t.Errorf("đuôi của credential còn trong config bị xoá: %q", tail)
	}
}

// Lịch sử ở request_attempts (không có usage_records) cũng đủ giữ đuôi: đường
// attempt là nơi ghi credential cho lượt gọi lỗi, và đó chính là những lượt admin
// cần đọc lại nhất.
func TestPruneKeepsTailReferencedOnlyByAttempts(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "tail2.db"))

	const id = "openai-compatibility:hermesgate:fa6ef8be6278"
	if _, errExec := db.SQL().Exec(`INSERT INTO upstream_accounts
		(id, provider, source, status, first_seen, last_seen)
		VALUES (?, 'x', 'config', 'active', 1, 1)`, id); errExec != nil {
		t.Fatalf("seed catalog: %v", errExec)
	}
	if errSet := db.Settings().Set("upstream_tail."+id, "78"); errSet != nil {
		t.Fatalf("seed tail: %v", errSet)
	}
	// request_attempts.request_id có FK sang request_logs, nên hàng cha phải có
	// trước — không phải chi tiết trang trí: nó là lý do bản test đầu đỏ.
	if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
		(request_id, mode, created_at) VALUES ('r-att', 'standard', 1)`); errExec != nil {
		t.Fatalf("seed request log: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO request_attempts
		(request_id, attempt_no, upstream_account, created_at)
		VALUES ('r-att', 1, ?, 1)`, id); errExec != nil {
		t.Fatalf("seed attempt: %v", errExec)
	}

	if _, _, errPrune := db.UpstreamAccounts().DeleteSynthesizedNotIn(
		map[string]bool{"claude:apikey:keepme00000": true}); errPrune != nil {
		t.Fatalf("prune: %v", errPrune)
	}
	if tail := db.Settings().Get("upstream_tail." + id); tail != "78" {
		t.Errorf("đuôi bị xoá dù request_attempts còn trỏ tới: %q", tail)
	}
}
