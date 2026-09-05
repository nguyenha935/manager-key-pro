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

// SettingBackfillFinalDone chốt "đã chạy xong lô cuối của phần DỌN LỊCH SỬ" —
// hai câu UPDATE toàn bảng (ReconcileAttemptOutcomes + ReaggregateRequestLogs)
// chỉ chạy đúng MỘT LẦN trong đời một DB.
//
// Vì sao cần cờ riêng thay vì chỉ dựa vào BackfillDone: BackfillDone so con trỏ
// với MAX(id) của usage_records — một bảng CÒN ĐƯỢC GHI liên tục. Có lưu lượng
// thật thì hàng mới đẩy MAX(id) vượt con trỏ mỗi nhịp janitor, khối if mở lại,
// và hai câu ~8 giây giữ khoá ghi chạy gần như MỖI 5 PHÚT. Đo trên journal sau
// deploy Q58: "q49 backfill: XONG toan bo bang" xuất hiện ở gần như mọi tick từ
// 16:21 tới 19:00. Chú thích trong startJanitor nói "chỉ chạy MỘT LẦN, ở lô
// cuối" — mã không giữ được lời đó vì điều kiện của nó luôn tự mở lại.
//
// Cờ ghi NGAY trong cùng lượt chạy cuối, nên restart không làm nó chạy lại.
const SettingBackfillFinalDone = "q49_backfill_final_done"

// BackfillDone báo việc dọn đã đi hết bảng hiện có chưa.
func (d *DB) BackfillDone() bool {
	var maxID int64
	if errRow := d.sql.QueryRow(`SELECT COALESCE(MAX(id),0) FROM usage_records`).
		Scan(&maxID); errRow != nil {
		return false
	}
	return d.Settings().GetInt(SettingBackfillCursor, 0) >= maxID
}

// BackfillFinalDone báo hai câu tổng hợp TOÀN BẢNG đã chạy xong chưa. Janitor
// dùng nó để không bao giờ mở lại khối đó trên dữ liệu sống.
func (d *DB) BackfillFinalDone() bool {
	return d.Settings().GetInt(SettingBackfillFinalDone, 0) != 0
}

// MarkBackfillFinalDone chốt cờ một-lần, gọi ngay khi khối cuối vừa chạy xong.
func (d *DB) MarkBackfillFinalDone() {
	_ = d.Settings().SetInt(SettingBackfillFinalDone, 1)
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
		   -- attempt_no = 0 là hàng KHÔNG thuộc một lượt gọi upstream nào (đường tự
		   -- đếm — xem recordInput.notAttempt). Nó không có lượt gọi nào để đi tìm,
		   -- và findRightAttempt so theo mốc thời gian sẽ gán nó cho một lượt gọi thật
		   -- rồi RebuildAttemptTotalsFromUsage đổ con số suy ra vào đó.
		   AND u.attempt_no > 0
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
			it.ustart, it.wrongRID, it.wrongANO)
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

// findRightAttempt tìm attempt ĐÚNG NHẤT theo mốc bắt đầu, trong cửa sổ ±2s của
// cùng (key, credential).
//
// LUẬT CỐT LÕI: chỗ usage đang nằm CŨNG LÀ MỘT ỨNG VIÊN.
//
// Bản trước loại nó ra bằng `request_id <> ?`, và đó là một lỗi HIGH đo được trên
// dữ liệu thật: usage.handle đã ghép usage ↔ attempt qua Claim với đúng cửa sổ ±2s
// và đúng phép ORDER BY khoảng cách, nên phần lớn usage GÁN ĐÚNG NGAY TỪ ĐẦU. Loại
// chính nó ra khỏi danh sách ứng viên biến hàm này thành "luôn tìm một request
// KHÁC", nên chỉ cần có một lượt gọi song song trên cùng credential trong cửa sổ là
// usage bị CƯỠNG CHUYỂN sang chủ sai.
//
// Đo trên DB thật (2026-08-30): usage 16497 gán đúng acb5ba3b attempt 3 (lệch 64ms)
// nhưng trong cửa sổ có c9c324b7 attempt 3 (lệch 1914ms) — bản cũ chuyển sang hàng
// lệch xa hơn 30 lần. usage 16470 đã bị chuyển như vậy: attempt 3 của acb5ba3b ôm
// HAI usage (87818+36983 in) trong khi c9c324b7 mất trắng, để lại hàng log 44650 có
// input_tokens=87818 mồ côi. 39/39 usage sinh trong 10 phút đều có hàng xóm song
// song, và journal đếm 49→108→64→38 usage "gán lại" mỗi tick 5 phút trong khi tổng
// usage mới chỉ ~400/20 phút. Hậu quả người vận hành thấy: chuỗi attempt loạn (lượt
// đầu succeeded rồi vẫn còn 2 lượt failed phía sau), 16 attempt succeeded không còn
// usage nào, và hàng có in/out mà không thu được tiền.
//
// Cách sửa: cho chỗ đang nằm vào cuộc so sánh và chỉ chuyển khi ứng viên mới GẦN
// HƠN THẬT SỰ. Ngưỡng lệch tối thiểu 250ms để nhiễu đo thời gian không tạo ra một
// vòng chuyển qua chuyển lại giữa hai attempt gần bằng nhau.
//
// Trả (request_id, attempt_no, ok). ok=false khi không có ứng viên nào tốt hơn rõ
// rệt — khi đó để nguyên chỗ đang gán.
func (d *DB) findRightAttempt(keyID, cred string, ustart int64, curRID string, curANO int) (string, int, bool) {
	// Khoảng lệch của chỗ usage ĐANG nằm. Không đọc được (attempt đã bị xoá) thì
	// coi như vô cùng để ứng viên nào cũng tốt hơn.
	curDelta := int64(1) << 62
	var curStarted int64
	if errCur := d.sql.QueryRow(
		`SELECT COALESCE(started_at,0) FROM request_attempts
		  WHERE request_id = ? AND attempt_no = ?`, curRID, curANO).
		Scan(&curStarted); errCur == nil && curStarted > 0 {
		curDelta = ustart - curStarted
		if curDelta < 0 {
			curDelta = -curDelta
		}
	}
	// minImprovement: ứng viên phải gần hơn ÍT NHẤT chừng này mới đáng chuyển.
	// Không có ngưỡng thì hai attempt lệch nhau vài chục ms đủ để mỗi vòng janitor
	// chuyển usage qua lại một lần, và mỗi lần chuyển là RebuildAttemptTotals đổi
	// chủ token — bảng log nhảy số mà không ai chạm vào dữ liệu.
	const minImprovement = 250

	var rid string
	var ano int
	err := d.sql.QueryRow(`
		SELECT request_id, attempt_no FROM request_attempts
		 WHERE key_id = ? AND upstream_account = ?
		   AND started_at BETWEEN ? AND ?
		 ORDER BY ABS(started_at - ?) ASC, attempt_no ASC, id ASC
		 LIMIT 1`,
		keyID, cred,
		ustart-2000, ustart+2000, ustart).Scan(&rid, &ano)
	if err == nil {
		if rid == curRID && ano == curANO {
			// Chỗ đang nằm CHÍNH LÀ ứng viên tốt nhất: không chuyển.
			return "", 0, false
		}
		var bestStarted int64
		if errBest := d.sql.QueryRow(
			`SELECT COALESCE(started_at,0) FROM request_attempts
			  WHERE request_id = ? AND attempt_no = ?`, rid, ano).
			Scan(&bestStarted); errBest != nil || bestStarted == 0 {
			return "", 0, false
		}
		bestDelta := ustart - bestStarted
		if bestDelta < 0 {
			bestDelta = -bestDelta
		}
		if curDelta-bestDelta < minImprovement {
			// Không tốt hơn rõ rệt: để nguyên. Đây là vế chặn vòng chuyển qua lại.
			return "", 0, false
		}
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
// phần, theo ĐÚNG quy ước cache của từng nhà cung cấp.
//
// GỐC CỦA LỖI ĐẾM HAI LẦN (đo trên DB thật 2026-08-30): công thức cũ là
// in + out + cache_read + cache_creation cho MỌI hàng. Nhưng cột input_tokens
// của gần như mọi nhà cung cấp ĐÃ BAO GỒM phần cache — 18/18 lượt CPA gửi chưa
// bị hàm này chạm có total = in + out, và 22.437 lượt đã bị chạm có
// total = in + out + cache. Cộng cache lần nữa thổi tổng gần gấp đôi:
// hàng 52557 tự khai total 73.607, DB ghi 146.793; toàn nhóm non-Anthropic thừa
// ~383 triệu token.
//
// Quy ước phân biệt bằng CHÍNH số liệu, không theo tên nhà cung cấp (cùng
// 'claude' có cả hai kiểu): nếu input_tokens >= cache_read + cache_creation thì
// cache đã nằm TRONG input (kiểu OpenAI, và luồng claude hiện tại) — total chỉ
// là in + out. Nếu input_tokens < cache_read + cache_creation thì input là phần
// TƯƠI tách rời (kiểu Anthropic cũ, 19 hàng id 3000–8000) — total phải cộng cả
// cache. reasoning_tokens KHÔNG cộng: nó nằm trong output (802/802 lượt rz>0 có
// total = in + out, không phải in + out + rz).
//
// Chỉ chạy trong migrate/janitor để dọn số CŨ. Luồng chạy thật nhận total thẳng
// từ CPA qua Claim và không đi qua đây.
func (d *DB) DeriveAttemptTotals() (int, error) {
	// CHỈ điền hàng total_tokens ĐANG TRỐNG, và điền bằng phép cộng trơn.
	//
	// Bản trước GHI ĐÈ total_tokens của MỌI hàng bằng một phép so số
	// (input >= cache ? bỏ cache : cộng cache). Hai chuyện sai ở đó:
	//
	//  1. Nó là bản thứ HAI của quy ước cache, cạnh bản ở SaveRecoveredInput và
	//     hai bản ở UI. Bốn bản của một luật thì chắc chắn lệch nhau.
	//  2. Nó ghi đè con số CPA đã tính đúng theo hình dạng. CPA biết hình dạng vì
	//     nó đọc thân gốc (parseClaudeUsageNode cộng cả cache vào total và nói rõ
	//     "cache fields are independent from input_tokens in the Messages API";
	//     parseOpenAIStyleUsageNode lấy total_tokens thẳng từ node và dựng
	//     NewSubsetTokenBreakdown). Tầng dọn KHÔNG có hình dạng đó — nó chỉ còn
	//     các con số — nên mọi kết luận về quy ước ở đây là suy diễn. Đo được hậu
	//     quả: 2.281 hàng claude:apikey bị coi là "input đã gồm cache", bỏ mất
	//     254.371.691 token.
	//
	// Nên hàm này chỉ làm hai việc, và CẢ HAI đều không cần biết quy ước cache:
	//
	//  a. XOÁ số ĐÃ CHẾT. Lượt gọi không còn khoản token nào (mọi cột thành phần
	//     bằng 0) mà total vẫn dương thì con số đó không thuộc về nó nữa — đúng
	//     hình dạng sau khi BackfillUsageAttribution chuyển usage sang chủ thật:
	//     usage rời đi, các cột thành phần về 0, còn total đứng lại. Không có vế
	//     này thì bảng log cộng lại số của lần gán sai. Cả hai quy ước cache đều
	//     cho 0 ở đây, nên không phải đoán gì.
	//  b. ĐIỀN hàng total đang trống mà có khoản: cộng trơn input+output. Không
	//     cộng cache: hàng không có total của CPA cũng không còn hình dạng để
	//     biết cache là tập con hay tách rời, và cộng vào là rủi ro đếm hai lần.
	//
	// Hàng có CẢ total và các khoản thì GIỮ NGUYÊN: đó là con số CPA tính từ thân
	// gốc, chính xác hơn mọi phép cộng lại ở đây.
	res, errExec := d.sql.Exec(`
		UPDATE request_attempts
		   SET total_tokens = COALESCE(input_tokens,0) + COALESCE(output_tokens,0)
		 WHERE (
		         COALESCE(total_tokens,0) > 0
		         AND COALESCE(input_tokens,0) + COALESCE(output_tokens,0)
		             + COALESCE(cache_read_tokens,0) + COALESCE(cache_creation_tokens,0)
		             + COALESCE(reasoning_tokens,0) = 0
		       )
		    OR (
		         COALESCE(total_tokens,0) = 0
		         AND COALESCE(input_tokens,0) + COALESCE(output_tokens,0) > 0
		       )`)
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
	// attemptRatioInSQL là số ĐEM ĐI SO với request_bytes: phần vào theo quy ước
	// total − output, cùng phép mà CalibrateBytesPerToken và implausibleInputSQL dùng.
	// Không cộng ba cột thành phần, để không có bản thứ hai của quy ước cache ở đây.
	const attemptRatioInSQL = `(SELECT COALESCE(SUM(a.total_tokens), 0)
		                                - COALESCE(SUM(a.output_tokens), 0)
		                            FROM request_attempts a
		                           WHERE a.request_id = request_logs.request_id)`
	// attemptBadSQL: số khai của attempt KHÔNG qua được kiểm chéo.
	attemptBadSQL := implausibleAttemptInputSQL(attemptRatioInSQL)
	// attemptInSumSQL giữ nguyên phép của bản trước — SUM(input_tokens) — vì nó ghi
	// vào ĐÚNG cột input_tokens, còn cache có cột riêng ngay dưới. Dùng total − output
	// ở đây là gộp cache vào input cho họ Anthropic rồi cộng lại một lần nữa ở hai
	// cột cache.
	const attemptInSumSQL = `(SELECT COALESCE(SUM(a.input_tokens), 0)
		                          FROM request_attempts a
		                         WHERE a.request_id = request_logs.request_id)`
	// attemptInUsableSQL: phần vào SAU kiểm chéo — 0 khi số khai bị loại, nên vế
	// "SUM = 0 thì giữ phần plugin tự đếm" tự động đúng cho CẢ HAI trường hợp
	// (attempt không khai gì, và attempt khai một con số không thể đúng).
	attemptInUsableSQL := `CASE WHEN ` + attemptBadSQL + `
		                        THEN 0 ELSE ` + attemptInSumSQL + ` END`
	res, errExec := d.sql.Exec(`
		UPDATE request_logs SET
		  -- MỌI cột token đều tổng hợp lại từ attempt. Bản đầu chỉ làm
		  -- total_tokens/cost nên cột In/Out giữ số của lần gán cũ: bảng log hiện
		  -- "in 1.286.877 / out 2.664" trên hàng mà tổng token = 0 và nhãn nói
		  -- "không có token". Hai cột kể hai chuyện là lỗi Cậu bắt.
		  -- Cột In/Out có HAI nguồn: số host khai (total qua attempt) và số
		  -- plugin đọc lại được khi host không mang về. Đo trên DB thật: hàng có
		  -- attempt 'abandoned' không token, token ra đọc từ thân = 2.495, vòng
		  -- tổng hợp ghi output = SUM(attempts) = 0 NGAY SAU khi vòng cứu vừa
		  -- điền — tổng hợp xóa công của cứu, hai vòng đánh nhau.
		  --
		  -- Luật như AttachUsage: phần cứu chỉ điền KHOẢNG TRỐNG. Host khai
		  -- (SUM > 0) thì số của host thắng và phần cứu đã bị trừ tại đó; host
		  -- không khai thì SUM = 0 và phần cứu là con số duy nhất đúng.
		  --
		  -- KIỂM CHÉO SỐ CỦA ATTEMPT TRƯỚC KHI GHI LẠI LÊN HÀNG. Con số khai của
		  -- host được ghi vào attempt (Claim), nên nếu vòng này không kiểm thì nó ghi
		  -- lại đúng con số giả lên hàng vừa đếm xong, và vế "SUM > 0 nên bỏ phần
		  -- recovered" ngay dưới xoá luôn số đếm — một vòng sửa, một vòng phá.
		  --
		  -- attemptInUsableSQL trả 0 khi số của attempt KHÔNG dùng được; khi đó hàng
		  -- giữ phần plugin tự đếm, đúng như khi attempt không khai gì.
		  input_tokens = ` + attemptInUsableSQL + `
		                 + CASE WHEN ` + attemptInUsableSQL + ` = 0
		                        THEN COALESCE(request_logs.recovered_input_tokens, 0)
		                        ELSE 0 END,
		  output_tokens = (SELECT COALESCE(SUM(a.output_tokens), 0)
		                     FROM request_attempts a
		                    WHERE a.request_id = request_logs.request_id)
		                 + CASE WHEN (SELECT COALESCE(SUM(a.output_tokens), 0)
		                                FROM request_attempts a
		                               WHERE a.request_id = request_logs.request_id) = 0
		                        THEN COALESCE(request_logs.recovered_output_tokens, 0)
		                        ELSE 0 END,
		  reasoning_tokens = (SELECT COALESCE(SUM(a.reasoning_tokens), 0)
		                        FROM request_attempts a
		                       WHERE a.request_id = request_logs.request_id),
		  cached_tokens = CASE WHEN ` + attemptBadSQL + `
		                      THEN 0
		                      ELSE (SELECT COALESCE(SUM(a.cached_tokens), 0)
		                              FROM request_attempts a
		                             WHERE a.request_id = request_logs.request_id) END,
		  cache_read_tokens = CASE WHEN ` + attemptBadSQL + `
		                      THEN 0
		                      ELSE (SELECT COALESCE(SUM(a.cache_read_tokens), 0)
		                              FROM request_attempts a
		                             WHERE a.request_id = request_logs.request_id) END,
		  cache_creation_tokens = CASE WHEN ` + attemptBadSQL + `
		                      THEN 0
		                      ELSE (SELECT COALESCE(SUM(a.cache_creation_tokens), 0)
		                              FROM request_attempts a
		                             WHERE a.request_id = request_logs.request_id) END,
		  -- total_tokens CỘNG THÊM phần token đã cứu được — nhưng theo TỪNG CHIỀU
		  -- và chỉ khi chiều đó còn trống, giống hệt hai cột In/Out ở trên.
		  --
		  -- Không cộng gì thì vòng tổng hợp này XOÁ công của vòng cứu token: attempt
		  -- không mang token vào (đúng — host chưa bao giờ khai nó), nên SUM trên
		  -- attempt trả về đúng phần out. Đo trên DB thật: 330 hàng có
		  -- recovered_input_tokens = 265.678 mà total_tokens vẫn là 838, tức tổng
		  -- nhỏ hơn cả một thành phần của chính nó.
		  --
		  -- Nhưng cộng VÔ ĐIỀU KIỆN thì đếm hai lần. Lập luận của bản trước —
		  -- "recovered_* chỉ khác 0 khi host chưa bao giờ khai" — sai ở chỗ usage về
		  -- MUỘN không đi qua AttachUsage (chỗ có vế trừ phần cứu) mà đi qua
		  -- RequestAttempts().Claim, nên cột cứu nằm lại trong khi attempt đã mang
		  -- số thật. Đo trên DB thật: 21 hàng có total_tokens lớn hơn
		  -- in+out+cache, thừa 80.827 token, và 20/21 hàng có phần thừa ĐÚNG BẰNG
		  -- recovered_input + recovered_output. Ví dụ hàng 47196: attempt SUM =
		  -- 183.339, recovered_output = 6, total ghi 183.345 — trong khi usage
		  -- record của nó đã khai đủ 183.333/6 và billed=1.
		  --
		  -- Vậy luật đúng là luật của hai cột In/Out: phần cứu chỉ điền KHOẢNG
		  -- TRỐNG của chính chiều đó. Claim nay cũng dọn cột cứu khi số thật về,
		  -- nên hai đường không còn chồng nhau.
		  total_tokens = CASE WHEN ` + attemptBadSQL + `
		                      -- Số khai bị loại: tổng của attempt cũng bị loại và chỉ
		                      -- phần RA được giữ, nếu không thì total của hàng không
		                      -- còn bằng các thành phần của chính nó.
		                      THEN (SELECT COALESCE(SUM(a.output_tokens), 0)
		                              FROM request_attempts a
		                             WHERE a.request_id = request_logs.request_id)
		                      ELSE (SELECT COALESCE(SUM(a.total_tokens), 0)
		                              FROM request_attempts a
		                             WHERE a.request_id = request_logs.request_id) END
		                 + CASE WHEN ` + attemptInUsableSQL + ` = 0
		                        THEN COALESCE(request_logs.recovered_input_tokens, 0)
		                        ELSE 0 END
		                 + CASE WHEN (SELECT COALESCE(SUM(a.output_tokens), 0)
		                                FROM request_attempts a
		                               WHERE a.request_id = request_logs.request_id) = 0
		                        THEN COALESCE(request_logs.recovered_output_tokens, 0)
		                        ELSE 0 END,
		  cost        = (SELECT COALESCE(SUM(a.cost), 0)
		                   FROM request_attempts a
		                  WHERE a.request_id = request_logs.request_id)
		  -- NHÃN (outcome/error_code/error_type/error_message/upstream_status) KHÔNG
		  -- còn quyết định ở đây. Trước bản này khối CASE dài 6.700 ký tự nằm đúng
		  -- chỗ này, và nó quyết định bằng EXISTS(bất kỳ lượt nào) chứ không theo
		  -- lượt fallback CUỐI — đo được 1.327 hàng ghi 'failed' khi lượt cuối là
		  -- 'abandoned' và 3 hàng ghi 'failed' khi lượt cuối THÀNH CÔNG.
		  --
		  -- Nó cũng không thể làm đúng: bậc quan trọng nhất của chuẩn phân loại là
		  -- ĐỌC CÂU LỖI ("model is disabled: X", "context canceled",
		  -- "connection reset by peer"…), việc mà logging.classifyMessage làm bằng
		  -- 20 luật từ khoá. Viết lại 20 luật đó bằng LIKE trong SQL là tạo ra bản
		  -- thứ hai chắc chắn sẽ lệch bản gốc.
		  --
		  -- Nhãn giờ do logging.RelabelBatch đặt, dùng CHÍNH logging.ClassifyFinal mà
		  -- hook request.complete dùng. Hàm này chỉ còn làm một việc: tổng hợp CON SỐ.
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
