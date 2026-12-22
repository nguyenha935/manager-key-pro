package request

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// attemptHasInput là điều kiện "host khai token vào" trên một hàng attempts,
// kể cả phần đệm. Cùng phép cộng với declaredInput, viết cho câu SQL.
const attemptHasInput = `input + MAX(cached, cache_read) + cache_creation > 0`

// Attribution nói mỗi dòng chốt của một request được tính từ lượt gọi nào.
//
// Màn hình log cần nó để đặt tiền và kết quả lên đúng lượt gọi, và câu trả lời
// phải là CỦA ĐƯỜNG CHỐT TIỀN: mỗi quy tắc dưới đây là đúng quy tắc dòng chốt ấy
// đã dùng để chọn lượt gọi. Bản trước để màn hình tự tra dòng chốt theo
// attempt_key, mà dòng của lượt đã phục vụ mang khoá "served" còn lượt gọi mang
// khoá credential@mốc, nên không lượt nào nhận được đồng nào: đo ngày
// 2026-09-25, request 9e385392 thu 43.836 micro mà bảng lượt gọi hiện $0.
type Attribution struct {
	// Served là lượt gọi đã phục vụ theo ServedAttemptID, 0 khi không có.
	Served int64
	// Lines ánh xạ attempt_key của dòng chốt sang id lượt gọi. Dòng không gắn
	// được về lượt nào thì vắng mặt, và tiền của nó là tiền ở mức request.
	Lines map[string]int64
}

// Attribute dựng Attribution cho một request.
//
// Bốn loại dòng chốt, bốn quy tắc:
//
//	served    lượt đã phục vụ (ServedAttemptID). Dòng bị ngắt sau khi có chữ mà
//	          không có lượt thành công nào thì lấy lượt ghép theo mã request gốc
//	          mới nhất, kể cả lượt hỏng: đó là lượt đã gửi chữ rồi mới đứt.
//	consumed  lượt thành công mà settleConsumed đã lấy chiều vào: cùng
//	          credential, cùng tên, có khai token vào, id nhỏ nhất như
//	          consumeLinked. Tên so với cả tên phía máy chủ lẫn tên gửi nhà
//	          cung cấp, vì trước 2026-09-25 17:09 dòng chốt ghi tên gửi đi.
//	tool      công cụ chạy trong lượt gọi nào thì thuộc lượt ấy; khoá của dòng là
//	          attempt_key của lượt nối với tên model công cụ (xem settleTools).
//	khác      dòng của một lượt bị ngắt riêng, khoá chính là attempt_key của
//	          lượt ấy (xem reconcileAttempt).
func Attribute(db *store.DB, requestID string) (Attribution, error) {
	out := Attribution{Lines: map[string]int64{}}
	served, _, hasServed, err := ServedAttemptID(db, requestID)
	if err != nil {
		return out, fmt.Errorf("tìm lượt gọi đã phục vụ: %w", err)
	}
	if hasServed {
		out.Served = served
	}

	type line struct{ key, kind, authID, model string }
	rows, err := db.SQL().Query(`
		SELECT attempt_key, kind, auth_id, model FROM settlements WHERE request_id = ?`, requestID)
	if err != nil {
		return out, fmt.Errorf("đọc dòng chốt: %w", err)
	}
	var lines []line
	for rows.Next() {
		var l line
		if errScan := rows.Scan(&l.key, &l.kind, &l.authID, &l.model); errScan != nil {
			_ = rows.Close()
			return out, fmt.Errorf("đọc dòng chốt: %w", errScan)
		}
		lines = append(lines, l)
	}
	_ = rows.Close()
	if errRows := rows.Err(); errRows != nil {
		return out, fmt.Errorf("duyệt dòng chốt: %w", errRows)
	}

	for _, l := range lines {
		var (
			query string
			args  []any
		)
		switch {
		case l.key == money.AttemptKeyServed && hasServed:
			out.Lines[l.key] = served
			continue
		case l.key == money.AttemptKeyServed && l.kind == money.KindInterrupted:
			query = `SELECT id FROM attempts WHERE request_id = ? AND match_method = ?
				ORDER BY requested_at DESC, id DESC LIMIT 1`
			args = []any{requestID, matchTraceID}
		case l.key == money.AttemptKeyServed:
			continue
		case l.key == money.AttemptKeyConsumed:
			query = `SELECT id FROM attempts
				 WHERE request_id = ? AND failed = 0 AND auth_id = ?
				   AND ? IN (TRIM(alias), TRIM(model)) AND ` + attemptHasInput + `
				 ORDER BY id LIMIT 1`
			args = []any{requestID, l.authID, l.model}
		case l.kind == money.KindTool:
			query = `SELECT id FROM attempts WHERE request_id = ? AND attempt_key = ? ORDER BY id LIMIT 1`
			args = []any{requestID, strings.TrimSuffix(l.key, money.ToolKeySep+l.model)}
		default:
			query = `SELECT id FROM attempts WHERE request_id = ? AND attempt_key = ? ORDER BY id LIMIT 1`
			args = []any{requestID, l.key}
		}
		var id int64
		errRow := db.SQL().QueryRow(query, args...).Scan(&id)
		if errors.Is(errRow, sql.ErrNoRows) {
			continue
		}
		if errRow != nil {
			return out, fmt.Errorf("tìm lượt gọi của dòng chốt %s: %w", l.key, errRow)
		}
		out.Lines[l.key] = id
	}
	return out, nil
}
