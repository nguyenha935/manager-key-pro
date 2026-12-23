package plans

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Vòng đời gói: MỘT cơ chế chung cho mọi gói.
//
// Luật người vận hành chốt, và cả ba nhánh dùng chung đúng một đường đi để không sinh
// bug ngầm:
//
//	ẩn gói   → ngừng bán, và xám trên key ĐANG GIỮ nó, nhưng grant còn dùng
//	           được VẪN CHẠY tới khi cạn. Ẩn là ngừng bán, không phải cắt
//	           ngay thứ khách đã trả tiền.
//	sửa gói  → đổi NỘI DUNG (giá, thời hạn, dòng hạn mức, credential, model,
//	           rate limit, preset key) tính là GÓI MỚI: gói cũ nghỉ bán, gói
//	           mới ra đời trỏ về nó. Đây chỉ là đường tắt của "xoá gói cũ,
//	           tạo gói mới", nên cùng một cơ chế. Đổi phần TRƯNG BÀY (tên, mô
//	           tả, hiện trên trang user, điều kiện bán) thì sửa tại chỗ: bắt
//	           tạo gói mới chỉ để bật tắt hiển thị là vô lý (người vận hành chốt
//	           2026-10-05).
//	admin xoá → grant ĐÃ XÁM xoá ngay; grant còn dùng được thì dùng hết mới
//	           tự xoá; hàng packages mất CUỐI CÙNG.
//
// Hệ quả lớn nhất của "sửa là tạo mới": NỘI DUNG GÓI BẤT BIẾN. Nhờ đó grant
// chỉ cần trỏ package_id và đọc thẳng package_credentials, không cần bảng ảnh
// chụp, và bài toán "khách mới nhận hạn mức khác quầy đang rao" không tồn tại.

// sqlNhómXám là các group_id của MỘT gói (tham số: mã gói) không còn phục vụ
// được lượt nào. Lượt quét xoá đúng những nhóm này, và hộp xoá đếm bằng cùng
// câu ấy, nên con số hứa với người vận hành là con số bị xoá.
//
// Xét theo CẢ NHÓM, không theo từng dòng: xoá riêng dòng đang chặn thì grant
// phục vụ tiếp bằng các dòng còn lại, tức gỡ luôn cái trần đã cạn. Một nhóm là
// xám khi:
//
//   - một DÒNG CHUNG (không phạm vi model, không phạm vi nguồn) đã cạn hay hết
//     hạn: dòng ấy chặn mọi lượt. Dòng có phạm vi chỉ chặn phần của nó. Dòng đã
//     tắt hay đã gỡ không canh lượt nào (xem Group.hiệuLực), nên không chặn;
//   - hoặc không còn dòng nào dùng được.
//
// awaiting_renewal KHÔNG phải xám, và đó là điểm dễ sai nhất: dòng rolling chờ
// gia hạn sẽ sống lại ở chu kỳ sau, nên xoá nó là xoá một thứ còn hạn.
const sqlNhómXám = `
	SELECT g.group_id FROM key_packages g WHERE g.package_id = ?
	 GROUP BY g.group_id
	HAVING SUM(CASE WHEN g.status IN ('expired', 'exhausted')
	                 AND g.scope_models = '' AND g.scope_refs = '' THEN 1 ELSE 0 END) > 0
	    OR SUM(CASE WHEN g.status IN ('expired', 'exhausted', 'removed', 'disabled')
	                THEN 0 ELSE 1 END) = 0`

// RetirePackage cho một gói NGHỈ BÁN.
//
// Đặt cả retired_at và visible = 0: retired_at là mốc để đọc lịch sử và để
// trang quản trị biết vì sao gói rời quầy, còn visible = 0 là thứ đường bán
// đang đọc. Giữ cả hai để không phải sửa mọi câu truy vấn đang có.
//
// Không làm gì nếu gói đã nghỉ bán: gọi lại lần nữa không được đổi mốc, vì mốc
// đầu tiên mới là lúc nó thật sự rời quầy.
func RetirePackage(db *store.DB, id string, at int64) error {
	if id == "" {
		return fmt.Errorf("cho gói nghỉ bán: thiếu mã gói")
	}
	if at == 0 {
		at = store.Now()
	}
	if _, err := db.SQL().Exec(
		`UPDATE packages SET retired_at = ?, visible = 0 WHERE id = ? AND retired_at = 0`,
		at, id); err != nil {
		return fmt.Errorf("cho gói %s nghỉ bán: %w", id, err)
	}
	return nil
}

// ValidateOffer canh trọn một gói sắp lên quầy: phần thân, các dòng hạn mức và tập
// credential. Gói không có dòng nào thì quầy vẫn bày mà lần mua nào cũng bị từ chối,
// nên phải có ít nhất một dòng.
func ValidateOffer(p Package, windows []Window, creds []Credential) error {
	if err := ValidatePackage(p); err != nil {
		return err
	}
	if len(windows) == 0 {
		return fmt.Errorf("gói phải có ít nhất một dòng hạn mức")
	}
	if err := ValidateWindows(windows); err != nil {
		return err
	}
	return ValidateCredentials(creds)
}

// CreateOffer tạo một gói trọn vẹn: hàng gói, các dòng hạn mức và tập
// credential trong MỘT giao dịch. Đứt giữa chừng thì không còn gì nằm lại, nên
// quầy không bao giờ bày một gói không mua được.
func CreateOffer(db *store.DB, p Package, windows []Window, creds []Credential) (Package, error) {
	var mới Package
	err := db.Tx(func(tx *sql.Tx) error {
		tạo, errCreate := createOfferTx(tx, p, windows, creds)
		mới = tạo
		return errCreate
	})
	if err != nil {
		return Package{}, err
	}
	return mới, nil
}

func createOfferTx(tx *sql.Tx, p Package, windows []Window, creds []Credential) (Package, error) {
	if errValid := ValidateOffer(p, windows, creds); errValid != nil {
		return Package{}, errValid
	}
	mới, errCreate := CreatePackageTx(tx, p)
	if errCreate != nil {
		return Package{}, errCreate
	}
	if errWindows := ReplaceWindowsTx(tx, mới.ID, windows); errWindows != nil {
		return Package{}, errWindows
	}
	if errCreds := ReplaceCredentialsTx(tx, mới.ID, creds); errCreds != nil {
		return Package{}, errCreds
	}
	return mới, nil
}

// ReplacePackage là phép SỬA GÓI: gói cũ nghỉ bán, gói mới ra đời trỏ về nó.
//
// Cả bốn việc nằm trong MỘT giao dịch, vì mỗi thứ tự đứt đoạn đều để lại một
// trạng thái sai đọc được từ ngoài: gói cũ nghỉ bán mà không có gói thay, hoặc
// gói mới lên quầy mà không có dòng hạn mức, hoặc hai gói cùng bán một thứ.
func ReplacePackage(db *store.DB, oldID string, p Package,
	windows []Window, creds []Credential) (Package, error) {
	if oldID == "" {
		return Package{}, fmt.Errorf("sửa gói: thiếu mã gói cũ")
	}
	at := store.Now()
	var mới Package
	err := db.Tx(func(tx *sql.Tx) error {
		if _, errGet := GetPackageTx(tx, oldID); errGet != nil {
			return errGet
		}
		if _, errRetire := tx.Exec(
			`UPDATE packages SET retired_at = ?, visible = 0 WHERE id = ? AND retired_at = 0`,
			at, oldID); errRetire != nil {
			return fmt.Errorf("cho gói cũ nghỉ bán: %w", errRetire)
		}
		// Gói mới KHÔNG mang mã của gói cũ, và KHÔNG thừa hưởng vòng đời của
		// nó: nó là một gói mới, chỉ trỏ về gói cũ để đọc được lịch sử một dòng
		// sản phẩm.
		p.ID = ""
		p.ReplacesID = oldID
		p.RetiredAt = 0
		p.PurgeAt = 0
		p.CreatedAt = at
		tạo, errCreate := createOfferTx(tx, p, windows, creds)
		mới = tạo
		return errCreate
	})
	if err != nil {
		return Package{}, err
	}
	return mới, nil
}

// SameOffer báo hai bản của một gói có CÙNG NỘI DUNG, tức cùng một lời chào
// hàng: người mua trước và người mua sau nhận đúng một thứ.
//
// Nội dung là mọi thứ quyết định người mua nhận gì: giá, thời hạn, rate limit,
// model cho phép, preset gieo vào key, dòng hạn mức và tập credential kèm trần.
// Phần trưng bày (tên, mô tả, hiện trên trang user, ba điều kiện bán) KHÔNG
// nằm trong phép so: đổi chúng không đổi thứ ai đã mua hay sẽ mua.
//
// So theo TẬP, không theo thứ tự: màn hình gửi lại các dòng theo thứ tự nó
// vẽ, và một lần đổi thứ tự không phải một gói khác.
func SameOffer(old Package, oldWindows []Window, oldCreds []Credential,
	p Package, windows []Window, creds []Credential) bool {
	if old.PriceCredit != p.PriceCredit || old.DurationDays != p.DurationDays ||
		old.RPM != p.RPM || old.LogMode != p.LogMode || old.BindingMode != p.BindingMode ||
		old.BindingStrategy != p.BindingStrategy || old.OverflowToWallet != p.OverflowToWallet {
		return false
	}
	return slices.Equal(tậpChuỗi(old.AllowedModels), tậpChuỗi(p.AllowedModels)) &&
		slices.Equal(tậpChuỗi(old.IPAllowlist), tậpChuỗi(p.IPAllowlist)) &&
		slices.Equal(NormalizeScopeModels(old.AllowedRefs), NormalizeScopeModels(p.AllowedRefs)) &&
		slices.Equal(dấuDòng(oldWindows), dấuDòng(windows)) &&
		slices.Equal(dấuCredential(oldCreds), dấuCredential(creds))
}

func tậpChuỗi(list []string) []string {
	out := make([]string, 0, len(list))
	for _, s := range list {
		out = append(out, strings.TrimSpace(s))
	}
	slices.Sort(out)
	return out
}

func dấuDòng(windows []Window) []string {
	out := make([]string, 0, len(windows))
	for _, w := range windows {
		trần := "vô hạn"
		if w.TotalAmount != nil {
			trần = fmt.Sprint(*w.TotalAmount)
		}
		out = append(out, fmt.Sprintf("%s|%d|%s|%s|%s", w.Dimension, w.WindowHours, trần,
			strings.Join(NormalizeScopeModels(w.ScopeModels), ","),
			strings.Join(NormalizeScopeModels(w.ScopeRefs), ",")))
	}
	slices.Sort(out)
	return out
}

func dấuCredential(creds []Credential) []string {
	out := make([]string, 0, len(creds))
	for _, c := range creds {
		out = append(out, fmt.Sprintf("%s|%s|%d|%d|%s", strings.TrimSpace(c.AccountRef),
			c.CapDimension, c.CapAmount, c.CapWindowHours, NormalizeScope(c.CapScope)))
	}
	slices.Sort(out)
	return out
}

// UpdateListing sửa TẠI CHỖ phần trưng bày của một gói đang bán: tên, mô tả,
// hiện trên trang user, và ba điều kiện bán. Mã gói giữ nguyên, nên key đã mua
// không đổi gì, và gói không sinh bản sao nào.
//
// Chỉ gói còn đang bán: gói đã nghỉ bán hay đang chờ xoá thì bật hiển thị cho
// nó là đưa một gói chết trở lại quầy.
func UpdateListing(db *store.DB, id string, p Package) error {
	if id == "" {
		return fmt.Errorf("sửa gói: thiếu mã gói")
	}
	if errValid := ValidatePackage(p); errValid != nil {
		return errValid
	}
	visible := 0
	if p.Visible {
		visible = 1
	}
	var maxPerUser, stockTotal any
	if p.MaxPerUser != nil {
		maxPerUser = *p.MaxPerUser
	}
	if p.StockTotal != nil {
		stockTotal = *p.StockTotal
	}
	result, errExec := db.SQL().Exec(`
		UPDATE packages
		SET name = ?, description = ?, visible = ?,
			max_per_user = ?, stock_total = ?, sell_until = ?
		WHERE id = ? AND retired_at = 0 AND purge_at = 0`,
		p.Name, p.Description, visible, maxPerUser, stockTotal, p.SellUntil, id)
	if errExec != nil {
		return fmt.Errorf("sửa gói %s: %w", id, errExec)
	}
	return requireOneRow(result, "sửa gói")
}

// MarkPurge là lúc admin bấm XOÁ.
//
// Nó KHÔNG xoá hàng packages ngay, và đó là toàn bộ điểm của xoá hai pha: một
// grant còn hạn mức vẫn phải đọc được nội dung gói của nó tới khi cạn. Hàng
// packages là thứ mất CUỐI CÙNG.
func MarkPurge(db *store.DB, id string, at int64) error {
	if id == "" {
		return fmt.Errorf("xoá gói: thiếu mã gói")
	}
	if at == 0 {
		at = store.Now()
	}
	return db.Tx(func(tx *sql.Tx) error {
		đánhDấu, err := tx.Exec(
			`UPDATE packages SET retired_at = CASE WHEN retired_at = 0 THEN ? ELSE retired_at END,
			        purge_at = ?, visible = 0 WHERE id = ?`,
			at, at, id)
		if err != nil {
			return fmt.Errorf("đánh dấu xoá gói %s: %w", id, err)
		}
		if err := requireOneRow(đánhDấu, "đánh dấu xoá gói"); err != nil {
			return err
		}
		// Báo cho màn hình rằng grant dùng hết là mất. Không đụng tới hạn mức của
		// nó, vì khách đã trả tiền cho phần ấy. Grant đã xám thì lượt quét ngay
		// dưới đây xoá luôn.
		if _, err := tx.Exec(
			`UPDATE key_packages SET purge_on_exhaust = 1, updated_at = ?
			 WHERE package_id = ?`, at, id); err != nil {
			return fmt.Errorf("đánh dấu grant tự xoá: %w", err)
		}
		return quétMộtGói(tx, id)
	})
}

// SweepPurged đi hết những gói đang chờ xoá và dọn phần đã đủ điều kiện.
//
// Trả về số HÀNG PACKAGES đã mất, để người gọi ghi log được một con số thay vì
// một câu chung chung.
func SweepPurged(db *store.DB) (int, error) {
	var đãXoá int
	err := db.Tx(func(tx *sql.Tx) error {
		rows, errRows := tx.Query(`SELECT id FROM packages WHERE purge_at > 0`)
		if errRows != nil {
			return fmt.Errorf("đọc gói đang chờ xoá: %w", errRows)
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
			mất, errSweep := quétMộtGóiĐếm(tx, id)
			if errSweep != nil {
				return errSweep
			}
			đãXoá += mất
		}
		return nil
	})
	return đãXoá, err
}

func quétMộtGói(tx *sql.Tx, id string) error {
	_, err := quétMộtGóiĐếm(tx, id)
	return err
}

// quétMộtGóiĐếm dọn một gói đang chờ xoá. Trả 1 nếu hàng packages đã mất.
//
// BỎ QUA grant còn hold đang mở: gói đã nhận lượt ấy vào thì gói phải trả cho nó.
// Xoá grant giữa chừng là lượt đang bay chốt vào ví của khách, hoặc thành khoản
// không thu được. Lượt cuối cùng chốt xong thì chính nó quét lại (xem settle).
//
// Hỏi theo holds.group_id chứ không qua hold_lines: cổng nhận chỉ ghi hàng giữ chỗ
// và không giữ trước hạn mức nào, nên hold_lines trống với mọi lượt gói hiện nay.
func quétMộtGóiĐếm(tx *sql.Tx, id string) (int, error) {
	// KHÔNG lọc theo purge_on_exhaust: hàm này chỉ chạy cho gói đang chờ xoá, và
	// bản trước không đánh cờ ấy lên dòng đã xám từ trước, nên lọc theo nó là để
	// gói nằm mãi ở "đang chờ xoá".
	if _, err := tx.Exec(`
		DELETE FROM key_packages
		 WHERE package_id = ? AND group_id IN (`+sqlNhómXám+`)
		   AND NOT EXISTS (
		     SELECT 1 FROM holds h
		      WHERE h.group_id = key_packages.group_id AND h.status = 'open')`,
		id, id); err != nil {
		return 0, fmt.Errorf("xoá grant đã xám của gói %s: %w", id, err)
	}
	var còn int
	if err := tx.QueryRow(
		`SELECT COUNT(*) FROM key_packages WHERE package_id = ?`, id).Scan(&còn); err != nil {
		return 0, fmt.Errorf("đếm grant còn lại của gói %s: %w", id, err)
	}
	if còn > 0 {
		return 0, nil
	}
	res, errDel := tx.Exec(`DELETE FROM packages WHERE id = ? AND purge_at > 0`, id)
	if errDel != nil {
		return 0, fmt.Errorf("xoá hàng gói %s: %w", id, errDel)
	}
	n, errRows := res.RowsAffected()
	if errRows != nil {
		return 0, fmt.Errorf("đếm hàng gói đã xoá: %w", errRows)
	}
	return int(n), nil
}

// GrantCounts đếm dòng hạn mức đang gắn trên key của một gói, chia làm dòng
// thuộc grant còn phục vụ và dòng thuộc grant đã xám.
//
// Hai con số này là thứ màn hình cần để nói ĐÚNG hậu quả của nút xoá: bao
// nhiêu mất ngay, bao nhiêu còn chạy tới khi cạn. Một câu chung chung ở chỗ đó
// là một câu người vận hành không kiểm được.
func GrantCounts(db *store.DB, packageID string) (sống int, xám int, err error) {
	if packageID == "" {
		return 0, 0, nil
	}
	if errScan := db.SQL().QueryRow(`
		SELECT COUNT(*) - COUNT(x.group_id), COUNT(x.group_id)
		  FROM key_packages kp LEFT JOIN (`+sqlNhómXám+`) x ON x.group_id = kp.group_id
		 WHERE kp.package_id = ?`, packageID, packageID).Scan(&sống, &xám); errScan != nil {
		return 0, 0, fmt.Errorf("đếm grant của gói %s: %w", packageID, errScan)
	}
	return sống, xám, nil
}
