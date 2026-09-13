// Package plans quản hạn mức: gói rao bán trong danh mục, gói đã gắn vào một
// key, và mọi phép trừ hay hoàn hạn mức.
//
// Ba điều gói này canh, và cả ba đều là chỗ bản trước đã sai:
//
//  1. total_amount NULL là KHÔNG GIỚI HẠN, còn 0 là CHẶN HẲN. Hai chuyện khác
//     nhau, nên nó là con trỏ *int64 chứ không phải một con số đặc biệt nào đó.
//
//  2. Các dòng cùng một group_id hợp thành MỘT gói và bị canh theo phép VÀ:
//     request chỉ đi qua khi mọi dòng còn chỗ, và mỗi dòng bị trừ theo đơn vị
//     riêng. Giữa các nhóm là dự phòng có thứ tự theo group_priority; key chỉ
//     bị chặn khi mọi nhóm đều cạn.
//
//  3. Mọi thay đổi của used_amount hay total_amount đi qua đúng MỘT hàm,
//     MoveQuota, và hàm đó ghi một dòng quota_ledger trong cùng giao dịch. Bản
//     trước có bốn chỗ tự sửa used_amount, trong đó một chỗ quên mở lại trạng
//     thái, nên gói còn 2180/3000 vẫn nằm 'exhausted' vĩnh viễn.
//
// Thời gian là mili giây, tiền là micro-credit, và không có ràng buộc CHECK nào
// canh danh sách giá trị chữ: việc đó nằm ở đây, trong Go.
package plans

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Đơn vị đo của một dòng hạn mức. Mỗi dòng đo một thứ, và trừ theo đúng thứ đó.
const (
	DimensionCredit  = "credit"
	DimensionToken   = "token"
	DimensionRequest = "request"
)

// Kiểu tổng của một gói.
//
//   - lifetime: cạn là thôi, không tự làm mới. Chỉ admin mới cứu được.
//   - rolling: làm mới theo chu kỳ window_hours.
const (
	ModeLifetime = "lifetime"
	ModeRolling  = "rolling"
)

// Trạng thái một dòng hạn mức. Ba trạng thái đầu là DẪN XUẤT từ số liệu, nên
// MarkStates tính lại chúng; ba trạng thái sau là quyết định của admin hoặc của
// hạn chót, nên không bao giờ bị hồi sinh tự động.
const (
	StatusActive          = "active"
	StatusExhausted       = "exhausted"
	StatusAwaitingRenewal = "awaiting_renewal"
	StatusExpired         = "expired"
	StatusDisabled        = "disabled"
	StatusRemoved         = "removed"
)

// MaxLines chặn số dòng hạn mức của một gói. Mỗi dòng đều được đọc và trừ ở MỌI
// request, nên trần này để chặn khối lượng việc đó, không phải để chặn cách bán.
const MaxLines = 12

// MaxWindowHours là trần của một chu kỳ: mười năm. window_hours là số giờ BẤT
// KỲ chứ không phải danh sách chọn sẵn, nên trần này chỉ để bắt một giá trị
// mili giây bị dán nhầm vào ô giờ.
const MaxWindowHours = 24 * 365 * 10

// DefaultPriority là chỗ đứng của một gói khi người gọi không nói. Mọi gói cùng
// một giá trị nghĩa là thứ tự rơi về tuổi, đúng điều một admin gắn từng gói một
// trông đợi.
const DefaultPriority = 100

// NoDeadline là giá trị valid_until của một gói không có hạn chót. Cùng quy ước
// với keys.expires_at, nên không chỗ nào phải nhớ hai cách viết "vô hạn".
const NoDeadline int64 = -1

// Package là một gói rao bán trong danh mục. Hạn mức KHÔNG nằm ở đây mà nằm
// trọn ở Window: một gói có thể vừa giới hạn token theo giờ vừa giới hạn lượt
// gọi theo ngày, nên đó là quan hệ một-nhiều.
type Package struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Description   string   `json:"description"`
	PriceCredit   int64    `json:"price_credit"`
	DurationDays  int64    `json:"duration_days"`
	AllowedModels []string `json:"allowed_models"`
	RPM           int      `json:"rpm"`
	Visible       bool     `json:"visible"`
	CreatedAt     int64    `json:"created_at"`
}

// Window là MỘT dòng hạn mức của một gói rao bán: bao nhiêu, đơn vị gì, trong
// chu kỳ bao lâu.
//
// TotalAmount nil là dòng không giới hạn — nó có khai, nhưng không bao giờ
// chặn. WindowHours bằng 0 là dòng không có chu kỳ, tức hạn mức tính trọn đời
// gói.
type Window struct {
	ID          string `json:"id"`
	PackageID   string `json:"package_id"`
	WindowHours int64  `json:"window_hours"`
	Dimension   string `json:"dimension"`
	TotalAmount *int64 `json:"total_amount"`
	Priority    int    `json:"priority"`
	CreatedAt   int64  `json:"created_at"`
}

// ValidDimension canh đơn vị đo. Lược đồ cố ý không có CHECK cho cột này, vì
// SQLite không sửa được CHECK bằng ALTER và bản trước phải dựng lại cả bảng ở
// mỗi lần khởi động chỉ để thêm một giá trị.
func ValidDimension(dimension string) bool {
	switch dimension {
	case DimensionCredit, DimensionToken, DimensionRequest:
		return true
	}
	return false
}

// ValidMode canh kiểu tổng.
func ValidMode(mode string) bool {
	return mode == ModeLifetime || mode == ModeRolling
}

// ValidStatus canh trạng thái.
func ValidStatus(status string) bool {
	switch status {
	case StatusActive, StatusExhausted, StatusAwaitingRenewal,
		StatusExpired, StatusDisabled, StatusRemoved:
		return true
	}
	return false
}

// newID sinh mã cho một hàng mới. Tiền tố giữ lại để đọc log biết ngay đang nói
// về bảng nào.
func newID(prefix string) string {
	var raw [10]byte
	if _, errRand := rand.Read(raw[:]); errRand != nil {
		// crypto/rand không hỏng trên một hệ đang chạy được; nếu nó hỏng thì
		// tiếp tục với một mã đoán được là tệ hơn im lặng sai.
		panic(fmt.Sprintf("sinh mã %s: %v", prefix, errRand))
	}
	return prefix + "_" + hex.EncodeToString(raw[:])
}

// encodeModels đưa danh sách model về dạng lưu. Danh sách rỗng ra "[]" chứ
// không ra "null": cột khai NOT NULL DEFAULT '[]', và một chuỗi "null" nằm đó
// sẽ làm mọi chỗ đọc phải chống đỡ thêm một trường hợp.
func encodeModels(models []string) (string, error) {
	if models == nil {
		return "[]", nil
	}
	raw, errMarshal := json.Marshal(models)
	if errMarshal != nil {
		return "", fmt.Errorf("mã hoá danh sách model: %w", errMarshal)
	}
	return string(raw), nil
}

func decodeModels(raw string) []string {
	if raw == "" {
		return []string{}
	}
	var models []string
	if errUnmarshal := json.Unmarshal([]byte(raw), &models); errUnmarshal != nil {
		// Dữ liệu hỏng ở cột này không đáng làm hỏng cả trang gói; coi như
		// không giới hạn model và để nguyên chuyện đó cho người vận hành thấy.
		return []string{}
	}
	if models == nil {
		return []string{}
	}
	return models
}

// validatePackage canh phần thân của một gói rao bán.
func validatePackage(p Package) error {
	if p.Name == "" {
		return fmt.Errorf("gói phải có tên")
	}
	if p.PriceCredit < 0 {
		return fmt.Errorf("giá gói không được âm, đang là %d", p.PriceCredit)
	}
	if p.DurationDays < 0 {
		return fmt.Errorf("số ngày hiệu lực không được âm, đang là %d", p.DurationDays)
	}
	if p.RPM < 0 {
		return fmt.Errorf("rpm không được âm, đang là %d", p.RPM)
	}
	return nil
}

const packageColumns = `id, name, description, price_credit, duration_days,
	allowed_models, rpm, visible, created_at`

func scanPackage(row interface{ Scan(...any) error }) (Package, error) {
	var p Package
	var models string
	var visible int
	if errScan := row.Scan(&p.ID, &p.Name, &p.Description, &p.PriceCredit,
		&p.DurationDays, &models, &p.RPM, &visible, &p.CreatedAt); errScan != nil {
		return Package{}, errScan
	}
	p.AllowedModels = decodeModels(models)
	p.Visible = visible != 0
	return p, nil
}

// CreatePackage thêm một gói vào danh mục. Gói mới chưa có dòng hạn mức nào;
// ReplaceWindows là chỗ khai chúng.
func CreatePackage(db *store.DB, p Package) (Package, error) {
	if errValid := validatePackage(p); errValid != nil {
		return Package{}, errValid
	}
	models, errModels := encodeModels(p.AllowedModels)
	if errModels != nil {
		return Package{}, errModels
	}
	if p.ID == "" {
		p.ID = newID("pkg")
	}
	if p.CreatedAt == 0 {
		p.CreatedAt = store.Now()
	}
	visible := 0
	if p.Visible {
		visible = 1
	}
	if _, errExec := db.SQL().Exec(`
		INSERT INTO packages (id, name, description, price_credit, duration_days,
			allowed_models, rpm, visible, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.Name, p.Description, p.PriceCredit, p.DurationDays,
		models, p.RPM, visible, p.CreatedAt); errExec != nil {
		return Package{}, fmt.Errorf("thêm gói: %w", errExec)
	}
	return GetPackage(db, p.ID)
}

// UpdatePackage ghi lại phần thân của một gói. Dòng hạn mức không đụng tới ở
// đây: đổi cách bán và đổi hạn mức là hai việc, và gộp chúng sẽ khiến một lần
// sửa tên gói lặng lẽ xoá mất các dòng hạn mức chưa kịp nạp lên màn hình.
func UpdatePackage(db *store.DB, p Package) error {
	if p.ID == "" {
		return fmt.Errorf("cập nhật gói: thiếu mã gói")
	}
	if errValid := validatePackage(p); errValid != nil {
		return errValid
	}
	models, errModels := encodeModels(p.AllowedModels)
	if errModels != nil {
		return errModels
	}
	visible := 0
	if p.Visible {
		visible = 1
	}
	result, errExec := db.SQL().Exec(`
		UPDATE packages SET name = ?, description = ?, price_credit = ?,
			duration_days = ?, allowed_models = ?, rpm = ?, visible = ?
		WHERE id = ?`,
		p.Name, p.Description, p.PriceCredit, p.DurationDays,
		models, p.RPM, visible, p.ID)
	if errExec != nil {
		return fmt.Errorf("cập nhật gói: %w", errExec)
	}
	return requireOneRow(result, "cập nhật gói")
}

// DeletePackage xoá một gói khỏi danh mục. Các dòng package_windows đi theo nhờ
// ON DELETE CASCADE; các key_packages đã bán ra thì KHÔNG, chúng chỉ mất liên
// kết (ON DELETE SET NULL) và tiếp tục phục vụ. Đó là chủ ý: gỡ một gói khỏi
// quầy không phải là cắt hạn mức của người đã mua.
func DeletePackage(db *store.DB, id string) error {
	result, errExec := db.SQL().Exec(`DELETE FROM packages WHERE id = ?`, id)
	if errExec != nil {
		return fmt.Errorf("xoá gói: %w", errExec)
	}
	return requireOneRow(result, "xoá gói")
}

// GetPackage đọc một gói.
func GetPackage(db *store.DB, id string) (Package, error) {
	p, errScan := scanPackage(db.SQL().QueryRow(
		`SELECT `+packageColumns+` FROM packages WHERE id = ?`, id))
	if errScan != nil {
		if errScan == sql.ErrNoRows {
			return Package{}, store.ErrNotFound
		}
		return Package{}, fmt.Errorf("đọc gói %s: %w", id, errScan)
	}
	return p, nil
}

// ListPackages liệt kê danh mục. onlyVisible dùng cho trang bán hàng; trang
// quản trị đọc cả gói đã ẩn.
func ListPackages(db *store.DB, onlyVisible bool) ([]Package, error) {
	query := `SELECT ` + packageColumns + ` FROM packages`
	if onlyVisible {
		query += ` WHERE visible = 1`
	}
	query += ` ORDER BY price_credit ASC, created_at ASC`
	rows, errQuery := db.SQL().Query(query)
	if errQuery != nil {
		return nil, fmt.Errorf("liệt kê gói: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Package, 0, 8)
	for rows.Next() {
		p, errScan := scanPackage(rows)
		if errScan != nil {
			return nil, fmt.Errorf("đọc hàng gói: %w", errScan)
		}
		out = append(out, p)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt gói: %w", errRows)
	}
	return out, nil
}

const windowColumns = `id, package_id, window_hours, dimension, total_amount, priority, created_at`

func scanWindow(row interface{ Scan(...any) error }) (Window, error) {
	var w Window
	var total sql.NullInt64
	if errScan := row.Scan(&w.ID, &w.PackageID, &w.WindowHours, &w.Dimension,
		&total, &w.Priority, &w.CreatedAt); errScan != nil {
		return Window{}, errScan
	}
	if total.Valid {
		amount := total.Int64
		w.TotalAmount = &amount
	}
	return w, nil
}

// ListWindows đọc các dòng hạn mức của một gói, theo thứ tự ưu tiên rồi tới chu
// kỳ ngắn trước.
func ListWindows(db *store.DB, packageID string) ([]Window, error) {
	rows, errQuery := db.SQL().Query(`SELECT `+windowColumns+`
		FROM package_windows WHERE package_id = ?
		ORDER BY priority ASC, window_hours ASC, dimension ASC`, packageID)
	if errQuery != nil {
		return nil, fmt.Errorf("liệt kê dòng hạn mức: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Window, 0, 4)
	for rows.Next() {
		w, errScan := scanWindow(rows)
		if errScan != nil {
			return nil, fmt.Errorf("đọc dòng hạn mức: %w", errScan)
		}
		out = append(out, w)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt dòng hạn mức: %w", errRows)
	}
	return out, nil
}

// ValidateWindows canh cả bộ dòng hạn mức của một gói.
//
// Bị từ chối: quá MaxLines dòng, chu kỳ ngoài [0, MaxWindowHours], đơn vị lạ,
// hạn mức âm, và hai dòng đo CÙNG một đơn vị trên CÙNG một chu kỳ — dòng thứ
// hai không bao giờ có cơ hội chặn, nên nó chỉ là một cái bẫy đọc.
//
// Được phép, và bản trước từng từ chối:
//   - Chu kỳ bất kỳ, không chỉ vài mốc dựng sẵn. Bán theo 6 giờ hay 90 ngày là
//     một lời chào hàng bình thường.
//   - Nhiều dòng chung một chu kỳ miễn là khác đơn vị. "100k token VÀ 20 lượt,
//     cùng trong 5 giờ" là hình dạng thường gặp nhất trên thị trường.
//   - Chu kỳ 0, tức dòng không có chu kỳ: đó là hình dạng của gói trọn đời.
func ValidateWindows(windows []Window) error {
	if len(windows) > MaxLines {
		return fmt.Errorf("một gói khai tối đa %d dòng hạn mức, đang có %d", MaxLines, len(windows))
	}
	type lineKey struct {
		hours     int64
		dimension string
	}
	seen := make(map[lineKey]bool, len(windows))
	for _, w := range windows {
		if w.WindowHours < 0 || w.WindowHours > MaxWindowHours {
			return fmt.Errorf("chu kỳ %d giờ nằm ngoài khoảng cho phép (0 là không chu kỳ, tối đa %d giờ)",
				w.WindowHours, MaxWindowHours)
		}
		if !ValidDimension(w.Dimension) {
			return fmt.Errorf("dòng hạn mức %d giờ có đơn vị lạ %q", w.WindowHours, w.Dimension)
		}
		if w.TotalAmount != nil && *w.TotalAmount < 0 {
			return fmt.Errorf("hạn mức %s mỗi %d giờ không được âm", w.Dimension, w.WindowHours)
		}
		key := lineKey{hours: w.WindowHours, dimension: w.Dimension}
		if seen[key] {
			return fmt.Errorf("trùng dòng hạn mức: %s mỗi %d giờ khai hai lần", w.Dimension, w.WindowHours)
		}
		seen[key] = true
	}
	return nil
}

// ReplaceWindows thay trọn bộ dòng hạn mức của một gói trong một giao dịch.
//
// Thay cả bộ chứ không sửa từng dòng: bộ dòng là một lời chào hàng duy nhất, và
// một lần sửa nửa vời sẽ để lại một gói đang canh theo một dòng không ai khai.
func ReplaceWindows(db *store.DB, packageID string, windows []Window) error {
	if packageID == "" {
		return fmt.Errorf("thay dòng hạn mức: thiếu mã gói")
	}
	if errValid := ValidateWindows(windows); errValid != nil {
		return errValid
	}
	now := store.Now()
	return db.Tx(func(tx *sql.Tx) error {
		if _, errExec := tx.Exec(
			`DELETE FROM package_windows WHERE package_id = ?`, packageID); errExec != nil {
			return fmt.Errorf("dọn dòng hạn mức cũ: %w", errExec)
		}
		for i, w := range windows {
			priority := w.Priority
			if priority <= 0 {
				priority = DefaultPriority + i
			}
			var total any
			if w.TotalAmount != nil {
				total = *w.TotalAmount
			}
			if _, errExec := tx.Exec(`INSERT INTO package_windows
				(id, package_id, window_hours, dimension, total_amount, priority, created_at)
				VALUES (?, ?, ?, ?, ?, ?, ?)`,
				newID("pw"), packageID, w.WindowHours, w.Dimension, total, priority, now); errExec != nil {
				return fmt.Errorf("thêm dòng hạn mức: %w", errExec)
			}
		}
		return nil
	})
}

// queryer là phần chung của *sql.DB và *sql.Tx.
//
// Vì sao cần: đường tính tiền gọi các hàm của gói này KHI ĐANG GIỮ khoá ghi
// trong một giao dịch của nó. Một hàm nhận *store.DB sẽ lấy một kết nối KHÁC từ
// hồ, và dưới WAL kết nối đó thấy ảnh chụp TRƯỚC giao dịch: phần hạn mức vừa
// trừ không hiện ra, nên phép tràn sang nhóm kế sẽ tính trên số cũ. Tệ hơn, một
// câu GHI từ kết nối khác sẽ chờ chính giao dịch của ta rồi hỏng SQLITE_BUSY.
//
// Nên mỗi thuật toán chỉ có MỘT thân hàm, viết theo giao diện này, và hai lớp
// vỏ mỏng: bản ...Tx cho người gọi đã ở trong giao dịch, bản thường cho người
// gọi chưa. Đừng gộp ngược lại.
type queryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
	Exec(query string, args ...any) (sql.Result, error)
}

// requireOneRow đổi "không hàng nào đổi" thành ErrNotFound. Không có nó thì mọi
// lệnh sửa một hàng không tồn tại đều báo thành công.
func requireOneRow(result sql.Result, what string) error {
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return fmt.Errorf("%s: đếm hàng đã đổi: %w", what, errRows)
	}
	if affected == 0 {
		return store.ErrNotFound
	}
	return nil
}
