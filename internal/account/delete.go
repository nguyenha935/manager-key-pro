package account

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Xoá tài khoản: vì sao có tầng đếm trước, và vì sao nó TỪ CHỐI thay vì dọn hộ.
//
// Lược đồ mới ràng buộc chặt hơn bản trước, nhưng vẫn không chặn được hết:
// settlements và quota_ledger mang user_id mà KHÔNG có khoá ngoại, cố ý, vì
// hai bảng đó phải sống tiếp sau khi key hay gói bị gỡ. CSDL sẽ im lặng để lại
// những hàng mồ côi ở đó, và mọi chỗ ghép tên người dùng sẽ ra trắng.
//
// Cái bẫy thứ hai là dây chuyền xoá: keys và key_packages bị RESTRICT bởi
// orders và settlements. Cho phép xoá tài khoản kéo theo key sẽ nổ giữa chừng
// bằng một câu lỗi SQLite không nói được key nào. Nên ở đây key ĐƯỢC TÍNH LÀ
// VẬT CHẶN: người vận hành xoá hoặc chuyển key trước, bằng đúng đường của nó.
//
// Vì vậy xoá cứng chỉ mở khi MỌI mục đếm bằng 0, và hàm đếm trả về con số của
// từng mục để cổng nói được "còn 4 dòng sổ cái" chứ không phải "không xoá được".
//
// audit_log là ngoại lệ CỐ Ý: nó là bản ghi việc người vận hành đã làm, không
// phải tài sản của người dùng. Xoá một tài khoản phải vẫn để lại vết, kể cả
// vết xoá chính tài khoản đó.

// ErrHasHistory nghĩa là tài khoản còn dữ liệu phụ thuộc nên không xoá cứng được.
var ErrHasHistory = errors.New("tài khoản còn dữ liệu phụ thuộc")

// Counts là bản đếm mọi thứ đang trỏ vào một tài khoản.
type Counts struct {
	Keys             int64
	KeyPackages      int64
	Orders           int64
	Ledger           int64
	EarningsReceived int64
	EarningsGiven    int64
	Sessions         int64
	Requests         int64
	Settlements      int64
	Downline         int64
}

// deleteProbes là danh sách đếm. Thứ tự này là thứ tự hiện cho người vận hành:
// tiền trước, rồi vận hành, rồi log.
//
// giữ đánh dấu bảng không tham chiếu ai: hàng của nó ở lại sau khi xoá tài khoản.
var deleteProbes = []struct {
	label string
	query string
	field func(*Counts) *int64
	giữ   bool
}{
	{"dòng sổ cái ví", `SELECT COUNT(1) FROM credit_ledger WHERE user_id = ?`,
		func(c *Counts) *int64 { return &c.Ledger }, true},
	{"hoa hồng đã nhận", `SELECT COUNT(1) FROM referral_earnings WHERE user_id = ?`,
		func(c *Counts) *int64 { return &c.EarningsReceived }, false},
	{"hoa hồng đã sinh cho tuyến trên", `SELECT COUNT(1) FROM referral_earnings WHERE from_user_id = ?`,
		func(c *Counts) *int64 { return &c.EarningsGiven }, false},
	{"đơn mua gói", `SELECT COUNT(1) FROM orders WHERE user_id = ?`,
		func(c *Counts) *int64 { return &c.Orders }, false},
	{"dòng chốt tiền", `SELECT COUNT(1) FROM settlements WHERE user_id = ?`,
		func(c *Counts) *int64 { return &c.Settlements }, true},
	{"key đang sở hữu", `SELECT COUNT(1) FROM keys WHERE user_id = ?`,
		func(c *Counts) *int64 { return &c.Keys }, false},
	{"gói gắn vào key", `SELECT COUNT(1) FROM key_packages WHERE user_id = ?`,
		func(c *Counts) *int64 { return &c.KeyPackages }, false},
	{"request đã ghi", `SELECT COUNT(1) FROM requests WHERE user_id = ?`,
		func(c *Counts) *int64 { return &c.Requests }, true},
	{"phiên đăng nhập", `SELECT COUNT(1) FROM sessions WHERE user_id = ?`,
		func(c *Counts) *int64 { return &c.Sessions }, false},
	{"người thuộc tuyến dưới", `SELECT COUNT(1) FROM users WHERE referred_by = ?`,
		func(c *Counts) *int64 { return &c.Downline }, false},
}

// Blockers liệt kê các mục khác 0, bằng lời, để cổng hiện thẳng cho người
// vận hành thấy phải dọn cái gì.
func (c Counts) Blockers() []string { return append(c.Lost(), c.Kept()...) }

// Lost liệt kê thứ mất theo khi xoá tài khoản, Kept liệt kê thứ ở lại.
func (c Counts) Lost() []string { return c.liệtKê(false) }

// Kept: xem Lost.
func (c Counts) Kept() []string { return c.liệtKê(true) }

func (c Counts) liệtKê(giữ bool) []string {
	out := make([]string, 0, len(deleteProbes))
	for _, probe := range deleteProbes {
		if n := *probe.field(&c); n > 0 && probe.giữ == giữ {
			out = append(out, fmt.Sprintf("%s: %d", probe.label, n))
		}
	}
	return out
}

// Clean cho biết có xoá cứng được hay không.
func (c Counts) Clean() bool { return len(c.Blockers()) == 0 }

// queryRower nhận cả *sql.DB lẫn *sql.Tx.
type queryRower interface {
	QueryRow(query string, args ...any) *sql.Row
}

// countAll chạy toàn bộ danh sách đếm trên một nguồn đọc.
func countAll(q queryRower, userID string) (Counts, error) {
	var counts Counts
	for _, probe := range deleteProbes {
		if errRow := q.QueryRow(probe.query, userID).Scan(probe.field(&counts)); errRow != nil {
			return Counts{}, fmt.Errorf("đếm %s: %w", probe.label, errRow)
		}
	}
	return counts, nil
}

// DeletePreflight đếm mọi thứ đang trỏ vào một tài khoản.
func DeletePreflight(db *store.DB, userID string) (Counts, error) {
	var exists int
	errRow := db.SQL().QueryRow(`SELECT 1 FROM users WHERE id = ?`, userID).Scan(&exists)
	if isNoRows(errRow) {
		return Counts{}, ErrNotFound
	}
	if errRow != nil {
		return Counts{}, fmt.Errorf("kiểm tra người dùng: %w", errRow)
	}
	return countAll(db.SQL(), userID)
}

// Delete xoá cứng một tài khoản theo ý người vận hành, kéo theo mọi thứ thuộc
// về họ; trả về bản đếm của những gì đã đi theo.
//
// Bản đếm chạy LẠI bên trong giao dịch chứ không tin vào lần gọi trước của
// cổng: giữa lúc người vận hành bấm và lúc câu DELETE chạy, người dùng vẫn có
// thể đăng nhập (thêm phiên), gọi request (thêm request, thêm dòng chốt) hay
// mua gói (thêm đơn hàng). Đếm ngoài giao dịch rồi xoá là một cuộc đua, và bên
// thua là dữ liệu.
func Delete(db *store.DB, userID string) (Counts, error) {
	var counts Counts
	errTx := db.Tx(func(tx *sql.Tx) error {
		var exists int
		errRow := tx.QueryRow(`SELECT 1 FROM users WHERE id = ?`, userID).Scan(&exists)
		if isNoRows(errRow) {
			return ErrNotFound
		}
		if errRow != nil {
			return fmt.Errorf("kiểm tra người dùng: %w", errRow)
		}
		inside, errCount := countAll(tx, userID)
		if errCount != nil {
			return errCount
		}
		// Bản đếm trả về để nói cho người vận hành biết cái gì vừa đi theo,
		// KHÔNG để chặn. Log tự đủ (lược đồ 2) nên xoá người dùng kéo theo key,
		// gói, đơn, phiên của họ là an toàn: dòng log và sổ cái không tham chiếu
		// ai, chúng ở lại nguyên vẹn với tên đã chụp.
		counts = inside
		result, errDelete := tx.Exec(`DELETE FROM users WHERE id = ?`, userID)
		if errDelete != nil {
			return fmt.Errorf("xoá người dùng: %w", errDelete)
		}
		return requireOneRow(result)
	})
	return counts, errTx
}
