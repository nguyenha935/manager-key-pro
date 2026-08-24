package store

import (
	"fmt"
	"path/filepath"
	"testing"
)

// Chuỗi attempt của cả trang log phải lấy được trong MỘT truy vấn, nhóm theo
// request và đúng thứ tự lượt — trang log không thể gọi ListByRequest từng dòng.
func TestListByRequestsGroupsChainsInOrder(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "chains.db"))
	seedKeyForLog(t, db, "k_ch", "u_ch")
	// attempt tham chiếu request_logs, nên mỗi request cần một hàng log trước.
	for _, req := range []string{"req-b", "req-a"} {
		if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
			(request_id, key_id, mode, created_at) VALUES (?, 'k_ch', 'standard', 1)`, req); errExec != nil {
			t.Fatalf("seed log %s: %v", req, errExec)
		}
	}
	for _, req := range []string{"req-b", "req-a"} {
		for i := 0; i < 3; i++ {
			if _, errReg := db.RequestAttempts().Register(RegisterAttemptInput{
				RequestID: req, KeyID: "k_ch", UpstreamAccount: fmt.Sprintf("claude:apikey:%s%d", req, i),
			}); errReg != nil {
				t.Fatalf("register %s #%d: %v", req, i+1, errReg)
			}
		}
	}
	chains, errChains := db.RequestAttempts().ListByRequests([]string{"req-a", "req-b", "req-none"})
	if errChains != nil {
		t.Fatalf("ListByRequests: %v", errChains)
	}
	if len(chains) != 2 {
		t.Fatalf("phải có đúng 2 request có attempt, có %d", len(chains))
	}
	for _, req := range []string{"req-a", "req-b"} {
		chain := chains[req]
		if len(chain) != 3 {
			t.Fatalf("%s: phải 3 attempt, có %d", req, len(chain))
		}
		for i, a := range chain {
			if a.AttemptNo != i+1 {
				t.Errorf("%s: attempt %d lệch thứ tự (%d)", req, i+1, a.AttemptNo)
			}
			if a.RequestID != req {
				t.Errorf("attempt lọt nhóm sai: %q thay vì %q", a.RequestID, req)
			}
		}
	}
	if _, ok := chains["req-none"]; ok {
		t.Error("request không có attempt không được xuất hiện trong map")
	}
}

// Danh sách rỗng là trường hợp bình thường (trang log lọc ra 0 dòng), không lỗi.
func TestListByRequestsEmpty(t *testing.T) {
	db := openTestDB(t, filepath.Join(t.TempDir(), "chains-empty.db"))
	chains, errChains := db.RequestAttempts().ListByRequests(nil)
	if errChains != nil {
		t.Fatalf("empty input: %v", errChains)
	}
	if len(chains) != 0 {
		t.Fatalf("muốn map rỗng, có %d mục", len(chains))
	}
}
