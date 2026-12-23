package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/usage"
)

// bangNhaCungCap gọi tuyến thống kê nhóm theo credential và trả cả hai bảng:
// bảng chung và bảng nhà cung cấp.
func bangNhaCungCap(t *testing.T, app *App, query string) ([]usage.Row, []credentialUsageRow) {
	t.Helper()
	status, body := call(t, app, "GET", "/usage/analytics?group=provider_key&metric=token&"+query, nil)
	if status != http.StatusOK {
		t.Fatalf("GET /usage/analytics?%s trả %d: %s", query, status, body)
	}
	var out struct {
		Rows      []usage.Row          `json:"rows"`
		Providers []credentialUsageRow `json:"providers"`
	}
	if errBody := json.Unmarshal(body, &out); errBody != nil {
		t.Fatalf("đọc trả lời thống kê: %v", errBody)
	}
	return out.Rows, out.Providers
}

// TestBangNhaCungCapCungTapVoiBangChung canh luật người vận hành chốt 2026-09-30: bảng nhà
// cung cấp của trang Tổng quan nói về ĐÚNG tập request của bảng chung. Bản trước
// tự hỏi "năm phút gần nhất" và bỏ qua bộ lọc, nên xem một ngày thì bảng chung
// có credential chạy hai giờ trước còn bảng nhà cung cấp không có, và lọc theo
// một key thì bảng nhà cung cấp vẫn hiện số của mọi key.
func TestBangNhaCungCapCungTapVoiBangChung(t *testing.T) {
	app := newTestApp(t)
	seedRequest(t, app.DB)
	now := store.Now()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, errExec := app.DB.SQL().Exec(query, args...); errExec != nil {
			t.Fatalf("dựng dữ liệu: %v", errExec)
		}
	}
	themRequest := func(id, key, auth, outcome string, at int64) {
		exec(`INSERT INTO requests (request_id, key_id, user_id, model_requested, model_resolved,
				started_at, finalized_at, outcome, selected_auth_id)
			VALUES (?,?,'u1','claude-opus-4','claude-opus-4',?,?,?,?)`, id, key, at, at, outcome, auth)
	}
	// r1 của seedRequest: auth-1, 1900 token, 4200 credit.
	exec(`UPDATE requests SET selected_auth_id = 'auth-1' WHERE request_id = 'r1'`)
	exec(`INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce, created_at, updated_at)
		VALUES ('k2','u1','hash2',X'00',X'00',?,?)`, now, now)
	// Hai giờ trước: ngoài năm phút, trong một ngày.
	themRequest("r3", "k1", "auth-2", "failed", now-2*3600_000)
	// Cùng credential với r1 nhưng của key khác, sớm hơn một giây, và mang nhãn
	// CŨ: credential được đặt lại nhãn giữa hai lượt. Nhóm theo cả nhãn như bản
	// "5 phút" cũ là tách auth-1 thành hai hàng.
	themRequest("r4", "k2", "auth-1", "canceled", now-1000)
	exec(`UPDATE requests SET auth_label = ? WHERE request_id = ?`, "nhãn mới", "r1")
	exec(`UPDATE requests SET auth_label = ? WHERE request_id = ?`, "nhãn cũ", "r4")
	// Bị chặn ở cửa plugin, chưa tới credential nào.
	themRequest("r5", "k1", "", "failed", now)

	theoMa := func(ps []credentialUsageRow) map[string]credentialUsageRow {
		m := map[string]credentialUsageRow{}
		for _, p := range ps {
			m[p.AuthID] = p
		}
		return m
	}

	for _, tc := range []struct {
		ten, query string
		mong       map[string]int64 // mã credential -> số lượt
	}{
		{"một ngày", "range=1d", map[string]int64{"auth-1": 2, "auth-2": 1}},
		{"một giờ", "range=1h", map[string]int64{"auth-1": 2}},
		{"một ngày, lọc key k2", "range=1d&key_id=k2", map[string]int64{"auth-1": 1}},
	} {
		rows, providers := bangNhaCungCap(t, app, tc.query)
		got := theoMa(providers)
		if len(providers) != len(tc.mong) {
			t.Errorf("%s: bảng nhà cung cấp có %d credential %v, mong %v", tc.ten, len(got), providers, tc.mong)
		}
		for ma, luot := range tc.mong {
			if got[ma].Requests != luot {
				t.Errorf("%s: %s có %d lượt, mong %d", tc.ten, ma, got[ma].Requests, luot)
			}
		}
		// Nhãn là nhãn của lượt MỚI NHẤT trong khoảng.
		want := "nhãn mới"
		if tc.query == "range=1d&key_id=k2" {
			want = "nhãn cũ" // lọc key k2 thì chỉ còn r4
		}
		if got["auth-1"].Label != want {
			t.Errorf("%s: nhãn của auth-1 là %q, mong %q", tc.ten, got["auth-1"].Label, want)
		}
		// Mỗi credential cho ĐÚNG số của nó ở bảng chung khi nhóm theo credential:
		// lượt, token, credit, lỗi, stream canceled và lần gọi cuối.
		for _, r := range rows {
			if r.Key == "(không rõ)" {
				if _, lot := got[""]; lot {
					t.Errorf("%s: request bị chặn ở cửa lọt vào bảng nhà cung cấp", tc.ten)
				}
				continue
			}
			p, co := got[r.Key]
			if !co {
				t.Errorf("%s: bảng chung có %s mà bảng nhà cung cấp không có", tc.ten, r.Key)
				continue
			}
			if p.Requests != r.Requests || p.Tokens != r.Tokens || p.Credit != r.Credit ||
				p.Failed != r.Failed || p.Canceled != r.Canceled || p.LastUsed != r.LastUsed {
				t.Errorf("%s: %s lệch bảng chung\n  nhà cung cấp %+v\n  bảng chung   %+v", tc.ten, r.Key, p, r)
			}
		}
	}
}
