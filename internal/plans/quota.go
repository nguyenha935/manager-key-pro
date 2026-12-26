package plans

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Lý do một hạn mức dịch chuyển. Mỗi giá trị có đúng một chỗ sinh ra nó, nên
// đọc sổ là đọc được đường đi của hạn mức mà không phải suy từ log.
const (
	// ActionHold giữ chỗ lúc nhận request, theo con số ước lượng.
	ActionHold = "hold"
	// ActionSettle chốt lại theo số thật sau khi biết mức dùng. Dấu của nó có
	// thể âm hoặc dương, vì số thật có thể nhỏ hơn hoặc lớn hơn phần đã giữ.
	ActionSettle = "settle"
	// ActionRefund trả lại phần giữ chỗ không dùng tới.
	ActionRefund = "refund"
	// ActionRelease nhả trọn phần giữ chỗ khi request không phục vụ được gì.
	ActionRelease = "release"
	// ActionInterrupted tính phần đã trả cho người dùng của một lượt bị đứt.
	ActionInterrupted = "interrupted"
	// ActionAdminReplenish là admin nạp thêm trần.
	ActionAdminReplenish = "admin_replenish"
	// ActionAdminReset là admin đưa phần đã dùng về 0.
	ActionAdminReset = "admin_reset"
	// ActionAdminExtend là admin dời hạn chót. Không đụng hạn mức.
	ActionAdminExtend = "admin_extend"
	// ActionOrderTopup là một đơn hàng nạp thêm trần cho gói đang có.
	ActionOrderTopup = "order_topup"
	// ActionUsage cộng mức dùng THẬT của một lượt đã phục vụ vào dòng của gói
	// đã nhận lượt ấy. Đây là phép ghi của luật "còn hạn mức thì cho chạy":
	// cổng nhận chỉ hỏi dòng còn chỗ hay không, không giữ trước theo ước tính,
	// và lúc chốt dòng nhận nguyên phần đã dùng, KỂ CẢ khi phần ấy vượt trần.
	// Phần vượt nằm ngay trên dòng (used_amount > total_amount) và lượt kế bị
	// chặn vì dòng đã hết chỗ.
	ActionUsage = "usage"
	// ActionCycle đánh dấu một chu kỳ của gói hồi theo thời gian đã đóng và
	// phần đã dùng bắt đầu lại từ 0.
	//
	// Đây là DẤU MỐC, không phải một lần dịch hạn mức: nó không đi qua
	// MoveQuota và không nằm trong phép cộng ra used_amount của chu kỳ đang
	// chạy. Nó có mặt để đọc riêng sổ là hiểu được vì sao con số tụt về 0,
	// không phải đối chiếu sang bảng khác mới đoán ra.
	ActionCycle = "cycle"
	// ActionArchive là tổng của những dòng sổ đã xoá vì quá hạn giữ lịch sử, xem
	// FoldLedger. MoveQuota không nhận lý do này: nó không dịch hạn mức, nó thay chỗ
	// cho những lần dịch cũ, nên vẫn nằm trong phép cộng ra used_amount.
	ActionArchive = "archive"
)

// ErrNoRoom báo phép trừ không thực hiện được vì dòng không còn chỗ, không còn
// hoạt động, hoặc vì một người khác đã lấy mất chỗ giữa lúc đọc và lúc ghi. Đây
// KHÔNG phải lỗi hệ thống: người gọi bình thường sẽ rơi xuống nhóm kế.
var ErrNoRoom = errors.New("dòng hạn mức không còn chỗ")

// ErrUnlimitedTopup báo không thể nạp thêm trần cho một dòng vốn không có trần.
var ErrUnlimitedTopup = errors.New("dòng không giới hạn thì không có trần để nạp thêm")

// ErrZeroDelta báo một lần dịch trần với số 0. Đây là lỗi của người nhập, không
// phải sự cố của hệ: bản trước trả nó dưới dạng lỗi thường nên API báo 500.
var ErrZeroDelta = errors.New("số nạp thêm phải khác 0")

// ErrTotalBelowUsed báo phép trừ trần sẽ hạ trần xuống dưới phần đã dùng.
//
// Đây là điều kiện duy nhất chặn một số âm. Trừ bớt trần là thao tác hợp lệ, và
// người vận hành cần nó khi nạp nhầm; nhưng hạ trần xuống dưới phần KHÁCH ĐÃ
// TIÊU thì không còn là sửa một con số, nó là xoá một khoản đã phục vụ.
var ErrTotalBelowUsed = errors.New("trần mới thấp hơn phần đã dùng")

// MoveInput mô tả một lần dịch chuyển hạn mức.
//
// Delta mang dấu, và nó dịch chuyển trục nào là do Action quyết định (xem
// actionAxis): dương là ăn vào chỗ trống, âm là trả lại chỗ trống. Với
// admin_reset và admin_extend thì Delta bị bỏ qua, vì số phải dịch chuyển là do
// chính trạng thái hiện tại của dòng quyết định.
type MoveInput struct {
	KeyPackageID string
	KeyID        string
	RequestID    string
	Action       string
	Delta        int64
	Actor        string
}

// Trục mà một lý do dịch chuyển.
const (
	axisUsed    = iota // đổi used_amount
	axisTotal          // đổi total_amount
	axisNeither        // không đổi số nào, chỉ ghi dấu
)

// actionAxis nói một lý do dịch chuyển trục nào, và nó là chỗ DUY NHẤT biết
// điều đó.
//
// Vì sao tách trục thay vì gộp: cột delta của sổ luôn nói "đã dịch bao nhiêu
// trên trục của chính lý do đó", còn cột used_after luôn nói phần đã dùng sau
// lần ghi. Nhờ vậy tổng delta của các lý do thuộc trục used bằng đúng
// used_amount — bất biến mà phép kiểm canh — mà số trần admin nạp thêm vẫn
// không mất khỏi lịch sử.
func actionAxis(action string) (int, bool) {
	switch action {
	case ActionHold, ActionSettle, ActionRefund, ActionRelease, ActionInterrupted, ActionUsage:
		return axisUsed, true
	case ActionAdminReset:
		return axisUsed, true
	case ActionAdminReplenish, ActionOrderTopup:
		return axisTotal, true
	case ActionAdminExtend:
		return axisNeither, true
	}
	return 0, false
}

// AffectsUsed báo một lý do có dịch chuyển used_amount hay không. Phép kiểm bất
// biến và các màn hình cộng sổ đọc hàm này thay vì tự chép lại danh sách.
func AffectsUsed(action string) bool {
	axis, known := actionAxis(action)
	return known && axis == axisUsed || action == ActionArchive
}

// MoveQuota là hàm DUY NHẤT đổi used_amount hay total_amount, và nó ghi một
// dòng quota_ledger trong cùng giao dịch. Đối xứng với hàm đổi số dư ví.
//
// Vì sao chỉ một hàm: bản trước có bốn chỗ tự sửa used_amount. Một trong bốn
// chỗ đó hoàn hạn mức mà quên mở lại trạng thái, nên một gói còn 2180/3000 nằm
// 'exhausted' vĩnh viễn và mọi request sau đó là 402 trên một gói chưa dùng
// hết. Gom về một chỗ thì vế hồi sinh chỉ phải đúng một lần.
//
// Trả về used_amount sau khi ghi.
func MoveQuota(tx *sql.Tx, in MoveInput) (usedAfter int64, err error) {
	if in.KeyPackageID == "" {
		return 0, fmt.Errorf("dịch hạn mức: thiếu mã dòng hạn mức")
	}
	axis, known := actionAxis(in.Action)
	if !known {
		return 0, fmt.Errorf("dịch hạn mức: lý do lạ %q", in.Action)
	}

	var (
		total   sql.NullInt64
		used    int64
		status  string
		rowKey  string
		nowMill = store.Now()
	)
	if errRow := tx.QueryRow(
		`SELECT total_amount, `+sqlUsedEffective+`, status, key_id
		   FROM key_packages WHERE id = ?`,
		append(usedEffectiveArgs(nowMill), in.KeyPackageID)...).
		Scan(&total, &used, &status, &rowKey); errRow != nil {
		if errors.Is(errRow, sql.ErrNoRows) {
			return 0, store.ErrNotFound
		}
		return 0, fmt.Errorf("đọc dòng hạn mức để dịch: %w", errRow)
	}
	if in.KeyID == "" {
		in.KeyID = rowKey
	}

	delta := in.Delta
	switch axis {
	case axisUsed:
		if in.Action == ActionAdminReset {
			// Số phải dịch là toàn bộ phần đã dùng, không phải một con số người
			// gọi tự khai.
			delta = -used
		}
		applied, errApply := applyUsed(tx, in.KeyPackageID, delta, nowMill, in.Action == ActionUsage)
		if errApply != nil {
			return 0, errApply
		}
		delta = applied
	case axisTotal:
		// Số ÂM là hợp lệ: nó trừ bớt trần. Chỉ số 0 bị chặn, vì một lần dịch
		// không dịch gì chỉ để lại một dòng sổ rỗng.
		if delta == 0 {
			return 0, fmt.Errorf("dịch hạn mức %q: %w", in.Action, ErrZeroDelta)
		}
		if !total.Valid {
			return 0, ErrUnlimitedTopup
		}
		// Canh trước để câu báo lỗi nói đúng chuyện gì xảy ra. Câu UPDATE có vế
		// canh y hệt và mới là chỗ bảo đảm thật, vì nó chạy nguyên tử cùng phép
		// ghi; phép canh ở đây chỉ để người vận hành đọc được lý do.
		if newTotal := total.Int64 + delta; newTotal < used {
			return 0, fmt.Errorf("%w: trần mới %d, phần đã dùng %d", ErrTotalBelowUsed, newTotal, used)
		}
		if errApply := applyTotal(tx, in.KeyPackageID, delta, nowMill); errApply != nil {
			return 0, errApply
		}
	case axisNeither:
		// admin_extend chỉ ghi dấu. Hàm gọi đã đổi hạn chót trong cùng giao dịch.
		delta = 0
	}

	// Đọc lại thay vì tự cộng trong Go: vế MAX(...) và vế canh trần nằm trong
	// chính câu cập nhật, nên con số đúng chỉ có ở hàng vừa ghi.
	if errRead := tx.QueryRow(
		`SELECT `+sqlUsedEffective+` FROM key_packages WHERE id = ?`,
		append(usedEffectiveArgs(nowMill), in.KeyPackageID)...).Scan(&usedAfter); errRead != nil {
		return 0, fmt.Errorf("đọc lại phần đã dùng: %w", errRead)
	}
	if axis == axisUsed {
		// Vế MAX(...,0) có thể cắt bớt phần hoàn; dòng sổ phải nói số THẬT đã
		// dịch, nếu không tổng delta sẽ không còn bằng used_amount.
		delta = usedAfter - used
	}

	if _, errLedger := tx.Exec(`
		INSERT INTO quota_ledger (key_package_id, key_id, request_id, action,
			delta, used_after, actor, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		in.KeyPackageID, in.KeyID, in.RequestID, in.Action,
		delta, usedAfter, in.Actor, nowMill); errLedger != nil {
		return 0, fmt.Errorf("ghi sổ hạn mức: %w", errLedger)
	}
	return usedAfter, nil
}

// applyUsed dịch used_amount. Trả về số đã xin dịch, hoặc ErrNoRoom khi câu
// cập nhật không chạm được hàng nào.
//
// vượtTrần chỉ đúng cho ActionUsage: phần dùng THẬT của một lượt đã phục vụ.
// Lượt ấy đã chạy và nhà cung cấp đã tính tiền, nên câu ghi không được từ chối
// vì trần hay vì trạng thái — từ chối ở đây là biến một lượt đã phục vụ thành
// một khoản không ai trả.
func applyUsed(tx *sql.Tx, keyPackageID string, delta, now int64, vượtTrần bool) (int64, error) {
	if delta == 0 {
		return 0, nil
	}
	if delta > 0 && vượtTrần {
		result, errExec := tx.Exec(`
			UPDATE key_packages
			SET used_amount = `+sqlUsedEffective+` + ?,
				used_cycle  = `+sqlCycleStart+`,
				updated_at  = ?
			WHERE id = ?`,
			concat(usedEffectiveArgs(now), delta, cycleStartArgs(now), now, keyPackageID)...)
		if errExec != nil {
			return 0, fmt.Errorf("cộng mức dùng: %w", errExec)
		}
		if errRow := requireOneRow(result, "cộng mức dùng"); errRow != nil {
			return 0, errRow
		}
		return delta, nil
	}
	if delta > 0 {
		// Vế `<phần đã dùng hiệu lực> + ? <= total_amount` nằm trong chính câu
		// cập nhật, nên hai request song song không cách nào cùng đẩy vượt trần:
		// câu thứ hai đơn giản là không khớp WHERE. Vế status = 'active' ở cùng
		// chỗ, vì một dòng đã tắt hay đã gỡ thì không được tiêu thêm.
		//
		// Phần đã dùng đọc qua sqlUsedEffective, và nhãn chu kỳ được đặt lại
		// TRONG CÙNG câu này. Nhờ vậy một dòng vừa bước sang cửa sổ mới tự về 0
		// đúng lúc nó bị trừ, không cần ai chạy lượt làm mới trước, và không có
		// khe nào giữa phép đọc và phép ghi để một request khác chen vào.
		result, errExec := tx.Exec(`
			UPDATE key_packages
			SET used_amount = `+sqlUsedEffective+` + ?,
				used_cycle  = `+sqlCycleStart+`,
				updated_at  = ?
			WHERE id = ? AND status = 'active'
			  AND (total_amount IS NULL OR `+sqlUsedEffective+` + ? <= total_amount)`,
			concat(usedEffectiveArgs(now), delta, cycleStartArgs(now), now,
				keyPackageID, usedEffectiveArgs(now), delta)...)
		if errExec != nil {
			return 0, fmt.Errorf("trừ hạn mức: %w", errExec)
		}
		affected, errRows := result.RowsAffected()
		if errRows != nil {
			return 0, fmt.Errorf("trừ hạn mức: đếm hàng đã đổi: %w", errRows)
		}
		if affected == 0 {
			return 0, ErrNoRoom
		}
		return delta, nil
	}

	// Hoàn hạn mức, kèm vế HỒI SINH trạng thái.
	//
	// Vế status là phần thiếu suốt bản trước. Phép trừ cắt phần giữ chỗ xuống
	// bằng ĐÚNG chỗ còn lại, nên một request ước lượng lớn hơn chỗ còn sẽ đẩy
	// used_amount chạm trần và MarkStates đóng dấu 'exhausted'. Lần chốt trả
	// lại phần không dùng — gói còn chỗ thật — nhưng dấu vẫn nằm đó, và mọi câu
	// lọc đều lọc status = 'active', nên gói chết vĩnh viễn dù còn chỗ.
	//
	// Chỉ mở lại 'exhausted' và 'awaiting_renewal', vì chúng là trạng thái DẪN
	// XUẤT từ used >= total; khi vế đó không còn đúng thì bỏ dấu mới là đúng.
	// 'disabled', 'removed', 'expired' là quyết định của admin hoặc của hạn
	// chót, không bao giờ bị chạm ở đây.
	//
	// MAX(used_amount - ?, 0) giữ CHECK (used_amount >= 0) an toàn kể cả khi
	// một lần hoàn về hai lần.
	//
	// Phần đã dùng ở đây cũng đọc qua cửa sổ đang chạy, nên một lượt hoàn cho
	// phần giữ chỗ của cửa sổ TRƯỚC không kéo cửa sổ hiện tại xuống âm: nó trừ
	// vào số 0 và bị MAX chặn lại. Đúng vậy, vì phần giữ chỗ ấy đã biến mất
	// cùng cửa sổ của nó.
	give := -delta
	result, errExec := tx.Exec(`
		UPDATE key_packages
		SET used_amount = MAX(`+sqlUsedEffective+` - ?, 0),
			used_cycle  = `+sqlCycleStart+`,
			status = CASE
				WHEN status IN ('exhausted','awaiting_renewal')
				 AND (total_amount IS NULL OR MAX(`+sqlUsedEffective+` - ?, 0) < total_amount)
				THEN 'active' ELSE status END,
			updated_at = ?
		WHERE id = ?`,
		concat(usedEffectiveArgs(now), give, cycleStartArgs(now),
			usedEffectiveArgs(now), give, now, keyPackageID)...)
	if errExec != nil {
		return 0, fmt.Errorf("hoàn hạn mức: %w", errExec)
	}
	if errRow := requireOneRow(result, "hoàn hạn mức"); errRow != nil {
		return 0, errRow
	}
	return delta, nil
}

// applyTotal nâng trần và mở lại dòng khi trần mới đã vượt phần đã dùng.
// applyTotal dịch trần lên hoặc xuống.
//
// Ba vế canh nằm TRONG câu lệnh chứ không đọc trước ghi sau, vì một phép đọc
// rồi ghi ở hai thời điểm khác nhau là chỗ hai lần dịch song song chen được vào
// nhau: trần không được âm, và trần mới không được thấp hơn phần đã dùng.
//
// Vế status đi CẢ HAI CHIỀU. Bản trước chỉ biết hồi sinh một dòng đã cạn khi
// trần tăng, vì lúc đó số nạp luôn dương. Trần giảm tới mức đã dùng mà trạng
// thái vẫn 'active' thì cổng vào sẽ nhận một dòng không còn chỗ.
func applyTotal(tx *sql.Tx, keyPackageID string, extra, now int64) error {
	result, errExec := tx.Exec(`
		UPDATE key_packages
		SET total_amount = total_amount + ?,
			status = CASE
				WHEN status IN ('exhausted','awaiting_renewal')
				 AND `+sqlUsedEffective+` < total_amount + ?
				THEN 'active'
				WHEN status = 'active'
				 AND `+sqlUsedEffective+` >= total_amount + ?
				THEN CASE quota_mode WHEN 'rolling' THEN 'awaiting_renewal' ELSE 'exhausted' END
				ELSE status END,
			updated_at = ?
		WHERE id = ? AND total_amount IS NOT NULL
		  AND total_amount + ? >= 0
		  AND total_amount + ? >= `+sqlUsedEffective+``,
		concat(extra, usedEffectiveArgs(now), extra, usedEffectiveArgs(now), extra,
			now, keyPackageID, extra, extra, usedEffectiveArgs(now))...)
	if errExec != nil {
		return fmt.Errorf("dịch trần: %w", errExec)
	}
	return requireOneRow(result, "dịch trần")
}

// ConsumeTx trừ amount vào một dòng hạn mức trong giao dịch của người gọi, và
// báo lại trừ được bao nhiêu.
//
// Ba điều nó canh:
//   - Dòng không ở trạng thái 'active' thì lấy 0 và không báo lỗi; người gọi
//     rơi xuống nhóm kế.
//   - Xin nhiều hơn phần còn trống thì cắt xuống bằng phần còn trống.
//   - Dòng không giới hạn thì cộng thẳng, không có trần nào để canh.
//
// Giao dịch bên ngoài làm cho cả nhóm nhiều dòng trừ trọn vẹn hoặc không trừ gì;
// còn việc hai request song song không vượt trần là do vế canh trong chính câu
// cập nhật của MoveQuota, chứ không do giao dịch.
func ConsumeTx(tx *sql.Tx, keyPackageID string, amount int64) (taken int64, err error) {
	return ConsumeTxAs(tx, MoveInput{
		KeyPackageID: keyPackageID,
		Action:       ActionHold,
		Delta:        amount,
	})
}

// ConsumeTxAs là ConsumeTx với đầy đủ lý do, mã request và người thực hiện, để
// dòng sổ nói được request nào đã tiêu số hạn mức đó.
func ConsumeTxAs(tx *sql.Tx, in MoveInput) (taken int64, err error) {
	if in.Delta <= 0 {
		return 0, nil
	}
	if !AffectsUsed(in.Action) {
		return 0, fmt.Errorf("trừ hạn mức: lý do %q không dịch phần đã dùng", in.Action)
	}
	var total sql.NullInt64
	var used int64
	var status string
	if errRow := tx.QueryRow(
		`SELECT total_amount, `+sqlUsedEffective+`, status FROM key_packages WHERE id = ?`,
		append(usedEffectiveArgs(store.Now()), in.KeyPackageID)...).
		Scan(&total, &used, &status); errRow != nil {
		if errors.Is(errRow, sql.ErrNoRows) {
			return 0, store.ErrNotFound
		}
		return 0, fmt.Errorf("đọc dòng hạn mức để trừ: %w", errRow)
	}
	if status != StatusActive {
		return 0, nil
	}
	want := in.Delta
	if total.Valid {
		room := total.Int64 - used
		if room <= 0 {
			return 0, nil
		}
		if want > room {
			want = room
		}
	}
	in.Delta = want
	if _, errMove := MoveQuota(tx, in); errMove != nil {
		if errors.Is(errMove, ErrNoRoom) {
			// Một người khác đã lấy mất chỗ giữa lúc đọc và lúc ghi. Không phải
			// lỗi: lấy 0 và để người gọi rơi xuống nhóm kế.
			return 0, nil
		}
		return 0, errMove
	}
	return want, nil
}

// ChargeTxAs cộng mức dùng thật vào một dòng, kể cả khi vượt trần. Xem
// ActionUsage. Action trong in bị bỏ qua: hàm này chỉ ghi đúng một lý do.
func ChargeTxAs(tx *sql.Tx, in MoveInput) error {
	if in.Delta <= 0 {
		return nil
	}
	in.Action = ActionUsage
	_, err := MoveQuota(tx, in)
	return err
}

// RefundTx hoàn amount vào một dòng hạn mức trong giao dịch của người gọi, kèm
// vế hồi sinh trạng thái. amount là số dương.
func RefundTx(tx *sql.Tx, keyPackageID string, amount int64) error {
	return RefundTxAs(tx, MoveInput{
		KeyPackageID: keyPackageID,
		Action:       ActionRefund,
		Delta:        amount,
	})
}

// RefundTxAs là RefundTx với đầy đủ lý do và mã request. Delta truyền vào là số
// dương, và hàm tự đổi dấu: người gọi nghĩ bằng "hoàn bao nhiêu", còn dấu là
// quy ước của sổ.
func RefundTxAs(tx *sql.Tx, in MoveInput) error {
	if in.Delta <= 0 {
		return nil
	}
	if !AffectsUsed(in.Action) {
		return fmt.Errorf("hoàn hạn mức: lý do %q không dịch phần đã dùng", in.Action)
	}
	in.Delta = -in.Delta
	_, errMove := MoveQuota(tx, in)
	return errMove
}

// Consume là ConsumeTx cho người gọi chưa ở trong giao dịch nào.
func Consume(db *store.DB, keyPackageID string, amount int64) (taken int64, err error) {
	errTx := db.Tx(func(tx *sql.Tx) error {
		var errConsume error
		taken, errConsume = ConsumeTx(tx, keyPackageID, amount)
		return errConsume
	})
	if errTx != nil {
		return 0, errTx
	}
	return taken, nil
}

// Refund là RefundTx cho người gọi chưa ở trong giao dịch nào.
func Refund(db *store.DB, keyPackageID string, amount int64) error {
	return db.Tx(func(tx *sql.Tx) error {
		return RefundTx(tx, keyPackageID, amount)
	})
}

// LedgerEntry là một dòng sổ hạn mức.
type LedgerEntry struct {
	ID           int64
	KeyPackageID string
	KeyID        string
	RequestID    string
	Action       string
	Delta        int64
	UsedAfter    int64
	Actor        string
	CreatedAt    int64
}

// Ledger đọc sổ của một dòng hạn mức, mới nhất trước. limit <= 0 là đọc hết.
func Ledger(db *store.DB, keyPackageID string, limit int) ([]LedgerEntry, error) {
	query := `SELECT id, key_package_id, key_id, request_id, action, delta,
			used_after, actor, created_at
		FROM quota_ledger WHERE key_package_id = ? ORDER BY id DESC`
	args := []any{keyPackageID}
	if limit > 0 {
		query += ` LIMIT ?`
		args = append(args, limit)
	}
	rows, errQuery := db.SQL().Query(query, args...)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc sổ hạn mức: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]LedgerEntry, 0, 16)
	for rows.Next() {
		var e LedgerEntry
		if errScan := rows.Scan(&e.ID, &e.KeyPackageID, &e.KeyID, &e.RequestID,
			&e.Action, &e.Delta, &e.UsedAfter, &e.Actor, &e.CreatedAt); errScan != nil {
			return nil, fmt.Errorf("đọc hàng sổ hạn mức: %w", errScan)
		}
		out = append(out, e)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt sổ hạn mức: %w", errRows)
	}
	return out, nil
}
