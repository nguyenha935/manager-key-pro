package plans

import (
	"database/sql"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// KeyPackage là MỘT dòng hạn mức đang gắn vào một key. Đây là nguồn sự thật của
// cổng chặn: mọi câu hỏi "request này có đi được không" cuối cùng đều đọc ở đây.
//
// TotalAmount là con trỏ vì nil (không giới hạn) và 0 (chặn hẳn) là hai chuyện
// khác nhau, và cả hai đều phải đi qua được vòng đọc-ghi mà không lẫn.
type KeyPackage struct {
	ID            string
	KeyID         string
	UserID        string
	PackageID     string // gói trong danh mục sinh ra nó; rỗng khi gắn tay
	GroupID       string
	GroupPriority int
	QuotaMode     string
	Dimension     string
	TotalAmount   *int64
	// UsedRaw là con số thô trong bảng. Nó CÓ THỂ thuộc về một cửa sổ đã đóng,
	// nên đừng bao giờ đem nó đi canh: dùng EffectiveUsed(now).
	//
	// Tên xấu là có chủ ý. Đọc thẳng con số thô đúng là chỗ lỗi cũ nằm, nên nó
	// phải gợn tay người viết.
	UsedRaw int64
	// UsedCycle là mốc mở cửa sổ mà UsedRaw thuộc về.
	UsedCycle   int64
	WindowHours int64
	// CycleStart là MỐC NEO, không phải cửa sổ đang chạy. Cửa sổ đang chạy tính
	// bằng CurrentCycleStart; xem cycle.go.
	CycleStart int64
	CycleEnd   int64
	ValidUntil int64 // -1 là không có hạn chót
	Status     string

	// PkgModels và PkgRPM là GATE CỦA GÓI, sống trên grant chứ không trên hàng
	// keys.
	//
	// Vì sao phải ở đây: một key giữ nhiều gói. Ghi gate vào hàng keys thì gói
	// thứ hai gắn vào cùng key sẽ đè gói thứ nhất, và cả ý "mỗi gói một phạm
	// vi riêng" sụp. Rỗng và 0 nghĩa là gói KHÔNG có ý kiến, và lớp key xử
	// như trước.
	PkgModels []string
	PkgRPM    int

	// PurgeOnExhaust: admin đã xoá gói sinh ra dòng này, và dòng tự mất khi
	// cạn. Đặt trên grant chứ không suy từ gói, vì một gói đang chờ xoá vẫn có
	// thể có dòng KHÔNG mang cờ này: dòng đã xám lúc admin bấm xoá thì mất
	// ngay, không cần chờ cạn.
	PurgeOnExhaust bool
	CreatedAt      int64
	UpdatedAt      int64
	CreatedBy      string
}

// IsUnlimited báo dòng này không có trần.
func (p KeyPackage) IsUnlimited() bool { return p.TotalAmount == nil }

// IsBlocked báo dòng này tồn tại chỉ để chặn: trần bằng 0.
func (p KeyPackage) IsBlocked() bool { return p.TotalAmount != nil && *p.TotalAmount == 0 }

// RemainingAt là phần còn lại trong cửa sổ đang chạy tại now. Dòng không giới
// hạn trả -1 để người gọi phân biệt được "không trần" với "không còn gì".
//
// Nhận now chứ không tự lấy đồng hồ: một dòng hồi theo thời gian có phần còn
// lại khác nhau ở hai thời điểm, và người gọi nào cũng đã cầm sẵn mốc của nó.
func (p KeyPackage) RemainingAt(now int64) int64 {
	if p.IsUnlimited() {
		return -1
	}
	remaining := *p.TotalAmount - p.EffectiveUsed(now)
	if remaining < 0 {
		return 0
	}
	return remaining
}

// HasRoomAt báo dòng còn chỗ tại now. Nó cố ý KHÔNG xét hạn chót; việc đó thuộc
// về Eligible và BlockingLine.
//
// Phần đã dùng đọc qua EffectiveUsed, nên một dòng vừa bước sang cửa sổ mới
// luôn còn chỗ dù con số thô trong bảng chưa ai dọn.
func (p KeyPackage) HasRoomAt(now int64) bool {
	if p.IsUnlimited() {
		return true
	}
	return p.EffectiveUsed(now) < *p.TotalAmount
}

// ReopensAt là lúc dòng này dùng lại được: chu kỳ kế với gói rolling, hạn chót
// với gói lifetime, 0 khi không biết.
func (p KeyPackage) ReopensAt() int64 {
	if p.QuotaMode == ModeRolling {
		return p.CycleEnd
	}
	if p.ValidUntil > 0 {
		return p.ValidUntil
	}
	return 0
}

// Line là một dòng hạn mức lúc gắn gói vào key: bao nhiêu, đơn vị gì, chu kỳ
// bao lâu.
type Line struct {
	Dimension   string
	TotalAmount *int64 // nil là không giới hạn
	WindowHours int64  // 0 là không có chu kỳ
}

// AttachInput mô tả MỘT gói đang được gắn vào một key.
//
// Hình dạng này chép đúng thứ người bán cấu hình: chọn đúng MỘT kiểu tổng
// (QuotaMode), rồi khai mọi dòng hạn mức của gói đó cùng lúc. Các dòng bị canh
// theo phép VÀ, nên dòng nào cạn trước thì dòng đó chặn request; dòng để trống
// trần thì không bao giờ chặn.
//
// GroupPriority đặt gói vào chuỗi dự phòng của key (nhỏ trước). Cạn gói này thì
// key rơi xuống gói kế chứ không hỏng, nên thứ tự thuộc về gói chứ không thuộc
// về từng dòng.
type AttachInput struct {
	KeyID         string
	UserID        string
	PackageID     string
	QuotaMode     string
	GroupPriority int
	ValidUntil    int64 // chỉ có nghĩa với lifetime; <= 0 là không hạn chót
	Lines         []Line
	CreatedBy     string

	// GATE CỦA GÓI, chép vào grant lúc gắn. Rỗng hoặc 0 nghĩa gói không có ý
	// kiến, và lớp key xử một mình.
	//
	// Nằm trên grant chứ không trên hàng keys vì một key mang nhiều gói: đặt
	// trên keys là gói sau ghi đè gói trước, và cả ý mỗi gói một phạm vi riêng
	// sụp theo.
	PkgModels []string
	PkgRPM    int
}

const keyPackageColumns = `id, key_id, user_id, COALESCE(package_id,''), group_id,
	group_priority, quota_mode, dimension, total_amount, used_amount, used_cycle,
	window_hours, cycle_start, cycle_end, valid_until, status, created_at, updated_at,
	created_by, pkg_models, pkg_rpm, purge_on_exhaust`

func scanKeyPackage(row interface{ Scan(...any) error }) (KeyPackage, error) {
	var p KeyPackage
	var total sql.NullInt64
	var models string
	if errScan := row.Scan(&p.ID, &p.KeyID, &p.UserID, &p.PackageID, &p.GroupID,
		&p.GroupPriority, &p.QuotaMode, &p.Dimension, &total, &p.UsedRaw, &p.UsedCycle,
		&p.WindowHours, &p.CycleStart, &p.CycleEnd, &p.ValidUntil, &p.Status,
		&p.CreatedAt, &p.UpdatedAt, &p.CreatedBy, &models, &p.PkgRPM,
		&p.PurgeOnExhaust); errScan != nil {
		return KeyPackage{}, errScan
	}
	if total.Valid {
		amount := total.Int64
		p.TotalAmount = &amount
	}
	p.PkgModels = decodeModels(models)
	return p, nil
}

// keyOwnedClause loại các hàng key_packages trỏ tới một key không còn tồn tại.
//
// Vì sao cần dù khoá ngoại đã khai ON DELETE CASCADE: cascade chỉ chạy khi hàng
// keys bị xoá QUA một kết nối đang bật foreign_keys. Trên dữ liệu thật của bản
// cũ đã đo được một hàng key_packages status='active' trỏ tới một key đã biến
// mất, và audit_log không có bản ghi xoá key nào cho nó — tức key đó mất ngoài
// đường của plugin. Hàng mồ côi đó là một hạn mức CÒN SỐNG của một key không
// tồn tại, và Eligible là đường cổng chặn đọc để quyết định request có đi được.
//
// Dùng EXISTS chứ không JOIN: giữ nguyên hình dạng cột nên scanKeyPackage không
// phải đổi, và SQLite dùng thẳng khoá chính của keys.
const keyOwnedClause = `EXISTS (SELECT 1 FROM keys k WHERE k.id = key_packages.key_id)`

// validateAttach canh một lần gắn gói trước khi có hàng nào được ghi.
func validateAttach(in AttachInput) error {
	if in.KeyID == "" || in.UserID == "" {
		return fmt.Errorf("gắn gói: thiếu key_id hoặc user_id")
	}
	if !ValidMode(in.QuotaMode) {
		return fmt.Errorf("gắn gói: kiểu tổng lạ %q", in.QuotaMode)
	}
	if len(in.Lines) == 0 {
		return fmt.Errorf("gắn gói: phải có ít nhất một dòng hạn mức")
	}
	windows := make([]Window, 0, len(in.Lines))
	for _, line := range in.Lines {
		windows = append(windows, Window{
			WindowHours: line.WindowHours,
			Dimension:   line.Dimension,
			TotalAmount: line.TotalAmount,
		})
	}
	if errValid := ValidateWindows(windows); errValid != nil {
		return errValid
	}
	if in.QuotaMode == ModeRolling {
		for _, line := range in.Lines {
			// Một dòng rolling không có chu kỳ thì không bao giờ làm mới được.
			// Chặn ở đây, vì để nó lọt xuống dữ liệu thì chủ key chỉ thấy "hết
			// hạn mức" và ngồi chờ một lần làm mới không bao giờ tới.
			if line.WindowHours <= 0 {
				return fmt.Errorf("gắn gói: dòng %s theo chu kỳ phải khai số giờ lớn hơn 0", line.Dimension)
			}
		}
	}
	return nil
}

// Attach gắn trọn một gói vào key: mỗi dòng hạn mức là một hàng key_packages,
// tất cả chung group_id và chung group_priority.
//
// Một giao dịch duy nhất. Gắn nửa vời là tệ hơn không gắn: các dòng bị canh
// theo phép VÀ, nên một nhóm thiếu dòng sẽ canh key theo một dòng không ai
// khai, còn một nhóm thừa dòng sẽ chặn key vì một hạn mức chưa hề được bán.
func Attach(db *store.DB, in AttachInput) (Group, error) {
	var group Group
	errTx := db.Tx(func(tx *sql.Tx) error {
		out, err := AttachTx(tx, in)
		group = out
		return err
	})
	if errTx != nil {
		return Group{}, errTx
	}
	return group, nil
}

// AttachTx là Attach chạy trong giao dịch của người gọi.
//
// Cần thiết vì đường MUA phải gộp ba việc vào MỘT giao dịch: trừ ví, nối đơn
// hàng với key, và gắn gói. Bản trước để chúng ở ba giao dịch rời rồi đền bù
// bằng một lần hoàn tiền, và một nhánh lỗi ở giữa đã bỏ quên phần hoàn ấy.
func AttachTx(tx *sql.Tx, in AttachInput) (Group, error) {
	if errValid := validateAttach(in); errValid != nil {
		return Group{}, errValid
	}
	priority := in.GroupPriority
	if priority <= 0 {
		priority = DefaultPriority
	}
	validUntil := in.ValidUntil
	if validUntil <= 0 || in.QuotaMode == ModeRolling {
		// Gói rolling sống bằng chu kỳ, không bằng hạn chót.
		validUntil = NoDeadline
	}

	groupID := newID("grp")
	now := store.Now()
	// Mã hoá MỘT LẦN ngoài vòng lặp: mọi dòng của một grant mang cùng một gate,
	// và mã hoá lại trong vòng lặp là một chỗ để hai dòng lệch nhau.
	gateModels, errGate := encodeModels(in.PkgModels)
	if errGate != nil {
		return Group{}, fmt.Errorf("mã hoá danh sách model của gói: %w", errGate)
	}
	err := func() error {
		for _, line := range in.Lines {
			var cycleStart, cycleEnd int64
			if in.QuotaMode == ModeRolling {
				// Mở chu kỳ đầu ngay, để gói dùng được mà không cần một lần làm
				// mới riêng.
				cycleStart = now
				cycleEnd = now + line.WindowHours*3600*1000
			}
			var total any
			if line.TotalAmount != nil {
				total = *line.TotalAmount
			}
			var packageID any
			if in.PackageID != "" {
				packageID = in.PackageID
			}
			if _, errExec := tx.Exec(`
				INSERT INTO key_packages (id, key_id, user_id, package_id, group_id,
					group_priority, quota_mode, dimension, total_amount, used_amount,
					window_hours, cycle_start, cycle_end, valid_until, status,
					created_at, updated_at, created_by, pkg_models, pkg_rpm)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, 'active', ?, ?, ?, ?, ?)`,
				newID("kpkg"), in.KeyID, in.UserID, packageID, groupID, priority,
				in.QuotaMode, line.Dimension, total, line.WindowHours,
				cycleStart, cycleEnd, validUntil, now, now, in.CreatedBy,
				gateModels, in.PkgRPM); errExec != nil {
				return fmt.Errorf("gắn dòng hạn mức %s: %w", line.Dimension, errExec)
			}
		}
		return nil
	}()
	if err != nil {
		return Group{}, err
	}
	return loadGroupOn(tx, in.KeyID, groupID)
}

// ByID đọc một dòng hạn mức.
func ByID(db *store.DB, id string) (KeyPackage, error) {
	p, errScan := scanKeyPackage(db.SQL().QueryRow(
		`SELECT `+keyPackageColumns+` FROM key_packages WHERE id = ?`, id))
	if errScan != nil {
		if errScan == sql.ErrNoRows {
			return KeyPackage{}, store.ErrNotFound
		}
		return KeyPackage{}, fmt.Errorf("đọc dòng hạn mức %s: %w", id, errScan)
	}
	return p, nil
}

// List trả mọi dòng hạn mức của một key theo thứ tự dự phòng, kể cả dòng đã gỡ
// để màn hình còn hiện được lịch sử.
//
// Hàng trỏ tới một key không còn tồn tại thì không trả về — xem keyOwnedClause.
func List(db *store.DB, keyID string) ([]KeyPackage, error) {
	return listOn(db.SQL(), keyID)
}

// ListTx là List đọc trên giao dịch của người gọi, nên nó thấy cả phần chưa
// kết. Xem queryer để biết vì sao cần bản này.
func ListTx(tx *sql.Tx, keyID string) ([]KeyPackage, error) {
	return listOn(tx, keyID)
}

func listOn(q queryer, keyID string) ([]KeyPackage, error) {
	return queryKeyPackages(q, `
		SELECT `+keyPackageColumns+` FROM key_packages
		WHERE key_id = ? AND `+keyOwnedClause+`
		ORDER BY group_priority ASC, created_at ASC, dimension ASC`, keyID)
}

// Eligible trả các dòng còn dùng được ngay lúc now, theo đúng thứ tự sẽ bị trừ.
//
// Người gọi phải chạy RenewDue trước để chu kỳ rolling là chu kỳ hiện hành: câu
// này chỉ đọc, nó không đẩy chu kỳ.
//
// Lưu ý đây là mức DÒNG, không phải mức nhóm. Cổng chặn quyết định theo nhóm
// (phép VÀ), nên nó đọc Chain/EligibleChain; hàm này dành cho các màn hình và
// phép kiểm cần nhìn từng dòng.
func Eligible(db *store.DB, keyID string, now int64) ([]KeyPackage, error) {
	return eligibleOn(db.SQL(), keyID, now)
}

// EligibleTx là Eligible đọc trên giao dịch của người gọi.
func EligibleTx(tx *sql.Tx, keyID string, now int64) ([]KeyPackage, error) {
	return eligibleOn(tx, keyID, now)
}

func eligibleOn(q queryer, keyID string, now int64) ([]KeyPackage, error) {
	// Không còn vế loại dòng rolling theo cycle_end: cửa sổ đang chạy được tính
	// nên nó không thể hết hạn, và phần đã dùng của cửa sổ cũ đã bị
	// sqlUsedEffective đưa về 0 ngay ở vế trần.
	rows, errQuery := queryKeyPackages(q, `
		SELECT `+keyPackageColumns+` FROM key_packages
		WHERE key_id = ? AND `+keyOwnedClause+`
		  AND status = 'active'
		  AND (total_amount IS NULL OR `+sqlUsedEffective+` < total_amount)
		  AND (quota_mode <> 'lifetime' OR valid_until <= 0 OR valid_until > ?)
		ORDER BY group_priority ASC, created_at ASC, dimension ASC`,
		concat(keyID, usedEffectiveArgs(now), now)...)
	if errQuery != nil {
		return nil, errQuery
	}
	out := make([]KeyPackage, 0, len(rows))
	for _, p := range rows {
		// total_amount = 0 tồn tại để chặn, và SQL không nói được điều đó cùng
		// lúc với trường hợp không giới hạn, nên lọc nốt ở đây.
		if p.IsBlocked() {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

func queryKeyPackages(q queryer, query string, args ...any) ([]KeyPackage, error) {
	rows, errQuery := q.Query(query, args...)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc dòng hạn mức: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]KeyPackage, 0, 4)
	for rows.Next() {
		p, errScan := scanKeyPackage(rows)
		if errScan != nil {
			return nil, fmt.Errorf("đọc hàng hạn mức: %w", errScan)
		}
		out = append(out, p)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt hàng hạn mức: %w", errRows)
	}
	return out, nil
}

// Remove gỡ trọn một gói khỏi key.
//
// Đóng dấu 'removed' chứ không xoá hàng: quota_ledger trỏ tới key_package_id mà
// không phải khoá ngoại, và lịch sử phải đọc được tên gói đã tiêu số hạn mức
// đó. Cả nhóm trong một giao dịch, vì gỡ nửa nhóm để lại một phép VÀ khập khiễng.
func Remove(db *store.DB, keyID, groupID string) error {
	if keyID == "" || groupID == "" {
		return fmt.Errorf("gỡ gói: thiếu key_id hoặc group_id")
	}
	return db.Tx(func(tx *sql.Tx) error {
		result, errExec := tx.Exec(`
			UPDATE key_packages SET status = 'removed', updated_at = ?
			WHERE key_id = ? AND group_id = ? AND status <> 'removed'`,
			store.Now(), keyID, groupID)
		if errExec != nil {
			return fmt.Errorf("gỡ gói: %w", errExec)
		}
		return requireOneRow(result, "gỡ gói")
	})
}

// SetStatus ép một trạng thái cho một dòng, dùng cho đường admin tắt hoặc bật
// lại. Trạng thái dẫn xuất do MarkStates tính; hàm này dành cho quyết định của
// người, nên nó canh danh sách giá trị ở Go rồi mới ghi.
func SetStatus(db *store.DB, keyPackageID, status string) error {
	if !ValidStatus(status) {
		return fmt.Errorf("trạng thái lạ %q", status)
	}
	result, errExec := db.SQL().Exec(
		`UPDATE key_packages SET status = ?, updated_at = ? WHERE id = ?`,
		status, store.Now(), keyPackageID)
	if errExec != nil {
		return fmt.Errorf("đặt trạng thái dòng hạn mức: %w", errExec)
	}
	return requireOneRow(result, "đặt trạng thái dòng hạn mức")
}

// SetGroupPriority xếp lại chỗ của một gói trong chuỗi dự phòng của key.
//
// Ghi MỌI thành viên trong một giao dịch: thứ tự của gói lưu trên từng hàng
// thành viên, và một nhóm có các thành viên nói hai con số khác nhau sẽ sắp xếp
// không đoán được. keyID là bắt buộc để một group_id gõ nhầm không chạm được
// vào hàng của key khác.
func SetGroupPriority(db *store.DB, keyID, groupID string, priority int) error {
	if keyID == "" || groupID == "" {
		return fmt.Errorf("đổi thứ tự gói: thiếu key_id hoặc group_id")
	}
	if priority <= 0 {
		return fmt.Errorf("thứ tự gói phải dương, đang là %d", priority)
	}
	return db.Tx(func(tx *sql.Tx) error {
		result, errExec := tx.Exec(`
			UPDATE key_packages SET group_priority = ?, updated_at = ?
			WHERE key_id = ? AND group_id = ? AND status <> 'removed'`,
			priority, store.Now(), keyID, groupID)
		if errExec != nil {
			return fmt.Errorf("đổi thứ tự gói: %w", errExec)
		}
		return requireOneRow(result, "đổi thứ tự gói")
	})
}

// Replenish dịch trần của một dòng và mở lại nó nếu nó đang cạn. Đây là đường
// cứu của gói lifetime, thứ không bao giờ tự hồi.
//
// extra mang dấu: dương là nạp thêm, ÂM là trừ bớt. Hệ không có chức năng trừ
// nào khác, nên chặn số âm ở đây tức là một lần nạp nhầm không sửa lại được.
// Phép canh thật, "không hạ trần xuống dưới phần đã dùng", nằm trong MoveQuota,
// nơi nó chạy nguyên tử cùng phép ghi.
//
// Đi qua MoveQuota vì nó đổi total_amount, và mọi thay đổi hạn mức phải để lại
// một dòng sổ.
func Replenish(db *store.DB, keyPackageID string, extra int64, actor string) error {
	if extra == 0 {
		return fmt.Errorf("số dịch trần phải khác 0")
	}
	return db.Tx(func(tx *sql.Tx) error {
		_, errMove := MoveQuota(tx, MoveInput{
			KeyPackageID: keyPackageID,
			Action:       ActionAdminReplenish,
			Delta:        extra,
			Actor:        actor,
		})
		return errMove
	})
}

// Reset đưa phần đã dùng về 0 và mở lại dòng đang cạn. Hạn chót không bị chạm:
// một dòng đã quá hạn vẫn quá hạn cho tới khi hạn chót được dời.
func Reset(db *store.DB, keyPackageID, actor string) error {
	return db.Tx(func(tx *sql.Tx) error {
		_, errMove := MoveQuota(tx, MoveInput{
			KeyPackageID: keyPackageID,
			Action:       ActionAdminReset,
			Actor:        actor,
		})
		return errMove
	})
}

// ExtendDeadline dời hạn chót của một dòng lifetime, và gỡ dấu 'expired' khi
// hạn chót mới còn ở phía trước.
//
// Hạn mức không đổi ở đây, nhưng lần dời vẫn để lại một dòng sổ delta 0: dòng
// thời gian của một gói phải đọc được liền mạch ở một chỗ, không phải ghép từ
// hai bảng.
func ExtendDeadline(db *store.DB, keyPackageID string, validUntil int64, actor string) error {
	return db.Tx(func(tx *sql.Tx) error {
		now := store.Now()
		deadline := validUntil
		if deadline <= 0 {
			deadline = NoDeadline
		}
		result, errExec := tx.Exec(`
			UPDATE key_packages
			SET valid_until = ?,
				status = CASE WHEN status = 'expired' AND (? <= 0 OR ? > ?)
						 THEN 'active' ELSE status END,
				updated_at = ?
			WHERE id = ? AND quota_mode = 'lifetime'`,
			deadline, deadline, deadline, now, now, keyPackageID)
		if errExec != nil {
			return fmt.Errorf("dời hạn chót: %w", errExec)
		}
		if errRow := requireOneRow(result, "dời hạn chót"); errRow != nil {
			return errRow
		}
		_, errMove := MoveQuota(tx, MoveInput{
			KeyPackageID: keyPackageID,
			Action:       ActionAdminExtend,
			Actor:        actor,
		})
		return errMove
	})
}
