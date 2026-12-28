package pricing

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Xuất xứ của một hàng trong bảng tên gọi khác.
const (
	// AliasAdmin là hàng người vận hành tự khai. Nó luôn thắng hàng tự map.
	AliasAdmin = "admin"
	// AliasAuto là hàng lượt quét sinh ra.
	AliasAuto = "auto"
	// AliasBlocked là BIA MỘ: người vận hành đã bỏ một hàng tự map, và lượt
	// quét sau không được dựng lại đúng hàng vừa bị bỏ.
	//
	// Bia mộ mang đích rỗng, và phép tra giá đã bỏ qua đích rỗng sẵn, nên nó
	// không cần một nhánh nào riêng trong Resolve.
	AliasBlocked = "blocked"
)

// SweepReport là kết quả một lượt quét.
type SweepReport struct {
	// Added là các phép map vừa ghi hoặc vừa cập nhật.
	Added []AutoMatch `json:"added,omitempty"`
	// Cleared là các hàng tự map vừa bị bỏ vì không còn đúng.
	Cleared []string `json:"cleared,omitempty"`
	// Skipped là các model không tìm được ứng viên nào; chúng đi đường miễn phí.
	Skipped []string `json:"skipped,omitempty"`
}

// SweepAutoAlias soát lại mọi hàng tự map rồi bổ sung hàng mới.
//
// Chạy ở CUỐI một lượt đồng bộ giá, vì đó là thời điểm duy nhất hồ ứng viên
// đổi, tức thời điểm duy nhất một phép map có thể trở nên khả thi hoặc trở nên
// sai. Nó không nằm trên đường request.
func SweepAutoAlias(db *store.DB) (SweepReport, error) {
	var report SweepReport
	if db == nil {
		return report, fmt.Errorf("quét tên gọi khác: chưa có kết nối cơ sở dữ liệu")
	}

	existing, errList := autoAliases(db)
	if errList != nil {
		return report, errList
	}
	pool, errPool := LoadPool(db)
	if errPool != nil {
		return report, errPool
	}
	// Bước dọn chạy TRƯỚC bước thêm, và bước dọn đầu tiên là bước quan trọng
	// nhất của cả hàm.
	for _, row := range existing {
		reason, drop := staleReason(db, row)
		if !drop {
			// Hàng còn giá nhưng phép khớp hôm nay có thể chọn đích khác: luật khớp
			// đã sửa, hoặc hồ đã có ứng viên tốt hơn. Model giải được giá qua hàng
			// này nên không bao giờ vào lại danh sách cần map bên dưới, và model
			// chưa ai gọi thì không có trong danh sách ấy ngay từ đầu. Vì vậy phải
			// GHI ĐÈ đích tại đây; xoá rồi trông vào bước thêm là để model ấy đi
			// đường miễn phí.
			match, ok := AutoMatchIn(db, pool, row.alias)
			if ok && match.Target == row.target {
				continue
			}
			if ok {
				if _, errWrite := writeAutoAlias(db, match); errWrite != nil {
					return report, errWrite
				}
				report.Added = append(report.Added, match)
				continue
			}
			reason = "không còn ứng viên đủ an toàn"
		}
		if _, errDel := db.SQL().Exec(
			`DELETE FROM pricing_alias WHERE alias = ? AND origin = ?`, row.alias, AliasAuto); errDel != nil {
			return report, fmt.Errorf("bỏ tên gọi khác tự map %q: %w", row.alias, errDel)
		}
		report.Cleared = append(report.Cleared, row.alias+" ("+reason+")")
	}

	wanted, errWanted := unresolvedModels(db)
	if errWanted != nil {
		return report, errWanted
	}
	if len(wanted) == 0 {
		return report, nil
	}
	for _, model := range wanted {
		match, ok := AutoMatchIn(db, pool, model)
		if !ok {
			report.Skipped = append(report.Skipped, model)
			continue
		}
		written, errWrite := writeAutoAlias(db, match)
		if errWrite != nil {
			return report, errWrite
		}
		if written {
			report.Added = append(report.Added, match)
		}
	}
	return report, nil
}

// aliasRow là một hàng tự map đang có.
type autoAliasRow struct {
	alias  string
	target string
}

func autoAliases(db *store.DB) ([]autoAliasRow, error) {
	rows, errQuery := db.SQL().Query(
		`SELECT alias, target FROM pricing_alias WHERE origin = ? ORDER BY alias`, AliasAuto)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc tên gọi khác tự map: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]autoAliasRow, 0, 8)
	for rows.Next() {
		var r autoAliasRow
		if errScan := rows.Scan(&r.alias, &r.target); errScan != nil {
			return nil, fmt.Errorf("đọc hàng tự map: %w", errScan)
		}
		out = append(out, r)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt tên gọi khác tự map: %w", errRows)
	}
	return out, nil
}

// staleReason cho biết một hàng tự map có còn đúng không.
//
// Hai lý do bỏ, và lý do thứ nhất là thứ giữ cho phép đoán không che mất sự
// thật: nếu model đó nay tự giải được giá khi KHÔNG có hàng alias, thì hàng
// alias đang đứng chắn trước một giá thật vừa được nguồn niêm yết. Bảng tên gọi
// khác được hỏi trước mọi bảng giá, nên phép che ấy là vĩnh viễn nếu không dọn.
func staleReason(db *store.DB, row autoAliasRow) (string, bool) {
	if isCombo(db, row.alias) {
		return "là tên một combo", true
	}
	if _, err := Resolve(db, row.target); err != nil {
		return "đích không còn giá", true
	}
	if resolvesWithoutAlias(db, row.alias) {
		return "đã có giá thật", true
	}
	return "", false
}

func isCombo(db *store.DB, name string) bool {
	var found int
	return db.SQL().QueryRow(`SELECT 1 FROM combos WHERE alias_key = lower(?)`, name).Scan(&found) == nil
}

// resolvesWithoutAlias giải giá một tên mà bỏ qua bảng tên gọi khác.
func resolvesWithoutAlias(db *store.DB, model string) bool {
	for _, name := range Candidates(Canonical(model)) {
		// Hàng admin chỉ sửa vài ô không phải một bảng giá: coi nó là "đã có giá
		// thật" sẽ làm lượt quét bỏ tên gọi khác của một model không có giá nào, và
		// model ấy rơi thẳng xuống phục vụ miễn phí.
		if _, ok := ownPrice(db.SQL(), name); ok {
			return true
		}
	}
	return false
}

// ReleaseAlias bỏ tên gọi khác của một model vừa có ĐỦ giá riêng, trong cùng giao
// dịch với lần lưu giá, và trả tên đích vừa bỏ.
//
// Bảng tên gọi khác được hỏi TRƯỚC bảng giá admin, nên một hàng còn sót lại sẽ
// che đúng cái giá vừa lưu: phép tra đi tiếp sang model đích và trả giá của model
// kia. Lượt quét đã có bước dọn cho chuyện này, nhưng nó chỉ chạy lúc đồng bộ giá,
// tức mỗi 6 giờ; giữa hai lượt, giá vừa đặt không có hiệu lực mà màn hình vẫn báo
// đã lưu.
//
// Hàng admin CHƯA đủ giá thì giữ nguyên tên gọi khác: đích của nó chính là nơi
// cấp các ô để trống, bỏ đi là model hết giá và được phục vụ miễn phí.
//
// Xoá thẳng chứ không để bia mộ: bia mộ để chặn lượt quét dựng lại hàng vừa bỏ,
// mà model đã có giá riêng thì nó không còn nằm trong danh sách model cần map nữa.
// Để bia mộ sẽ chặn luôn phép tự map về sau nếu người vận hành bỏ giá.
func ReleaseAlias(tx *sql.Tx, model string) (string, error) {
	name := Canonical(model)
	if admin, ok := adminRow(tx, name); !ok || !admin.full {
		return "", nil
	}
	target, errTarget := aliasTarget(tx, name)
	if errTarget != nil {
		return "", fmt.Errorf("đọc tên gọi khác của %s: %w", name, errTarget)
	}
	if _, errDel := tx.Exec(`DELETE FROM pricing_alias WHERE alias = ?`, name); errDel != nil {
		return "", fmt.Errorf("bỏ tên gọi khác của %s: %w", name, errDel)
	}
	return target, nil
}

// unresolvedModels liệt kê model cần map: máy chủ đang phục vụ, hoặc đã có
// request hỏi tới, mà vẫn chưa giải được giá. Combo, của MKP hay của
// model-router, không cần giá: tiền của nó tính theo model đã phục vụ.
func unresolvedModels(db *store.DB) ([]string, error) {
	rows, errQuery := db.SQL().Query(`
		SELECT model FROM (SELECT model FROM host_models WHERE owned_by <> 'model-router' UNION SELECT model FROM unpriced_models) m
		 WHERE NOT EXISTS (SELECT 1 FROM combos WHERE alias_key = lower(m.model))`)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc model cần map: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()

	seen := map[string]bool{}
	names := make([]string, 0, 16)
	for rows.Next() {
		var model string
		if errScan := rows.Scan(&model); errScan != nil {
			return nil, fmt.Errorf("đọc hàng model cần map: %w", errScan)
		}
		name := Canonical(model)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, name)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt model cần map: %w", errRows)
	}
	// Resolve xin thêm kết nối của hồ, nên chỉ gọi khi câu đọc trên đã trả kết
	// nối của nó (cùng lý do với usage.GroupRows).
	_ = rows.Close()
	if own, errOwn := store.OwnServedModels(db); errOwn == nil {
		for _, om := range own {
			name := Canonical(om.Model)
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			names = append(names, name)
		}
	}
	out := make([]string, 0, len(names))
	for _, name := range names {
		if _, err := Resolve(db, name); err == nil {
			continue
		} else if !errors.Is(err, ErrUnpriced) {
			return nil, fmt.Errorf("giải giá %q: %w", name, err)
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

// writeAutoAlias ghi một hàng tự map, và KHÔNG bao giờ đè lên quyết định của
// người vận hành.
//
// Mệnh đề WHERE trên nhánh xung đột là toàn bộ luật "admin thắng": một hàng
// admin hay một bia mộ đều không khớp, nên câu ghi lặng lẽ không làm gì.
//
// Khoá là TÊN ĐẦY ĐỦ đã chuẩn hoá, không bao giờ là tên đã cắt hậu tố. Ghi dưới
// tên đã cắt thì mọi biến thể cùng gốc đều bị hàng này hút vào và mất giá riêng
// của chúng, vì phép tra giá hỏi tên gọi khác theo TỪNG tên đã nới.
func writeAutoAlias(db *store.DB, match AutoMatch) (bool, error) {
	reason, errJSON := json.Marshal(match)
	if errJSON != nil {
		return false, fmt.Errorf("đóng gói lý do tự map: %w", errJSON)
	}
	result, errExec := db.SQL().Exec(`
		INSERT INTO pricing_alias (alias, target, note, origin, auto_reason, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(alias) DO UPDATE
		   SET target      = excluded.target,
		       note        = excluded.note,
		       auto_reason = excluded.auto_reason,
		       updated_at  = excluded.updated_at
		 WHERE pricing_alias.origin = ?`,
		match.Model, match.Target, match.Reason(), AliasAuto, string(reason), store.Now(), AliasAuto)
	if errExec != nil {
		return false, fmt.Errorf("ghi tên gọi khác tự map %q: %w", match.Model, errExec)
	}
	affected, errRows := result.RowsAffected()
	if errRows != nil {
		return false, fmt.Errorf("đếm hàng tự map đã ghi: %w", errRows)
	}
	return affected > 0, nil
}

// BlockAlias bỏ một hàng tên gọi khác, và hàng đã bỏ thì không quay lại.
//
// Để lại BIA MỘ khi lượt quét sẽ dựng lại đúng tên ấy: lượt quét sau chạy trên
// cùng dữ liệu tính ra đúng phép map vừa bị bỏ, và dựng lại nó là làm quyết định
// của người vận hành thành vô nghĩa.
//
// Câu hỏi là "lượt quét có dựng lại không", không phải "hàng này xuất xứ gì".
// Bản trước chỉ nhìn xuất xứ hiện tại, nên một hàng tự map người vận hành đã
// sửa (sửa là nâng xuất xứ thành admin) bị xoá hẳn khi bỏ, và lượt đồng bộ kế
// dựng lại đúng phép map vừa bỏ. Hàng tự khai cho một tên lượt quét không map
// được thì vẫn xoá hẳn: bia mộ ở đó không chặn được gì hôm nay, chỉ chặn phép
// tự map về sau.
//
// Trả về false khi không có hàng nào mang tên ấy. Bia mộ cũng tính là không có:
// màn hình không liệt kê nó, và xoá nó đi là mở đường cho lượt quét dựng lại.
func BlockAlias(db *store.DB, alias string) (bool, error) {
	canonical := Canonical(alias)
	if canonical == "" {
		return false, fmt.Errorf("bỏ tên gọi khác: tên rỗng")
	}
	var origin string
	errRow := db.SQL().QueryRow(
		`SELECT origin FROM pricing_alias WHERE alias = ?`, canonical).Scan(&origin)
	if errors.Is(errRow, sql.ErrNoRows) {
		return false, nil
	}
	if errRow != nil {
		return false, fmt.Errorf("đọc tên gọi khác %q: %w", canonical, errRow)
	}
	if origin == AliasBlocked {
		return false, nil
	}
	if origin != AliasAuto {
		again, errAgain := sweepWouldMap(db, canonical)
		if errAgain != nil {
			return false, errAgain
		}
		if !again {
			if _, errDel := db.SQL().Exec(
				`DELETE FROM pricing_alias WHERE alias = ?`, canonical); errDel != nil {
				return false, fmt.Errorf("xoá tên gọi khác %q: %w", canonical, errDel)
			}
			return true, nil
		}
	}
	if _, errExec := db.SQL().Exec(`
		UPDATE pricing_alias
		   SET target = '', origin = ?, auto_reason = '',
		       note = 'người vận hành đã bỏ phép tự map', updated_at = ?
		 WHERE alias = ?`, AliasBlocked, store.Now(), canonical); errExec != nil {
		return false, fmt.Errorf("dựng bia mộ cho %q: %w", canonical, errExec)
	}
	return true, nil
}

// sweepWouldMap trả lời câu lượt quét sẽ hỏi khi tên này không còn hàng nào:
// nó chưa có giá riêng, và có một ứng viên đủ an toàn. Hỏi bằng chính
// AutoMatchIn của lượt quét chứ không tự suy lại luật khớp, để hai nơi không
// bao giờ trả lời khác nhau.
func sweepWouldMap(db *store.DB, name string) (bool, error) {
	if resolvesWithoutAlias(db, name) {
		return false, nil
	}
	pool, errPool := LoadPool(db)
	if errPool != nil {
		return false, errPool
	}
	_, ok := AutoMatchIn(db, pool, name)
	return ok, nil
}
