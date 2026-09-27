package money

import (
	"database/sql"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// SettleInput là mọi thứ cần để chốt một lượt.
type SettleInput struct {
	RequestID string
	// AttemptKey phân biệt các lượt của cùng một request. 'served' là lượt đã
	// phục vụ người dùng; các lượt khác mang khoá '<credential>@<mốc gọi>'.
	AttemptKey string
	Kind       string
	KeyID      string
	UserID     string
	Model      string
	AuthID     string
	Provider   string

	Shape       tokens.Shape
	TokenSource string
	// TokenNote là VÌ SAO con số token của dòng này ra như vậy.
	//
	// Reconcile đã tính sẵn chuỗi này từ lâu rồi bị vứt ngay trong cùng một
	// hàm: không trường nào nhận, không cột nào lưu. Đúng chỗ câu hỏi "vì sao
	// dòng này là ước lượng" phải trả lời được thì không còn gì để trả lời.
	TokenNote    string
	ServedChars  int64
	Price        pricing.Resolved
	Multiplier   float64
	RateSnapshot string
	// TokenRatio là tỷ lệ quy đổi ký tự sang token đã dùng cho dòng này, để
	// ảnh chụp dựng lại được cả phép đếm token chứ chỉ riêng đơn giá.
	TokenRatio pricing.TokenRatio

	OverflowToWallet bool
	SettledBy        string

	// At là mốc chốt. Người gọi truyền vào để hàng trạng thái request và dòng
	// chốt tiền mang ĐÚNG CÙNG MỘT con số. Hai mốc lệch nhau dù chỉ một mili
	// giây là dấu hiệu tiền chốt ở một nhịp khác với lúc log hiện, và chính
	// khoảng lệch đó là thứ bản trước để trôi tới năm phút. Bằng 0 thì lấy giờ
	// hiện tại.
	At int64
}

// Result nói lần chốt này đã làm gì.
type Result struct {
	// Already = true nghĩa là một đường khác đã chốt lượt này trước, và lần gọi
	// này không đụng vào đồng nào. Đây là kết quả BÌNH THƯỜNG, không phải lỗi:
	// ba đường đều có quyền thử chốt, và đúng một đường thắng.
	Already bool

	CostMicro int64
	// BilledTokens và BilledRequests là phần gói token và gói lượt của lần
	// tính này, đúng con số ghi xuống dòng chốt.
	BilledTokens    int64
	BilledRequests  int64
	ChargedWallet   int64
	ChargedQuota    int64
	UncoveredMicro  int64
	UncoveredReason string

	// GroupID là nhóm gói đã trả tiền cho lượt này, rỗng khi ví trả hoặc khi
	// không ai trả được.
	//
	// Nó đi vào cột group_id của dòng chốt, và đó là thứ biến "gói P đã rút
	// bao nhiêu từ credential X" thành MỘT câu truy vấn. Không có cột ấy thì
	// phép đo trần của gói trên từng credential phải join qua holds theo
	// request_id, mà hàng holds bị đóng và có thể bị dọn, nên phép đo sẽ trả
	// số nhỏ dần theo thời gian mà không ai thấy.
	GroupID string
}

// Settle chốt một lượt: ghi dòng chốt tiền, trừ hạn mức và ví, đóng phần giữ
// chỗ. Tất cả trong giao dịch mà người gọi đưa vào.
//
// Phép chống ghi hai lần nằm ở đúng một chỗ: khoá chính của bảng chốt tiền gồm
// cả khoá lượt, và chỉ luồng nào CHÈN được dòng mới có quyền đụng vào tiền. Hai
// luồng kia thấy xung đột và lui, không cần khoá nào khác.
//
// Dòng chốt được chèn TRƯỚC khi trừ tiền, rồi mới điền số đã thu vào. Chèn
// trước là để giành quyền; điền sau là vì con số thu được chỉ biết sau khi trừ.
// Cả hai nằm trong một giao dịch nên bên ngoài chỉ nhìn thấy một hàng hoàn
// chỉnh, đúng một lần.
// ReasonUnclassified là lý do ghi nợ cho phần token không quy được về khoản
// nào. Là một hằng để phép kiểm bất biến của verify-prod và màn hình nhận ra
// đúng chuỗi ấy, thay vì mỗi nơi tự viết một câu.
const ReasonUnclassified = "phần token không quy được về khoản nào nên chưa tính được giá"

// gopNo cộng phần chưa tính được giá vào số nợ đã có.
//
// Tách thành hàm thuần để canh được bằng phép kiểm: cả cây không có phép kiểm
// nào gọi Settle, nên nếu phép cộng này nằm trong thân Settle thì nó không có
// gì canh.
//
// CỘNG chứ không ghi đè, và đó là chỗ dễ sai nhất: hai nghĩa khác nhau cùng vào
// một cột. Phần "tính được giá mà hạn mức hay ví không đủ" do applyCharges đặt
// trước, còn phần này là "không quy được về khoản nào nên chưa tính được giá".
// Ghi đè một trong hai là làm mất nửa số nợ, và số nợ là thứ duy nhất cho thấy
// tiền đã đi đâu.
func gopNo(daNo int64, lyDo string, chuaTinh int64) (int64, string) {
	if chuaTinh <= 0 {
		return daNo, lyDo
	}
	if lyDo == "" {
		return daNo + chuaTinh, ReasonUnclassified
	}
	return daNo + chuaTinh, lyDo + "; " + ReasonUnclassified
}

func Settle(tx *sql.Tx, l Ledger, in SettleInput) (Result, error) {
	at := in.At
	if at == 0 {
		at = now()
	}
	var out Result
	// Một hệ số cho cả lần tính: tiền, token của gói và ảnh chụp đơn giá đều
	// dùng đúng con số này.
	in.Multiplier = heSoHopLe(in.Multiplier)

	charge, err := chargeOf(tx, in)
	if err != nil {
		return out, err
	}
	out.CostMicro = charge.CostMicro
	out.BilledTokens, out.BilledRequests = charge.Tokens, charge.Requests

	claimed, err := claim(tx, in, charge, at)
	if err != nil {
		return out, err
	}
	if !claimed {
		return Result{Already: true}, nil
	}

	if err := applyCharges(tx, l, in, charge, &out, at); err != nil {
		return out, err
	}

	// PHẦN KHÔNG TÍNH ĐƯỢC GIÁ CŨNG LÀ TIỀN CHƯA THU, và nó phải vào sổ.
	//
	// Hai nghĩa khác nhau cùng vào một cột, nên chúng CỘNG chứ không ghi đè, và
	// lý do nói ra cái nào: applyCharges đặt phần "tính được giá mà hạn mức hay
	// ví không đủ", còn đây là phần "không quy được về khoản nào nên chưa tính
	// được giá". Ghi đè một trong hai là làm mất nửa số nợ.
	if in.Kind != KindReleased {
		chua := pricing.UnclassifiedCost(in.Shape, in.Price.Rate, in.Multiplier)
		out.UncoveredMicro, out.UncoveredReason = gopNo(out.UncoveredMicro, out.UncoveredReason, chua)
	}

	// group_id điền Ở ĐÂY, cùng câu đã có, chứ không ở lúc chèn dòng chốt:
	// nhóm nào trả tiền chỉ biết được SAU khi applyCharges đọc phần giữ chỗ
	// hoặc đi hết chuỗi nhóm. Chèn trước rồi điền sau là đúng thứ tự sự thật.
	if _, err := tx.Exec(`
		UPDATE settlements
		   SET charged_wallet_micro      = ?,
		       charged_quota_micro_equiv = ?,
		       uncovered_micro           = ?,
		       uncovered_reason          = ?,
		       group_id                  = ?
		 WHERE request_id = ? AND attempt_key = ?`,
		out.ChargedWallet, out.ChargedQuota, out.UncoveredMicro, out.UncoveredReason,
		out.GroupID, in.RequestID, in.AttemptKey); err != nil {
		return out, fmt.Errorf("điền số đã thu cho %s/%s: %w", in.RequestID, in.AttemptKey, err)
	}

	if err := l.Quota.MarkStates(tx, in.KeyID, at); err != nil {
		return out, fmt.Errorf("tính lại trạng thái gói: %w", err)
	}
	return out, nil
}

// chargeOf là LẦN TÍNH DUY NHẤT của một dòng chốt. Mọi gói trừ theo kết quả
// của nó, và dòng chốt lưu lại đúng kết quả ấy.
//
// Lượt của gói chỉ tính cho dòng tính tiền đầu tiên của request: dòng của lượt
// bị ngắt và dòng chiều vào đã xử lý vẫn thu tiền và token, nhưng không làm
// một request thành hai lượt. Phép đếm đọc trong chính giao dịch chốt, nên hai
// dòng của cùng request không thể cùng thấy "chưa có".
func chargeOf(tx *sql.Tx, in SettleInput) (Charge, error) {
	var c Charge
	if in.Kind == KindReleased {
		return c, nil
	}
	c.CostMicro = pricing.Cost(in.Shape, in.Price.Rate, in.Multiplier)
	c.Tokens = nhanHeSo(in.Shape.Total, in.Multiplier)
	if in.Shape.Billable() <= 0 {
		return c, nil
	}
	var counted int
	if err := tx.QueryRow(`
		SELECT COUNT(*) FROM settlements WHERE request_id = ? AND billed_requests > 0`,
		in.RequestID).Scan(&counted); err != nil {
		return c, fmt.Errorf("đọc lượt đã tính của %s: %w", in.RequestID, err)
	}
	if counted == 0 {
		c.Requests = 1
	}
	return c, nil
}

// claim chèn dòng chốt. Trả false khi một đường khác đã chèn trước.
func claim(tx *sql.Tx, in SettleInput, c Charge, at int64) (bool, error) {
	snapshot := in.RateSnapshot
	if snapshot == "" {
		snapshot = pricing.Snapshot(in.Price, in.Multiplier, in.TokenRatio)
	}
	res, err := tx.Exec(`
		INSERT INTO settlements (
			request_id, attempt_key, kind, key_id, user_id, model, auth_id, provider,
			uncached_input, cache_read, cache_write, output, reasoning, unclassified,
			total_tokens, token_source, token_quality, token_note, convention, served_chars,
			rate_json, multiplier, cost_micro, billed_tokens, billed_requests,
			settled_at, settled_by)
		VALUES (?,?,?,?,?,?,?,?, ?,?,?,?,?,?, ?,?,?,?,?,?, ?,?,?,?,?,?,?)
		ON CONFLICT (request_id, attempt_key) DO NOTHING`,
		in.RequestID, in.AttemptKey, in.Kind, in.KeyID, in.UserID, in.Model, in.AuthID, in.Provider,
		in.Shape.UncachedInput, in.Shape.CacheRead, in.Shape.CacheWrite,
		in.Shape.Output, in.Shape.Reasoning, in.Shape.Unclassified,
		in.Shape.Total, in.TokenSource, string(in.Shape.Quality), in.TokenNote, string(in.Shape.Convention),
		in.ServedChars, snapshot, in.Multiplier, c.CostMicro, c.Tokens, c.Requests,
		at, in.SettledBy)
	if err != nil {
		return false, fmt.Errorf("ghi dòng chốt %s/%s: %w", in.RequestID, in.AttemptKey, err)
	}
	n, err := rowsAffected(res)
	if err != nil {
		return false, err
	}
	return n == 1, nil
}

// applyCharges trừ hạn mức và ví theo đúng phần giữ chỗ đã có.
func applyCharges(tx *sql.Tx, l Ledger, in SettleInput, c Charge, out *Result, at int64) error {
	held, hasHold, err := loadHold(tx, in.RequestID)
	if err != nil {
		return err
	}
	out.GroupID = held.GroupID

	if !hasHold {
		// Không có phần giữ chỗ: đây là một lượt khác bị ngắt, phát hiện qua
		// bản ghi mức dùng về sau. Trừ thẳng, không có gì để hoàn.
		//
		// Chỉ bỏ qua khi lần tính ra 0 CẢ BA đại lượng. Bản trước bỏ qua khi
		// tiền bằng 0, nên dòng của model miễn phí không trừ token hay lượt nào
		// ở đường này, trong khi đường có hold vẫn trừ.
		if in.Kind == KindReleased || c.empty() {
			return nil
		}
		return chargeDirect(tx, l, in, c, out, at)
	}

	if in.Kind == KindReleased {
		return releaseAll(tx, l, in, held, at)
	}
	return settleAgainstHold(tx, l, in, c, held, out, at)
}

// releaseAll hoàn nguyên phần giữ chỗ: request này không phục vụ được gì.
func releaseAll(tx *sql.Tx, l Ledger, in SettleInput, held Hold, at int64) error {
	meta := MoveMeta{KeyID: in.KeyID, RequestID: in.RequestID, Action: "release", Actor: in.SettledBy}
	for _, line := range held.Lines {
		if line.Amount <= 0 {
			continue
		}
		if err := l.Quota.Refund(tx, line.KeyPackageID, line.Amount, meta); err != nil {
			return fmt.Errorf("hoàn chỗ gói %s: %w", line.KeyPackageID, err)
		}
	}
	if held.WalletMicro > 0 {
		if _, err := l.Wallet.Adjust(tx, in.UserID, held.WalletMicro,
			"release", in.RequestID, "", in.KeyID); err != nil {
			return fmt.Errorf("hoàn ví: %w", err)
		}
	}
	return closeHold(tx, in.RequestID, "released", at)
}

// settleAgainstHold đối chiếu từng dòng đã giữ với số thật sự dùng.
//
// Mỗi dòng làm việc bằng ĐƠN VỊ CỦA CHÍNH NÓ, nên một dòng đo bằng token không
// bao giờ lãnh một con số đo bằng tiền. Phần vượt của một dòng được trừ tiếp
// vào chính dòng đó, hết chỗ thì tràn sang NHÓM KẾ chứ không sang dòng anh em:
// các dòng trong một nhóm là các ngân sách độc lập, cộng chúng lại là sai
// nghĩa.
func settleAgainstHold(tx *sql.Tx, l Ledger, in SettleInput, c Charge, held Hold, out *Result, at int64) error {
	meta := MoveMeta{KeyID: in.KeyID, RequestID: in.RequestID, Action: "settle", Actor: in.SettledBy}
	worstShortfall := 0.0

	for _, line := range held.Lines {
		spend := UnitSpend(line.Dimension, c)
		if spend < 0 {
			spend = 0
		}
		switch {
		case spend == line.Amount:
			// Giữ đúng bằng dùng. Không làm gì.
		case spend < line.Amount:
			refund := line.Amount - spend
			if err := l.Quota.Refund(tx, line.KeyPackageID, refund,
				MoveMeta{in.KeyID, in.RequestID, "refund", in.SettledBy}); err != nil {
				return fmt.Errorf("hoàn chênh gói %s: %w", line.KeyPackageID, err)
			}
		default:
			extra := spend - line.Amount
			taken, err := l.Quota.Consume(tx, line.KeyPackageID, extra, meta)
			if err != nil {
				return fmt.Errorf("trừ phần vượt gói %s: %w", line.KeyPackageID, err)
			}
			if taken < extra {
				spilled, errSpill := spill(tx, l, in, held.GroupID, line.Dimension, extra-taken, at)
				if errSpill != nil {
					return errSpill
				}
				if short := extra - taken - spilled; short > 0 && spend > 0 {
					if ratio := float64(short) / float64(spend); ratio > worstShortfall {
						worstShortfall = ratio
					}
				}
			}
		}
	}

	// Phần tiền mà hạn mức không phủ nổi, quy về micro theo đúng tỷ lệ thiếu
	// của dòng thiếu nhiều nhất.
	uncovered := int64(float64(out.CostMicro) * worstShortfall)
	if uncovered > out.CostMicro {
		uncovered = out.CostMicro
	}

	if held.Source == SourceWallet {
		return settleWalletHold(tx, l, in, held, out, at)
	}

	out.ChargedQuota = out.CostMicro - uncovered
	if uncovered > 0 {
		if in.OverflowToWallet {
			if _, err := l.Wallet.Adjust(tx, in.UserID, -uncovered,
				"usage", in.RequestID, "", in.KeyID); err != nil {
				out.UncoveredMicro = uncovered
				out.UncoveredReason = "hạn mức không đủ và ví cũng không đủ"
			} else {
				out.ChargedWallet = uncovered
			}
		} else {
			out.UncoveredMicro = uncovered
			out.UncoveredReason = "hạn mức không đủ, và key không cho tính tiếp vào ví"
		}
	}
	return closeHold(tx, in.RequestID, "settled", at)
}

// settleWalletHold xử lý phần giữ chỗ bằng ví: hoàn nguyên phần đã giữ rồi trừ
// đúng số thật.
//
// Hai dòng sổ thay vì một dòng chênh lệch, vì sổ cái phải đọc được: "đã giữ
// bấy nhiêu, trả lại, rồi thu bấy nhiêu" nói rõ chuyện gì đã xảy ra, còn một
// dòng chênh thì không.
func settleWalletHold(tx *sql.Tx, l Ledger, in SettleInput, held Hold, out *Result, at int64) error {
	if held.WalletMicro > 0 {
		if _, err := l.Wallet.Adjust(tx, in.UserID, held.WalletMicro,
			"release", in.RequestID, "", in.KeyID); err != nil {
			return fmt.Errorf("hoàn phần giữ chỗ ví: %w", err)
		}
	}
	if out.CostMicro > 0 {
		if _, err := l.Wallet.Adjust(tx, in.UserID, -out.CostMicro,
			"usage", in.RequestID, "", in.KeyID); err != nil {
			out.UncoveredMicro = out.CostMicro
			out.UncoveredReason = "ví không đủ để thanh toán lượt đã phục vụ"
		} else {
			out.ChargedWallet = out.CostMicro
		}
	}
	return closeHold(tx, in.RequestID, "settled", at)
}

// chargeDirect trừ tiền khi không có phần giữ chỗ nào.
//
// Đây là đường của một lượt gọi KHÁC đã trả chữ rồi bị ngắt, chỉ lộ ra khi bản
// ghi mức dùng của máy chủ về tới. Nó có thật: người dùng đã nhận chữ, nhà cung
// cấp đã tính tiền, nên hệ này cũng phải tính.
//
// Phép chọn nhóm giống hệt lúc giữ chỗ, và giống vì cùng một lý do: các dòng
// trong một nhóm hợp thành phép VÀ, nên trừ được nửa nhóm là tiêu hạn mức của
// những dòng kia cho một lượt mà nhóm đó không gánh nổi. Nhóm nào trừ đủ mọi
// dòng thì nhóm đó gánh; không nhóm nào đủ thì tính vào ví, hoặc nói rõ là
// không thu được.
func chargeDirect(tx *sql.Tx, l Ledger, in SettleInput, c Charge, out *Result, at int64) error {
	groups, err := l.Quota.Groups(tx, in.KeyID, at)
	if err != nil {
		return fmt.Errorf("đọc nhóm gói của key %s: %w", in.KeyID, err)
	}
	meta := MoveMeta{KeyID: in.KeyID, RequestID: in.RequestID,
		Action: "interrupted", Actor: in.SettledBy}

	// Đường này KHÔNG áp cổng của lớp gói, và đó là chủ ý. Nó chỉ chạy khi một
	// lượt ĐÃ phục vụ mà phần giữ chỗ không còn: chữ đã trả cho khách rồi, nên
	// tiền phải đáp xuống đâu đó. Áp cổng ở đây là biến một lượt đã phục vụ
	// thành một khoản không thu được, tức đổi sai chiều: doctrine của dự án nói
	// trường hợp xấu nhất phải là một dòng đọc được, không phải một khoản mất.
	for _, group := range groups {
		covered, err := chargeGroup(tx, l, group, c, meta)
		if err != nil {
			return err
		}
		if covered {
			out.ChargedQuota = out.CostMicro
			out.GroupID = group.ID
			return nil
		}
	}

	// Không nhóm nào gánh, và lần tính không ra đồng nào: không có tiền để
	// đặt vào ví hay ghi nợ. Gọi ví với 0 là ghi một dòng sổ về khoản không có.
	if out.CostMicro <= 0 {
		return nil
	}

	if in.OverflowToWallet {
		if _, err := l.Wallet.Adjust(tx, in.UserID, -out.CostMicro,
			"usage", in.RequestID, "", in.KeyID); err == nil {
			out.ChargedWallet = out.CostMicro
			return nil
		}
	}
	out.UncoveredMicro = out.CostMicro
	out.UncoveredReason = "lượt bị ngắt sau khi đã trả chữ, nhưng không còn hạn mức lẫn số dư"
	return nil
}

// chargeGroup thử trừ MỌI dòng của một nhóm. Thiếu một dòng thì trả lại tất cả
// và báo nhóm này không gánh được.
//
// Nhóm gánh được khi mọi dòng nhận đủ phần của nó, KỂ CẢ dòng có phần bằng 0:
// gói lượt đã tính request này ở dòng tính tiền đầu tiên, nên dòng sau của cùng
// request không trừ thêm lượt nào mà vẫn thuộc về gói ấy. Bản trước đòi phải
// trừ được ít nhất một đơn vị, vì khi đó mỗi dòng đều trừ thêm một lượt.
func chargeGroup(tx *sql.Tx, l Ledger, group Group, c Charge, meta MoveMeta) (bool, error) {
	taken := make([]HeldLine, 0, len(group.Lines))
	for _, line := range group.Lines {
		want := UnitSpend(line.Dimension, c)
		if want <= 0 {
			continue
		}
		got, err := l.Quota.Consume(tx, line.KeyPackageID, want, meta)
		if err != nil {
			return false, fmt.Errorf("trừ gói %s: %w", line.KeyPackageID, err)
		}
		if got > 0 {
			taken = append(taken, HeldLine{line.KeyPackageID, line.Dimension, got})
		}
		if got < want {
			refundMeta := MoveMeta{KeyID: meta.KeyID, RequestID: meta.RequestID,
				Action: "refund", Actor: meta.Actor}
			for _, t := range taken {
				if err := l.Quota.Refund(tx, t.KeyPackageID, t.Amount, refundMeta); err != nil {
					return false, fmt.Errorf("trả lại chỗ gói %s: %w", t.KeyPackageID, err)
				}
			}
			return false, nil
		}
	}
	return true, nil
}

// spill trừ phần vượt sang các nhóm KHÁC.
//
// Không tràn sang dòng anh em cùng nhóm: các dòng trong một nhóm là những ngân
// sách độc lập đo bằng những đơn vị khác nhau, và cộng chúng lại là sai nghĩa.
func spill(tx *sql.Tx, l Ledger, in SettleInput, excludeGroup, dimension string,
	amount int64, at int64) (int64, error) {
	if amount <= 0 {
		return 0, nil
	}
	groups, err := l.Quota.Groups(tx, in.KeyID, at)
	if err != nil {
		return 0, fmt.Errorf("đọc nhóm gói để tràn: %w", err)
	}
	meta := MoveMeta{KeyID: in.KeyID, RequestID: in.RequestID, Action: "settle", Actor: in.SettledBy}

	var total int64
	for _, group := range groups {
		if group.ID == excludeGroup || amount <= 0 {
			continue
		}
		for _, line := range group.Lines {
			if line.Dimension != dimension || amount <= 0 {
				continue
			}
			taken, errConsume := l.Quota.Consume(tx, line.KeyPackageID, amount, meta)
			if errConsume != nil {
				return total, fmt.Errorf("tràn sang gói %s: %w", line.KeyPackageID, errConsume)
			}
			total += taken
			amount -= taken
		}
	}
	return total, nil
}
