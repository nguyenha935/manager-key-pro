package store

import (
	"database/sql"
	"fmt"
	"log"
)

// BackfillUsageAttribution gán lại usage_records.request_id / attempt_no về
// đúng attempt dựa theo mốc thời gian bắt đầu. Trả về số hàng đã chuyển.
//
// Khoá ghép: (key_id, upstream_account) + started_at trong ±2s của
// (usage.created_at - usage.latency_ms) — ứng viên nào gần nhất là chủ thật.
// Khi có usage_requested_at (cột mới ở v18, Claim mới ghi) thì dùng nó, không
// cần trừ latency.
//
// KHÔNG đụng: usage_records.billed (hạn mức/ví đã bị trừ thật), reservation/
// credit_ledger (tầng billing tự sửa nếu cần). request_attempts.total_tokens/
// cost được cập nhật theo từng cặp (trừ cũ + cộng mới trong cùng tx) để tổng
// toàn cục không đổi. Sau đó ReaggregateRequestLogs sẽ tổng hợp từ attempt
// lên request_logs.
// SettingBackfillCursor là id usage_record cuối cùng đã xét. Việc dọn chạy theo
// lô nên phải nhớ chỗ dừng; không có nó thì mỗi lô lại quét từ đầu.
const SettingBackfillCursor = "q49_backfill_cursor"

// BackfillDone báo việc dọn đã đi hết bảng chưa.
func (d *DB) BackfillDone() bool {
	var maxID int64
	if errRow := d.sql.QueryRow(`SELECT COALESCE(MAX(id),0) FROM usage_records`).
		Scan(&maxID); errRow != nil {
		return false
	}
	return d.Settings().GetInt(SettingBackfillCursor, 0) >= maxID
}

// BackfillUsageAttribution xử lý MỘT LÔ, bắt đầu từ con trỏ đã lưu, và trả về
// (số hàng đã chuyển, con trỏ mới). Gọi lại tới khi BackfillDone() là true.
//
// Vì sao theo lô: nạp cả 9.700 hàng rồi chạy một mạch mất hơn 4 phút trên DB
// 160MB đang bị CPA tranh chấp. Đặt việc đó ở boot đã làm CPA không mở được cổng
// và cả hệ thống trả 502.
func (d *DB) BackfillUsageAttribution(limit int) (int, error) {
	if limit <= 0 {
		limit = 300
	}
	cursor := d.Settings().GetInt(SettingBackfillCursor, 0)
	rows, errQuery := d.sql.Query(`
		SELECT u.id, u.key_id, u.upstream_account,
		       u.request_id, u.attempt_no,
		       u.created_at, COALESCE(u.latency_ms, 0), u.status,
		       COALESCE(u.ref_requested_at, 0)
		  FROM usage_records u
		 WHERE u.id > ?
		   AND u.request_id IS NOT NULL
		   AND u.upstream_account IS NOT NULL
		   AND (u.ref_requested_at > 0 OR u.latency_ms IS NOT NULL)
		 ORDER BY u.id ASC LIMIT ?`, cursor, limit)
	if errQuery != nil {
		return 0, fmt.Errorf("backfill list: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	// KHÔNG mang theo cột token: hàm này chỉ ĐỔI CHỦ của usage record. Con số trên
	// attempt do RebuildAttemptTotalsFromUsage đặt lại từ nguồn usage_records.
	// Mang token theo là mời gọi phép cộng-trừ tăng dần quay lại — chính nó đã
	// làm mất 1.974.146 token khi chọn sai chủ.
	type item struct {
		id          int64
		keyID, cred string
		wrongRID    string
		wrongANO    int
		ustart      int64
	}
	var items []item
	for rows.Next() {
		var it item
		var status string
		var createdAt, latencyMs, refReqAt int64
		if errScan := rows.Scan(&it.id, &it.keyID, &it.cred,
			&it.wrongRID, &it.wrongANO,
			&createdAt, &latencyMs, &status, &refReqAt); errScan != nil {
			return 0, fmt.Errorf("backfill scan: %w", errScan)
		}
		// Tính mốc bắt đầu: ưu tiên ref_requested_at (Claim mới ghi),
		// nếu không thì trừ latency từ created_at. status='failed' mà latency
		// = 0 thì rơi về created_at − 1s (ước lượng) để ±2s vẫn có thể match.
		if refReqAt > 0 {
			it.ustart = refReqAt
		} else if latencyMs > 0 {
			it.ustart = createdAt - latencyMs
		} else {
			it.ustart = createdAt - 1000
		}
		items = append(items, it)
	}
	if errRows := rows.Err(); errRows != nil {
		return 0, fmt.Errorf("backfill iterate: %w", errRows)
	}
	if len(items) == 0 {
		// Hết hàng đủ điều kiện trong lô này, nhưng bảng có thể còn hàng KHÔNG đủ
		// điều kiện ở phía sau. Đẩy con trỏ tới hết bảng để BackfillDone chốt
		// được, thay vì quét lại vô ích mỗi 5 phút.
		var maxID int64
		if errMax := d.sql.QueryRow(`SELECT COALESCE(MAX(id),0) FROM usage_records`).
			Scan(&maxID); errMax == nil && maxID > cursor {
			_ = d.Settings().SetInt(SettingBackfillCursor, maxID)
		}
		return 0, nil
	}

	moved := 0
	for _, it := range items {
		rightRID, rightANO, ok := d.findRightAttempt(it.keyID, it.cred,
			it.ustart, it.wrongRID)
		if !ok {
			continue
		}
		if rightRID == it.wrongRID && rightANO == it.wrongANO {
			continue
		}
		// CHỈ đổi chủ của usage record. Con số trên attempt KHÔNG cộng-trừ tay:
		// phép cộng-trừ tăng dần là chính nguồn của việc mất số (khi chọn sai chủ,
		// hàng gốc bị trừ mà không ai cộng lại — 9 hàng mất 1.974.146 token).
		// RebuildAttemptTotalsFromUsage đặt lại con số TỪ NGUỒN usage_records sau
		// mỗi lô, nên sai chủ chỉ còn là gán sai, không làm bốc hơi số liệu.
		errTx := d.Tx(func(tx *sql.Tx) error {
			if _, errUp := tx.Exec(`
				UPDATE usage_records
				   SET request_id = ?, attempt_no = ?, ref_requested_at = ?
				 WHERE id = ?`,
				rightRID, rightANO, it.ustart, it.id); errUp != nil {
				return fmt.Errorf("backfill update: %w", errUp)
			}
			return nil
		})
		if errTx != nil {
			log.Printf("[mkp] backfill usage id=%d: %v", it.id, errTx)
			continue
		}
		moved++
	}
	// Sau khi đổi chủ: ĐẶT LẠI con số của attempt từ nguồn usage_records, rồi dẫn
	// xuất cột tổng. Cả hai đều idempotent, nên một lô chạy lại không tích lũy
	// sai số — khác hẳn phép cộng-trừ tăng dần đã làm mất 1.974.146 token.
	if moved > 0 {
		if _, errRebuild := d.RebuildAttemptTotalsFromUsage(); errRebuild != nil {
			return moved, errRebuild
		}
		if _, errDerive := d.DeriveAttemptTotals(); errDerive != nil {
			return moved, errDerive
		}
	}
	// Con trỏ tiến lên tới hàng cuối của lô — kể cả những hàng không phải chuyển,
	// vì chúng đã được xét.
	if last := items[len(items)-1].id; last > cursor {
		_ = d.Settings().SetInt(SettingBackfillCursor, last)
	}
	return moved, nil
}

// findRightAttempt tìm attempt đúng theo mốc bắt đầu. Cửa sổ ±2s trước, ±30s
// sau. KHÔNG rơi về hàng đợi cũ — chính hàng đợi cũ đã sinh ra lỗi gán nhầm.
//
// Trả (request_id, attempt_no, ok). ok=false khi không tìm được attempt nào
// khác request hiện tại trong (key, credential) và cùng cửa sổ.
func (d *DB) findRightAttempt(keyID, cred string, ustart int64, skipRID string) (string, int, bool) {
	var rid string
	var ano int
	err := d.sql.QueryRow(`
		SELECT request_id, attempt_no FROM request_attempts
		 WHERE key_id = ? AND upstream_account = ?
		   AND request_id <> ?
		   AND started_at BETWEEN ? AND ?
		 ORDER BY ABS(started_at - ?) ASC, attempt_no ASC, id ASC
		 LIMIT 1`,
		keyID, cred, skipRID,
		ustart-2000, ustart+2000, ustart).Scan(&rid, &ano)
	if err == nil {
		return rid, ano, true
	}
	// KHÔNG nới cửa sổ. Bản đầu nới ±30s và nó gán token cho lượt của request
	// KHÁC: usage lệch 5,3s so với attempt thật vẫn rơi vào ±30s, ORDER BY khoảng
	// cách chọn sai chủ, token bị dồn đi rồi trừ khỏi hàng gốc — 9 hàng mất
	// 1.974.146 token / 9,90 credit.
	//
	// Không tìm được chủ trong ±2s thì để nguyên chỗ đang gán. Để nguyên có thể
	// vẫn sai (đó là lỗi cũ), nhưng dồn bừa thì TẠO RA lỗi mới và làm mất số.
	return "", 0, false
}

// DeriveAttemptTotals dẫn xuất total_tokens của từng lượt gọi TỪ các cột thành
// phần, thay vì để nó là một con số ghi rời có thể lệch.
//
// Công thức đối chiếu trên DB thật: 11.136 / 11.138 lượt có
// total = in + out + cache_read + cache_creation (hai lượt còn lại là dạng cũ
// cộng cả reasoning). CPA gửi total_tokens riêng, nên trước đây nó và các cột
// thành phần là hai nguồn số độc lập — dồn một bên mà quên bên kia thì bảng log
// kể hai chuyện: nhãn nói "không có token" trong khi cột In/Out vẫn có số.
//
// Chỉ chạy trong migrate (dữ liệu cũ). Luồng chạy thật vẫn nhận total từ CPA.
func (d *DB) DeriveAttemptTotals() (int, error) {
	res, errExec := d.sql.Exec(`
		UPDATE request_attempts
		   SET total_tokens = COALESCE(input_tokens,0) + COALESCE(output_tokens,0)
		                    + COALESCE(cache_read_tokens,0)
		                    + COALESCE(cache_creation_tokens,0)
		 WHERE COALESCE(total_tokens,0) <>
		       COALESCE(input_tokens,0) + COALESCE(output_tokens,0)
		     + COALESCE(cache_read_tokens,0) + COALESCE(cache_creation_tokens,0)`)
	if errExec != nil {
		return 0, fmt.Errorf("derive attempt totals: %w", errExec)
	}
	affected, errRows := res.RowsAffected()
	if errRows != nil {
		return 0, fmt.Errorf("derive attempt totals rows: %w", errRows)
	}
	return int(affected), nil
}

// RebuildAttemptTotalsFromUsage ĐẶT LẠI token/tiền của mọi attempt bằng tổng các
// usage record đang trỏ vào chính nó.
//
// Vì sao cần: bản đầu của backfill dồn token bằng cách CỘNG-TRỪ tăng dần, và khi
// nó chọn sai chủ (cửa sổ ±30s quá rộng) thì hàng gốc bị trừ mất số mà không ai
// cộng lại — đo được 9 hàng mất 1.974.146 token / 9,90 credit.
//
// usage_records là NGUỒN, không hàng nào bị xoá, nên dựng lại từ đó là phép sửa
// đúng. Và ĐẶT LẠI thì idempotent: chạy bao nhiêu lần cũng một kết quả, khác hẳn
// cộng-trừ vốn tích lũy sai số mỗi lần chạy.
//
// KHÔNG lọc "chỉ attempt có usage": attempt vừa BỊ MẤT usage (usage đã chuyển
// sang chủ khác) cũng phải về 0, nếu không nó tiếp tục ôm token của request khác.
// Tổng con (SUM của tập rỗng) là 0 nhờ COALESCE, nên một câu UPDATE lo cả hai.
func (d *DB) RebuildAttemptTotalsFromUsage() (int, error) {
	res, errExec := d.sql.Exec(`
		UPDATE request_attempts SET
		  input_tokens = (SELECT COALESCE(SUM(u.input_tokens),0) FROM usage_records u
		                   WHERE u.request_id = request_attempts.request_id
		                     AND u.attempt_no = request_attempts.attempt_no),
		  output_tokens = (SELECT COALESCE(SUM(u.output_tokens),0) FROM usage_records u
		                    WHERE u.request_id = request_attempts.request_id
		                      AND u.attempt_no = request_attempts.attempt_no),
		  reasoning_tokens = (SELECT COALESCE(SUM(u.reasoning_tokens),0) FROM usage_records u
		                       WHERE u.request_id = request_attempts.request_id
		                         AND u.attempt_no = request_attempts.attempt_no),
		  cached_tokens = (SELECT COALESCE(SUM(u.cached_tokens),0) FROM usage_records u
		                    WHERE u.request_id = request_attempts.request_id
		                      AND u.attempt_no = request_attempts.attempt_no),
		  cache_read_tokens = (SELECT COALESCE(SUM(u.cache_read_tokens),0) FROM usage_records u
		                        WHERE u.request_id = request_attempts.request_id
		                          AND u.attempt_no = request_attempts.attempt_no),
		  cache_creation_tokens = (SELECT COALESCE(SUM(u.cache_creation_tokens),0) FROM usage_records u
		                            WHERE u.request_id = request_attempts.request_id
		                              AND u.attempt_no = request_attempts.attempt_no),
		  cost = (SELECT COALESCE(SUM(u.cost),0) FROM usage_records u
		           WHERE u.request_id = request_attempts.request_id
		             AND u.attempt_no = request_attempts.attempt_no)
		 WHERE request_attempts.request_id IS NOT NULL`)
	if errExec != nil {
		return 0, fmt.Errorf("rebuild attempt totals: %w", errExec)
	}
	affected, errRows := res.RowsAffected()
	if errRows != nil {
		return 0, fmt.Errorf("rebuild attempt totals rows: %w", errRows)
	}
	return int(affected), nil
}

// ReconcileAttemptOutcomes đồng bộ outcome của TỪNG attempt theo bằng chứng của
// chính nó. Phải chạy sau BackfillUsageAttribution: khi token được dồn sang
// attempt đúng, cột outcome KHÔNG tự đi theo, nên attempt vừa nhận token vẫn ghi
// 'failed'/'abandoned' và attempt vừa mất token vẫn ghi 'succeeded'.
//
// Quy tắc, theo đúng thứ tự bằng chứng:
//  1. có token  ⇒ succeeded (đã phục vụ thật, bất kể nhãn cũ nói gì);
//  2. 0 token + HTTP 400–599 ⇒ failed (upstream đã trả lỗi);
//  3. 0 token + đã claim + không status ⇒ giữ nguyên (upstream trả rỗng);
//  4. 0 token + CHƯA claim + request cha đã kết thúc ⇒ abandoned (CPA bỏ lượt).
//
// error_code của attempt CÓ token bị xoá: nó là nhãn của lượt gọi khác, dồn
// sang đây theo token là sai — lượt này đã phục vụ.
func (d *DB) ReconcileAttemptOutcomes() (int, error) {
	res, errExec := d.sql.Exec(`
		UPDATE request_attempts SET
		  outcome = CASE
		              WHEN COALESCE(total_tokens,0) > 0 THEN 'succeeded'
		              WHEN COALESCE(http_status,0) BETWEEN 400 AND 599 THEN 'failed'
		              -- 0 token và usage record CỦA CHÍNH LƯỢT NÀY nói failed:
		              -- nhãn phải theo bằng chứng của nó, không giữ 'succeeded'
		              -- (đo được 685 lượt ghi succeeded trong khi usage nói failed).
		              WHEN COALESCE(total_tokens,0) = 0
		                   AND EXISTS (SELECT 1 FROM usage_records u
		                                WHERE u.request_id = request_attempts.request_id
		                                  AND u.attempt_no = request_attempts.attempt_no
		                                  AND u.status = 'failed')
		                THEN 'failed'
		              -- 0 token và KHÔNG usage record nào trỏ vào lượt này: không có
		              -- bằng chứng nó phục vụ được gì. Sau khi dồn token về chủ thật,
		              -- 874 lượt rơi vào dạng này mà vẫn ghi 'succeeded'.
		              WHEN COALESCE(total_tokens,0) = 0
		                   AND NOT EXISTS (SELECT 1 FROM usage_records u
		                                    WHERE u.request_id = request_attempts.request_id
		                                      AND u.attempt_no = request_attempts.attempt_no)
		                   AND EXISTS (SELECT 1 FROM request_logs rl
		                                WHERE rl.request_id = request_attempts.request_id
		                                  AND rl.completed_at IS NOT NULL)
		                THEN 'abandoned'
		              WHEN claimed_at IS NULL
		                   AND EXISTS (SELECT 1 FROM request_logs rl
		                                WHERE rl.request_id = request_attempts.request_id
		                                  AND rl.completed_at IS NOT NULL)
		                THEN 'abandoned'
		              ELSE outcome
		            END,
		  error_code = CASE WHEN COALESCE(total_tokens,0) > 0 THEN NULL
		                    ELSE error_code END,
		  error_type = CASE WHEN COALESCE(total_tokens,0) > 0 THEN NULL
		                    ELSE error_type END,
		  error_message = CASE WHEN COALESCE(total_tokens,0) > 0 THEN NULL
		                       ELSE error_message END,
		  http_status = CASE WHEN COALESCE(total_tokens,0) > 0
		                          AND COALESCE(http_status,0) BETWEEN 400 AND 599
		                     THEN NULL ELSE http_status END`)
	if errExec != nil {
		return 0, fmt.Errorf("reconcile attempt outcomes: %w", errExec)
	}
	affected, errRows := res.RowsAffected()
	if errRows != nil {
		return 0, fmt.Errorf("reconcile attempt rows: %w", errRows)
	}
	return int(affected), nil
}

// ReaggregateRequestLogs tổng hợp lại token/cost/outcome/error_code/upstream_status
// của mỗi request TỪ các attempt của nó. Chạy sau ReconcileAttemptOutcomes.
//
// KHÔNG đụng: rejected rows (đã chốt ở quota-deny), quota_charged/refunded,
// key_package_id, upstream_account, started_at, created_at, request_context,
// response_body. Hàng log không có attempt → bỏ qua.
func (d *DB) ReaggregateRequestLogs() (int, error) {
	res, errExec := d.sql.Exec(`
		UPDATE request_logs SET
		  -- MỌI cột token đều tổng hợp lại từ attempt. Bản đầu chỉ làm
		  -- total_tokens/cost nên cột In/Out giữ số của lần gán cũ: bảng log hiện
		  -- "in 1.286.877 / out 2.664" trên hàng mà tổng token = 0 và nhãn nói
		  -- "không có token". Hai cột kể hai chuyện là lỗi Cậu bắt.
		  input_tokens = (SELECT COALESCE(SUM(a.input_tokens), 0)
		                    FROM request_attempts a
		                   WHERE a.request_id = request_logs.request_id),
		  output_tokens = (SELECT COALESCE(SUM(a.output_tokens), 0)
		                     FROM request_attempts a
		                    WHERE a.request_id = request_logs.request_id),
		  reasoning_tokens = (SELECT COALESCE(SUM(a.reasoning_tokens), 0)
		                        FROM request_attempts a
		                       WHERE a.request_id = request_logs.request_id),
		  cached_tokens = (SELECT COALESCE(SUM(a.cached_tokens), 0)
		                     FROM request_attempts a
		                    WHERE a.request_id = request_logs.request_id),
		  cache_read_tokens = (SELECT COALESCE(SUM(a.cache_read_tokens), 0)
		                         FROM request_attempts a
		                        WHERE a.request_id = request_logs.request_id),
		  cache_creation_tokens = (SELECT COALESCE(SUM(a.cache_creation_tokens), 0)
		                             FROM request_attempts a
		                            WHERE a.request_id = request_logs.request_id),
		  total_tokens = (SELECT COALESCE(SUM(a.total_tokens), 0)
		                    FROM request_attempts a
		                   WHERE a.request_id = request_logs.request_id),
		  cost        = (SELECT COALESCE(SUM(a.cost), 0)
		                   FROM request_attempts a
		                  WHERE a.request_id = request_logs.request_id),
		  outcome     = CASE
		                  WHEN COALESCE(request_logs.outcome,'') = 'rejected' THEN 'rejected'
		                  WHEN EXISTS (SELECT 1 FROM request_attempts a
		                                WHERE a.request_id = request_logs.request_id
		                                  AND (COALESCE(a.total_tokens,0) > 0
		                                       OR COALESCE(a.input_tokens,0) > 0
		                                       OR COALESCE(a.output_tokens,0) > 0))
		                    THEN 'succeeded'
		                  WHEN EXISTS (SELECT 1 FROM request_attempts a
		                                WHERE a.request_id = request_logs.request_id
		                                  AND a.outcome = 'failed'
		                                  AND a.http_status BETWEEN 400 AND 599)
		                    THEN 'failed'
		                  -- Client TỰ NGẮT mà không lượt nào lỗi upstream: 'canceled'
		                  -- vẫn là câu đúng nhất, giữ nguyên. (Hàng canceled mà CÓ
		                  -- lỗi upstream đã rơi vào nhánh 'failed' bên trên — đó là
		                  -- 249 hàng từng che mã 500/502/429.)
		                  WHEN COALESCE(request_logs.outcome,'') = 'canceled'
		                    THEN 'canceled'
		                  -- Không lượt nào sinh token và CÓ lượt lỗi: request này
		                  -- không phục vụ được gì. CPA báo 'succeeded' vì client
		                  -- nhận 200 rỗng, nhưng hàng log phải nói theo bằng chứng
		                  -- (đo được 1.336 hàng succeeded mà mọi lượt là
		                  -- abandoned/failed).
		                  WHEN EXISTS (SELECT 1 FROM request_attempts a
		                                WHERE a.request_id = request_logs.request_id
		                                  AND a.outcome = 'failed')
		                    THEN 'failed'
		                  WHEN request_logs.completed_at IS NULL
		                       AND EXISTS (SELECT 1 FROM request_attempts a
		                                    WHERE a.request_id = request_logs.request_id
		                                      AND a.outcome IN ('abandoned','in_flight'))
		                    THEN 'in_flight'
		                  -- Đã kết thúc, không lượt nào sinh token, mọi lượt bị CPA
		                  -- bỏ giữa đường: cũng không phải thành công.
		                  WHEN request_logs.completed_at IS NOT NULL
		                       AND EXISTS (SELECT 1 FROM request_attempts a
		                                    WHERE a.request_id = request_logs.request_id
		                                      AND a.outcome = 'abandoned')
		                    THEN 'failed'
		                  ELSE request_logs.outcome
		                END,
		  error_code  = CASE
		                  WHEN COALESCE(request_logs.outcome,'') = 'rejected' THEN request_logs.error_code
		                  WHEN EXISTS (SELECT 1 FROM request_attempts a
		                                WHERE a.request_id = request_logs.request_id
		                                  AND a.outcome = 'succeeded'
		                                  AND a.total_tokens > 0)
		                    THEN NULL
		                  ELSE COALESCE(
		                         (SELECT a.error_code FROM request_attempts a
		                           WHERE a.request_id = request_logs.request_id
		                             AND a.outcome IN ('failed','abandoned')
		                             AND a.error_code IS NOT NULL AND a.error_code <> ''
		                           ORDER BY a.attempt_no DESC LIMIT 1),
		                         (SELECT CASE
		                                   WHEN a.http_status = 402 THEN 'upstream_credit'
		                                   WHEN a.http_status IN (408, 504) THEN 'upstream_timeout'
		                                   WHEN a.http_status = 429 THEN 'rate_limited'
		                                   WHEN a.http_status = 502 THEN 'upstream_gateway_error'
		                                   WHEN a.http_status = 503 THEN 'upstream_overloaded'
		                                   WHEN a.http_status >= 500 THEN 'upstream_failing'
		                                   WHEN a.http_status >= 400 THEN 'upstream_other'
		                                   ELSE NULL END
		                            FROM request_attempts a
		                           WHERE a.request_id = request_logs.request_id
		                             AND a.http_status BETWEEN 400 AND 599
		                           ORDER BY a.attempt_no DESC LIMIT 1),
		                         -- Client tự ngắt, 0 token, không lỗi upstream: nói
		                         -- đúng là client ngắt. Nhãn này giờ chỉ còn đúng
		                         -- nghĩa, vì hàng canceled CÓ token đã thành succeeded
		                         -- ở nhánh đầu — đúng chỗ Cậu bắt "ngắt sớm mà vẫn có
		                         -- in/out".
		                         CASE WHEN COALESCE(request_logs.outcome,'') = 'canceled'
		                              THEN 'client_canceled' ELSE NULL END,
		                         -- Không lượt nào sinh token và không lượt nào có mã
		                         -- HTTP lỗi: request này chẳng phục vụ được gì. Mã sẵn
		                         -- có cho đúng chuyện đó là no_tokens. Nhánh này cũng
		                         -- dọn nhãn 'retry_succeeded' trên hàng 0 token — nhãn
		                         -- đó khẳng định một lượt retry đã phục vụ thật.
		                         CASE WHEN NOT EXISTS (SELECT 1 FROM request_attempts a
		                                                WHERE a.request_id = request_logs.request_id
		                                                  AND COALESCE(a.total_tokens,0) > 0)
		                                   AND NOT EXISTS (SELECT 1 FROM request_attempts a
		                                                    WHERE a.request_id = request_logs.request_id
		                                                      AND a.http_status BETWEEN 400 AND 599)
		                              THEN 'no_tokens' ELSE NULL END,
		                         CASE WHEN request_logs.error_code IN
		                                   ('retry_succeeded','no_tokens','upstream_no_reply',
		                                    'client_canceled','client_canceled_after_serve')
		                              THEN NULL ELSE request_logs.error_code END)
		                END,
		  upstream_status = CASE
		                     WHEN COALESCE(request_logs.outcome,'') = 'rejected' THEN request_logs.upstream_status
		                     ELSE (
		                       SELECT a.http_status FROM request_attempts a
		                        WHERE a.request_id = request_logs.request_id
		                        ORDER BY a.attempt_no DESC LIMIT 1)
		                   END
		 WHERE request_logs.request_id IS NOT NULL
		   AND EXISTS (SELECT 1 FROM request_attempts a
		                WHERE a.request_id = request_logs.request_id)
		   AND COALESCE(request_logs.outcome, '') <> 'rejected'`)
	if errExec != nil {
		return 0, fmt.Errorf("reaggregate: %w", errExec)
	}
	affected, errRows := res.RowsAffected()
	if errRows != nil {
		return 0, fmt.Errorf("reaggregate rows: %w", errRows)
	}
	return int(affected), nil
}
