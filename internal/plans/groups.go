package plans

import (
	"database/sql"
	"errors"
	"fmt"
	"sort"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Group là MỘT gói đang gắn vào key: mọi dòng hạn mức chung một group_id.
//
// Hai luật, và chúng là hai luật khác nhau:
//
//   - TRONG một nhóm là phép VÀ. Request chỉ đi qua khi MỌI dòng còn chỗ, và nó
//     trừ mọi dòng theo đơn vị riêng của từng dòng. Dòng nào cạn trước thì dòng
//     đó chặn request.
//   - GIỮA các nhóm là dự phòng có thứ tự. Nhóm này cạn thì key rơi xuống nhóm
//     kế theo group_priority. Key chỉ bị chặn khi MỌI nhóm đều cạn.
type Group struct {
	ID        string
	KeyID     string
	PackageID string
	Priority  int
	QuotaMode string
	Members   []KeyPackage
}

// RPM là số lượt mỗi phút của một nhóm gói, 0 là không đặt. Mọi dòng của một grant chép
// cùng một con số lúc gắn; lấy số nhỏ nhất khác 0 cho chắc trên dữ liệu sửa tay.
func (g Group) RPM() int {
	rpm := 0
	for _, m := range g.Members {
		if m.PkgRPM > 0 && (rpm == 0 || m.PkgRPM < rpm) {
			rpm = m.PkgRPM
		}
	}
	return rpm
}

// HasRoomAt báo mọi dòng trong nhóm còn chỗ tại now. Đây là vế phép VÀ ở dạng
// thuần số; hạn chót do BlockingLine xét.
func (g Group) HasRoomAt(now int64) bool {
	for _, member := range g.Members {
		if !member.HasRoomAt(now) {
			return false
		}
	}
	return len(g.Members) > 0
}

// AllUnlimited báo mọi dòng trong nhóm đều không có trần.
func (g Group) AllUnlimited() bool {
	for _, member := range g.Members {
		if !member.IsUnlimited() {
			return false
		}
	}
	return len(g.Members) > 0
}

// BlockingLine trả dòng đang chặn nhóm này, nil khi nhóm còn phục vụ được.
//
// Phép xét ở đây phải khớp ĐÚNG phép xét của cổng chặn — trạng thái, chỗ còn
// lại, và cửa sổ của chính dòng đó. Một màn hình nói "đang dùng" trong khi cổng
// trả 402 còn tệ hơn không có nhãn nào.
// chặnDẫnXuất là phép suy THUẦN: dòng này có chặn nhóm hay không, tính từ số
// liệu chứ không từ cột trạng thái dẫn xuất.
//
// ĐÂY LÀ NGUỒN SỰ THẬT DUY NHẤT của câu hỏi ấy, và hai đường gọi nó khác nhau
// đúng MỘT vế, khai ngay dưới đây.
//
// Cột status KHÔNG được dùng cho 'exhausted' và 'awaiting_renewal': chúng là
// dẫn xuất từ used >= total, mà HasRoomAt đã tính điều đó trên cửa sổ ĐANG
// CHẠY. Một dòng rolling vừa bước sang cửa sổ mới còn mang dấu cũ trong bảng
// cho tới khi ai đó chạy lượt dọn, và tin dấu ấy là từ chối oan — đã đo 57 lần
// trong một ngày trước khi cửa sổ được chuyển sang tính thay vì nhớ.
//
// Ba trạng thái CÒN LẠI thì tin: 'disabled' và 'removed' là quyết định của
// người, 'expired' là hạn chót đã qua. Không phép tính nào suy ra được chúng.
func chặnDẫnXuất(member *KeyPackage, now int64) bool {
	switch member.Status {
	case StatusDisabled, StatusExpired:
		return true
	}
	if !member.HasRoomAt(now) {
		return true
	}
	return member.ValidUntil > 0 && member.ValidUntil <= now
}

// BlockingLine là bản cho ĐƯỜNG TÍNH TIỀN.
//
// Nó thêm vế `status == active` vào phép suy, và vế ấy là BẮT BUỘC ở đây chứ
// không phải thừa: câu trừ hạn mức trong applyUsed lọc `status = 'active'` ngay
// trong chính câu cập nhật. Nếu phép chọn nhóm rộng hơn câu ghi, nó sẽ chọn một
// nhóm mà câu ghi từ chối, phép trừ trả ErrNoRoom, và hạn mức rơi sang nhóm KẾ
// trong khi nhóm trước còn chỗ — tức thứ tự dự phòng bị lệch mà không ai thấy.
// Hai phép phải nói cùng một câu, nên bản này đi theo câu ghi.
//
// KHÔNG có vế chặn vì chu kỳ hết hạn. Vế cũ đọc cột cycle_end đã lưu, nên một
// dòng vừa qua ranh giới bị coi là chặn tới khi có ai chạy lượt làm mới.
func (g Group) BlockingLine(now int64) *KeyPackage {
	for i := range g.Members {
		member := &g.Members[i]
		if member.Status == StatusRemoved {
			continue
		}
		if member.Status != StatusActive || chặnDẫnXuất(member, now) {
			return member
		}
	}
	return nil
}

// BlockingLineDerived là bản cho ĐƯỜNG ĐỌC: nhãn trên màn hình.
//
// Nó bỏ vế `status == active`, nên nhãn nói đúng cả khi chưa ai chạy lượt dọn.
// Trước bản này đường đọc nói đúng chỉ vì BuildView chạy MarkStates — một lượt
// GHI — ngay trước khi đọc; tức một trang chỉ để xem phải mở hai giao dịch ghi
// cho mỗi key chỉ để nhãn của nó không sai.
func (g Group) BlockingLineDerived(now int64) *KeyPackage {
	for i := range g.Members {
		member := &g.Members[i]
		if member.Status == StatusRemoved {
			continue
		}
		if chặnDẫnXuất(member, now) {
			return member
		}
	}
	return nil
}

// Deadline là hạn dùng của gói: hạn chót sớm nhất trong các dòng, NoDeadline
// khi không dòng nào có hạn. Gắn gói và đặt hạn đều ghi cả nhóm một lượt, nên
// các dòng mang cùng một hạn; "sớm nhất" chỉ khác "của dòng đầu" trên dữ liệu
// sửa tay, và khi đó dòng hết hạn trước là dòng chặn cả gói.
func (g Group) Deadline() int64 {
	deadline := NoDeadline
	for _, member := range g.Members {
		if member.Status == StatusRemoved || member.ValidUntil <= 0 {
			continue
		}
		if deadline <= 0 || member.ValidUntil < deadline {
			deadline = member.ValidUntil
		}
	}
	return deadline
}

// ExpiredAt báo gói đã hết hạn dùng tại now: có dòng đã đóng dấu hết hạn, hoặc
// hạn đã qua mà lượt dọn cột trạng thái chưa chạy.
func (g Group) ExpiredAt(now int64) bool {
	for _, member := range g.Members {
		if member.Status == StatusRemoved {
			continue
		}
		if member.Status == StatusExpired || (member.ValidUntil > 0 && member.ValidUntil <= now) {
			return true
		}
	}
	return false
}

// CreatedAt là tuổi của nhóm, dùng làm khoá phụ khi hai nhóm cùng thứ tự.
func (g Group) CreatedAt() int64 {
	oldest := int64(0)
	for _, member := range g.Members {
		if oldest == 0 || member.CreatedAt < oldest {
			oldest = member.CreatedAt
		}
	}
	return oldest
}

// Chain trả các nhóm của một key theo đúng thứ tự dự phòng: group_priority tăng
// dần, hoà thì nhóm già đứng trước.
//
// Dòng đã gỡ hoặc đã tắt bị loại, và nhóm rỗng rơi khỏi danh sách. Thứ tự áp ở
// đây một cách tường minh chứ không thừa hưởng từ câu SQL của List: để thứ tự
// của gói là hệ quả của thứ tự từng dòng thì người chủ không cách nào xếp lại
// cả gói, đúng chỗ bản trước mắc.
func Chain(db *store.DB, keyID string) ([]Group, error) {
	return chainOn(db.SQL(), keyID)
}

// ChainTx là Chain đọc trên giao dịch của người gọi, nên nó thấy cả phần hạn
// mức vừa trừ mà chưa kết. Xem queryer để biết vì sao cần bản này.
func ChainTx(tx *sql.Tx, keyID string) ([]Group, error) {
	return chainOn(tx, keyID)
}

func chainOn(q queryer, keyID string) ([]Group, error) {
	rows, errList := listOn(q, keyID)
	if errList != nil {
		return nil, errList
	}
	return GroupsFrom(keyID, rows), nil
}

// GroupsFrom gom các hàng rời thành nhóm, cho người gọi đã cầm sẵn hàng và
// không được truy vấn lại.
//
// Hàng không có group_id được cho một nhóm riêng chứ không gộp chung: hai dòng
// không nhóm là hai gói độc lập, và gộp chúng lại sẽ canh theo phép VÀ hai dòng
// chưa bao giờ định canh lẫn nhau.
//
// Dòng đã tắt bị loại: nó không canh request nào. Màn hình thì vẫn phải thấy
// nó, xem GroupsForView.
func GroupsFrom(keyID string, rows []KeyPackage) []Group {
	return gomNhóm(keyID, rows, false)
}

// GroupsForView là GroupsFrom GIỮ LẠI dòng đã tắt, cho đường đọc.
//
// Bản trước dùng chung GroupsFrom cho màn hình, nên bấm "Tắt dòng này" là dòng
// biến khỏi trang và nút "Bật lại dòng" không còn chỗ nào để bấm; tắt hết các
// dòng của một gói thì cả gói biến mất. Phép xét trạng thái của nhóm vẫn chỉ
// nhìn dòng đang hiệu lực, xem Group.hiệuLực.
func GroupsForView(keyID string, rows []KeyPackage) []Group {
	return gomNhóm(keyID, rows, true)
}

// hiệuLực là nhóm chỉ còn các dòng đang canh request: bỏ dòng đã tắt và đã gỡ.
// Mọi phép suy trạng thái trên đường đọc đi qua đây, để một dòng đã tắt không
// làm cả gói đọc ra "bị chặn" trong khi cổng vẫn cho qua.
func (g Group) hiệuLực() Group {
	out := g
	out.Members = make([]KeyPackage, 0, len(g.Members))
	for _, member := range g.Members {
		if member.Status != StatusRemoved && member.Status != StatusDisabled {
			out.Members = append(out.Members, member)
		}
	}
	return out
}

func gomNhóm(keyID string, rows []KeyPackage, giữDòngTắt bool) []Group {
	groups := make([]Group, 0, len(rows))
	index := make(map[string]int, len(rows))
	for i, row := range rows {
		if row.Status == StatusRemoved || (row.Status == StatusDisabled && !giữDòngTắt) {
			continue
		}
		id := row.GroupID
		if id == "" {
			id = fmt.Sprintf("%s#%d", row.ID, i)
		}
		at, seen := index[id]
		if !seen {
			at = len(groups)
			index[id] = at
			groups = append(groups, Group{
				ID: id, KeyID: keyID, PackageID: row.PackageID,
				Priority: row.GroupPriority, QuotaMode: row.QuotaMode,
			})
		}
		groups[at].Members = append(groups[at].Members, row)
	}
	for i := range groups {
		if groups[i].Priority <= 0 {
			groups[i].Priority = DefaultPriority
		}
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].Priority != groups[j].Priority {
			return groups[i].Priority < groups[j].Priority
		}
		return groups[i].CreatedAt() < groups[j].CreatedAt()
	})
	return groups
}

// LoadGroup đọc một nhóm của một key.
func LoadGroup(db *store.DB, keyID, groupID string) (Group, error) {
	return loadGroupOn(db.SQL(), keyID, groupID)
}

// LoadGroupTx là LoadGroup đọc trên giao dịch của người gọi. Đường chốt tiền
// dùng nó để đọc lại đúng nhóm đã nhận lượt lúc cổng nhận.
func LoadGroupTx(tx *sql.Tx, keyID, groupID string) (Group, error) {
	return loadGroupOn(tx, keyID, groupID)
}

func loadGroupOn(q queryer, keyID, groupID string) (Group, error) {
	rows, errList := listOn(q, keyID)
	if errList != nil {
		return Group{}, errList
	}
	for _, group := range GroupsFrom(keyID, rows) {
		if group.ID == groupID {
			return group, nil
		}
	}
	return Group{}, store.ErrNotFound
}

// EligibleChain lọc Chain xuống các nhóm còn phục vụ được ngay lúc now, giữ
// nguyên thứ tự dự phòng. Nhóm đầu tiên trả về là nhóm mà một lần giữ chỗ phải
// thử trước.
//
// Người gọi phải chạy RenewDue và MarkStates trước: hàm này chỉ đọc.
func EligibleChain(db *store.DB, keyID string, now int64) ([]Group, error) {
	return eligibleChainOn(db.SQL(), keyID, now)
}

// EligibleChainTx là EligibleChain đọc trên giao dịch của người gọi.
//
// Đây là bản mà đường tính tiền phải dùng. Nó vừa trừ hạn mức của một nhóm
// trong giao dịch của nó rồi mới hỏi nhóm nào còn dùng được; hỏi qua *store.DB
// sẽ lấy một kết nối khác, và dưới WAL kết nối đó vẫn thấy số TRƯỚC lần trừ,
// nên phép tràn sang nhóm kế tính trên số cũ và tiêu quá tay.
func EligibleChainTx(tx *sql.Tx, keyID string, now int64) ([]Group, error) {
	return eligibleChainOn(tx, keyID, now)
}

// EligibleChainFor là EligibleChain cho MỘT lượt gọi: nhóm được giữ khi nó
// phục vụ được model ấy (ServesModel), nên dòng có phạm vi của model khác không
// chặn nhóm. Đây là bản mà cổng nhận và đường chốt phải dùng.
func EligibleChainFor(db *store.DB, keyID string, now int64, requested, resolved string) ([]Group, error) {
	return eligibleChainForOn(db.SQL(), keyID, now, requested, resolved)
}

// EligibleChainForTx là EligibleChainFor đọc trên giao dịch của người gọi.
func EligibleChainForTx(tx *sql.Tx, keyID string, now int64, requested, resolved string) ([]Group, error) {
	return eligibleChainForOn(tx, keyID, now, requested, resolved)
}

func eligibleChainForOn(q queryer, keyID string, now int64, requested, resolved string) ([]Group, error) {
	all, errChain := chainOn(q, keyID)
	if errChain != nil {
		return nil, errChain
	}
	out := make([]Group, 0, len(all))
	for _, group := range all {
		if group.ServesModel(now, requested, resolved) {
			out = append(out, group)
		}
	}
	return out, nil
}

func eligibleChainOn(q queryer, keyID string, now int64) ([]Group, error) {
	all, errChain := chainOn(q, keyID)
	if errChain != nil {
		return nil, errChain
	}
	out := make([]Group, 0, len(all))
	for _, group := range all {
		if group.BlockingLine(now) == nil {
			out = append(out, group)
		}
	}
	return out, nil
}

// maxRenewCatchUp chặn số chu kỳ mà một lần RenewDue chịu đẩy. Ở chu kỳ 5 giờ,
// con số này phủ một gói bị bỏ quên hai tháng; và nó là thứ giữ cho một gói bỏ
// quên nhiều năm không quay vòng mãi ở đây.
const maxRenewCatchUp = 300

// RenewCAS đẩy một dòng rolling sang chu kỳ kế, nhưng chỉ khi người gọi vẫn còn
// thấy đúng cycle_end mà nó đã đọc.
//
// Vế so-sánh-rồi-đổi là thứ làm cho nhiều luồng cùng làm mới vẫn an toàn: nhiều
// luồng có thể thử, đúng một luồng thắng, các luồng còn lại đọc lại.
//
// Chu kỳ mới neo vào cycle_end CŨ chứ không neo vào lúc này, để dãy cửa sổ liền
// mạch kể cả khi không ai đụng tới key một thời gian dài. Neo vào hiện tại sẽ
// làm mỗi lần bỏ quên đẩy lệch toàn bộ dãy cửa sổ về sau.
func RenewCAS(db *store.DB, keyPackageID string, expectedCycleEnd int64) (renewed bool, err error) {
	var mode string
	var windowHours int64
	if errRow := db.SQL().QueryRow(
		`SELECT quota_mode, window_hours FROM key_packages WHERE id = ?`,
		keyPackageID).Scan(&mode, &windowHours); errRow != nil {
		if errors.Is(errRow, sql.ErrNoRows) {
			return false, store.ErrNotFound
		}
		return false, fmt.Errorf("đọc dòng hạn mức để làm mới: %w", errRow)
	}
	if mode != ModeRolling || windowHours <= 0 {
		// Gói lifetime không bao giờ tự làm mới, và một dòng rolling không có
		// chu kỳ thì không có gì để đẩy tới.
		return false, nil
	}

	span := windowHours * 3600 * 1000
	newEnd := expectedCycleEnd + span
	now := store.Now()
	// Một giao dịch cho cả phép đẩy chu kỳ lẫn dấu mốc trong sổ: một chu kỳ mở
	// ra mà sổ không nói con số vì sao tụt về 0 là một khoảng trống người đọc
	// sổ không tự lấp được.
	errTx := db.Tx(func(tx *sql.Tx) error {
		// Phần đã dùng mang nhãn chu kỳ của nó (used_cycle). Lượt chạy qua ranh
		// giới chốt SAU mốc đóng thì applyUsed đã ghi nó vào chu kỳ mới, trong
		// khi hàng còn chưa được đẩy: phần ấy phải ở lại. Bản trước đưa về 0 vô
		// điều kiện, nên cả chùm lượt gọi sát mốc được dùng miễn phí.
		var used, usedCycle int64
		if errRead := tx.QueryRow(
			`SELECT used_amount, used_cycle FROM key_packages WHERE id = ?`, keyPackageID).
			Scan(&used, &usedCycle); errRead != nil {
			return fmt.Errorf("đọc phần đã dùng của chu kỳ cũ: %w", errRead)
		}
		cleared, kept := used, int64(0)
		if usedCycle >= expectedCycleEnd {
			cleared, kept = 0, used
		}
		result, errExec := tx.Exec(`
			UPDATE key_packages
			SET cycle_start = ?, cycle_end = ?, used_amount = ?, used_cycle = MAX(used_cycle, ?),
				status = CASE WHEN status IN ('exhausted','awaiting_renewal')
						 THEN 'active' ELSE status END,
				updated_at = ?
			WHERE id = ? AND cycle_end = ? AND quota_mode = 'rolling'`,
			expectedCycleEnd, newEnd, kept, expectedCycleEnd, now, keyPackageID, expectedCycleEnd)
		if errExec != nil {
			return fmt.Errorf("làm mới chu kỳ: %w", errExec)
		}
		affected, errRows := result.RowsAffected()
		if errRows != nil {
			return fmt.Errorf("làm mới chu kỳ: đếm hàng đã đổi: %w", errRows)
		}
		if affected != 1 {
			return nil
		}
		renewed = true
		var keyID string
		if errKey := tx.QueryRow(`SELECT key_id FROM key_packages WHERE id = ?`, keyPackageID).
			Scan(&keyID); errKey != nil {
			return fmt.Errorf("đọc key của dòng hạn mức: %w", errKey)
		}
		// Mốc ghi là lúc chu kỳ cũ ĐÓNG, không phải lúc chạy tới đây: phép đẩy
		// có thể chạy muộn hàng giờ, và dấu mốc phải nằm đúng ranh giới hai chu
		// kỳ thì phép cộng "sổ của chu kỳ đang chạy" mới cắt đúng chỗ.
		if _, errLedger := tx.Exec(`
			INSERT INTO quota_ledger (key_package_id, key_id, request_id, action,
				delta, used_after, actor, created_at)
			VALUES (?, ?, '', ?, ?, ?, 'cycle', ?)`,
			keyPackageID, keyID, ActionCycle, -cleared, kept, expectedCycleEnd); errLedger != nil {
			return fmt.Errorf("ghi dấu mốc chu kỳ: %w", errLedger)
		}
		return nil
	})
	if errTx != nil {
		return false, errTx
	}
	return renewed, nil
}

// RenewDue đẩy mọi dòng rolling của một key đã hết chu kỳ. Một chu kỳ lỡ nhiều
// cửa sổ được đẩy liên tiếp cho tới khi phủ được lúc now, nên một key ngủ lâu
// không quay lại với một cửa sổ cũ.
//
// Làm mới ĐƯA used_amount về 0 mà không đi qua MoveQuota, và đó là chủ ý: đây
// không phải một lần dịch hạn mức mà là một chu kỳ khác bắt đầu. Sổ của chu kỳ
// cũ vẫn đọc được nguyên vẹn, và cộng nó ra đúng phần đã dùng của chu kỳ đó.
func RenewDue(db *store.DB, keyID string, now int64) error {
	rows, errQuery := db.SQL().Query(`
		SELECT id, cycle_end, valid_until FROM key_packages
		WHERE key_id = ? AND quota_mode = 'rolling'
		  AND status IN ('active','exhausted','awaiting_renewal')
		  AND cycle_end > 0 AND cycle_end <= ?`, keyID, now)
	if errQuery != nil {
		return fmt.Errorf("đọc dòng tới hạn làm mới: %w", errQuery)
	}
	type due struct {
		id         string
		cycleEnd   int64
		validUntil int64
	}
	pending := make([]due, 0, 4)
	for rows.Next() {
		var d due
		if errScan := rows.Scan(&d.id, &d.cycleEnd, &d.validUntil); errScan != nil {
			_ = rows.Close()
			return fmt.Errorf("đọc hàng tới hạn làm mới: %w", errScan)
		}
		pending = append(pending, d)
	}
	if errRows := rows.Err(); errRows != nil {
		_ = rows.Close()
		return fmt.Errorf("duyệt hàng tới hạn làm mới: %w", errRows)
	}
	if errClose := rows.Close(); errClose != nil {
		return fmt.Errorf("đóng con trỏ hàng tới hạn: %w", errClose)
	}

	for _, d := range pending {
		cycleEnd := d.cycleEnd
		// Không mở cửa sổ nào từ hạn dùng trở đi: gói đã hết hạn, và mỗi lần mở
		// là một dấu mốc chu kỳ trong sổ cho một hạn mức không ai dùng được.
		for i := 0; i < maxRenewCatchUp && cycleEnd > 0 && cycleEnd <= now &&
			(d.validUntil <= 0 || cycleEnd < d.validUntil); i++ {
			renewed, errRenew := RenewCAS(db, d.id, cycleEnd)
			if errRenew != nil {
				return errRenew
			}
			if !renewed {
				// Thua cuộc so-sánh-rồi-đổi, hoặc dòng không còn là rolling.
				// Ai thắng thì đã đẩy nó tới rồi.
				break
			}
			row, errLoad := ByID(db, d.id)
			if errLoad != nil {
				return errLoad
			}
			cycleEnd = row.CycleEnd
		}
	}
	return nil
}

// MarkStates tính lại trạng thái DẪN XUẤT của mọi dòng trên một key.
//
// Thứ tự bốn câu là một phần của luật, không phải tuỳ tiện:
//
//  1. Hồi sinh trước. Dòng đang 'exhausted' hoặc 'awaiting_renewal' mà đã có
//     chỗ lại thì về 'active'. Chạy đầu tiên có chủ ý: ba câu sau xét lại NGAY
//     hàng vừa hồi sinh trong cùng một lần chạy, nên một dòng đã quá hạn chót
//     ra khỏi hàm này là 'expired' chứ không phải 'active'. Đây cũng là đường
//     tự chữa cho những hàng đã mắc từ trước, khi phép hoàn của bản cũ không mở
//     dấu: lần đầu mở trang key là chúng sống lại, không cần sửa tay dữ liệu.
//  2. Quá hạn dùng thì 'expired', bất kể còn bao nhiêu hạn mức và bất kể kiểu
//     tổng: gói đặt lại theo chu kỳ cũng có hạn dùng.
//  3. Lifetime hết hạn mức thì 'exhausted', nằm đó tới khi admin ra tay.
//  4. Rolling hết hạn mức giữa chu kỳ thì 'awaiting_renewal'. Chu kỳ KHÔNG được
//     mở sớm chỉ vì gói đã cạn — mở sớm là tặng thêm một cửa sổ hạn mức.
//
// Không bao giờ đụng tới 'disabled' và 'removed': đó là quyết định của admin.
//
// Bốn câu phải nằm trong một giao dịch, nếu không một người đọc chen vào giữa
// sẽ thấy hàng vừa hồi sinh mà chưa kịp bị đóng dấu hết hạn.
func MarkStates(db *store.DB, keyID string, now int64) error {
	return db.Tx(func(tx *sql.Tx) error {
		return MarkStatesTx(tx, keyID, now)
	})
}

// MarkStatesTx là MarkStates chạy trong giao dịch của người gọi.
//
// Đây là bản mà đường tính tiền phải dùng. Bốn câu này GHI, và ghi từ một kết
// nối khác trong lúc giao dịch của người gọi đang giữ khoá ghi thì chỉ có một
// kết cục: chờ hết busy_timeout rồi hỏng SQLITE_BUSY.
func MarkStatesTx(tx *sql.Tx, keyID string, now int64) error {
	statements := []struct {
		query string
		args  []any
	}{
		{
			`UPDATE key_packages SET status = 'active', updated_at = ?
			 WHERE key_id = ? AND status IN ('exhausted','awaiting_renewal')
			   AND total_amount IS NOT NULL AND ` + sqlUsedEffective + ` < total_amount`,
			concat(now, keyID, usedEffectiveArgs(now)),
		},
		{
			`UPDATE key_packages SET status = 'expired', updated_at = ?
			 WHERE key_id = ? AND status IN ('active','exhausted','awaiting_renewal')
			   AND valid_until > 0 AND valid_until <= ?`,
			[]any{now, keyID, now},
		},
		{
			`UPDATE key_packages SET status = 'exhausted', updated_at = ?
			 WHERE key_id = ? AND quota_mode = 'lifetime' AND status = 'active'
			   AND total_amount IS NOT NULL AND used_amount >= total_amount`,
			[]any{now, keyID},
		},
		{
			`UPDATE key_packages SET status = 'awaiting_renewal', updated_at = ?
			 WHERE key_id = ? AND quota_mode = 'rolling' AND status = 'active'
			   AND total_amount IS NOT NULL AND ` + sqlUsedEffective + ` >= total_amount`,
			concat(now, keyID, usedEffectiveArgs(now)),
		},
	}
	for _, statement := range statements {
		if _, errExec := tx.Exec(statement.query, statement.args...); errExec != nil {
			return fmt.Errorf("tính lại trạng thái dòng hạn mức: %w", errExec)
		}
	}
	return nil
}

// SweepPurgedForKey dọn những gói đang chờ xoá mà một key đang giữ dòng.
//
// TÁCH KHỎI MarkStates, và đó là một bài học chứ không phải một lựa chọn trình
// bày. Bản đầu gọi nó NGAY TRONG MarkStatesTx, tức trong giao dịch của
// money.Settle. Đường usage nuốt lỗi chốt vào log (usage.go: "đối chiếu lượt
// gọi"), nên một lỗi của lượt quét — việc DỌN NHÀ — sẽ lặng lẽ làm MẤT một
// dòng tiền. Đo được: `go test ./...` đỏ ở TestLuotKhacBiNgatDuocChotRieng với
// "có 1 dòng chốt, muốn 2", và chỉ đỏ khi cả bộ chạy song song.
//
// Nay nó chạy SAU giao dịch chốt, trong giao dịch riêng, và lỗi của nó chỉ vào
// log. Hẹp theo key chứ không quét cả bảng vì nó nằm trên đường của MỘT
// request.
func SweepPurgedForKey(db *store.DB, keyID string) error {
	return db.Tx(func(tx *sql.Tx) error {
		return quétGóiChờXoáCủaKey(tx, keyID)
	})
}

func quétGóiChờXoáCủaKey(tx *sql.Tx, keyID string) error {
	rows, errRows := tx.Query(`
		SELECT DISTINCT p.id FROM packages p
		  JOIN key_packages kp ON kp.package_id = p.id
		 WHERE p.purge_at > 0 AND kp.key_id = ?`, keyID)
	if errRows != nil {
		return fmt.Errorf("đọc gói chờ xoá của key %s: %w", keyID, errRows)
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if errScan := rows.Scan(&id); errScan != nil {
			_ = rows.Close()
			return fmt.Errorf("đọc mã gói chờ xoá: %w", errScan)
		}
		ids = append(ids, id)
	}
	if errClose := rows.Close(); errClose != nil {
		return fmt.Errorf("đóng con trỏ gói chờ xoá: %w", errClose)
	}
	if errRowsErr := rows.Err(); errRowsErr != nil {
		return fmt.Errorf("duyệt gói chờ xoá: %w", errRowsErr)
	}
	for _, id := range ids {
		if err := quétMộtGói(tx, id); err != nil {
			return err
		}
	}
	return nil
}
