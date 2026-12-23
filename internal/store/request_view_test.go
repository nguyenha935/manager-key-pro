package store

import (
	"path/filepath"
	"strings"
	"testing"
)

func openViewDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// Khung nhìn cộng tiền và token của MỌI dòng chốt một request, còn các cột
// token của dòng log chỉ lấy dòng đã phục vụ. Request chưa có dòng chốt nào ra
// số 0 và nhà cung cấp lấy từ bản chụp lúc chọn credential.
func TestKhungNhinCongDungMoiDongChot(t *testing.T) {
	db := openViewDB(t)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.SQL().Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO requests (request_id, key_id, user_id, started_at, auth_provider)
	      VALUES ('r1', 'k', 'u', 1000, 'chup'), ('r2', 'k', 'u', 2000, 'chup2')`)
	exec(`INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id, settled_at,
	        provider, cost_micro, charged_wallet_micro, charged_quota_micro_equiv, uncovered_micro,
	        total_tokens, uncached_input, cache_read, cache_write, output, served_chars)
	      VALUES ('r1', 'served', 'served', 'k', 'u', 1100, 'that', 100, 30, 50, 20, 10, 3, 2, 1, 4, 9),
	             ('r1', 'attempt:2', 'interrupted', 'k', 'u', 1050, 'khac', 7, 7, 0, 0, 5, 1, 0, 0, 4, 0)`)

	type row struct {
		cost, charged, wallet, quota, uncovered, lines, settled, settledIn, settledOut int64
		total, output, chars                                                           int64
		provider                                                                       string
	}
	read := func(id string) row {
		t.Helper()
		var r row
		if err := db.SQL().QueryRow(`
			SELECT cost_micro, charged_micro, charged_wallet_micro, charged_quota_micro,
			       uncovered_micro, settlement_lines, settled_tokens, settled_input, settled_output,
			       total_tokens, output_tokens, served_chars, provider
			  FROM request_view WHERE request_id = ?`, id).Scan(
			&r.cost, &r.charged, &r.wallet, &r.quota, &r.uncovered, &r.lines,
			&r.settled, &r.settledIn, &r.settledOut, &r.total, &r.output, &r.chars, &r.provider); err != nil {
			t.Fatalf("đọc %s: %v", id, err)
		}
		return r
	}
	want1 := row{cost: 107, charged: 87, wallet: 37, quota: 50, uncovered: 20, lines: 2,
		settled: 15, settledIn: 7, settledOut: 8, total: 10, output: 4, chars: 9, provider: "that"}
	if got := read("r1"); got != want1 {
		t.Fatalf("r1 = %+v\nmuốn %+v", got, want1)
	}
	if got := read("r2"); got != (row{provider: "chup2"}) {
		t.Fatalf("request chưa chốt = %+v, muốn toàn số 0 và nhà cung cấp chup2", got)
	}
}

// Khung nhìn KHÔNG được gộp lại cả bảng settlements cho từng câu hỏi. Bản nối
// bảng gộp theo request_id làm mọi câu hỏi qua khung nhìn tốn 0,4-0,7 giây
// trên hơn một trăm nghìn dòng chốt, kể cả câu chỉ lấy hai mươi hàng, và chậm dần theo
// bảng. Câu hỏi theo thời gian phải đi bằng chỉ mục của requests.
func TestKhungNhinKhongGopCaBangChot(t *testing.T) {
	db := openViewDB(t)
	for _, c := range []struct {
		name, query, index string
	}{
		{"hai mươi hàng mới nhất",
			`SELECT request_id, cost_micro, settled_tokens FROM request_view ORDER BY started_at DESC LIMIT 20`,
			"idx_requests_time"},
		{"hàng của một key",
			`SELECT request_id, charged_micro FROM request_view WHERE key_id = 'k' ORDER BY started_at DESC LIMIT 50`,
			"idx_requests_key_time"},
		{"nhóm theo model trong một khoảng",
			`SELECT model_resolved, SUM(settled_tokens), SUM(cost_micro) FROM request_view WHERE started_at > 0 GROUP BY 1`,
			"idx_requests_time"},
	} {
		rows, err := db.SQL().Query(`EXPLAIN QUERY PLAN ` + c.query)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		_ = rows.Close()
		joined := strings.Join(plan, " | ")
		if strings.Contains(joined, "MATERIALIZE") {
			t.Errorf("%s gộp lại bảng: %s", c.name, joined)
		}
		if !strings.Contains(joined, c.index) {
			t.Errorf("%s không đi bằng %s: %s", c.name, c.index, joined)
		}
	}
}
