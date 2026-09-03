package store

import (
	"fmt"
	"time"
)

// SettingHostErrorCursor là id hàng log cuối cùng đã xét việc điền câu lỗi của
// host vào cột bất biến. Cùng khuôn với mọi con trỏ dọn khác và cùng một lý do
// (bài học Q49b: không bao giờ quét cả bảng ở boot).
const SettingHostErrorCursor = "q59_host_error_cursor"

// hostErrorCandidateWhere định nghĩa "hàng còn việc điền câu lỗi host" — MỘT
// chuỗi dùng cho cả Batch và Done, vì Done gác việc gọi Batch trong janitor: hai
// điều kiện lệch nhau nghĩa là Done chốt "xong" trong khi Batch vẫn còn hàng, và
// vòng điền không bao giờ chạy mà cũng không có lỗi nào để đọc.
//
// Hàng có nguồn nhưng nguồn là câu do PLUGIN viết thì KHÔNG phải ứng viên: điền
// nó vào cột bằng chứng là tái tạo đúng vòng tròn mà v23 vừa cắt.
const hostErrorCandidateWhere = `
	   AND host_error_message IS NULL
	   AND (
	         (COALESCE(error_message,'') <> ''
	          AND error_message NOT IN (` + pluginPhraseList + `))
	         OR EXISTS (SELECT 1 FROM request_attempts a
	                     WHERE a.request_id = request_logs.request_id
	                       AND COALESCE(a.error_message,'') <> '')
	       )`

// pluginPhraseList là các câu do CHÍNH plugin viết lên hàng log ở những vòng gán
// nhãn trước. Chúng không phải bằng chứng của host: đưa lại vào bộ phân loại chỉ
// dẫn về đúng kết luận cũ (ClassifyError không khớp luật từ khoá nào nên trả
// upstream_other — BỊA ra một lỗi upstream chưa từng có, đo được trên 43 hàng).
//
// Danh sách CHỈ dùng ở đây, cho việc dọn dữ liệu cũ. Đường sinh đã bịt: từ v23
// câu của host đi vào cột riêng, nên hàng MỚI không bao giờ cần lọc.
const pluginPhraseList = `
	           'không lượt gọi nào sinh token',
	           'upstream không trả phản hồi nào',
	           'upstream đã trả nội dung nhưng không có usage record nào',
	           'upstream trả về mà không có token nào',
	           'request biến mất trước khi có kết quả (không có completion nào về)'`

// BackfillHostErrorBatch điền host_error_message cho MỘT lô hàng cũ.
//
// VÌ SAO CẦN: cột sinh ra ở v23 nên 19.812 hàng cũ có nó rỗng, và evidenceOf từ
// nay đọc CHÍNH cột đó. Không điền thì bậc 4 của chuẩn phân loại mất nguồn duy
// nhất của mình trên dữ liệu cũ, và 2.391 + 1.282 hàng đang có câu lỗi thật sẽ bị
// gán lại thành no_tokens — sửa gốc mà làm hồi quy lịch sử.
//
// HAI NGUỒN, theo thứ tự tin cậy:
//  1. request_logs.error_message khi nó KHÔNG phải câu plugin viết. Với dữ liệu
//     cũ đó chính là câu host đã tóm tắt — đúng giả định mà evidenceOf vẫn dùng.
//     Đo được 3.633 hàng còn giữ câu thật.
//  2. request_attempts.error_message của lượt cuối, cho hàng mà câu ở tầng log ĐÃ
//     BỊ vòng gán nhãn ghi đè. Đo được 588 hàng bị ghi đè, trong đó 104 hàng cứu
//     lại được từ đây.
//
// Theo lô + con trỏ, một câu UPDATE có LIMIT theo id: đúng luật Q49b.
func (d *DB) BackfillHostErrorBatch(limit int) (int, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	cursor := int64(d.Settings().GetInt(SettingHostErrorCursor, 0))
	// Trần của lô: id cao nhất trong `limit` hàng ứng viên kế tiếp. Tính trước rồi
	// UPDATE theo dải id, vì SQLite không cho LIMIT trong UPDATE mặc định.
	var upTo int64
	if errRow := d.sql.QueryRow(`
		SELECT COALESCE(MAX(id),0) FROM (
		  SELECT id FROM request_logs
		   WHERE id > ?`+hostErrorCandidateWhere+`
		   ORDER BY id ASC LIMIT ?)`, cursor, limit).Scan(&upTo); errRow != nil {
		return 0, fmt.Errorf("host error batch ceiling: %w", errRow)
	}
	if upTo <= 0 {
		// Hết ứng viên phía sau con trỏ. Đẩy con trỏ tới hết bảng để Done chốt
		// được, thay vì đọc lại vô ích mỗi 5 phút.
		var maxID int64
		if errMax := d.sql.QueryRow(`SELECT COALESCE(MAX(id),0) FROM request_logs`).
			Scan(&maxID); errMax == nil && maxID > cursor {
			_ = d.Settings().SetInt(SettingHostErrorCursor, maxID)
		}
		return 0, nil
	}
	res, errExec := d.sql.Exec(`
		UPDATE request_logs
		   SET host_error_message = CASE
		         WHEN COALESCE(error_message,'') <> ''
		              AND error_message NOT IN (`+pluginPhraseList+`)
		         THEN error_message
		         ELSE (SELECT a.error_message FROM request_attempts a
		                WHERE a.request_id = request_logs.request_id
		                  AND COALESCE(a.error_message,'') <> ''
		                ORDER BY a.attempt_no DESC LIMIT 1)
		       END
		 WHERE id > ? AND id <= ?`+hostErrorCandidateWhere, cursor, upTo)
	if errExec != nil {
		return 0, fmt.Errorf("backfill host error: %w", errExec)
	}
	affected, errRows := res.RowsAffected()
	if errRows != nil {
		return 0, fmt.Errorf("backfill host error rows: %w", errRows)
	}
	if errCursor := d.Settings().SetInt(SettingHostErrorCursor, upTo); errCursor != nil {
		return int(affected), fmt.Errorf("advance host error cursor: %w", errCursor)
	}
	return int(affected), nil
}

// hostErrorSweepBudget là trần thời gian một vòng janitor dành cho việc này.
//
// Cùng khuôn RelabelSweep và cùng một lý do đã đo được: MỘT lô mỗi nhịp janitor thì
// 12 lô mất một tiếng (đo trên bản sao DB thật 2026-08-31: 5.999 hàng = 12 lô, mỗi
// lô 35-154ms, tổng 7,7 giây). Một tiếng đó không chỉ là chậm — Q51 và Q57 đều ĐỢI
// cờ của vòng này (chúng đọc host_error_message làm bằng chứng), nên toàn bộ việc
// gán nhãn đóng băng suốt thời gian đó.
//
// Nhưng gộp thành một câu quét cả bảng là đúng lỗi Q49b (khoá ghi hàng phút, CPA
// trả 502). Lời giải là nhiều lô nhỏ, mỗi lô một câu riêng, nhả khoá giữa các lô.
const hostErrorSweepBudget = 20 * time.Second

// BackfillHostErrorSweep chạy nhiều lô cho tới khi hết bảng hoặc hết ngân sách.
// Trả về số hàng đã điền của cả vòng.
func (d *DB) BackfillHostErrorSweep() (int, error) {
	deadline := time.Now().Add(hostErrorSweepBudget)
	total := 0
	for time.Now().Before(deadline) {
		filled, errFill := d.BackfillHostErrorBatch(500)
		if errFill != nil {
			return total, errFill
		}
		total += filled
		// filled == 0 nghĩa là hết ứng viên (Batch đã tự đẩy con trỏ tới hết bảng):
		// dừng, đừng quay vòng không tải.
		if filled == 0 || d.HostErrorBackfillDone() {
			break
		}
	}
	return total, nil
}

// HostErrorBackfillDone báo còn ứng viên nào phía sau con trỏ hay không.
//
// Vòng gán nhãn PHẢI đợi cờ này: nó đọc host_error_message làm bằng chứng, nên
// gán nhãn trước khi điền là đọc một cột rỗng rồi kết luận "không nguồn nào biết
// nguyên nhân" — và con trỏ gán nhãn đi một chiều nên kết luận đó đứng lại vĩnh
// viễn.
func (d *DB) HostErrorBackfillDone() bool {
	cursor := int64(d.Settings().GetInt(SettingHostErrorCursor, 0))
	var remaining int64
	if errRow := d.sql.QueryRow(`
		SELECT COUNT(1) FROM request_logs
		 WHERE id > ?`+hostErrorCandidateWhere, cursor).Scan(&remaining); errRow != nil {
		return false
	}
	return remaining == 0
}
