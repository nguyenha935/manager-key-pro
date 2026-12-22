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

	// ScopeModels là PHẠM VI MODEL của dòng: dòng chỉ tính cho lượt gọi model
	// trong danh sách. Rỗng là mọi model. Xem AppliesTo.
	ScopeModels []string
	// ScopeRefs là PHẠM VI NGUỒN của dòng: dòng chỉ tính khi lượt chạy trên
	// nguồn này. Rỗng là mọi nguồn. Xem AppliesToCall.
	ScopeRefs []string
	// PkgRefs là NGUỒN ĐƯỢC DÙNG của cả grant. Rỗng là mọi nguồn.
	PkgRefs []string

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

// ReopensAt là lúc dòng đang cạn dùng lại được: lúc cửa sổ đang chạy đóng, với
// dòng đặt lại theo chu kỳ. 0 khi không có lúc nào như thế.
//
// Dòng không chu kỳ KHÔNG mở lại theo thời gian. Bản trước trả hạn chót của
// nó, tức màn hình hứa "đặt lại" đúng vào lúc gói hết hạn. Cửa sổ kế mở ở hoặc
// sau hạn dùng cũng không phải một lần mở lại: lúc đó gói đã hết hạn.
//
// Đọc cửa sổ ĐANG CHẠY chứ không đọc cycle_end đã lưu: đường danh sách key
// dựng nhãn mà không chạy RenewDue trước, nên cột ấy có thể cũ một nhịp.
func (p KeyPackage) ReopensAt(now int64) int64 {
	end := p.CurrentCycleEnd(now)
	if end <= 0 || (p.ValidUntil > 0 && end >= p.ValidUntil) {
		return 0
	}
	return end
}

// Line là một dòng hạn mức lúc gắn gói vào key: bao nhiêu, đơn vị gì, chu kỳ
// bao lâu.
type Line struct {
	Dimension   string
	TotalAmount *int64 // nil là không giới hạn
	WindowHours int64  // 0 là không có chu kỳ
	// ScopeModels: dòng chỉ tính cho các model này. Rỗng là mọi model.
	ScopeModels []string
	// ScopeRefs: dòng chỉ tính khi lượt chạy trên các nguồn này. Rỗng là mọi
	// nguồn.
	ScopeRefs []string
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
	ValidUntil    int64 // hạn dùng của gói, cho cả hai kiểu tổng; <= 0 là không hạn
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
	// PkgRefs là nguồn được dùng của grant. Rỗng là mọi nguồn.
	PkgRefs []string
}

const keyPackageColumns = `id, key_id, user_id, COALESCE(package_id,''), group_id,
	group_priority, quota_mode, dimension, total_amount, used_amount, used_cycle,
	window_hours, cycle_start, cycle_end, valid_until, status, created_at, updated_at,
	created_by, pkg_models, pkg_rpm, purge_on_exhaust, scope_models, scope_refs, pkg_refs`

func scanKeyPackage(row interface{ Scan(...any) error }) (KeyPackage, error) {
	var p KeyPackage
	var total sql.NullInt64
	var models, scope, scopeRefs, pkgRefs string
	if errScan := row.Scan(&p.ID, &p.KeyID, &p.UserID, &p.PackageID, &p.GroupID,
		&p.GroupPriority, &p.QuotaMode, &p.Dimension, &total, &p.UsedRaw, &p.UsedCycle,
		&p.WindowHours, &p.CycleStart, &p.CycleEnd, &p.ValidUntil, &p.Status,
		&p.CreatedAt, &p.UpdatedAt, &p.CreatedBy, &models, &p.PkgRPM,
		&p.PurgeOnExhaust, &scope, &scopeRefs, &pkgRefs); errScan != nil {
		return KeyPackage{}, errScan
	}
	if total.Valid {
		amount := total.Int64
		p.TotalAmount = &amount
	}
	p.PkgModels = decodeModels(models)
	p.ScopeModels = decodeModels(scope)
	p.ScopeRefs = decodeModels(scopeRefs)
	p.PkgRefs = decodeModels(pkgRefs)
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
// ValidateAttach là phép kiểm của Attach, mở ra để lớp API trả 400 kèm lý do
// thay vì để lời gắn sai rơi xuống thành lỗi nội bộ.
func ValidateAttach(in AttachInput) error { return validateAttach(in) }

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
			ScopeModels: line.ScopeModels,
			ScopeRefs:   line.ScopeRefs,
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
	// HẠN DÙNG áp cho CẢ HAI kiểu tổng. Bản trước vứt nó đi với gói rolling
	// ("gói rolling sống bằng chu kỳ"), nên gói ghi 3 ngày mà hạn mức đặt lại
	// mỗi 24 giờ bán ra là dùng mãi: đo được 1 grant như vậy trên bản thật ngày
	// 2026-10-05. Chu kỳ là nhịp ĐẶT LẠI hạn mức, hạn dùng là lúc gói hết
	// phục vụ; hai chuyện khác nhau.
	validUntil := in.ValidUntil
	if validUntil <= 0 {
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
	pkgRefs, errPkgRefs := encodeScope(in.PkgRefs)
	if errPkgRefs != nil {
		return Group{}, fmt.Errorf("mã hoá nguồn được dùng của gói: %w", errPkgRefs)
	}
	nền := nềnGrant{
		keyID: in.KeyID, userID: in.UserID, packageID: in.PackageID, groupID: groupID,
		priority: priority, mode: in.QuotaMode, validUntil: validUntil, by: in.CreatedBy,
		gateModels: gateModels, rpm: in.PkgRPM, pkgRefs: pkgRefs,
	}
	for _, line := range in.Lines {
		if err := chènDòng(tx, nền, line, now); err != nil {
			return Group{}, err
		}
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
		  AND (valid_until <= 0 OR valid_until > ?)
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
	return db.Tx(func(tx *sql.Tx) error { return ReplenishTx(tx, keyPackageID, extra, actor) })
}

// ReplenishTx là Replenish cho người gọi đã ở trong giao dịch.
func ReplenishTx(tx *sql.Tx, keyPackageID string, extra int64, actor string) error {
	if extra == 0 {
		return ErrZeroDelta
	}
	_, errMove := MoveQuota(tx, MoveInput{
		KeyPackageID: keyPackageID,
		Action:       ActionAdminReplenish,
		Delta:        extra,
		Actor:        actor,
	})
	return errMove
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

// SetPlanDeadline đặt hạn dùng cho TRỌN một gói trên key: mọi dòng chung
// group_id, dù gói là trọn đời hay đặt lại theo chu kỳ. validUntil <= 0 là bỏ
// hạn. Dòng đang 'expired' mở lại khi hạn mới còn ở phía trước; rút hạn về quá
// khứ thì lượt MarkStates kế tiếp đóng dấu hết hạn.
//
// Theo GÓI chứ không theo dòng, và đó là chỗ bản trước sai: hạn dùng là của
// gói, nhưng nút dời hạn nằm trên từng dòng và câu ghi chỉ khớp dòng trọn đời,
// nên bấm trên một dòng đặt lại theo chu kỳ trả "không tìm thấy" (Cậu báo
// 2026-10-05). Dời một dòng mà không dời các dòng cùng gói cũng để lại một
// phép VÀ có hai hạn chót.
//
// Mỗi dòng vẫn để lại một dòng sổ delta 0: dòng thời gian của một gói phải đọc
// được liền mạch ở một chỗ, không phải ghép từ hai bảng.
func SetPlanDeadline(db *store.DB, keyID, groupID string, validUntil int64, actor string) error {
	return db.Tx(func(tx *sql.Tx) error { return SetPlanDeadlineTx(tx, keyID, groupID, validUntil, actor) })
}

// SetPlanDeadlineTx là SetPlanDeadline cho người gọi đã ở trong giao dịch.
func SetPlanDeadlineTx(tx *sql.Tx, keyID, groupID string, validUntil int64, actor string) error {
	if keyID == "" || groupID == "" {
		return fmt.Errorf("đặt hạn dùng gói: thiếu key_id hoặc group_id")
	}
	deadline := validUntil
	if deadline <= 0 {
		deadline = NoDeadline
	}
	rows, errRows := tx.Query(`
		SELECT id FROM key_packages
		WHERE key_id = ? AND group_id = ? AND status <> 'removed'`, keyID, groupID)
	if errRows != nil {
		return fmt.Errorf("đọc dòng của gói: %w", errRows)
	}
	var ids []string
	for rows.Next() {
		var id string
		if errScan := rows.Scan(&id); errScan != nil {
			_ = rows.Close()
			return fmt.Errorf("đọc mã dòng của gói: %w", errScan)
		}
		ids = append(ids, id)
	}
	if errClose := rows.Close(); errClose != nil {
		return fmt.Errorf("đóng con trỏ dòng của gói: %w", errClose)
	}
	if errIter := rows.Err(); errIter != nil {
		return fmt.Errorf("duyệt dòng của gói: %w", errIter)
	}
	if len(ids) == 0 {
		return store.ErrNotFound
	}
	now := store.Now()
	if _, errExec := tx.Exec(`
		UPDATE key_packages
		SET valid_until = ?,
			status = CASE WHEN status = 'expired' AND (? <= 0 OR ? > ?)
					 THEN 'active' ELSE status END,
			updated_at = ?
		WHERE key_id = ? AND group_id = ? AND status <> 'removed'`,
		deadline, deadline, deadline, now, now, keyID, groupID); errExec != nil {
		return fmt.Errorf("đặt hạn dùng gói: %w", errExec)
	}
	for _, id := range ids {
		if _, errMove := MoveQuota(tx, MoveInput{
			KeyPackageID: id,
			Action:       ActionAdminExtend,
			Actor:        actor,
		}); errMove != nil {
			return errMove
		}
	}
	return nil
}

// nềnGrant là phần MỌI dòng của một grant dùng chung: chủ, gói, nhóm, ưu tiên,
// kiểu tổng, hạn dùng, gate của gói. Một chỗ ghi cho cả lúc gắn gói lẫn lúc
// thêm dòng vào grant đã có, để hai đường không lệch nhau ở cột nào.
type nềnGrant struct {
	keyID, userID, packageID, groupID string
	priority                          int
	mode                              string
	validUntil                        int64
	by                                string
	gateModels                        string
	rpm                               int
	pkgRefs                           string
	purge                             bool
}

func chènDòng(tx *sql.Tx, nền nềnGrant, line Line, now int64) error {
	var cycleStart, cycleEnd int64
	if nền.mode == ModeRolling {
		// Mở chu kỳ đầu ngay, để dòng dùng được mà không cần một lần làm mới
		// riêng.
		cycleStart = now
		cycleEnd = now + line.WindowHours*3600*1000
	}
	var total any
	if line.TotalAmount != nil {
		total = *line.TotalAmount
	}
	var packageID any
	if nền.packageID != "" {
		packageID = nền.packageID
	}
	scope, errScope := encodeScope(line.ScopeModels)
	if errScope != nil {
		return fmt.Errorf("mã hoá phạm vi model của dòng %s: %w", line.Dimension, errScope)
	}
	scopeRefs, errRefs := encodeScope(line.ScopeRefs)
	if errRefs != nil {
		return fmt.Errorf("mã hoá phạm vi nguồn của dòng %s: %w", line.Dimension, errRefs)
	}
	purge := 0
	if nền.purge {
		purge = 1
	}
	if _, errExec := tx.Exec(`
		INSERT INTO key_packages (id, key_id, user_id, package_id, group_id,
			group_priority, quota_mode, dimension, total_amount, used_amount,
			window_hours, cycle_start, cycle_end, valid_until, status,
			created_at, updated_at, created_by, pkg_models, pkg_rpm, scope_models,
			scope_refs, pkg_refs, purge_on_exhaust)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, 'active', ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		newID("kpkg"), nền.keyID, nền.userID, packageID, nền.groupID, nền.priority,
		nền.mode, line.Dimension, total, line.WindowHours,
		cycleStart, cycleEnd, nền.validUntil, now, now, nền.by,
		nền.gateModels, nền.rpm, scope, scopeRefs, nền.pkgRefs, purge); errExec != nil {
		return fmt.Errorf("gắn dòng hạn mức %s: %w", line.Dimension, errExec)
	}
	return nil
}

// AddLines thêm dòng hạn mức vào một grant ĐÃ CÓ trên key: giới hạn riêng của
// key này trên gói đó, ví dụ "gói 100M token, riêng opus tối đa 20M".
//
// Dòng mới mang đúng nền của grant (gói, nhóm, ưu tiên, kiểu tổng, hạn dùng,
// gate model/rpm/nguồn được dùng) nên nó chạy theo phép VÀ với các dòng sẵn có:
// dòng nào hết trước thì chặn trước. Gói trong danh mục KHÔNG đổi.
//
// Trùng một dòng còn sống (cùng đại lượng, chu kỳ, phạm vi model và nguồn) là
// lỗi, như khi khai gói. Grant kiểu đặt lại theo chu kỳ thì dòng mới phải có
// chu kỳ; grant hạn mức một lần thì dòng mới không có chu kỳ.
func AddLines(db *store.DB, keyID, groupID string, lines []Line, by string) (Group, error) {
	if keyID == "" || groupID == "" {
		return Group{}, fmt.Errorf("thêm dòng: thiếu key_id hoặc group_id")
	}
	if len(lines) == 0 {
		return Group{}, fmt.Errorf("thêm dòng: phải có ít nhất một dòng hạn mức")
	}
	var group Group
	errTx := db.Tx(func(tx *sql.Tx) error {
		rows, err := listOn(tx, keyID)
		if err != nil {
			return err
		}
		var mẫu *KeyPackage
		windows := make([]Window, 0, len(rows)+len(lines))
		for i := range rows {
			r := rows[i]
			if r.GroupID != groupID || r.Status == StatusRemoved {
				continue
			}
			if mẫu == nil {
				mẫu = &rows[i]
			}
			if r.Status == StatusDisabled {
				continue
			}
			windows = append(windows, Window{WindowHours: r.WindowHours, Dimension: r.Dimension,
				TotalAmount: r.TotalAmount, ScopeModels: r.ScopeModels, ScopeRefs: r.ScopeRefs})
		}
		if mẫu == nil {
			return fmt.Errorf("thêm dòng: key %s không có gói %s: %w", keyID, groupID, store.ErrNotFound)
		}
		for _, line := range lines {
			if mẫu.QuotaMode == ModeRolling && line.WindowHours <= 0 {
				return fmt.Errorf("thêm dòng: gói đặt lại theo chu kỳ nên dòng %s phải khai số giờ lớn hơn 0", line.Dimension)
			}
			if mẫu.QuotaMode != ModeRolling && line.WindowHours != 0 {
				return fmt.Errorf("thêm dòng: gói hạn mức một lần nên dòng %s không có chu kỳ", line.Dimension)
			}
			windows = append(windows, Window{WindowHours: line.WindowHours, Dimension: line.Dimension,
				TotalAmount: line.TotalAmount, ScopeModels: line.ScopeModels, ScopeRefs: line.ScopeRefs})
		}
		if err := ValidateWindows(windows); err != nil {
			return err
		}
		gateModels, err := encodeModels(mẫu.PkgModels)
		if err != nil {
			return fmt.Errorf("mã hoá danh sách model của gói: %w", err)
		}
		pkgRefs, err := encodeScope(mẫu.PkgRefs)
		if err != nil {
			return fmt.Errorf("mã hoá nguồn được dùng của gói: %w", err)
		}
		nền := nềnGrant{
			keyID: keyID, userID: mẫu.UserID, packageID: mẫu.PackageID, groupID: groupID,
			priority: mẫu.GroupPriority, mode: mẫu.QuotaMode, validUntil: mẫu.ValidUntil, by: by,
			gateModels: gateModels, rpm: mẫu.PkgRPM, pkgRefs: pkgRefs, purge: mẫu.PurgeOnExhaust,
		}
		now := store.Now()
		for _, line := range lines {
			if err := chènDòng(tx, nền, line, now); err != nil {
				return err
			}
		}
		out, err := loadGroupOn(tx, keyID, groupID)
		group = out
		return err
	})
	if errTx != nil {
		return Group{}, errTx
	}
	return group, nil
}
