package plugin

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// "Đang xử lý" phải là request THẬT SỰ còn chạy.
//
// Lỗi Cậu bắt được: trang tổng quan báo 27 đang xử lý trong khi hệ thống chỉ chạy
// một hai lượt. Nguyên nhân: đếm mọi reservation 'open', mà hold của request đã
// xong thường bị bỏ lại 'open' do usage.handle claim lệch attempt (nó lấy attempt
// chưa claim CŨ NHẤT của cùng key/credential, không phải attempt của chính nó).
// Đếm rác không phải đếm việc đang chạy.
func TestAnalyticsInflightCountsOnlyRunningRequests(t *testing.T) {
	booted := bootTestApp(t)
	db := booted.db
	now := store.Now()

	if _, errExec := db.SQL().Exec(`INSERT INTO users
		(id, username, role, status, referral_code, created_at)
		VALUES ('u_if', 'u_if', 'user', 'active', 'ref_if', 1)`); errExec != nil {
		t.Fatalf("seed user: %v", errExec)
	}
	if _, errExec := db.SQL().Exec(`INSERT INTO keys
		(id, user_id, key_hash, key_cipher, key_nonce, prefix, name, status, created_at, updated_at)
		VALUES ('k_if', 'u_if', 'hash_if', x'00', x'00', 'sk-if', 'k', 'active', 1, 1)`); errExec != nil {
		t.Fatalf("seed key: %v", errExec)
	}

	// Ba reservation 'open' với ba tình huống khác nhau.
	cases := []struct{ reqID, outcome string }{
		{"r-running", ""},           // chưa có kết thúc → ĐANG chạy
		{"r-inflight", "in_flight"}, // vẫn đang chạy
		{"r-done", "succeeded"},     // đã xong, hold bị bỏ lại
		{"r-failed", "failed"},      // đã xong, hold bị bỏ lại
	}
	for _, c := range cases {
		if _, errExec := db.SQL().Exec(`INSERT INTO reservations
			(reservation_id, key_id, user_id, model, hold, source, status, created_at)
			VALUES (?, 'k_if', 'u_if', 'claude-opus-5', 100, 'key_quota', 'open', ?)`,
			c.reqID, now); errExec != nil {
			t.Fatalf("seed reservation %s: %v", c.reqID, errExec)
		}
		if _, errExec := db.SQL().Exec(`INSERT INTO request_logs
			(request_id, key_id, mode, outcome, created_at)
			VALUES (?, 'k_if', 'standard', ?, ?)`,
			c.reqID, nullOrEmpty(c.outcome), now); errExec != nil {
			t.Fatalf("seed log %s: %v", c.reqID, errExec)
		}
	}

	out := decodeAnalytics(t, nil)
	live, _ := out["live"].(map[string]any)
	if live == nil {
		t.Fatal("khong co khoi live")
	}
	if live["inflight"] != float64(2) {
		t.Errorf("inflight = %v, muon 2 (chi request con chay)", live["inflight"])
	}

	// Hold của request ĐÃ kết thúc phải TỰ ĐÓNG ngay ở đường đọc analytics —
	// không nằm lại 'open' rồi cần một badge cảnh báo để giải thích.
	var stillOpen int64
	if errRow := db.SQL().QueryRow(`
		SELECT COUNT(1) FROM reservations r
		 WHERE r.status = 'open'
		   AND EXISTS (SELECT 1 FROM request_logs rl
		                WHERE rl.request_id = r.reservation_id
		                  AND rl.outcome IS NOT NULL
		                  AND rl.outcome <> 'in_flight')`).Scan(&stillOpen); errRow != nil {
		t.Fatalf("dem hold treo: %v", errRow)
	}
	if stillOpen != 0 {
		t.Errorf("con %d hold cua request da ket thuc chua duoc dong", stillOpen)
	}

	// Hold của request còn chạy KHÔNG được đóng oan.
	var runningOpen int64
	if errRow := db.SQL().QueryRow(`
		SELECT COUNT(1) FROM reservations WHERE status = 'open'`).Scan(&runningOpen); errRow != nil {
		t.Fatalf("dem hold open: %v", errRow)
	}
	if runningOpen != 2 {
		t.Errorf("con %d hold open, muon 2 (dung cac request con chay)", runningOpen)
	}
}

func nullOrEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}
