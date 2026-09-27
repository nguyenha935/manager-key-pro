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
	// chạy tiếp sang nhóm kế. Đó là hành vi Cậu chốt: không qua được gói này
	// thì thử gói tiếp theo, hết gói mới từ chối.
	GroupAllowed func(groupID string) bool
}

// Hold là kết quả giữ chỗ.
type Hold struct {
	Source      string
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

// PlaceHold giữ chỗ cho một request và ghi hàng giữ chỗ.
//
// Thứ tự: thử từng nhóm gói theo thứ tự dự phòng; trong một nhóm phải giữ được
// MỌI dòng, không thì trả lại những dòng vừa giữ và sang nhóm kế. Hết nhóm thì
// tính vào ví nếu key cho phép, không thì từ chối.
//
// Phép tất-cả-hoặc-không-gì là bắt buộc chứ không phải cho gọn: một nhóm giữ
// được nửa số dòng nghĩa là request đó đã tiêu hạn mức của những dòng kia mà
// không bao giờ chạy, và không ai đi hoàn lại.
func PlaceHold(tx *sql.Tx, l Ledger, in HoldInput) (Hold, error) {
	at := now()
	out := Hold{}

	groups, err := l.Quota.Groups(tx, in.KeyID, at)
	if err != nil {
		return out, fmt.Errorf("đọc nhóm gói của key %s: %w", in.KeyID, err)
	}

	for _, group := range groups {
		if in.GroupAllowed != nil && !in.GroupAllowed(group.ID) {
			continue
		}
		held, ok, errGroup := holdGroup(tx, l, group, in, at)
		if errGroup != nil {
			return out, errGroup
		}
		if !ok {
			continue
		}
		out.Source = SourceKeyQuota
		out.GroupID = group.ID
		out.Lines = held
		return out, writeHold(tx, in, out, at)
	}

	// Không nhóm nào còn chỗ.
	if !in.OverflowToWallet {
		return out, ErrQuotaExhausted
	}
	amount := nhanHeSo(pricing.HoldAmount(in.Price.Rate), in.Multiplier)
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

// holdGroup thử giữ mọi dòng của một nhóm.
func holdGroup(tx *sql.Tx, l Ledger, group Group, in HoldInput, at int64) ([]HeldLine, bool, error) {
	held := make([]HeldLine, 0, len(group.Lines))
	meta := MoveMeta{KeyID: in.KeyID, RequestID: in.RequestID, Action: "hold", Actor: "request"}

	for _, line := range group.Lines {
		want := holdUnit(line.Dimension, in.Price.Rate, in.Multiplier)
		taken, err := l.Quota.Consume(tx, line.KeyPackageID, want, meta)
		if err != nil {
			return nil, false, fmt.Errorf("giữ chỗ gói %s: %w", line.KeyPackageID, err)
		}
		if taken < want {
			// Dòng này không đủ chỗ. Trả lại tất cả những gì vừa giữ trong
			// nhóm, kể cả phần vừa trừ một phần của chính dòng này.
			if taken > 0 {
				held = append(held, HeldLine{line.KeyPackageID, line.Dimension, taken})
			}
			if err := releaseLines(tx, l, held, in, "release"); err != nil {
				return nil, false, err
			}
			return nil, false, nil
		}
		held = append(held, HeldLine{line.KeyPackageID, line.Dimension, taken})
	}
	if err := l.Quota.MarkStates(tx, in.KeyID, at); err != nil {
		return nil, false, fmt.Errorf("tính lại trạng thái gói: %w", err)
	}
	return held, true, nil
}

// releaseLines hoàn lại một loạt dòng đã giữ.
func releaseLines(tx *sql.Tx, l Ledger, lines []HeldLine, in HoldInput, action string) error {
	meta := MoveMeta{KeyID: in.KeyID, RequestID: in.RequestID, Action: action, Actor: "request"}
	for _, line := range lines {
		if line.Amount <= 0 {
			continue
		}
		if err := l.Quota.Refund(tx, line.KeyPackageID, line.Amount, meta); err != nil {
			return fmt.Errorf("hoàn chỗ gói %s: %w", line.KeyPackageID, err)
		}
	}
	return nil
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

// loadHold đọc lại phần giữ chỗ đang mở của một request.
//
// Trả ok = false khi không có hàng nào đang mở: hoặc request này chưa từng giữ
// chỗ (lượt đếm token, hoặc lượt khác bị ngắt được chốt riêng), hoặc một đường
// khác đã đóng nó rồi.
func loadHold(tx *sql.Tx, requestID string) (Hold, bool, error) {
	var h Hold
	err := tx.QueryRow(`
		SELECT source, group_id, wallet_micro FROM holds
		 WHERE request_id = ? AND status = 'open'`, requestID).
		Scan(&h.Source, &h.GroupID, &h.WalletMicro)
	if err == sql.ErrNoRows {
		return h, false, nil
	}
	if err != nil {
		return h, false, fmt.Errorf("đọc phần giữ chỗ %s: %w", requestID, err)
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
