package money

import (
	"database/sql"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
)

// HoldInput là mọi thứ cần để giữ chỗ cho một request.
type HoldInput struct {
	RequestID string
	KeyID     string
	UserID    string
	Model     string
	// Requested là tên model khách gọi. Phạm vi model của dòng khớp khi tên
	// khách gọi HOẶC tên đã giải (Model) khớp, như gate model của gói.
	Requested string
	// Price là đơn giá đã giải tại cửa vào. Nó được chụp lại vào hàng giữ chỗ
	// và không bao giờ tra lại: sửa bảng giá giữa chừng không được làm đổi con
	// số của một request đang chạy.
	Price pricing.Resolved
	// Multiplier là hệ số giá của key. Nó nhân vào phần hold đo bằng tiền và
	// bằng token, đúng như lần tính lúc chốt, và đi vào ảnh chụp cùng cột
	// key_multiplier của hàng giữ chỗ.
	//
	// Chỉ có tầng key ở đây, và đó là tất cả những gì biết được lúc nhận
	// request: máy chủ chưa chọn credential nên chưa có nhà cung cấp nào để
	// tra. Tiền thật tính lại lúc chốt, khi đã biết đủ ba phạm vi.
	Multiplier float64
	// OverflowToWallet: khi mọi nhóm gói đều cạn, tính tiếp vào ví hay dừng.
	OverflowToWallet bool

	// GroupAllowed là CỔNG CỦA LỚP GÓI, do người gọi cài. nil nghĩa mọi nhóm
	// đều được xét, đúng hành vi trước đây.
	//
	// Vì sao là một hàm truyền vào chứ không là phép kiểm viết thẳng ở đây:
	// gói là LỚP TRÊN của key, và luật của lớp ấy hỏi những thứ gói này không
	// được biết — credential còn sống trong danh mục không, gói đã nghỉ bán
	// chưa, model có qua gate của gói không. Gói money chỉ biết tiền. Người
	// gọi ở tầng trên trả lời, money vẫn là nơi DUY NHẤT ghi sổ.
	//
	// Nhóm bị cổng từ chối được BỎ QUA y như nhóm đã cạn, nên chuỗi gói vẫn
	// chạy tiếp sang nhóm kế. Đó là hành vi người vận hành chốt: không qua được gói này
	// thì thử gói tiếp theo, hết gói mới từ chối.
	GroupAllowed func(groupID string) bool
}

// Hold là kết quả của cổng nhận: lượt này do nhóm gói nào hay do ví trả.
//
// Lines chỉ còn ở phần giữ chỗ KIỂU CŨ, ghi trước bản "còn hạn mức thì cho
// chạy". Lượt đang bay lúc nâng bản vẫn mang chúng, và đường chốt hoàn lại
// đúng các con số ấy trước khi cộng mức dùng thật.
type Hold struct {
	Source string
	// Open nói phần giữ chỗ còn mở. Chỉ có nghĩa ở hàng đọc lại bằng loadHold.
	Open        bool
	GroupID     string
	WalletMicro int64
	Lines       []HeldLine
}

// HeldLine là một dòng đã giữ, kèm số đã giữ theo đơn vị của chính nó.
type HeldLine struct {
	KeyPackageID string
	Dimension    string
	Amount       int64
}

// PlaceHold quyết ai trả cho một request và ghi hàng giữ chỗ.
//
// Thứ tự: nhóm gói đầu tiên (theo thứ tự dự phòng) mà mọi dòng còn chỗ thì nhận
// lượt, không trừ gì trước. Hết nhóm thì giữ chỗ trên ví nếu key cho phép,
// không thì từ chối. Ví vẫn giữ trước, vì ví trả trước không xuống âm được: bỏ
// giữ chỗ ở ví là biến lượt đã chạy mà ví không đủ thành một khoản mất.
func PlaceHold(tx *sql.Tx, l Ledger, in HoldInput) (Hold, error) {
	at := now()
	out := Hold{}

	groups, err := l.Quota.Groups(tx, in.KeyID, at, in.Requested, in.Model)
	if err != nil {
		return out, fmt.Errorf("đọc nhóm gói của key %s: %w", in.KeyID, err)
	}

	// CÒN HẠN MỨC THÌ CHO CHẠY (người vận hành chốt 26/11/2026).
	//
	// Nhóm đầu tiên còn chỗ ở MỌI dòng nhận lượt, và không dòng nào bị trừ trước.
	// Groups đã lọc qua EligibleChain, tức chỉ trả nhóm mà mọi dòng còn
	// used < total; đó chính là câu hỏi "còn hạn mức không", không cần ước tính.
	// Lúc chốt, nhóm ấy nhận nguyên phần dùng thật kể cả khi vượt trần.
	//
	// Bản trước giữ trước một con số ước lượng trên từng dòng rồi đòi trừ đủ cả
	// nhóm. Ước lượng lệch xa thật (một model giữ tới 15$ trong khi lượt thật
	// trung bình 0,31$), nên key còn 9,6$ bị từ chối 17 lần.
	for _, group := range groups {
		if in.GroupAllowed != nil && !in.GroupAllowed(group.ID) {
			continue
		}
		out.Source = SourceKeyQuota
		out.GroupID = group.ID
		return out, writeHold(tx, in, out, at)
	}

	// Không nhóm nào còn chỗ.
	if !in.OverflowToWallet {
		return out, ErrQuotaExhausted
	}
	amount := nhanHeSo(pricing.HoldAmount(in.Price.Rate), in.Multiplier)
	// Model có giá thì ví phải còn chi được, kể cả khi người vận hành đặt hệ số
	// hold bằng 0. Không giữ trước nghĩa là tin khách trả sau lượt này, không
	// phải là phục vụ một ví đã cạn.
	if !in.Price.Rate.Free && amount <= 0 {
		còn, err := l.Wallet.Spendable(tx, in.UserID)
		if err != nil {
			return out, fmt.Errorf("đọc ví: %w", err)
		}
		if còn <= 0 {
			return out, ErrInsufficientBalance
		}
	}
	// Hold bằng 0 thì KHÔNG chạm vào ví.
	//
	// Gọi Adjust với 0 vẫn ghi một dòng sổ ví nói về một khoản không có, và sổ
	// ví là thứ phép kiểm bất biến đối chiếu với số dư. Bỏ hẳn lời gọi là cách
	// duy nhất giữ cho "không hold" nghĩa đúng là không có gì xảy ra.
	if amount > 0 {
		if _, err := l.Wallet.Adjust(tx, in.UserID, -amount, "hold", in.RequestID, "", in.KeyID); err != nil {
			return out, fmt.Errorf("%w: %v", ErrInsufficientBalance, err)
		}
	}
	out.Source = SourceWallet
	out.WalletMicro = amount
	return out, writeHold(tx, in, out, at)
}

// writeHold ghi hàng giữ chỗ và các dòng của nó.
func writeHold(tx *sql.Tx, in HoldInput, h Hold, at int64) error {
	res, err := tx.Exec(`
		INSERT INTO holds (request_id, key_id, user_id, model, source, status,
			group_id, wallet_micro, rate_json, key_multiplier, created_at)
		VALUES (?,?,?,?,?,'open',?,?,?,?,?)`,
		in.RequestID, in.KeyID, in.UserID, in.Model, h.Source,
		h.GroupID, h.WalletMicro, // Lúc giữ chỗ chưa có lượt nào chạy, nên chưa có tỷ lệ token nào
		// đã dùng. Ảnh chụp ở đây chỉ cần đơn giá.
		pricing.Snapshot(in.Price, in.Multiplier, pricing.TokenRatio{}),
		in.Multiplier, at)
	if err != nil {
		return fmt.Errorf("ghi phần giữ chỗ %s: %w", in.RequestID, err)
	}
	if n, errRows := rowsAffected(res); errRows != nil {
		return errRows
	} else if n != 1 {
		return fmt.Errorf("ghi phần giữ chỗ %s: đã có sẵn", in.RequestID)
	}

	for _, line := range h.Lines {
		if _, err := tx.Exec(`
			INSERT INTO hold_lines (request_id, key_package_id, dimension, amount)
			VALUES (?,?,?,?)`,
			in.RequestID, line.KeyPackageID, line.Dimension, line.Amount); err != nil {
			return fmt.Errorf("ghi dòng giữ chỗ %s: %w", line.KeyPackageID, err)
		}
	}
	return nil
}

// loadHold đọc lại phần giữ chỗ của một request, kể cả khi nó đã đóng: hàng ấy
// vẫn là chỗ duy nhất nói gói nào hay ví nào đã nhận request. Các dòng đã giữ
// chỉ đọc khi còn mở, vì đóng rồi thì không còn gì để hoàn.
//
// Trả ok = false khi request này chưa từng giữ chỗ.
func loadHold(tx *sql.Tx, requestID string) (Hold, bool, error) {
	var h Hold
	err := tx.QueryRow(`
		SELECT source, group_id, wallet_micro, status = 'open' FROM holds
		 WHERE request_id = ?`, requestID).
		Scan(&h.Source, &h.GroupID, &h.WalletMicro, &h.Open)
	if err == sql.ErrNoRows {
		return h, false, nil
	}
	if err != nil {
		return h, false, fmt.Errorf("đọc phần giữ chỗ %s: %w", requestID, err)
	}
	if !h.Open {
		return h, true, nil
	}

	rows, err := tx.Query(`
		SELECT key_package_id, dimension, amount FROM hold_lines WHERE request_id = ?`, requestID)
	if err != nil {
		return h, false, fmt.Errorf("đọc dòng giữ chỗ %s: %w", requestID, err)
	}
	defer rows.Close()
	for rows.Next() {
		var line HeldLine
		if err := rows.Scan(&line.KeyPackageID, &line.Dimension, &line.Amount); err != nil {
			return h, false, fmt.Errorf("đọc dòng giữ chỗ %s: %w", requestID, err)
		}
		h.Lines = append(h.Lines, line)
	}
	if err := rows.Err(); err != nil {
		return h, false, fmt.Errorf("duyệt dòng giữ chỗ %s: %w", requestID, err)
	}
	return h, true, nil
}

// closeHold đóng hàng giữ chỗ.
func closeHold(tx *sql.Tx, requestID, status string, at int64) error {
	_, err := tx.Exec(`
		UPDATE holds SET status = ?, closed_at = ?
		 WHERE request_id = ? AND status = 'open'`, status, at, requestID)
	if err != nil {
		return fmt.Errorf("đóng phần giữ chỗ %s: %w", requestID, err)
	}
	return nil
}
