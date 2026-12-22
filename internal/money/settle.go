package money

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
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
	// Bậc giá của request dài chọn theo chính số token sắp ghi vào dòng này.
	in.Price.Rate = in.Price.Rate.For(in.Shape)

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
	if in.Shape.Billable() <= 0 && in.Shape.SearchUnits <= 0 && c.CostMicro <= 0 {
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
//
// AI NHẬN REQUEST THÌ TRẢ MỌI DÒNG CỦA NÓ. Một request có thể chốt thành nhiều
// dòng (lượt khác bị ngắt, chiều vào đã xử lý, công cụ của nhà cung cấp), và các
// dòng ấy tới trước hoặc sau dòng chính. Bản trước chỉ hỏi phần giữ chỗ ĐANG MỞ,
// nên dòng tới sau được tính lại từ đầu chuỗi gói và rơi vào một gói không cho
// phép model ấy; còn dòng tới trước thì đóng luôn phần giữ chỗ, và lượt đã phục
// vụ tới sau không còn ai trả.
//
// Vì vậy chỉ dòng CHÍNH đụng tới phần giữ chỗ: hoàn nó, đóng nó. Dòng khác tính
// vào đúng nơi đã nhận request và để nguyên phần giữ chỗ.
func applyCharges(tx *sql.Tx, l Ledger, in SettleInput, c Charge, out *Result, at int64) error {
	held, hasHold, err := loadHold(tx, in.RequestID)
	if err != nil {
		return err
	}
	out.GroupID = held.GroupID
	chính := held.Open && in.AttemptKey == AttemptKeyServed

	if in.Kind == KindReleased {
		if chính {
			return releaseAll(tx, l, in, held, at)
		}
		return nil
	}
	if !chính {
		// Chỉ bỏ qua khi lần tính ra 0 CẢ BA đại lượng: dòng của model miễn
		// phí vẫn trừ token và lượt.
		if c.empty() {
			return nil
		}
		if !hasHold {
			return chargeDirect(tx, l, in, c, out, at)
		}
		return chargeHeld(tx, l, in, held, c, out, at)
	}
	if held.Source == SourceWallet {
		return settleWalletHold(tx, l, in, held, out, at)
	}
	// Phần giữ chỗ KIỂU CŨ của lượt đang bay lúc nâng bản: trả lại đúng các
	// con số đã giữ, rồi cộng mức dùng thật như mọi lượt khác. Thứ tự này
	// giữ cho tổng sổ của dòng bằng đúng phần đã dùng thật.
	if err := refundLines(tx, l, in, held.Lines, ActionRefundLegacy); err != nil {
		return err
	}
	if err := chargeHeld(tx, l, in, held, c, out, at); err != nil {
		return err
	}
	return closeHold(tx, in.RequestID, "settled", at)
}

// chargeHeld tính một dòng vào ĐÚNG gói hoặc ví đã nhận request, không đụng tới
// phần giữ chỗ.
func chargeHeld(tx *sql.Tx, l Ledger, in SettleInput, held Hold, c Charge, out *Result, at int64) error {
	if held.Source == SourceWallet {
		return chargeWallet(tx, l, in, out, thiếuVí)
	}
	requested, resolved, err := modelsOf(tx, in)
	if err != nil {
		return err
	}
	meta := MoveMeta{KeyID: in.KeyID, RequestID: in.RequestID, Action: "usage", Actor: in.SettledBy}
	charged, err := chargeGroupFull(tx, l, in, held.GroupID, requested, resolved, c, meta)
	if err != nil {
		return err
	}
	if charged {
		out.ChargedQuota = out.CostMicro
		return nil
	}
	// Nhóm đã nhận lượt không còn dòng nào (admin gỡ gói giữa lúc lượt đang
	// chạy). Lượt đã phục vụ nên tiền phải đáp xuống đâu đó: đi đúng đường của
	// lượt không có phần giữ chỗ.
	out.GroupID = ""
	return chargeDirect(tx, l, in, c, out, at)
}

// modelsOf trả cặp tên model mà CỔNG NHẬN đã dùng để chọn nhóm: tên khách gọi
// (requests.model_requested) và tên đã giải (holds.model). Lúc chốt phải khớp
// phạm vi model bằng ĐÚNG cặp ấy; tên nhà cung cấp trả về (in.Model) có thể
// khác tên đã giải, và khớp bằng nó là tính vào một dòng cổng nhận không hề hỏi.
// Không có phần giữ chỗ thì lấy in.Model cho tên đã giải.
func modelsOf(tx *sql.Tx, in SettleInput) (string, string, error) {
	var requested, resolved string
	err := tx.QueryRow(`
		SELECT COALESCE(r.model_requested, ''), COALESCE(h.model, '')
		  FROM requests r LEFT JOIN holds h ON h.request_id = r.request_id
		 WHERE r.request_id = ?`, in.RequestID).Scan(&requested, &resolved)
	if err != nil && err != sql.ErrNoRows {
		return "", "", fmt.Errorf("đọc model của %s: %w", in.RequestID, err)
	}
	if resolved == "" {
		resolved = in.Model
	}
	return requested, resolved, nil
}

// ActionRefundLegacy là lý do sổ khi trả lại phần giữ chỗ kiểu cũ.
const ActionRefundLegacy = "refund"

// refundLines trả lại các dòng đã giữ của một phần giữ chỗ kiểu cũ.
func refundLines(tx *sql.Tx, l Ledger, in SettleInput, lines []HeldLine, action string) error {
	meta := MoveMeta{KeyID: in.KeyID, RequestID: in.RequestID, Action: action, Actor: in.SettledBy}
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

// releaseAll hoàn nguyên phần giữ chỗ: request này không phục vụ được gì.
//
// Với nhóm gói, chỉ phần giữ chỗ kiểu cũ có dòng để hoàn; cổng nhận mới không
// trừ trước gì nên không có gì để trả.
func releaseAll(tx *sql.Tx, l Ledger, in SettleInput, held Hold, at int64) error {
	if err := refundLines(tx, l, in, held.Lines, "release"); err != nil {
		return err
	}
	if err := releaseWallet(tx, l, in, held); err != nil {
		return err
	}
	return closeHold(tx, in.RequestID, "released", at)
}

// releaseWallet trả lại phần ví đã giữ.
//
// Người dùng bị xoá giữa lượt thì không còn ví nào để trả, và lượt ấy vẫn phải đóng.
// Coi đó là lỗi thì lần chốt nào cũng lùi lại, và request treo tới khi có người sửa
// cơ sở dữ liệu bằng tay.
func releaseWallet(tx *sql.Tx, l Ledger, in SettleInput, held Hold) error {
	if held.WalletMicro <= 0 {
		return nil
	}
	if _, err := l.Wallet.Adjust(tx, in.UserID, held.WalletMicro,
		"release", in.RequestID, "", in.KeyID); err != nil && !errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("hoàn phần giữ chỗ ví: %w", err)
	}
	return nil
}

// chargeGroupFull cộng mức dùng thật vào MỌI dòng của một nhóm, mỗi dòng theo
// đơn vị của chính nó, kể cả khi vượt trần.
//
// Không tràn sang nhóm khác và không ghi nợ: nhóm đã nhận lượt lúc còn chỗ thì
// nhóm ấy gánh trọn lượt. Phần vượt hiện ngay trên dòng và lượt kế bị chặn.
//
// Trả false khi nhóm không còn dòng nào để ghi.
func chargeGroupFull(tx *sql.Tx, l Ledger, in SettleInput, groupID, requested, resolved string,
	c Charge, meta MoveMeta) (bool, error) {
	if groupID == "" {
		return false, nil
	}
	lines, err := l.Quota.GroupLines(tx, in.KeyID, groupID, requested, resolved, in.Provider, in.AuthID)
	if err != nil {
		return false, fmt.Errorf("đọc dòng của nhóm %s: %w", groupID, err)
	}
	if len(lines) == 0 {
		return false, nil
	}
	for _, line := range lines {
		if err := l.Quota.Charge(tx, line.KeyPackageID, UnitSpend(line.Dimension, c), meta); err != nil {
			return false, fmt.Errorf("cộng mức dùng gói %s: %w", line.KeyPackageID, err)
		}
	}
	return true, nil
}

// thiếuVí là lý do ghi nợ khi ví đã nhận lượt mà không đủ trả.
const thiếuVí = "ví không đủ để thanh toán lượt đã phục vụ"

// settleWalletHold xử lý phần giữ chỗ bằng ví: hoàn nguyên phần đã giữ rồi trừ
// đúng số thật.
//
// Hai dòng sổ thay vì một dòng chênh lệch, vì sổ cái phải đọc được: "đã giữ
// bấy nhiêu, trả lại, rồi thu bấy nhiêu" nói rõ chuyện gì đã xảy ra, còn một
// dòng chênh thì không.
func settleWalletHold(tx *sql.Tx, l Ledger, in SettleInput, held Hold, out *Result, at int64) error {
	if err := releaseWallet(tx, l, in, held); err != nil {
		return err
	}
	if err := chargeWallet(tx, l, in, out, thiếuVí); err != nil {
		return err
	}
	return closeHold(tx, in.RequestID, "settled", at)
}

// chargeWallet thu tiền một lượt ĐÃ phục vụ từ ví: thu hết phần còn chi được,
// phần thiếu ghi vào khoản không thu được.
//
// Thu một phần chứ không bỏ cả khoản. Bản trước hoặc trừ đủ hoặc không trừ
// đồng nào, nên ví còn 1$ mà lượt tốn 5$ thì số dư đứng yên ở 1$, và lượt sau
// lại qua được cổng giữ chỗ: khách dùng miễn phí mãi.
func chargeWallet(tx *sql.Tx, l Ledger, in SettleInput, out *Result, thiếu string) error {
	if out.CostMicro <= 0 {
		return nil
	}
	còn, err := l.Wallet.Spendable(tx, in.UserID)
	if err != nil {
		return fmt.Errorf("đọc ví để thu tiền lượt %s: %w", in.RequestID, err)
	}
	if thu := min(còn, out.CostMicro); thu > 0 {
		if _, err := l.Wallet.Adjust(tx, in.UserID, -thu,
			"usage", in.RequestID, "", in.KeyID); err != nil {
			return fmt.Errorf("thu tiền lượt %s từ ví: %w", in.RequestID, err)
		}
		out.ChargedWallet = thu
	}
	if out.ChargedWallet < out.CostMicro {
		out.UncoveredMicro = out.CostMicro - out.ChargedWallet
		out.UncoveredReason = thiếu
	}
	return nil
}

// chargeDirect tính tiền khi không biết ai đã nhận request: nó chưa từng giữ
// chỗ, hoặc nhóm đã nhận nó không còn dòng nào.
//
// Nhóm đầu tiên còn chỗ gánh trọn lượt, đúng luật của cổng nhận. Không nhóm nào
// còn chỗ thì tính vào ví, hoặc nói rõ là không thu được.
//
// Đường này KHÔNG áp cổng của lớp gói, và đó là chủ ý: chữ đã trả cho khách rồi,
// nên tiền phải đáp xuống đâu đó.
func chargeDirect(tx *sql.Tx, l Ledger, in SettleInput, c Charge, out *Result, at int64) error {
	requested, resolved, err := modelsOf(tx, in)
	if err != nil {
		return err
	}
	groups, err := l.Quota.Groups(tx, in.KeyID, at, requested, resolved)
	if err != nil {
		return fmt.Errorf("đọc nhóm gói của key %s: %w", in.KeyID, err)
	}
	meta := MoveMeta{KeyID: in.KeyID, RequestID: in.RequestID,
		Action: "interrupted", Actor: in.SettledBy}
	for _, group := range groups {
		charged, err := chargeGroupFull(tx, l, in, group.ID, requested, resolved, c, meta)
		if err != nil {
			return err
		}
		if charged {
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

	const hếtChỗ = "lượt bị ngắt sau khi đã trả chữ, nhưng không còn hạn mức lẫn số dư"
	if in.OverflowToWallet {
		return chargeWallet(tx, l, in, out, hếtChỗ)
	}
	out.UncoveredMicro = out.CostMicro
	out.UncoveredReason = hếtChỗ
	return nil
}
