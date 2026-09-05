package store

import (
	"database/sql"
	"fmt"
	"strings"
)

// SettingRelabelCursor là id hàng log cuối cùng đã được gán nhãn lại. Việc dọn
// chạy theo lô nên phải nhớ chỗ dừng — bài học Q49b: đặt việc quét cả bảng ở
// boot làm CPA không mở được cổng hơn 4 phút và cả hệ thống trả 502.
const SettingRelabelCursor = "q51_relabel_cursor"

// SettingRelabelStandard là PHIÊN BẢN của bộ luật đã gán nhãn xong lần cuối.
//
// Vì sao cần: con trỏ chỉ nói "đã đi hết bảng", không nói "đi hết bảng BẰNG LUẬT
// NÀO". Mỗi lần sửa ClassifyFinal, hàng cũ vẫn mang nhãn của luật cũ mà janitor
// coi là XONG — phải đặt lại con trỏ bằng tay, và lần đầu việc đó cần một
// migration riêng chỉ để ghi số 0. Giữ số phiên bản ở đây thì mỗi lần đổi luật
// chỉ cần tăng logging.RelabelStandardVersion.
const SettingRelabelStandard = "q51_relabel_standard"

// EnsureRelabelStandard đặt lại con trỏ khi bộ luật đã đổi, và trả về true nếu
// nó vừa đặt lại. Ghi số phiên bản NGAY: vòng gán nhãn theo lô và dừng được giữa
// chừng, nên con trỏ tự nhớ chỗ dừng — không cần ghi lại số này mỗi lô.
func (d *DB) EnsureRelabelStandard(version int64) bool {
	if d.Settings().GetInt(SettingRelabelStandard, 0) == version {
		return false
	}
	if errCursor := d.Settings().SetInt(SettingRelabelCursor, 0); errCursor != nil {
		return false
	}
	if errVersion := d.Settings().SetInt(SettingRelabelStandard, version); errVersion != nil {
		return false
	}
	return true
}

// RelabelRow là MỌI bằng chứng cần để gán lại nhãn cho một hàng log, đọc bằng
// một câu cho cả lô.
//
// Tầng store chỉ ĐỌC bằng chứng và GHI kết luận. Nó không quyết định nhãn: quyết
// định nằm ở logging.ClassifyFinal, chỗ duy nhất biết 20 luật đọc câu lỗi. Viết
// lại các luật đó bằng LIKE trong SQL là tạo ra bản thứ hai chắc chắn sẽ lệch.
type RelabelRow struct {
	LogID     int64
	RequestID string

	// Nhãn hiện tại của hàng log.
	Outcome    string
	HTTPStatus int
	ErrorCode  string

	// HostErrorMessage là câu lỗi HOST viết, đọc từ cột bất biến
	// request_logs.host_error_message (v23). ĐÂY là nguồn của bậc 4 trong chuẩn
	// phân loại — nguồn duy nhất còn lại cho hàng có lượt cuối 'abandoned'.
	//
	// Trước v23 chỗ này là error_message, và error_message lại là cột mà
	// ApplyRelabel GHI ĐÈ bằng câu do plugin sinh. Nên lần gán nhãn thứ hai đọc
	// bằng chứng mà chính lần thứ nhất đã xoá: "context canceled" biến mất khỏi
	// hàng, bậc "client ngắt" không kích hoạt nữa, và hàng rơi xuống no_tokens.
	// Đo trên bản sao DB thật: vòng cửa sổ sửa đúng 2 hàng cần sửa nhưng LÀM SAI
	// 18 hàng khác. Cột riêng cắt đúng vòng đó, nên vòng cửa sổ không còn cần cái
	// chặn một hướng (recentUpgradeOnly) đã bỏ cùng bản này.
	HostErrorMessage string

	HasLastAttempt bool
	LastOutcome    string
	LastStatus     int
	LastCode       string
	LastMessage    string

	AnyTokensServed bool
	// AnyOutputServed is the canonical name; keep the legacy alias above while
	// callers migrate so old store tests and API consumers remain source-safe.
	AnyOutputServed    bool
	ResponseHasContent bool

	// HadFailedAttemptBeforeServe: chuỗi attempt có lượt 'failed' TRƯỚC lượt thành
	// công đầu tiên. Bắt buộc phải mang theo, nếu không vòng gán nhãn này xoá lại
	// đúng nhãn "thử lại thành công" mà ReconcileRetryLabels vừa gán — hai vòng
	// dọn đánh nhau, admin thấy nhãn nhảy qua nhảy lại mỗi 5 phút.
	HadFailedAttemptBeforeServe bool
}

// RelabelDecision là kết luận cho một hàng, do tầng logging đưa ra.
type RelabelDecision struct {
	LogID        int64
	Outcome      string
	ErrorCode    string
	ErrorType    string
	ErrorMessage string
	HTTPStatus   int
}

// RelabelCandidates đọc một lô hàng log kèm bằng chứng, theo thứ tự id tăng dần
// từ con trỏ đã lưu.
//
// KHÔNG lấy hàng 'rejected': nhãn của chúng đã chốt ở admission (plugin tự chặn
// trước khi gọi upstream), không có bằng chứng nào mới để xét lại.
func (d *DB) RelabelCandidates(afterID int64, limit int) ([]RelabelRow, error) {
	if limit <= 0 || limit > 2000 {
		limit = 200
	}
	rows, errQuery := d.sql.Query(`
		SELECT rl.id, COALESCE(rl.request_id,''), COALESCE(rl.outcome,''),
		       COALESCE(rl.upstream_status,0), COALESCE(rl.error_code,''),
		       -- CÂU CỦA HOST từ cột bất biến, KHÔNG phải error_message (cột đó là
		       -- câu hiển thị mà chính vòng này ghi đè — xem RelabelRow).
		       COALESCE(rl.host_error_message,''),
		       la.outcome, la.http_status, la.error_code, la.error_message,
		       -- Đã phục vụ chưa. TOKEN PLUGIN TỰ CỨU cũng là bằng chứng đã phục
		       -- vụ: nó đọc từ thân phản hồi CHÍNH upstream gửi, tức thật hơn cả
		       -- usage record (đường usage là chỗ số liệu bị mất). Thiếu hai vế
		       -- recovered_*/output_tokens ở đây thì cứu được token ra chỉ làm 15
		       -- hàng nhảy từ upstream_no_reply sang usage_missing — vẫn là nhãn
		       -- sai, chỉ đổi tên, vì bậc 2 không thấy token nên bậc 7 bắt được.
		       CASE WHEN EXISTS (SELECT 1 FROM request_attempts a
		                          WHERE a.request_id = rl.request_id
		                            AND COALESCE(a.total_tokens,0) > 0)
		              OR EXISTS (SELECT 1 FROM usage_records u
		                          WHERE u.request_id = rl.request_id
		                            AND u.input_tokens + u.output_tokens > 0)
		              OR COALESCE(rl.recovered_input_tokens,0) > 0
		              OR COALESCE(rl.output_tokens,0) > 0
		              OR COALESCE(rl.input_tokens,0) > 0
		            THEN 1 ELSE 0 END,
		       -- Thân phản hồi ĐÃ TỪNG có nội dung hay không.
		       --
		       -- HAI nguồn, và thứ tự có lý do: DẤU ĐÃ ĐÓNG trước, thân thật sau.
		       --
		       -- Thân là dữ liệu khách hàng và PurgeExpired xoá nó khi hết TTL (đo trên
		       -- DB thật 2026-08-31: 15.971/20.240 hàng mode=full đã mất thân), nên đọc
		       -- thân KHÔNG THÔI là để bằng chứng chết theo lịch giữ dữ liệu. Chạy thử
		       -- vòng gán nhãn hai chiều trên bản sao: 40 hàng usage_missing bị hạ xuống
		       -- no_tokens, cả 40 đều đã mất thân — một chẩn đoán cụ thể ("upstream đã
		       -- trả nội dung, token mất ở đường usage") thành "không nguồn nào biết".
		       -- PurgeExpired nay đóng dấu had_response_content ngay trong câu xoá.
		       --
		       -- Biểu thức đọc thân được SINH RA từ store.contentEvidenceSQL, tức từ
		       -- CHÍNH danh sách mà store.HasContentEvidence dùng — không còn bản LIKE
		       -- viết tay thứ hai. Hai bản viết tay đã lệch nhau thật: bản SQL thiếu
		       -- '"content":""' nên nó gán "có nội dung" cho 6 hàng mà hàm Go gán "im
		       -- lặng", và nhãn nhảy tuỳ theo đường nào chạy sau; trước đó nó còn bỏ sót
		       -- cả stream kiểu OpenAI (287 hàng) và mọi phản hồi tool_use.
		       CASE WHEN COALESCE(rl.had_response_content,0) = 1 THEN 1
		            ELSE `+contentEvidenceSQL("rl.response_body")+` END,
		       CASE WHEN EXISTS (SELECT 1 FROM request_attempts f
		                          WHERE f.request_id = rl.request_id
		                            AND f.outcome = 'failed'
		                            AND f.attempt_no < (
		                                SELECT MIN(s.attempt_no) FROM request_attempts s
		                                 WHERE s.request_id = rl.request_id
		                                   AND s.outcome = 'succeeded'))
		            THEN 1 ELSE 0 END
		  FROM request_logs rl
		  LEFT JOIN (
		       SELECT a.request_id, a.outcome, a.http_status, a.error_code, a.error_message
		         FROM request_attempts a
		        WHERE a.attempt_no = (SELECT MAX(a2.attempt_no) FROM request_attempts a2
		                               WHERE a2.request_id = a.request_id)
		  ) la ON la.request_id = rl.request_id
		 WHERE rl.id > ?
		   AND rl.request_id IS NOT NULL AND rl.request_id <> ''
		   AND COALESCE(rl.outcome,'') <> 'rejected'
		 ORDER BY rl.id ASC
		 LIMIT ?`, afterID, limit)
	if errQuery != nil {
		return nil, fmt.Errorf("relabel candidates: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]RelabelRow, 0, limit)
	for rows.Next() {
		var r RelabelRow
		var lastOutcome, lastCode, lastMessage sql.NullString
		var lastStatus sql.NullInt64
		var served, hasContent, hadFailedFirst int
		if errScan := rows.Scan(&r.LogID, &r.RequestID, &r.Outcome,
			&r.HTTPStatus, &r.ErrorCode, &r.HostErrorMessage,
			&lastOutcome, &lastStatus, &lastCode, &lastMessage,
			&served, &hasContent, &hadFailedFirst); errScan != nil {
			return nil, fmt.Errorf("scan relabel row: %w", errScan)
		}
		if lastOutcome.Valid {
			r.HasLastAttempt = true
			r.LastOutcome = lastOutcome.String
		}
		if lastStatus.Valid {
			r.HasLastAttempt = true
			r.LastStatus = int(lastStatus.Int64)
		}
		if lastCode.Valid {
			r.LastCode = lastCode.String
		}
		if lastMessage.Valid {
			r.LastMessage = lastMessage.String
		}
		r.AnyTokensServed = served != 0
		r.AnyOutputServed = r.AnyTokensServed
		r.ResponseHasContent = hasContent != 0
		r.HadFailedAttemptBeforeServe = hadFailedFirst != 0
		out = append(out, r)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("iterate relabel rows: %w", errRows)
	}
	return out, nil
}

// RelabelRecentCandidates đọc N hàng MỚI NHẤT, KHÔNG theo con trỏ.
//
// VÌ SAO BẮT BUỘC PHẢI CÓ: con trỏ gán nhãn chỉ đi MỘT CHIỀU, nên hàng nào được
// xét trước lúc bằng chứng của nó về thì mang nhãn sai VĨNH VIỄN — không vòng nào
// quay lại. Và bằng chứng về muộn là chuyện thường xuyên, không ngoại lệ:
// request.complete chạy trên hàng đợi khác usage.handle, đo được usage về trung
// bình ~1,2 giây sau khi hàng log sinh, có hàng tới vài phút.
//
// Đo trên DB thật 2026-08-30: hàng 47196 và 47070 mang 'failed/client_canceled'
// trong khi input_tokens là 183.333 / 180.813 và cost 916.815 / 904.215 — tức đã
// phục vụ và đã thu tiền. Chạy ClassifyFinal trên đúng bằng chứng hiện tại của
// chúng trả về 'succeeded' không mã lỗi. Nhãn không sai vì luật sai; nó sai vì
// KHÔNG AI XÉT LẠI sau khi con trỏ (47769) đã đi qua. Cùng cơ chế giữ 14 hàng
// 'usage_missing' và các hàng "có in/out mà không thu được".
//
// Chi phí có trần cứng: ORDER BY id DESC LIMIT N trên khoá chính, không quét bảng
// — đúng luật Q49b (việc ở janitor phải bị chặn trên, boot chỉ làm việc O(1)).
// Idempotent: ApplyRelabel chỉ ghi hàng thật sự đổi, nên vòng nào không có gì mới
// thì không ghi gì.
func (d *DB) RelabelRecentCandidates(limit int) ([]RelabelRow, error) {
	if limit <= 0 || limit > 2000 {
		limit = 400
	}
	var minID int64
	if errRow := d.sql.QueryRow(
		`SELECT COALESCE(MIN(id),0) FROM (SELECT id FROM request_logs ORDER BY id DESC LIMIT ?)`,
		limit).Scan(&minID); errRow != nil {
		return nil, fmt.Errorf("relabel recent floor: %w", errRow)
	}
	if minID <= 0 {
		return nil, nil
	}
	// Dùng lại ĐÚNG câu đọc bằng chứng của vòng theo con trỏ: hai vòng phải nhìn
	// cùng một bộ bằng chứng, nếu không chúng gán hai nhãn khác nhau cho cùng hàng
	// và admin thấy nhãn nhảy mỗi 5 phút.
	return d.RelabelCandidates(minID-1, limit)
}

// ApplyRelabel ghi kết luận cho một lô trong MỘT giao dịch, và chỉ ghi hàng nào
// thật sự đổi — số hàng trả về là số hàng ĐÃ ĐỔI, để log janitor nói đúng.
func (d *DB) ApplyRelabel(decisions []RelabelDecision) (int, error) {
	if len(decisions) == 0 {
		return 0, nil
	}
	changed := 0
	errTx := d.Tx(func(tx *sql.Tx) error {
		stmt, errPrep := tx.Prepare(`
			UPDATE request_logs
			   SET outcome = ?, error_code = ?, error_type = ?,
			       error_message = ?, upstream_status = ?
			 WHERE id = ?
			   AND (COALESCE(outcome,'') <> ?
			        OR COALESCE(error_code,'') <> ?
			        OR COALESCE(error_type,'') <> ?
			        OR COALESCE(error_message,'') <> ?
			        OR COALESCE(upstream_status,0) <> ?)`)
		if errPrep != nil {
			return fmt.Errorf("prepare relabel: %w", errPrep)
		}
		defer func() { _ = stmt.Close() }()
		for _, dec := range decisions {
			res, errExec := stmt.Exec(
				nullIfEmpty(dec.Outcome), nullIfEmpty(dec.ErrorCode),
				nullIfEmpty(dec.ErrorType), nullIfEmpty(dec.ErrorMessage),
				nullIfZero(int64(dec.HTTPStatus)),
				dec.LogID,
				dec.Outcome, dec.ErrorCode, dec.ErrorType, dec.ErrorMessage, dec.HTTPStatus)
			if errExec != nil {
				return fmt.Errorf("apply relabel %d: %w", dec.LogID, errExec)
			}
			if n, errRows := res.RowsAffected(); errRows == nil {
				changed += int(n)
			}
		}
		return nil
	})
	if errTx != nil {
		return 0, errTx
	}
	return changed, nil
}

// RelabelDone báo việc gán lại nhãn đã đi hết bảng chưa.
func (d *DB) RelabelDone() bool {
	var maxID int64
	if errRow := d.sql.QueryRow(`SELECT COALESCE(MAX(id),0) FROM request_logs`).
		Scan(&maxID); errRow != nil {
		return false
	}
	return d.Settings().GetInt(SettingRelabelCursor, 0) >= maxID
}

// AdvanceRelabelCursor lưu chỗ dừng của lô vừa xong.
func (d *DB) AdvanceRelabelCursor(lastID int64) error {
	return d.Settings().SetInt(SettingRelabelCursor, lastID)
}

// countMatching là tiện ích cho test và cho báo cáo: đếm hàng log khớp một điều
// kiện WHERE cho trước. Chuỗi cond do CHÍNH mã nguồn cấp, không bao giờ đến từ
// người dùng.
func (d *DB) countMatching(cond string, args ...any) (int64, error) {
	var n int64
	query := `SELECT COUNT(1) FROM request_logs`
	if strings.TrimSpace(cond) != "" {
		query += ` WHERE ` + cond
	}
	if errRow := d.sql.QueryRow(query, args...).Scan(&n); errRow != nil {
		return 0, errRow
	}
	return n, nil
}
