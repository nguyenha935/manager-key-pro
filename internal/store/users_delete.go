package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// Xoá user: vì sao có tầng đếm trước, và vì sao nó TỪ CHỐI thay vì dọn hộ.
//
// users bị 8 khoá ngoại trỏ vào (đo trên DB thật 2026-09-05):
//
//	keys.user_id                  CASCADE
//	sessions.user_id              CASCADE
//	credit_ledger.user_id         NO ACTION  (= RESTRICT khi foreign_keys ON)
//	orders.user_id                NO ACTION
//	referral_earnings.user_id     NO ACTION
//	referral_earnings.from_user_id NO ACTION
//	reservations.user_id          NO ACTION
//	users.referred_by             NO ACTION
//
// và 4 bảng nữa mang user_id KHÔNG có khoá ngoại, nên SQLite không chặn gì cả:
// key_packages, usage_records, request_logs, audit_log.
//
// Hai cái bẫy nằm đúng ở chỗ này:
//
//  1. Nếu chỉ dựa vào khoá ngoại thì bốn bảng sau bị bỏ qua im lặng. Xoá một
//     user có 8 usage_records và 4 request_logs là làm hỏng đúng ba việc plugin
//     này tồn tại để làm — giữ log, tính token, hiển thị đúng — vì log còn đó mà
//     chủ thì không, nên mọi chỗ join username ra trắng.
//  2. keys.user_id CASCADE nghe như tiện, nhưng key còn có người phụ thuộc
//     riêng: orders.key_id là RESTRICT. Cascade sẽ nổ giữa transaction với một
//     câu lỗi SQLite không nói được key nào. Đường đúng đã có sẵn:
//     Keys().DeleteWithOrderHistory. Nên ở đây key ĐƯỢC TÍNH LÀ VẬT CHẶN, admin
//     xoá hoặc chuyển key trước bằng đúng đường ấy.
//
// Vì vậy xoá cứng chỉ mở khi MỌI mục đếm bằng 0, và hàm này trả về con số của
// từng mục để cổng nói được "còn 4 dòng sổ cái" chứ không phải "không xoá được".
//
// audit_log là ngoại lệ CỐ Ý: nó là bản ghi việc admin đã làm, không phải tài sản
// của user. Xoá user phải vẫn để lại vết — kể cả vết xoá chính user đó.

// UserDeleteCount là một mục đếm trong bản kiểm tra trước khi xoá.
type UserDeleteCount struct {
	Table string `json:"table"` // tên bảng thật, để tra lại được
	Label string `json:"label"` // tên tiếng Việt hiện cho admin
	Count int64  `json:"count"`
}

// UserDeletePreflight là kết quả kiểm tra trước khi xoá một user.
type UserDeletePreflight struct {
	UserID    string            `json:"user_id"`
	Username  string            `json:"username"`
	Protected bool              `json:"protected"` // user hệ thống, không bao giờ xoá
	Reason    string            `json:"reason"`    // vì sao được bảo vệ; rỗng nếu không
	Blockers  []UserDeleteCount `json:"blockers"`  // các mục > 0 đang chặn
	Allowed   bool              `json:"allowed"`
}

// userDeleteProbes là danh sách đếm. Thứ tự này là thứ tự hiện cho admin: tiền
// trước, rồi vận hành, rồi log.
var userDeleteProbes = []struct {
	table string
	label string
	query string
}{
	{"credit_ledger", "dòng sổ cái ví", `SELECT COUNT(1) FROM credit_ledger WHERE user_id = ?`},
	{"orders", "đơn mua gói", `SELECT COUNT(1) FROM orders WHERE user_id = ?`},
	{"referral_earnings", "dòng hoa hồng giới thiệu", `SELECT COUNT(1) FROM referral_earnings WHERE user_id = ? OR from_user_id = ?`},
	{"usage_records", "bản ghi thu tiền", `SELECT COUNT(1) FROM usage_records WHERE user_id = ?`},
	{"reservations", "lượt giữ hạn mức", `SELECT COUNT(1) FROM reservations WHERE user_id = ?`},
	{"keys", "key đang sở hữu", `SELECT COUNT(1) FROM keys WHERE user_id = ?`},
	{"key_packages", "gói gắn vào key", `SELECT COUNT(1) FROM key_packages WHERE user_id = ?`},
	{"request_logs", "bản ghi log", `SELECT COUNT(1) FROM request_logs WHERE user_id = ?`},
	{"sessions", "phiên đăng nhập còn hiệu lực", `SELECT COUNT(1) FROM sessions WHERE user_id = ?`},
	{"users", "người được user này giới thiệu", `SELECT COUNT(1) FROM users WHERE referred_by = ?`},
}

// DeletePreflight đếm mọi thứ đang trỏ vào user và cho biết có xoá cứng được không.
//
// protectedUsername là tên user hệ thống (xem plugin.EnsureSystemUser): key không
// có chủ được gán cho nó, nên xoá nó là làm mồ côi toàn bộ đường key-không-chủ.
// Truyền chuỗi rỗng nếu không có user nào cần bảo vệ.
func (r *UsersRepo) DeletePreflight(userID, protectedUsername string) (UserDeletePreflight, error) {
	u, errUser := r.ByID(userID)
	if errUser != nil {
		return UserDeletePreflight{}, errUser
	}
	out := UserDeletePreflight{UserID: u.ID, Username: u.Username, Blockers: []UserDeleteCount{}}
	if protectedUsername != "" && u.Username == protectedUsername {
		out.Protected = true
		out.Reason = "user hệ thống giữ mọi key không có chủ, xoá nó là làm mồ côi số key đó"
		return out, nil
	}
	for _, probe := range userDeleteProbes {
		args := []any{userID}
		// referral_earnings đếm hai cột nên cần hai tham số cùng giá trị.
		if probe.table == "referral_earnings" {
			args = append(args, userID)
		}
		var n int64
		if errScan := r.db.sql.QueryRow(probe.query, args...).Scan(&n); errScan != nil {
			return UserDeletePreflight{}, fmt.Errorf("đếm %s: %w", probe.table, errScan)
		}
		if n > 0 {
			out.Blockers = append(out.Blockers, UserDeleteCount{Table: probe.table, Label: probe.label, Count: n})
		}
	}
	out.Allowed = len(out.Blockers) == 0
	return out, nil
}

// ErrUserHasHistory nghĩa là user còn dữ liệu phụ thuộc nên không xoá cứng được.
var ErrUserHasHistory = errors.New("user still has dependent rows")

// Delete xoá cứng một user, và CHỈ khi bản đếm trước sạch trơn.
//
// Bản đếm được chạy LẠI bên trong transaction, không phải tin vào lần gọi trước
// của cổng: giữa lúc admin bấm và lúc câu DELETE chạy, user vẫn có thể đăng nhập
// (thêm sessions), gọi request (thêm request_logs, reservations, usage_records)
// hay mua gói (thêm orders). Đếm ngoài transaction rồi xoá là một cuộc đua và
// bên thua là dữ liệu.
func (r *UsersRepo) Delete(userID, protectedUsername string) (UserDeletePreflight, error) {
	var pre UserDeletePreflight
	errTx := r.db.Tx(func(tx *sql.Tx) error {
		var username string
		if errRow := tx.QueryRow(`SELECT username FROM users WHERE id = ?`, userID).Scan(&username); errRow != nil {
			if errors.Is(errRow, sql.ErrNoRows) {
				return ErrNotFound
			}
			return fmt.Errorf("đọc user: %w", errRow)
		}
		pre = UserDeletePreflight{UserID: userID, Username: username, Blockers: []UserDeleteCount{}}
		if protectedUsername != "" && username == protectedUsername {
			pre.Protected = true
			pre.Reason = "user hệ thống giữ mọi key không có chủ, xoá nó là làm mồ côi số key đó"
			return ErrUserHasHistory
		}
		for _, probe := range userDeleteProbes {
			args := []any{userID}
			if probe.table == "referral_earnings" {
				args = append(args, userID)
			}
			var n int64
			if errScan := tx.QueryRow(probe.query, args...).Scan(&n); errScan != nil {
				return fmt.Errorf("đếm %s: %w", probe.table, errScan)
			}
			if n > 0 {
				pre.Blockers = append(pre.Blockers, UserDeleteCount{Table: probe.table, Label: probe.label, Count: n})
			}
		}
		if len(pre.Blockers) > 0 {
			return ErrUserHasHistory
		}
		result, errDel := tx.Exec(`DELETE FROM users WHERE id = ?`, userID)
		if errDel != nil {
			return fmt.Errorf("xoá user: %w", errDel)
		}
		return requireOneRow(result)
	})
	return pre, errTx
}

// ClearLock mở khoá đăng nhập do sai mật khẩu nhiều lần.
//
// Trước hàm này, locked_until chỉ được xoá bởi RecordLogin — tức là bởi một lần
// đăng nhập THÀNH CÔNG, thứ mà người đang bị khoá không làm được. Khoá chỉ 15
// phút nên nó tự hết, nhưng admin không có cách nào rút ngắn và cổng cũng không
// hiện ra là ai đang bị khoá.
func (r *UsersRepo) ClearLock(userID string) error {
	result, errExec := r.db.sql.Exec(
		`UPDATE users SET failed_logins = 0, locked_until = NULL WHERE id = ?`, userID)
	if errExec != nil {
		return fmt.Errorf("mở khoá đăng nhập: %w", errExec)
	}
	return requireOneRow(result)
}

// UpdateFields ghi nhiều cột của một user trong MỘT câu lệnh, trong MỘT transaction.
//
// Bản trước ở mgmt_extra.go chạy mỗi cột một câu UPDATE riêng, lặp trên một map:
//
//	for col, val := range updates { app.db.SQL().Exec("UPDATE users SET "+col+" = ? …") }
//
// Đổi username sang tên đã có người dùng thì câu username nổ vì UNIQUE, còn các
// câu chạy trước đó ĐÃ commit. Thứ tự lặp trên map lại ngẫu nhiên nên lần nào
// hỏng nửa nào cũng khác. Admin thấy "lỗi" và không biết mình vừa đổi được gì.
//
// cols phải là tên cột do người gọi chốt cứng, không lấy từ input người dùng.
func (r *UsersRepo) UpdateFields(userID string, cols []string, vals []any) error {
	if len(cols) == 0 {
		return nil
	}
	if len(cols) != len(vals) {
		return fmt.Errorf("số cột (%d) khác số giá trị (%d)", len(cols), len(vals))
	}
	set := ""
	for i, col := range cols {
		if i > 0 {
			set += ", "
		}
		set += col + " = ?"
	}
	args := append(append([]any{}, vals...), userID)
	return r.db.Tx(func(tx *sql.Tx) error {
		result, errExec := tx.Exec(`UPDATE users SET `+set+` WHERE id = ?`, args...)
		if errExec != nil {
			if isUniqueViolation(errExec) {
				return ErrDuplicate
			}
			return fmt.Errorf("cập nhật user: %w", errExec)
		}
		return requireOneRow(result)
	})
}

// ValidateUsername từ chối những ký tự làm vỡ chính cái nút đang hiện tên đó.
//
// Username trước đây KHÔNG bị kiểm một ký tự nào ở bất kỳ đường nào: mgmtCreateUser
// chỉ chặn chuỗi rỗng, và portal signup cũng vậy. Trang admin thì nhét tên vào
// thuộc tính onclick="rechargeUser('u_x','<tên>')", và esc() của trang KHÔNG escape
// dấu nháy đơn (nó chỉ đổi & < > "). Nên một username có dấu ' làm vỡ cú pháp JS
// của cả hàng nút: nút không chạy, và không có lỗi nào hiện ra để biết vì sao.
//
// Đặt ở đây — trong Create — chứ không chỉ ở tầng HTTP: có HAI đường tạo user
// (management API và portal signup), và chỉ chặn ở một đường là để đường kia mở.
//
// Đây là DANH SÁCH CẤM chứ không phải danh sách cho phép, cố ý: username tiếng
// Việt có dấu, có khoảng trắng, có emoji đều đang dùng thật và không được gãy vì
// một lần siết. Chỉ ký tự phá cú pháp markup/JS và ký tự điều khiển bị chặn.
func ValidateUsername(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("tên đăng nhập không được để trống")
	}
	if len([]rune(name)) > 64 {
		return errors.New("tên đăng nhập quá 64 ký tự")
	}
	for _, r := range name {
		if strings.ContainsRune("'\"<>\\`", r) {
			return fmt.Errorf("tên đăng nhập không được chứa ký tự %q", r)
		}
		if unicode.IsControl(r) {
			return errors.New("tên đăng nhập không được chứa ký tự điều khiển")
		}
	}
	return nil
}
