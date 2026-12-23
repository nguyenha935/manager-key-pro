package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// dayMs là một ngày tính bằng mili giây. Mọi mốc thời gian của lược đồ là mili
// giây, nên phép đổi ngày sang mốc chỉ viết ở một chỗ.
const dayMs int64 = 24 * 60 * 60 * 1000

// ------------------------------------------------------------- gia hạn key

// renewLine là một dòng hạn mức được nạp thêm trong lần gia hạn.
//
// Số nạp thêm phải khai theo từng dòng chứ không suy ra được từ key: mỗi dòng
// đo một đơn vị riêng (credit, token, lượt gọi), nên không có con số nào dùng
// chung cho cả key.
type renewLine struct {
	ID     string `json:"id"`
	Amount int64  `json:"amount"`
}

// renewPlan là một gói được dời hạn dùng trong lần gia hạn, tính bằng ngày.
type renewPlan struct {
	GroupID string `json:"group_id"`
	Days    int64  `json:"days"`
}

// keysRenew gia hạn một key: dời hạn của chính key, dời hạn dùng của những gói
// được chỉ đích danh, và nạp thêm cho những dòng được chỉ đích danh.
//
// HẠN KEY VÀ HẠN GÓI LÀ HAI THỨ (Cậu chốt 2026-10-05). Bản trước đặt hạn mọi
// gói trọn đời bằng đúng hạn key mỗi lần dời hạn key, tức một gói mua 30 ngày
// có thể bị kéo dài hay cắt ngắn theo một con số không phải của nó, còn gói
// đặt lại theo chu kỳ thì không được dời chút nào.
//
// Vì sao hạn mức đi qua plans.Replenish chứ không qua một câu UPDATE ở đây: mọi
// thay đổi của total_amount phải để lại một dòng quota_ledger, và plans.Replenish
// là đường duy nhất làm được cả hai việc trong cùng một giao dịch. Bản trước ghi
// thẳng vào một cột mà cổng chặn không đọc, nên bấm "gia hạn" là API trả 200 còn
// hạn mức thật không đổi một đơn vị nào.
func keysRenew(a *App, c *Ctx) (any, error) {
	var in struct {
		KeyID       string      `json:"key_id"`
		ExtendDays  int64       `json:"extend_days"`
		ExpiresAt   *int64      `json:"expires_at"`
		Replenish   []renewLine `json:"replenish"`
		ExtendPlans []renewPlan `json:"extend_plans"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.KeyID == "" {
		return nil, fmt.Errorf("%w: thiếu key_id", errBadRequest)
	}
	if in.ExtendDays == 0 && in.ExpiresAt == nil && len(in.Replenish) == 0 && len(in.ExtendPlans) == 0 {
		return nil, fmt.Errorf("%w: cần extend_days, expires_at, replenish hoặc extend_plans", errBadRequest)
	}
	key, errKey := keys.ByID(a.DB, in.KeyID)
	if errKey != nil {
		return nil, errKey
	}
	lines, errLines := plans.List(a.DB, key.ID)
	if errLines != nil {
		return nil, errLines
	}
	// Canh trọn danh sách nạp thêm TRƯỚC khi ghi dòng nào: một id gõ nhầm ở
	// cuối danh sách không được để lại nửa lần gia hạn đã thực hiện.
	owned := make(map[string]string, len(lines)) // mã dòng → đơn vị của nó
	for _, line := range lines {
		owned[line.ID] = line.Dimension
	}
	for _, top := range in.Replenish {
		// Số ÂM là hợp lệ: nó trừ bớt trần, giống hệt ô nạp ví. Chỉ số 0 bị
		// chặn, vì nó không nói người vận hành muốn gì. Phép canh "không hạ trần
		// xuống dưới phần đã dùng" nằm trong plans.MoveQuota, nơi nó chạy nguyên
		// tử cùng phép ghi.
		if top.Amount == 0 {
			return nil, fmt.Errorf("%w: số dịch của dòng %s phải khác 0", errBadRequest, top.ID)
		}
		if _, có := owned[top.ID]; !có {
			return nil, fmt.Errorf("%w: dòng hạn mức %q không thuộc key %s",
				errBadRequest, top.ID, key.ID)
		}
	}
	// Gói được dời hạn cũng canh trọn TRƯỚC khi ghi, cùng lý do. Gồm cả gói đã
	// tắt hết dòng: hộp gia hạn bày nó, và SetPlanDeadline dời được nó.
	gói := make(map[string]plans.Group, len(lines))
	for _, g := range plans.GroupsForView(key.ID, lines) {
		gói[g.ID] = g
	}
	for _, p := range in.ExtendPlans {
		g, có := gói[p.GroupID]
		switch {
		case p.Days == 0:
			return nil, fmt.Errorf("%w: số ngày dời của gói %s phải khác 0", errBadRequest, p.GroupID)
		case !có:
			return nil, fmt.Errorf("%w: gói %q không thuộc key %s", errBadRequest, p.GroupID, key.ID)
		case g.Deadline() <= 0:
			// Dời thêm N ngày cho một gói không hạn là ĐẶT một hạn mới, tức làm
			// ngược điều người bấm "gia hạn" muốn. Đặt hạn là một nút riêng.
			return nil, fmt.Errorf("%w: gói %s không có hạn dùng để dời", errBadRequest, p.GroupID)
		}
	}

	now := store.Now()
	expires := key.ExpiresAt
	switch {
	case in.ExpiresAt != nil:
		expires = *in.ExpiresAt
	case in.ExtendDays != 0 && key.ExpiresAt != keys.NeverExpires:
		// Cộng dồn trên phần hạn còn lại, nhưng key đã quá hạn thì tính từ bây
		// giờ: cộng vào một mốc đã trôi qua là bán một khoảng thời gian đã mất.
		//
		// Nền "từ bây giờ" chỉ đúng khi ĐANG NỚI. Rút ngắn một key đã quá hạn mà
		// tính từ bây giờ sẽ đẩy hạn của nó ra xa hơn, tức làm ngược hẳn điều
		// người vận hành vừa gõ.
		base := key.ExpiresAt
		if in.ExtendDays > 0 && base < now {
			base = now
		}
		expires = base + in.ExtendDays*dayMs
	}

	// MỘT giao dịch cho cả lần gia hạn. Bản trước ghi từng phần: dòng nạp thêm bị
	// từ chối thì trang báo lỗi, nhưng hạn key và hạn gói đã dời rồi, và mỗi lần
	// người vận hành sửa số rồi bấm lại là dời thêm một lần nữa.
	replenished := make([]string, 0, len(in.Replenish))
	if errTx := a.DB.Tx(func(tx *sql.Tx) error {
		// Hỏi "có xin đổi hạn không" chứ không hỏi "hạn có khác không": key không
		// hạn mà còn mang dấu 'expired' cũng phải gỡ được dấu ấy ở đây.
		if in.ExpiresAt != nil || in.ExtendDays != 0 {
			if errSet := keys.SetExpiryTx(tx, key.ID, expires, now); errSet != nil {
				return errSet
			}
		}
		// Cùng luật nền với hạn key: gói đã quá hạn thì cộng từ bây giờ, nhưng
		// chỉ khi đang NỚI; rút ngắn thì tính trên hạn cũ.
		for _, p := range in.ExtendPlans {
			base := gói[p.GroupID].Deadline()
			if p.Days > 0 && base < now {
				base = now
			}
			if errSet := plans.SetPlanDeadlineTx(tx, key.ID, p.GroupID, base+p.Days*dayMs, "management"); errSet != nil {
				return errSet
			}
		}
		for _, top := range in.Replenish {
			if errTopUp := plans.ReplenishTx(tx, top.ID, top.Amount, "management"); errTopUp != nil {
				return errTopUp
			}
			replenished = append(replenished, top.ID)
		}
		return nil
	}); errTx != nil {
		return nil, errTx
	}
	var đổi sổĐổi
	đổi.ô("hạn key", hạnSổ(key.ExpiresAt), hạnSổ(expires))
	for _, p := range in.ExtendPlans {
		đổi = append(đổi, fmt.Sprintf("gói %s dời %d ngày", p.GroupID, p.Days))
	}
	for _, top := range in.Replenish {
		đổi = append(đổi, nạpSổ(top.Amount, owned[top.ID])+" (dòng "+top.ID+")")
	}
	c.auditDetail = đổi.String()
	return map[string]any{
		"key_id":            key.ID,
		"expires_at":        expires,
		"plans_extended":    len(in.ExtendPlans),
		"lines_replenished": replenished,
	}, nil
}

// keyPackageOptions liệt kê các gói bán được, kèm sẵn dòng hạn mức của từng gói
// để giao diện dựng bộ chọn mà không phải hỏi lại danh mục cho từng gói.
//
// Dùng chung hình dạng packageRow với màn hình danh mục: hai bề mặt mô tả cùng
// một gói mà khác hình dạng là hai chỗ phải giữ đồng bộ với nhau.
func keyPackageOptions(a *App, c *Ctx) (any, error) {
	list, errList := plans.ListPackages(a.DB, true)
	if errList != nil {
		return nil, errList
	}
	rows := make([]packageRow, 0, len(list))
	for _, p := range list {
		windows, errWindows := plans.ListWindows(a.DB, p.ID)
		if errWindows != nil {
			return nil, errWindows
		}
		rows = append(rows, packageRow{Package: p, Windows: windows})
	}
	return map[string]any{"options": rows}, nil
}

// ----------------------------------------------------------------- đơn hàng

// orderRow là một đơn hàng trên màn hình. Tên người mua và tên gói đi kèm để
// màn hình không phải hỏi lại hai bảng khác cho từng dòng.
//
// PackageID và KeyID là con trỏ vì lược đồ để đơn sống tiếp khi gói hay key
// bị xoá (ON DELETE SET NULL): đơn là bằng chứng đã thu tiền. Bản trước đọc
// package_id vào chuỗi, nên xoá một gói còn đơn làm cả danh sách đơn hàng báo
// lỗi "converting NULL to string" (2026-10-19). PackageName là tên chụp lúc
// mua (orders.package_name), không phải tên hiện tại của gói.
type orderRow struct {
	ID          string  `json:"id"`
	UserID      string  `json:"user_id"`
	Username    string  `json:"username"`
	PackageID   *string `json:"package_id"`
	PackageName string  `json:"package_name"`
	KeyID       *string `json:"key_id"`
	Kind        string  `json:"kind"`
	PriceCredit int64   `json:"price_credit"`
	Status      string  `json:"status"`
	CreatedAt   int64   `json:"created_at"`
}

func ordersList(a *App, c *Ctx) (any, error) {
	var (
		clauses []string
		args    []any
	)
	if userID := c.Str("user_id"); userID != "" {
		clauses = append(clauses, "o.user_id = ?")
		args = append(args, userID)
	}
	if status := c.Str("status"); status != "" {
		clauses = append(clauses, "o.status = ?")
		args = append(args, status)
	}
	where := ""
	if len(clauses) > 0 {
		where = " WHERE " + strings.Join(clauses, " AND ")
	}
	limit, offset := c.limit(100, 500)
	args = append(args, limit, offset)

	rows, errQuery := a.DB.SQL().Query(`
		SELECT o.id, o.user_id, COALESCE(u.username, ''), o.package_id,
			CASE WHEN o.package_name <> '' THEN o.package_name ELSE COALESCE(p.name, '') END,
			o.key_id, o.kind, o.price_credit, o.status, o.created_at
		  FROM orders o
		  LEFT JOIN users u ON u.id = o.user_id
		  LEFT JOIN packages p ON p.id = o.package_id`+where+`
		 ORDER BY o.created_at DESC
		 LIMIT ? OFFSET ?`, args...)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc đơn hàng: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]orderRow, 0, 64)
	for rows.Next() {
		var r orderRow
		if errScan := rows.Scan(&r.ID, &r.UserID, &r.Username, &r.PackageID,
			&r.PackageName, &r.KeyID, &r.Kind, &r.PriceCredit, &r.Status,
			&r.CreatedAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng đơn hàng: %w", errScan)
		}
		out = append(out, r)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt đơn hàng: %w", errRows)
	}
	return map[string]any{"orders": out}, nil
}

// ------------------------------------------------------------ kiểm toán

// auditRow là một dòng nhật ký kiểm toán.
type auditRow struct {
	ID        int64  `json:"id"`
	UserID    string `json:"user_id"`
	KeyID     string `json:"key_id"`
	Actor     string `json:"actor"`
	Action    string `json:"action"`
	Detail    string `json:"detail"`
	IP        string `json:"ip"`
	CreatedAt int64  `json:"created_at"`
}

func auditList(a *App, c *Ctx) (any, error) {
	var (
		clauses []string
		args    []any
	)
	for _, f := range []struct {
		param  string
		column string
	}{
		{"user_id", "user_id"},
		{"key_id", "key_id"},
		{"action", "action"},
	} {
		if v := c.Str(f.param); v != "" {
			clauses = append(clauses, f.column+" = ?")
			args = append(args, v)
		}
	}
	if q := c.Str("q"); q != "" {
		clauses = append(clauses, "actor || ' ' || action || ' ' || detail || ' ' || key_id || ' ' || user_id || ' ' || ip LIKE ?")
		args = append(args, "%"+q+"%")
	}
	if from := c.Int("from", 0); from > 0 {
		clauses = append(clauses, "created_at >= ?")
		args = append(args, from)
	}
	if to := c.Int("to", 0); to > 0 {
		clauses = append(clauses, "created_at <= ?")
		args = append(args, to)
	}
	where := ""
	if len(clauses) > 0 {
		where = " WHERE " + strings.Join(clauses, " AND ")
	}
	limit, offset := c.limit(100, 1000)
	args = append(args, limit, offset)

	rows, errQuery := a.DB.SQL().Query(`
		SELECT id, user_id, key_id, actor, action, detail, ip, created_at
		  FROM audit_log`+where+`
		 ORDER BY created_at DESC, id DESC
		 LIMIT ? OFFSET ?`, args...)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc nhật ký kiểm toán: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]auditRow, 0, 64)
	for rows.Next() {
		var r auditRow
		if errScan := rows.Scan(&r.ID, &r.UserID, &r.KeyID, &r.Actor, &r.Action,
			&r.Detail, &r.IP, &r.CreatedAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng kiểm toán: %w", errScan)
		}
		out = append(out, r)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt nhật ký kiểm toán: %w", errRows)
	}
	// Tổng theo cùng bộ lọc để phân trang, còn danh sách thao tác thì của cả sổ: nó dựng
	// ô chọn, và một ô chọn co theo chính lựa chọn của nó thì không đổi sang mục khác được.
	var total int64
	if err := a.DB.SQL().QueryRow(`SELECT COUNT(*) FROM audit_log`+where, args[:len(args)-2]...).Scan(&total); err != nil {
		return nil, fmt.Errorf("đếm nhật ký kiểm toán: %w", err)
	}
	actions, errActions := auditActions(a)
	if errActions != nil {
		return nil, errActions
	}
	return map[string]any{"audit": out, "total": total, "actions": actions}, nil
}

// auditActions liệt kê mọi thao tác đang có trong sổ.
func auditActions(a *App) ([]string, error) {
	rows, errQuery := a.DB.SQL().Query(`SELECT DISTINCT action FROM audit_log ORDER BY action`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc danh sách thao tác: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]string, 0, 32)
	for rows.Next() {
		var action string
		if err := rows.Scan(&action); err != nil {
			return nil, fmt.Errorf("đọc hàng danh sách thao tác: %w", err)
		}
		out = append(out, action)
	}
	return out, rows.Err()
}

// --------------------------------------------------------- cấu hình ghi log

// settingLogModeGlobal là khoá cài đặt của chế độ ghi log chung. Tên khoá trùng
// đúng khoá gói core đọc (settingsAdapter.LogMode); đặt một tên khác ở đây là
// để màn hình ghi vào một chỗ mà đường request không bao giờ đọc tới.
const settingLogModeGlobal = "log_mode_global"

// Ba chế độ ghi log. Lược đồ cố ý không có CHECK cho cột chữ, nên phép canh nằm
// ở Go, ngay tại tuyến đặt giá trị.
const (
	logModeNormal    = "normal"
	logModeFull      = "full"
	logModeErrorOnly = "error_only"
)

func validLogMode(mode string) bool {
	switch mode {
	case logModeNormal, logModeFull, logModeErrorOnly:
		return true
	}
	return false
}

// keyLogMode là một key có đặt riêng chế độ ghi log.
type keyLogMode struct {
	KeyID   string `json:"key_id"`
	UserID  string `json:"user_id"`
	Name    string `json:"name"`
	LogMode string `json:"log_mode"`
}

// readLogConfig đọc trọn cấu hình ghi log: mức chung và các key đặt riêng.
//
// Chỉ trả về key CÓ đặt riêng: cột rỗng nghĩa là theo mức chung, và liệt kê mọi
// key chỉ để in lại mức chung hàng nghìn lần là mời người đọc hiểu nhầm rằng
// từng key đã được đặt.
func readLogConfig(a *App) (any, error) {
	values, errRead := readSettings(a)
	if errRead != nil {
		return nil, errRead
	}
	global := values[settingLogModeGlobal]
	if global == "" {
		global = logModeNormal
	}
	rows, errQuery := a.DB.SQL().Query(`
		SELECT id, user_id, name, log_mode
		  FROM keys
		 WHERE log_mode <> ''
		 ORDER BY id`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc chế độ ghi log của key: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]keyLogMode, 0, 16)
	for rows.Next() {
		var r keyLogMode
		if errScan := rows.Scan(&r.KeyID, &r.UserID, &r.Name, &r.LogMode); errScan != nil {
			return nil, fmt.Errorf("đọc hàng chế độ ghi log: %w", errScan)
		}
		out = append(out, r)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt chế độ ghi log: %w", errRows)
	}
	return map[string]any{
		"global": global,
		"keys":   out,
		"modes":  []string{logModeNormal, logModeFull, logModeErrorOnly},
	}, nil
}

func logsConfigGet(a *App, c *Ctx) (any, error) {
	return readLogConfig(a)
}

func logsConfigSet(a *App, c *Ctx) (any, error) {
	var in struct {
		Global  *string `json:"global"`
		KeyID   string  `json:"key_id"`
		LogMode *string `json:"log_mode"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.Global == nil && in.KeyID == "" {
		return nil, fmt.Errorf("%w: cần global hoặc key_id", errBadRequest)
	}
	if in.Global != nil && !validLogMode(*in.Global) {
		return nil, fmt.Errorf("%w: chế độ ghi log %q không có", errBadRequest, *in.Global)
	}
	if in.KeyID != "" {
		if in.LogMode == nil {
			return nil, fmt.Errorf("%w: thiếu log_mode cho key %s", errBadRequest, in.KeyID)
		}
		// Chuỗi rỗng là "theo mức chung", và nó phải đặt lại được: thiếu đường
		// này thì một key đã đặt riêng sẽ mắc kẹt ở chế độ đó vĩnh viễn.
		if *in.LogMode != "" && !validLogMode(*in.LogMode) {
			return nil, fmt.Errorf("%w: chế độ ghi log %q không có", errBadRequest, *in.LogMode)
		}
	}
	var đổi sổĐổi

	// Một giao dịch cho cả hai việc: đặt được mức chung rồi hỏng ở mức key sẽ
	// để lại một cấu hình chưa ai đặt.
	errTx := a.DB.Tx(func(tx *sql.Tx) error {
		if in.Global != nil {
			cũ := logModeNormal
			if err := đọcCũ(tx, `SELECT value FROM settings WHERE key = ?`, []any{settingLogModeGlobal}, &cũ); err != nil {
				return err
			}
			đổi.ô("chế độ log toàn cục", chữSổ(cũ), chữSổ(*in.Global))
			if _, errExec := tx.Exec(`
				INSERT INTO settings (key, value) VALUES (?, ?)
				ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
				settingLogModeGlobal, *in.Global); errExec != nil {
				return fmt.Errorf("ghi chế độ ghi log chung: %w", errExec)
			}
		}
		if in.KeyID != "" {
			var cũ string
			if err := đọcCũ(tx, `SELECT log_mode FROM keys WHERE id = ?`, []any{in.KeyID}, &cũ); err != nil {
				return err
			}
			đổi.ô("chế độ log của key", logSổ(cũ), logSổ(*in.LogMode))
			result, errExec := tx.Exec(
				`UPDATE keys SET log_mode = ?, updated_at = ? WHERE id = ?`,
				*in.LogMode, store.Now(), in.KeyID)
			if errExec != nil {
				return fmt.Errorf("ghi chế độ ghi log của key %s: %w", in.KeyID, errExec)
			}
			affected, errCount := result.RowsAffected()
			if errCount != nil {
				return fmt.Errorf("đếm hàng đã sửa: %w", errCount)
			}
			if affected == 0 {
				return store.ErrNotFound
			}
		}
		return nil
	})
	if errTx != nil {
		return nil, errTx
	}
	c.auditDetail = đổi.String()
	return readLogConfig(a)
}

// logsScrub xoá nội dung đã lưu của MỘT request và không đụng vào gì khác.
//
// Hàng requests ở lại và dòng chốt tiền ở lại: xoá chúng là làm một request biến
// mất khỏi mọi con số đã cộng, và số tiền đã thu thì không được mất đi vì một
// thao tác dọn nội dung.
func logsScrub(a *App, c *Ctx) (any, error) {
	requestID, errID := c.Require("request_id")
	if errID != nil {
		return nil, errID
	}
	var exists int
	errRow := a.DB.SQL().QueryRow(
		`SELECT 1 FROM requests WHERE request_id = ?`, requestID).Scan(&exists)
	if errors.Is(errRow, sql.ErrNoRows) {
		return nil, store.ErrNotFound
	}
	if errRow != nil {
		return nil, fmt.Errorf("tìm request %s: %w", requestID, errRow)
	}
	result, errExec := a.DB.SQL().Exec(`
		UPDATE request_bodies
		   SET request_excerpt = '', response_excerpt = ''
		 WHERE request_id = ?`, requestID)
	if errExec != nil {
		return nil, fmt.Errorf("xoá nội dung đã lưu của %s: %w", requestID, errExec)
	}
	affected, errCount := result.RowsAffected()
	if errCount != nil {
		return nil, fmt.Errorf("đếm hàng đã xoá nội dung: %w", errCount)
	}
	// cleared = false nghĩa là request này vốn không lưu nội dung nào. Nói thật
	// con số đó chứ không báo "đã xoá" cho một việc chưa hề xảy ra.
	return map[string]any{"request_id": requestID, "cleared": affected > 0}, nil
}

// ------------------------------------------------------------- giới thiệu

// referralConfigRow là cấu hình hoa hồng trên màn hình.
//
// Tên trường JSON theo giao diện, còn KHOÁ LƯU vẫn là các hằng settingReferral*
// đã có: đường nạp tiền đọc cấu hình qua referralConfig(), nên ghi sang một khoá
// khác ở đây là để màn hình và đường tính hoa hồng đọc hai cấu hình khác nhau.
type referralConfigRow struct {
	Mode            string `json:"referral_mode"`
	Tiers           []int  `json:"referral_tiers"`
	FixedCredit     int64  `json:"referral_fixed_credit"`
	QualifyRecharge int64  `json:"referral_qualify_recharge"`
}

func rowOfReferral(cfg account.ReferralConfig) referralConfigRow {
	tiers := cfg.Tiers
	if tiers == nil {
		tiers = []int{}
	}
	return referralConfigRow{
		Mode: cfg.Mode, Tiers: tiers,
		FixedCredit: cfg.FixedCredit, QualifyRecharge: cfg.QualifyRecharge,
	}
}

func referralConfigGet(a *App, c *Ctx) (any, error) {
	cfg, errCfg := referralConfig(a)
	if errCfg != nil {
		return nil, errCfg
	}
	return map[string]any{"config": rowOfReferral(cfg)}, nil
}

func referralConfigSet(a *App, c *Ctx) (any, error) {
	var in referralConfigRow
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if errCheck := checkReferral(in); errCheck != nil {
		return nil, errCheck
	}
	cũ, errOld := referralConfig(a)
	if errOld != nil {
		return nil, errOld
	}
	if errTx := a.DB.Tx(func(tx *sql.Tx) error { return writeReferral(tx, in) }); errTx != nil {
		return nil, errTx
	}
	// Đọc lại qua chính đường mà đường nạp tiền đọc: màn hình phải thấy đúng
	// cấu hình sẽ được dùng, không phải thấy lại cái mình vừa gửi lên.
	cfg, errCfg := referralConfig(a)
	if errCfg != nil {
		return nil, errCfg
	}
	chếĐộ := func(mode string) string {
		if mode == "" {
			return "tắt"
		}
		return chữSổ(mode)
	}
	tầng := func(tiers []int) string {
		out := make([]string, 0, len(tiers))
		for _, percent := range tiers {
			out = append(out, strconv.Itoa(percent)+"%")
		}
		return strings.Join(out, ", ")
	}
	var đổi sổĐổi
	đổi.ô("chế độ thưởng", chếĐộ(cũ.Mode), chếĐộ(cfg.Mode))
	đổi.ô("tầng", tầng(cũ.Tiers), tầng(cfg.Tiers))
	đổi.ô("thưởng cố định", tiềnSổ(float64(cũ.FixedCredit)), tiềnSổ(float64(cfg.FixedCredit)))
	đổi.ô("ngưỡng nạp", tiềnSổ(float64(cũ.QualifyRecharge)), tiềnSổ(float64(cfg.QualifyRecharge)))
	c.auditDetail = đổi.String()
	return map[string]any{"config": rowOfReferral(cfg)}, nil
}

// checkReferral là phép kiểm DUY NHẤT của cấu hình hoa hồng. Tuyến màn hình và
// phép di trú lúc khởi động cùng đi qua nó: payPercent trả đúng con số nó được
// đưa, nên một tầng 150% lọt vào bảng settings là trả 150% khoản nạp thật.
func checkReferral(in referralConfigRow) error {
	// Chuỗi rỗng là TẮT hoa hồng, và đó là một lựa chọn hợp lệ; mọi giá trị
	// khác hai chế độ đã khai thì bị chặn ngay, chứ không lặng lẽ thành "tắt"
	// sau khi đã ghi xuống.
	if in.Mode != "" && in.Mode != account.ReferralPercent && in.Mode != account.ReferralFixed {
		return fmt.Errorf("%w: chế độ giới thiệu %q không có", errBadRequest, in.Mode)
	}
	for tier, percent := range in.Tiers {
		if percent < 0 || percent > 100 {
			return fmt.Errorf("%w: phần trăm tầng %d phải từ 0 tới 100, đang là %d",
				errBadRequest, tier+1, percent)
		}
	}
	if in.FixedCredit < 0 || in.QualifyRecharge < 0 {
		return fmt.Errorf("%w: số tiền cấu hình không được âm", errBadRequest)
	}
	return nil
}

// writeReferral ghi cả bốn khoá trong giao dịch của người gọi.
func writeReferral(tx *sql.Tx, in referralConfigRow) error {
	// nil đóng gói thành "null", và một ô cấu hình mang chữ null thì lần đọc
	// sau không ra danh sách nào. Ghi "[]" để mọi lần đọc đều ra một danh sách.
	tiers := in.Tiers
	if tiers == nil {
		tiers = []int{}
	}
	rawTiers, errTiers := json.Marshal(tiers)
	if errTiers != nil {
		return fmt.Errorf("đóng gói danh sách tầng: %w", errTiers)
	}
	for key, value := range map[string]string{
		settingReferralMode:    in.Mode,
		settingReferralTiers:   string(rawTiers),
		settingReferralFixed:   strconv.FormatInt(in.FixedCredit, 10),
		settingReferralQualify: strconv.FormatInt(in.QualifyRecharge, 10),
	} {
		if _, errExec := tx.Exec(`
			INSERT INTO settings (key, value) VALUES (?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
			key, value); errExec != nil {
			return fmt.Errorf("ghi cấu hình giới thiệu %q: %w", key, errExec)
		}
	}
	return nil
}

// referralLegacyKeys là tên bốn khoá cấu hình hoa hồng của bản v0.2.0; tên mới
// là bốn hằng settingReferral* mà writeReferral ghi. Đợt viết lại v1 (2026-09-13) đổi tên chúng sang dấu chấm mà không có
// bước di trú, còn mkpctl import chép nguyên tên khoá cũ. Đo trên bản thật ngày
// 2026-10-06: chế độ percent, tầng [10,3,1] nằm ở tên cũ, tên mới không tồn tại,
// nên màn hình và cả hai đường nạp tiền đều đọc ra "tắt hoa hồng".
var referralLegacyKeys = [...]string{
	"referral_mode", "referral_tiers", "referral_fixed_credit", "referral_qualify_recharge",
}

// MigrateReferralLegacy chuyển cấu hình hoa hồng của bản trước sang các khoá mã
// này đọc, đúng khuôn của pricing.MigrateFXLegacy: chạy mỗi lần khởi động, tự
// im khi không có gì để làm, và không bao giờ đè lên cấu hình đã đặt.
//
// Bốn khoá đi chung một giao dịch: chuyển chế độ mà thiếu danh sách tầng là
// dựng ra một cấu hình chưa từng ai đặt. Đã có khoá mới nào thì người vận hành
// đã lưu trên màn hình, nên khoá cũ chỉ còn là rác và bị dọn. Giá trị cũ phải
// qua checkReferral; hỏng thì không chuyển và GIỮ khoá cũ để còn đọc lại được.
//
// Trả câu mô tả việc đã làm cho nơi gọi ghi log, rỗng khi không có gì.
func MigrateReferralLegacy(db *store.DB) (string, error) {
	if db == nil {
		return "", nil
	}
	var note string
	errTx := db.Tx(func(tx *sql.Tx) error {
		old := map[string]string{}
		for _, key := range referralLegacyKeys {
			var value string
			switch errRow := tx.QueryRow(`SELECT value FROM settings WHERE key = ?`,
				key).Scan(&value); {
			case errRow == nil:
				old[key] = value
			case !errors.Is(errRow, sql.ErrNoRows):
				return fmt.Errorf("đọc khoá cũ %q: %w", key, errRow)
			}
		}
		if len(old) == 0 {
			return nil
		}
		var set int
		if errRow := tx.QueryRow(`SELECT COUNT(*) FROM settings WHERE key IN (?, ?, ?, ?)`,
			settingReferralMode, settingReferralTiers, settingReferralFixed,
			settingReferralQualify).Scan(&set); errRow != nil {
			return fmt.Errorf("đọc cấu hình hoa hồng hiện có: %w", errRow)
		}
		note = "dọn khoá hoa hồng của bản trước: cấu hình đã đặt trên màn hình được giữ"
		if set == 0 {
			in, errParse := referralFromLegacy(old)
			if errParse == nil {
				errParse = checkReferral(in)
			}
			if errParse != nil {
				note = "không di trú cấu hình hoa hồng của bản trước, giữ nguyên khoá cũ: " + errParse.Error()
				return nil
			}
			if errWrite := writeReferral(tx, in); errWrite != nil {
				return errWrite
			}
			note = fmt.Sprintf("di trú cấu hình hoa hồng của bản trước: chế độ %q, tầng %v, "+
				"thưởng cố định %d, ngưỡng nạp %d", in.Mode, in.Tiers, in.FixedCredit, in.QualifyRecharge)
		}
		for _, key := range referralLegacyKeys {
			if _, errExec := tx.Exec(`DELETE FROM settings WHERE key = ?`, key); errExec != nil {
				return fmt.Errorf("dọn khoá cũ %q: %w", key, errExec)
			}
		}
		return nil
	})
	if errTx != nil {
		return "", fmt.Errorf("di trú cấu hình hoa hồng: %w", errTx)
	}
	return note, nil
}

// referralFromLegacy đọc bốn giá trị chuỗi của bản trước. Khoá vắng là số 0 và
// danh sách rỗng, đúng như màn hình lưu một cấu hình chưa điền.
func referralFromLegacy(old map[string]string) (referralConfigRow, error) {
	in := referralConfigRow{Mode: strings.TrimSpace(old["referral_mode"])}
	if raw := strings.TrimSpace(old["referral_tiers"]); raw != "" {
		if errJSON := json.Unmarshal([]byte(raw), &in.Tiers); errJSON != nil {
			return in, fmt.Errorf("danh sách tầng %q không đọc được: %w", raw, errJSON)
		}
	}
	for _, f := range []struct {
		key string
		dst *int64
	}{{"referral_fixed_credit", &in.FixedCredit}, {"referral_qualify_recharge", &in.QualifyRecharge}} {
		if raw := strings.TrimSpace(old[f.key]); raw != "" {
			n, errParse := strconv.ParseInt(raw, 10, 64)
			if errParse != nil {
				return in, fmt.Errorf("%s %q không phải số: %w", f.key, raw, errParse)
			}
			*f.dst = n
		}
	}
	return in, nil
}

// referralRow là một dòng tổng hợp hoa hồng. Gói account trả cấu trúc không có
// thẻ JSON, nên tên trường đặt ở đây, cùng lối snake_case với mọi tuyến khác.
type referralRow struct {
	UserID      string `json:"user_id"`
	Username    string `json:"username"`
	Invites     int64  `json:"invites"`
	Payouts     int64  `json:"payouts"`
	TotalReward int64  `json:"total_reward"`
	LastAt      int64  `json:"last_at"`
}

func referralReport(a *App, c *Ctx) (any, error) {
	list, errReport := account.Report(a.DB)
	if errReport != nil {
		return nil, errReport
	}
	out := make([]referralRow, 0, len(list))
	for _, r := range list {
		out = append(out, referralRow{
			UserID: r.UserID, Username: r.Username, Invites: r.Invites,
			Payouts: r.Payouts, TotalReward: r.TotalReward, LastAt: r.LastAt,
		})
	}
	return map[string]any{"report": out}, nil
}
