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

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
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

// Bốn loại dòng chốt.
const (
	KindServed      = "served"
	KindInterrupted = "interrupted"
	KindReleased    = "released"
	// KindConsumedNoOutput: nhà cung cấp đã nhận và xử lý lượt gọi (host khai
	// token vào) nhưng không chữ nào tới người dùng. Chỉ chiều vào được thu,
	// theo đúng lời khai; phần ra không thu vì người dùng không nhận được nó.
	KindConsumedNoOutput = "consumed_no_output"
)

// AttemptKeyServed là khoá của dòng chốt cho lượt đã phục vụ người dùng. Mỗi
// request có nhiều nhất một dòng như vậy, và chính khoá chính của bảng chốt
// tiền canh điều đó.
const AttemptKeyServed = "served"

// AttemptKeyConsumed là khoá của dòng consumed_no_output. Cũng nhiều nhất một
// dòng mỗi request, và khoá chính canh điều đó: request có hai lượt gọi thành
// công thì lượt tới sau thấy dòng đã có và lui.
const AttemptKeyConsumed = "consumed"

// Ước lượng giữ chỗ cho hai đơn vị không phải tiền. Chưa gọi nhà cung cấp thì
// chưa biết sẽ tốn bao nhiêu; hai con số này chỉ cần đủ lớn để chặn một key đã
// cạn gọi liên tục, và chúng được hoàn đúng phần chênh ngay lúc chốt.
const (
	holdTokens   int64 = 30_000
	holdRequests int64 = 1
)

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
	ID    string
	Lines []Line
}

// Quota là mặt tiếp xúc với gói hạn mức.
//
// Khai ở đây dưới dạng giao diện chứ không gọi thẳng gói plans, vì hai lý do:
// nó giữ phép tính tiền kiểm thử được mà không cần dựng cả kho gói, và nó ghi
// rõ ĐÚNG những gì đường tiền được phép làm với hạn mức. Bốn việc, không hơn.
type Quota interface {
	// Groups trả các nhóm còn dùng được của một key, theo thứ tự dự phòng.
	Groups(tx *sql.Tx, keyID string, now int64) ([]Group, error)
	// Consume trừ hạn mức, trả số thật sự trừ được (có thể ít hơn số xin).
	Consume(tx *sql.Tx, keyPackageID string, amount int64, meta MoveMeta) (int64, error)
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
	Adjust(tx *sql.Tx, userID string, delta int64, reason, refID, channel, keyID string) (int64, error)
}

// Ledger gom hai mặt tiếp xúc lại, để nơi gọi chỉ phải truyền một thứ.
type Ledger struct {
	Quota  Quota
	Wallet Wallet
}

// UnitSpend quy số liệu của một lượt về đơn vị đo của một dòng hạn mức.
//
// Mỗi dòng có đơn vị riêng, và dòng nào cũng chỉ nhận con số đo bằng chính đơn
// vị của nó. Bản trước gán MỘT đơn vị cho cả nhóm rồi trừ mọi dòng bằng con số
// đó, nên một dòng đo bằng token lãnh nguyên con số tiền và ngược lại.
func UnitSpend(dimension string, shape tokens.Shape, costMicro int64) int64 {
	switch dimension {
	case DimensionToken:
		// Đọc Total của hình dạng đã phân loại, không đọc lời khai thô: đường
		// tự ước lượng không có lời khai nào, và đọc lời khai ở đó ra 0.
		return shape.Total
	case DimensionRequest:
		// Một request là một đơn vị khi nó đã phục vụ. Chưa phục vụ gì thì 0,
		// nên phép trừ chênh lúc chốt ra đúng 0 chứ không âm.
		if shape.Billable() > 0 {
			return 1
		}
		return 0
	default:
		return costMicro
	}
}

// holdUnit là số hold cho một dòng, theo đơn vị của dòng đó.
//
// Hệ số hold nhân vào CẢ BA đơn vị, không riêng tiền: người vận hành đặt 0 là
// nói "đừng thu trước gì cả", và một dòng đo bằng token vẫn giữ 30.000 token
// thì câu nói ấy chỉ đúng một phần.
//
// Bỏ hold KHÔNG bỏ phép canh hạn mức: nhóm đã được lọc qua EligibleChain trước
// khi tới đây, nên một gói đã cạn vẫn bị chặn như thường. Thứ mất đi chỉ là
// phần thu trước.
// HAI CON SỐ NỀN LÀ CON SỐ Ở HỆ SỐ MẶC ĐỊNH, nên chúng co giãn theo tỷ lệ giữa
// hệ số hiệu lực và mặc định, không nhân thẳng hệ số. Nhân thẳng thì hôm nay
// hold token nhảy từ 30.000 lên 45.000 chỉ vì hai hệ số cũ gộp làm một, tức một
// bản nâng cấp lặng lẽ đổi số thu trước của 8 dòng hạn mức đang chạy.
// HỆ SỐ GIÁ NHÂN VÀO PHẦN HOLD ĐO BẰNG TIỀN, không vào hai đại lượng còn lại:
// nó là hệ số GIÁ, nó không làm một lượt tốn thêm token hay thêm request nào.
// Thiếu vế này thì một key đặt hệ số 10 giữ trước đúng bằng key hệ số 1, tức
// thu trước hụt 10 lần cho đúng nhóm đắt nhất — mà hold tồn tại chính để chặn
// người hết tiền gọi liên tục.
func holdUnit(dimension string, rate pricing.Rate, multiplier float64) int64 {
	if rate.HoldMultiplier <= 0 {
		return 0
	}
	scale := rate.HoldMultiplier / pricing.DefaultHoldMultiplier
	switch dimension {
	case DimensionToken:
		return scaleUnit(holdTokens, scale)
	case DimensionRequest:
		return scaleUnit(holdRequests, scale)
	default:
		return nhanHeSo(pricing.HoldAmount(rate), multiplier)
	}
}

// nhanHeSo nhân một khoản tiền với hệ số giá.
//
// Hệ số không hợp lệ lùi về 1 chứ không về 0: 1 là phần tử trung hoà, nó giữ
// đúng số tiền của khi tính năng này chưa tồn tại, còn 0 là lặng lẽ tắt hold.
func nhanHeSo(micro int64, multiplier float64) int64 {
	if multiplier <= 0 || math.IsNaN(multiplier) || math.IsInf(multiplier, 0) {
		return micro
	}
	return int64(float64(micro)*multiplier + 0.5)
}

// scaleUnit nhân một số nguyên với hệ số, và không bao giờ trả 0 khi hệ số còn
// dương: hold nửa đơn vị vẫn là hold, còn 0 nghĩa là tắt.
func scaleUnit(base int64, scale float64) int64 {
	n := int64(float64(base)*scale + 0.5)
	if n < 1 {
		return 1
	}
	return n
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
