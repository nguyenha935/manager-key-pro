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
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/keys"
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
	// AllowedRefs là NGUỒN ĐƯỢC DÙNG của gói: mục "<ncc>" (cả nguồn) hoặc
	// "<ncc>:<mã>" (một credential). Rỗng là mọi nguồn. Chép vào grant lúc gắn.
	AllowedRefs []string `json:"allowed_refs"`

	// PRESET của key. Gieo vào hàng keys lúc bán key MỚI; lượt mua thêm không
	// đụng hàng keys, vì gói thứ hai gieo tiếp là ghi đè gói thứ nhất.
	LogMode         string `json:"log_mode"`
	BindingMode     string `json:"binding_mode"`
	BindingStrategy string `json:"binding_strategy"`
	// Hai trường này là giá trị KHỞI TẠO, không phải luật: người dùng tự sửa
	// được cả hai trên key của họ.
	OverflowToWallet bool     `json:"overflow_to_wallet"`
	IPAllowlist      []string `json:"ip_allowlist"`

	// ĐIỀU KIỆN BÁN. nil là vô hạn, 0 là ngừng bán. Hai chuyện khác nhau, nên
	// không dùng một con số nào làm dấu hiệu thay.
	MaxPerUser *int64 `json:"max_per_user"`
	StockTotal *int64 `json:"stock_total"`
	// Mốc hết hạn bán, 0 là không hạn.
	SellUntil int64 `json:"sell_until"`

	// VÒNG ĐỜI. Cột nội dung là bất biến: đổi nội dung là tạo gói mới (xem
	// SameOffer). Ngoài hai cột này, chỉ phần trưng bày sửa được tại chỗ.
	RetiredAt int64 `json:"retired_at"`
	PurgeAt   int64 `json:"purge_at"`
	// Gói mới sinh ra khi sửa trỏ về gói cũ, để đọc được lịch sử một dòng sản
	// phẩm mà không phải đoán theo tên.
	ReplacesID string `json:"replaces_id"`

	CreatedAt int64 `json:"created_at"`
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
	// ScopeModels: dòng chỉ tính cho các model này. Rỗng là mọi model.
	ScopeModels []string `json:"scope_models"`
	// ScopeRefs: dòng chỉ tính khi lượt chạy trên các nguồn này. Rỗng là mọi
	// nguồn.
	ScopeRefs []string `json:"scope_refs"`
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

// ValidatePackage canh phần thân của một gói rao bán.
func ValidatePackage(p Package) error {
	// Preset của gói phải là giá trị KEY nhận được. Không canh ở đây thì lỗi
	// nổ ở bước sinh key, tức sau khi đã trừ tiền, và người mua chỉ thấy một
	// câu "hệ thống đang trục trặc".
	if errPreset := keys.ValidatePresets(p.LogMode, p.BindingMode, p.BindingStrategy); errPreset != nil {
		return fmt.Errorf("gói: %w", errPreset)
	}
	if strings.TrimSpace(p.Name) == "" {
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
	// nil là vô hạn nên không canh; 0 là ngừng bán nên hợp lệ. Chỉ số âm là vô
	// nghĩa, và nó lọt vào được vì trang gửi số trần.
	if p.MaxPerUser != nil && *p.MaxPerUser < 0 {
		return fmt.Errorf("số lượt mua mỗi người không được âm, đang là %d", *p.MaxPerUser)
	}
	if p.StockTotal != nil && *p.StockTotal < 0 {
		return fmt.Errorf("số suất bán không được âm, đang là %d", *p.StockTotal)
	}
	if p.SellUntil < 0 {
		return fmt.Errorf("mốc hết hạn bán không được âm, đang là %d", p.SellUntil)
	}
	return nil
}

const packageColumns = `id, name, description, price_credit, duration_days,
	allowed_models, rpm, visible, log_mode, binding_mode, binding_strategy,
	overflow_to_wallet, ip_allowlist, max_per_user, stock_total, sell_until,
	retired_at, purge_at, COALESCE(replaces_id, ''), created_at, allowed_refs`

func scanPackage(row interface{ Scan(...any) error }) (Package, error) {
	var p Package
	var models, ips, refs string
	var visible, overflow int
	var maxPerUser, stockTotal sql.NullInt64
	if errScan := row.Scan(&p.ID, &p.Name, &p.Description, &p.PriceCredit,
		&p.DurationDays, &models, &p.RPM, &visible,
		&p.LogMode, &p.BindingMode, &p.BindingStrategy, &overflow, &ips,
		&maxPerUser, &stockTotal, &p.SellUntil,
		&p.RetiredAt, &p.PurgeAt, &p.ReplacesID, &p.CreatedAt, &refs); errScan != nil {
		return Package{}, errScan
	}
	p.AllowedModels = decodeModels(models)
	p.AllowedRefs = decodeModels(refs)
	p.IPAllowlist = decodeModels(ips)
	p.Visible = visible != 0
	p.OverflowToWallet = overflow != 0
	// NULL giữ nguyên là nil: nil là vô hạn, 0 là ngừng bán, và đổi NULL thành
	// 0 ở đây sẽ biến một gói bán mãi thành một gói ngừng bán.
	if maxPerUser.Valid {
		v := maxPerUser.Int64
		p.MaxPerUser = &v
	}
	if stockTotal.Valid {
		v := stockTotal.Int64
		p.StockTotal = &v
	}
	return p, nil
}

// cộtGóiGhiĐược trả về phần giá trị dùng chung cho câu thêm và câu sửa.
//
// Một hàm cho cả hai đường: hai bản mã hoá riêng đã từng để lại một đường ghi
// đúng và một đường ghi thiếu, và lỗi ấy chỉ hiện ra khi ai đó sửa gói.
func cộtGóiGhiĐược(p Package) ([]any, error) {
	models, errModels := encodeModels(p.AllowedModels)
	if errModels != nil {
		return nil, errModels
	}
	ips, errIPs := encodeModels(p.IPAllowlist)
	if errIPs != nil {
		return nil, errIPs
	}
	visible := 0
	if p.Visible {
		visible = 1
	}
	overflow := 0
	if p.OverflowToWallet {
		overflow = 1
	}
	var maxPerUser, stockTotal any
	if p.MaxPerUser != nil {
		maxPerUser = *p.MaxPerUser
	}
	if p.StockTotal != nil {
		stockTotal = *p.StockTotal
	}
	refs, errRefs := encodeScope(p.AllowedRefs)
	if errRefs != nil {
		return nil, errRefs
	}
	return []any{p.Name, p.Description, p.PriceCredit, p.DurationDays, models,
		p.RPM, visible, p.LogMode, p.BindingMode, p.BindingStrategy, overflow,
		ips, maxPerUser, stockTotal, p.SellUntil, refs}, nil
}

// CreatePackage thêm riêng HÀNG gói, chưa có dòng hạn mức nào. Tạo một gói để
// bán thì gọi CreateOffer.
func CreatePackage(db *store.DB, p Package) (Package, error) {
	return createPackageOn(db.SQL(), p)
}

// CreatePackageTx là CreatePackage chạy trong giao dịch của người gọi.
//
// Hai vỏ mỏng trên một thân, đúng quy ước của gói này: một lời gọi qua
// *store.DB bên trong giao dịch của người khác sẽ lấy một kết nối khác trong
// hồ, và dưới WAL nó thấy ảnh chụp TRƯỚC giao dịch ấy.
func CreatePackageTx(tx *sql.Tx, p Package) (Package, error) {
	return createPackageOn(tx, p)
}

func createPackageOn(q queryer, p Package) (Package, error) {
	if errValid := ValidatePackage(p); errValid != nil {
		return Package{}, errValid
	}
	giáTrị, errCột := cộtGóiGhiĐược(p)
	if errCột != nil {
		return Package{}, errCột
	}
	if p.ID == "" {
		p.ID = newID("pkg")
	}
	if p.CreatedAt == 0 {
		p.CreatedAt = store.Now()
	}
	var replaces any
	if p.ReplacesID != "" {
		replaces = p.ReplacesID
	}
	args := append([]any{p.ID}, giáTrị...)
	args = append(args, p.RetiredAt, p.PurgeAt, replaces, p.CreatedAt)
	if _, errExec := q.Exec(`
		INSERT INTO packages (id, name, description, price_credit, duration_days,
			allowed_models, rpm, visible, log_mode, binding_mode, binding_strategy,
			overflow_to_wallet, ip_allowlist, max_per_user, stock_total, sell_until,
			allowed_refs, retired_at, purge_at, replaces_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		args...); errExec != nil {
		return Package{}, fmt.Errorf("thêm gói: %w", errExec)
	}
	return getPackageOn(q, p.ID)
}

// GetPackage đọc một gói.
func GetPackage(db *store.DB, id string) (Package, error) {
	return getPackageOn(db.SQL(), id)
}

// GetPackageTx là GetPackage chạy trong giao dịch của người gọi.
func GetPackageTx(tx *sql.Tx, id string) (Package, error) {
	return getPackageOn(tx, id)
}

func getPackageOn(q queryer, id string) (Package, error) {
	p, errScan := scanPackage(q.QueryRow(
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

const windowColumns = `id, package_id, window_hours, dimension, total_amount, priority, created_at, scope_models, scope_refs`

func scanWindow(row interface{ Scan(...any) error }) (Window, error) {
	var w Window
	var total sql.NullInt64
	var scope, refs string
	if errScan := row.Scan(&w.ID, &w.PackageID, &w.WindowHours, &w.Dimension,
		&total, &w.Priority, &w.CreatedAt, &scope, &refs); errScan != nil {
		return Window{}, errScan
	}
	w.ScopeModels = decodeModels(scope)
	w.ScopeRefs = decodeModels(refs)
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
		scope     string
		refs      string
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
		// Cùng đơn vị, cùng chu kỳ chỉ là trùng khi cùng cả phạm vi model:
		// "100M token tổng" và "20M token cho opus" là hai ngân sách khác nhau.
		key := lineKey{hours: w.WindowHours, dimension: w.Dimension,
			scope: strings.Join(NormalizeScopeModels(w.ScopeModels), ","),
			refs:  strings.Join(NormalizeScopeModels(w.ScopeRefs), ",")}
		if seen[key] {
			return fmt.Errorf("trùng dòng hạn mức: %s mỗi %d giờ khai hai lần cho cùng phạm vi model và nguồn",
				w.Dimension, w.WindowHours)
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
	return db.Tx(func(tx *sql.Tx) error {
		return ReplaceWindowsTx(tx, packageID, windows)
	})
}

// ReplaceWindowsTx là ReplaceWindows chạy trong giao dịch của người gọi.
func ReplaceWindowsTx(tx *sql.Tx, packageID string, windows []Window) error {
	if packageID == "" {
		return fmt.Errorf("thay dòng hạn mức: thiếu mã gói")
	}
	if errValid := ValidateWindows(windows); errValid != nil {
		return errValid
	}
	now := store.Now()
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
		scope, errScope := encodeScope(w.ScopeModels)
		if errScope != nil {
			return fmt.Errorf("mã hoá phạm vi model: %w", errScope)
		}
		refs, errRefs := encodeScope(w.ScopeRefs)
		if errRefs != nil {
			return fmt.Errorf("mã hoá phạm vi nguồn: %w", errRefs)
		}
		if _, errExec := tx.Exec(`INSERT INTO package_windows
			(id, package_id, window_hours, dimension, total_amount, priority, created_at, scope_models, scope_refs)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID("pw"), packageID, w.WindowHours, w.Dimension, total, priority, now, scope, refs); errExec != nil {
			return fmt.Errorf("thêm dòng hạn mức: %w", errExec)
		}
	}
	return nil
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
