package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// ChargeClaimEstimated là giá trị claimed_by của đường TỰ ĐỌC / TỰ ĐẾM.
//
// Cột claimed_by không phải để lọc — hôm nay chỉ có đúng một đường giành khoá. Nó
// tồn tại để một hàng trong charge_claims tự nói ai đã giành, thay vì để người đọc
// dữ liệu phải suy từ chỗ gọi trong mã nguồn.
const ChargeClaimEstimated = "estimated"

// ChargeClaimsRepo quản bảng phân xử "ai được thu tiền cho request này".
type ChargeClaimsRepo struct{ db *DB }

// ChargeClaims trả repo.
func (d *DB) ChargeClaims() *ChargeClaimsRepo { return &ChargeClaimsRepo{db: d} }

// ClaimForEstimate giành quyền thu tiền cho ĐƯỜNG ƯỚC LƯỢNG của một request.
// Trả true đúng MỘT lần cho mỗi request_id, kể cả khi hai tiến trình gọi song song.
//
// ── VÌ SAO PHẢI LÀ MỘT LẦN GHI, KHÔNG PHẢI MỘT CÂU HỎI ───────────────────────
//
// Vế chặn trước đây hỏi: "usage_records đã có hàng nào của host mang token chưa?"
// Câu hỏi đó ĐỌC, nên nó chỉ nói được trạng thái ở thời điểm đọc. Sau khi đọc, cửa
// tiền còn phải tra giá, settle hold, trừ gói — mấy chục milligiây — rồi mới ghi.
// Đường của host chạy song song trong khoảng đó và cũng thấy "chưa ai thu".
//
// Đo trên hệ thật 2026-09-06, sáu hàng trượt đúng theo chiều này: hàng af33c263
// host ghi trước plugin 8ms, ac03e46d 49ms, 21ffd865 95ms, 00dd4f27 107ms. Vế chặn
// đúng luật và vẫn trượt, vì khoảng cách giữa hai đường nhỏ hơn thời gian nó cần
// để đi từ lúc hỏi tới lúc ghi.
//
// INSERT vào một bảng có request_id là KHOÁ CHÍNH thì SQLite phân xử, không phải
// plugin: hàng thứ hai vi phạm khoá, RowsAffected = 0, bên đó không thu. Câu hỏi
// đổi từ "bên kia đã thu chưa" (đọc, đua được) thành "tôi có phải người đầu tiên"
// (ghi, không đua được).
//
// ── VÌ SAO CHỈ ĐƯỜNG ƯỚC LƯỢNG ĐI QUA ĐÂY ────────────────────────────────────
//
// Đường của host KHÔNG được giành khoá này. Một request bị CPA retry có nhiều lượt
// gọi upstream, mỗi lượt một usage record với ref_id riêng ('usage:<rid>:<n>'), và
// MỌI lượt đều phải thu — token đã tiêu thật ở từng lượt. Cho host giành khoá theo
// request_id là chặn oan lượt thứ hai trở đi, tức tạo ra đúng lớp lỗi đang sửa chỉ
// theo chiều ngược. Tính idempotent của đường host đã có sẵn và ở tầng đúng của nó:
// UNIQUE(ref_id) trên usage_records, một khoá cho mỗi lượt gọi.
//
// ── HẬU QUẢ ĐÃ CHẤP NHẬN ─────────────────────────────────────────────────────
//
// Giành được khoá rồi mà việc thu thất bại ở bước sau thì request đó KHÔNG được thu
// lại: không còn vòng dọn nào xét lại (anh Hà đã bỏ janitor sửa dữ liệu). Đó là
// hướng đúng của sai số — thu hai lần là lấy tiền không có thật, còn thiếu thu là
// mất doanh thu của một request. Đổi chiều thì phải có một vòng chạy mãi.
func (r *ChargeClaimsRepo) ClaimForEstimate(requestID string) (bool, error) {
	if requestID == "" {
		return false, nil
	}
	result, errExec := r.db.sql.Exec(`
		INSERT INTO charge_claims (request_id, claimed_by, claimed_at)
		VALUES (?, ?, ?)
		ON CONFLICT(request_id) DO NOTHING`,
		requestID, ChargeClaimEstimated, Now())
	if errExec != nil {
		return false, fmt.Errorf("claim charge for %s: %w", requestID, errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return false, fmt.Errorf("claim charge rows affected: %w", errRows)
	}
	return affected == 1, nil
}

// ReleaseClaim bỏ khoá đã giành.
//
// Dùng khi đã giành được nhưng KHÔNG thu (hàng không đủ điều kiện, hoặc việc thu
// thất bại trước khi tiền chuyển). Không có vế này thì một lần giành rồi bỏ dở khoá
// vĩnh viễn một request khỏi đường ước lượng, mà nó chưa hề được thu đồng nào.
func (r *ChargeClaimsRepo) ReleaseClaim(requestID string) error {
	if requestID == "" {
		return nil
	}
	if _, errExec := r.db.sql.Exec(
		`DELETE FROM charge_claims WHERE request_id = ?`, requestID); errExec != nil {
		return fmt.Errorf("release charge claim %s: %w", requestID, errExec)
	}
	return nil
}

// ClaimedBy nói ai đã giành khoá của request này, rỗng nếu chưa ai.
func (r *ChargeClaimsRepo) ClaimedBy(requestID string) (string, error) {
	if requestID == "" {
		return "", nil
	}
	var by string
	errRow := r.db.sql.QueryRow(
		`SELECT claimed_by FROM charge_claims WHERE request_id = ?`, requestID).Scan(&by)
	if errors.Is(errRow, sql.ErrNoRows) {
		return "", nil
	}
	if errRow != nil {
		return "", fmt.Errorf("read charge claim %s: %w", requestID, errRow)
	}
	return by, nil
}

// PurgeOlderThan xoá khoá cũ hơn mốc.
//
// Bảng này lớn cùng nhịp với request_logs, và một khoá chỉ có ích trong lúc hai
// đường tiền còn có thể tranh nhau — tính bằng giây. Dọn theo tuổi đi cùng
// logging.Purge, không phải một vòng dọn mới: nó không sửa một con số hay một nhãn
// nào của request, nó chỉ bỏ bằng chứng của một cuộc tranh đã kết thúc từ lâu.
func (r *ChargeClaimsRepo) PurgeOlderThan(cutoffMs int64) (int64, error) {
	result, errExec := r.db.sql.Exec(
		`DELETE FROM charge_claims WHERE claimed_at < ?`, cutoffMs)
	if errExec != nil {
		return 0, fmt.Errorf("purge charge claims: %w", errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return 0, fmt.Errorf("purge charge claims rows: %w", errRows)
	}
	return affected, nil
}
