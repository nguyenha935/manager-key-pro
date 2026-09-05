package store

import (
	"path/filepath"
	"testing"
)

// Đếm theo LƯỢT, và 'abandoned' không phải lỗi của credential.
//
// Hai vế giữ cạnh nhau vì chúng là cùng một câu hỏi: "credential này có tồi
// không". Vế đếm theo lượt giữ cho lần hỏng của credential thứ nhất không bị
// lượt retry thành công xoá đi. Vế 'abandoned' giữ cho plugin không bắt
// credential chịu tội vì chính plugin thiếu usage record.
func TestOutcomeCountsByCredentialCountsAttemptsAndIgnoresAbandoned(t *testing.T) {
	db, errOpen := Open(filepath.Join(t.TempDir(), "cred.db"))
	if errOpen != nil {
		t.Fatalf("open db: %v", errOpen)
	}
	defer db.Close()

	now := Now()
	// request_attempts.request_id là FK trỏ request_logs, nên hàng cha phải có
	// trước — cùng lý do khiến bản trước của test này đỏ với "FOREIGN KEY
	// constraint failed": DB test mở với foreign_keys(ON) y như production.
	parent := map[string]bool{}
	seed := func(requestID string, attemptNo int, cred, outcome string) {
		t.Helper()
		if !parent[requestID] {
			if _, errLog := db.SQL().Exec(
				`INSERT INTO request_logs (request_id, mode, created_at) VALUES (?, 'standard', ?)`,
				requestID, now); errLog != nil {
				t.Fatalf("seed request_logs %s: %v", requestID, errLog)
			}
			parent[requestID] = true
		}
		if _, errExec := db.SQL().Exec(`
			INSERT INTO request_attempts (request_id, attempt_no, upstream_account, outcome, created_at)
			VALUES (?, ?, ?, ?, ?)`, requestID, attemptNo, cred, outcome, now); errExec != nil {
			t.Fatalf("seed attempt %s#%d: %v", requestID, attemptNo, errExec)
		}
	}

	// Một request MỘT LẦN retry: credential A hỏng, credential B phục vụ. Theo
	// request_logs đây là 1 request thành công và lần hỏng của A biến mất.
	seed("req-retry", 1, "cred-a", "failed")
	seed("req-retry", 2, "cred-b", "succeeded")
	// A còn một lượt thành công, để nó không phải hàng toàn-lỗi.
	seed("req-ok", 1, "cred-a", "succeeded")
	// Hai lượt bị bỏ giữa đường của A — KHÔNG được vào vế nào.
	seed("req-ab1", 1, "cred-a", "abandoned")
	seed("req-ab2", 1, "cred-a", "abandoned")
	// Hàng thiếu credential không được tạo khoá rỗng trong map.
	seed("req-nocred", 1, "", "failed")

	counts, errCounts := db.RequestAttempts().OutcomeCountsByCredential()
	if errCounts != nil {
		t.Fatalf("OutcomeCountsByCredential: %v", errCounts)
	}

	a := counts["cred-a"]
	if a.Succeeded != 1 || a.Failed != 1 {
		t.Errorf("cred-a = %d ok / %d loi, muon 1/1 — lan hong cua credential dau chuoi phai con lai, va 2 luot abandoned khong duoc tinh", a.Succeeded, a.Failed)
	}
	b := counts["cred-b"]
	if b.Succeeded != 1 || b.Failed != 0 {
		t.Errorf("cred-b = %d ok / %d loi, muon 1/0", b.Succeeded, b.Failed)
	}
	if _, present := counts[""]; present {
		t.Error("map co khoa rong — hang thieu upstream_account phai bi loai")
	}
	if len(counts) != 2 {
		t.Errorf("co %d credential trong map, muon 2: %v", len(counts), counts)
	}
}
