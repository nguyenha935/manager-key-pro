// Package money là chỗ DUY NHẤT tiền đổi chủ.
//
// Hai hàm công khai làm hết việc: PlaceHold giữ chỗ lúc nhận request, và Settle
// chốt lại. Không có hàm hoàn tiền riêng, không có vòng quét dọn, không có
// đường nào khác chạm vào bảng chốt tiền.
//
// Bản trước có ba đường cùng chốt được một request và hai vòng quét đi dọn
// những phần giữ chỗ mà chúng tưởng là bỏ quên. Một trong hai vòng chạy trên
// đường đọc màn hình tổng quan, ba giây một lần, nên nó thường xuyên hoàn tiền
// ngay trước khi cửa chốt kịp trừ: đo được 766 trên 1.802 phần giữ chỗ bị hoàn
// rồi phải trừ lại.
//
// Ở đây phần giữ chỗ được đóng trong CHÍNH giao dịch chốt tiền, nên không còn
// gì để đi dọn.
package money

import (
	"database/sql"
	"errors"
	"fmt"
	"math"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Ba đơn vị đo hạn mức.
const (
	DimensionCredit  = "credit"
	DimensionToken   = "token"
	DimensionRequest = "request"
)

// Nguồn giữ chỗ.
const (
	SourceKeyQuota = "key_quota"
	SourceWallet   = "wallet"
)

// Năm loại dòng chốt.
const (
	KindServed      = "served"
	KindInterrupted = "interrupted"
	KindReleased    = "released"
	// KindConsumedNoOutput: nhà cung cấp đã nhận và xử lý lượt gọi (host khai
	// token vào) nhưng không chữ nào tới người dùng. Chỉ chiều vào được thu,
	// theo đúng lời khai; phần ra không thu vì người dùng không nhận được nó.
	KindConsumedNoOutput = "consumed_no_output"
	// KindTool: mức dùng của công cụ nhà cung cấp chạy trong một lượt gọi bằng một
	// model khác, như công cụ tạo ảnh của Codex. Tính theo giá model ấy.
	KindTool = "tool"
)

// AttemptKeyServed là khoá của dòng chốt cho lượt đã phục vụ người dùng. Mỗi
// request có nhiều nhất một dòng như vậy, và chính khoá chính của bảng chốt
// tiền canh điều đó.
const AttemptKeyServed = "served"

// AttemptKeyConsumed là khoá của dòng consumed_no_output. Cũng nhiều nhất một
// dòng mỗi request, và khoá chính canh điều đó: request có hai lượt gọi thành
// công thì lượt tới sau thấy dòng đã có và lui.
const AttemptKeyConsumed = "consumed"

// ToolKeySep nối attempt_key của lượt gọi với tên model công cụ thành khoá của
// dòng KindTool: mỗi công cụ của mỗi lượt gọi nhiều nhất một dòng.
const ToolKeySep = "#"

// ErrQuotaExhausted: mọi nhóm gói của key đều cạn và key không cho tính tiếp
// vào ví.
var ErrQuotaExhausted = errors.New("hạn mức của key đã cạn")

// ErrInsufficientBalance: ví không đủ để giữ chỗ.
var ErrInsufficientBalance = errors.New("số dư ví không đủ")

// MoveMeta là những gì một lần đổi hạn mức cần ghi lại vào sổ.
type MoveMeta struct {
	KeyID     string
	RequestID string
	Action    string
	Actor     string
}

// Line là một dòng hạn mức trong một nhóm.
type Line struct {
	KeyPackageID string
	Dimension    string
}

// Group là một nhóm gói: request chỉ đi qua khi MỌI dòng trong nhóm còn chỗ.
type Group struct {
	ID string
}

// Quota là mặt tiếp xúc với gói hạn mức.
//
// Khai ở đây dưới dạng giao diện chứ không gọi thẳng gói plans, vì hai lý do:
// nó giữ phép tính tiền kiểm thử được mà không cần dựng cả kho gói, và nó ghi
// rõ ĐÚNG những gì đường tiền được phép làm với hạn mức. Bốn việc, không hơn.
type Quota interface {
	// Groups trả các nhóm còn dùng được của một key, theo thứ tự dự phòng.
	// Groups trả các nhóm phục vụ được MỘT lượt gọi model ấy, theo thứ tự dự
	// phòng: dòng có phạm vi model khác không chặn nhóm.
	Groups(tx *sql.Tx, keyID string, now int64, requested, resolved string) ([]Group, error)
	// Consume trừ hạn mức, trả số thật sự trừ được (có thể ít hơn số xin).
	// Charge cộng mức dùng THẬT vào một dòng, kể cả khi vượt trần. Đây là phép
	// ghi duy nhất của đường chốt: cổng nhận không giữ trước gì nữa.
	Charge(tx *sql.Tx, keyPackageID string, amount int64, meta MoveMeta) error
	// GroupLines đọc lại các dòng còn hiệu lực của đúng nhóm đã nhận lượt.
	// Chỉ các dòng tính cho model của lượt (phạm vi rỗng hoặc khớp).
	// provider và authID là credential lượt đã chạy: dòng có phạm vi nguồn chỉ
	// được tính khi khớp.
	GroupLines(tx *sql.Tx, keyID, groupID, requested, resolved, provider, authID string) ([]Line, error)
	// Refund hoàn hạn mức, kèm hồi sinh trạng thái gói nếu gói còn chỗ trở lại.
	Refund(tx *sql.Tx, keyPackageID string, amount int64, meta MoveMeta) error
	// MarkStates tính lại trạng thái dẫn xuất của mọi gói trên key.
	MarkStates(tx *sql.Tx, keyID string, now int64) error
	// RenewDue đẩy mọi gói chu kỳ đã hết cửa sổ sang cửa sổ kế.
	//
	// KHÔNG nhận giao dịch, khác mọi hàm còn lại ở đây, và đó là chuyện bắt
	// buộc chứ không phải cho tiện: phép làm mới dùng so-sánh-rồi-đổi trên
	// từng dòng và mỗi lần đổi phải chốt riêng, nên nó không chạy được bên
	// trong giao dịch giữ chỗ. Người gọi phải chạy nó TRƯỚC khi mở giao dịch.
	RenewDue(keyID string, now int64) error
}

// Wallet là mặt tiếp xúc với ví. Đúng một hàm, vì ví chỉ có đúng một đường đổi
// số dư, và hàm đó ghi sổ cái trong cùng giao dịch.
type Wallet interface {
	// Adjust trả store.ErrNotFound khi người dùng không còn, xem releaseWallet.
	Adjust(tx *sql.Tx, userID string, delta int64, reason, refID, channel, keyID string) (int64, error)
	// Spendable là số tiền ví còn chi được trước khi chạm sàn.
	Spendable(tx *sql.Tx, userID string) (int64, error)
}

// Ledger gom hai mặt tiếp xúc lại, để nơi gọi chỉ phải truyền một thứ.
type Ledger struct {
	Quota  Quota
	Wallet Wallet
}

// Charge là KẾT QUẢ DUY NHẤT của một lần tính cho một dòng chốt.
//
// Mỗi request chỉ tính một lần, và mọi gói trừ theo đúng lần tính đó: gói
// credit trừ tiền, gói token trừ token đã nhân hệ số, gói lượt trừ một lượt.
// Ba con số ra từ một chỗ duy nhất trong Settle và được ghi xuống dòng chốt,
// nên trần credential và trần gán trên key đọc lại đúng con số gói đã trừ.
//
// Bản trước chỉ tiền mới nhân hệ số: gói token trừ token thô, còn hai trần kia
// tự cộng lại total_tokens và COUNT(*), tức ba nơi ra ba con số cho một lượt.
type Charge struct {
	CostMicro int64
	// Tokens là tổng token nhân hệ số của chính lần tính này.
	Tokens int64
	// Requests là 1 cho dòng tính tiền ĐẦU TIÊN của một request, 0 cho mọi
	// dòng sau. Gói lượt không dính tới giá: một request là một lượt, dù nó
	// chốt thành mấy dòng.
	Requests int64
}

func (c Charge) empty() bool {
	return c.CostMicro <= 0 && c.Tokens <= 0 && c.Requests <= 0
}

// UnitSpend là phần một dòng hạn mức phải trừ, theo đơn vị của chính dòng ấy.
//
// Mỗi dòng chỉ nhận con số đo bằng đơn vị của nó. Bản trước gán MỘT đơn vị cho
// cả nhóm rồi trừ mọi dòng bằng con số đó, nên một dòng đo bằng token lãnh
// nguyên con số tiền và ngược lại.
func UnitSpend(dimension string, c Charge) int64 {
	switch dimension {
	case DimensionToken:
		return c.Tokens
	case DimensionRequest:
		return c.Requests
	default:
		return c.CostMicro
	}
}

// nhanHeSo nhân một số lượng (tiền hoặc token) với hệ số giá.
//
// Hệ số không hợp lệ lùi về 1 chứ không về 0: 1 là phần tử trung hoà, nó giữ
// đúng số tiền của khi tính năng này chưa tồn tại, còn 0 là lặng lẽ tắt hold.
func nhanHeSo(amount int64, multiplier float64) int64 {
	return int64(float64(amount)*heSoHopLe(multiplier) + 0.5)
}

// heSoHopLe là hệ số sẽ thật sự áp: hệ số không hợp lệ tính như 1.
func heSoHopLe(multiplier float64) float64 {
	if multiplier <= 0 || math.IsNaN(multiplier) || math.IsInf(multiplier, 0) {
		return 1
	}
	return multiplier
}

// rowsAffected là phép kiểm duy nhất chống ghi hai lần.
func rowsAffected(res sql.Result) (int64, error) {
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("đếm hàng đã ghi: %w", err)
	}
	return n, nil
}

// now trả mốc thời gian, tách ra để phép kiểm thử đặt được mốc cố định.
var now = store.Now
