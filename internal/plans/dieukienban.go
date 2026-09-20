package plans

import (
	"errors"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ErrNotForSale là lý do một gói không bán được NGAY LÚC NÀY.
//
// Một mã lỗi riêng chứ không phải một câu chữ, vì tầng tuyến phải đổi nó thành
// đúng mã HTTP và trang phải phân biệt được "gói không còn bán" với "hệ thống
// trục trặc".
var ErrNotForSale = errors.New("gói không còn bán")

// SellBlock nói RÕ vì sao gói không bán được, để màn hình không phải đoán.
type SellBlock struct {
	Reason string
}

func (b SellBlock) Error() string { return b.Reason }
func (b SellBlock) Unwrap() error { return ErrNotForSale }

// CanSell trả nil khi một người CỤ THỂ mua được gói này ngay lúc này.
//
// BỐN ĐIỀU KIỆN, và mỗi cái có một cách sai riêng nên chúng tách rời:
//
//	rời quầy     retired_at > 0 hoặc visible = 0
//	hết giờ bán  sell_until > 0 và đã qua
//	hết suất     số đơn đã trả >= stock_total
//	hết lượt     số đơn đã trả CỦA NGƯỜI NÀY >= max_per_user
//
// HAI BẪY NULL, và cả hai đều đã được thiết kế ra để tránh:
//
// Thứ nhất, KHÔNG so trong SQL. `bought < NULL` trả NULL, tức falsy, nên một
// câu `WHERE bought < max_per_user` sẽ chặn SẠCH mọi gói vô hạn — đúng nhóm gói
// phổ biến nhất. Ở đây đếm trước rồi so trong Go, và nil nghĩa vô hạn.
//
// Thứ hai, max_per_user = 0 phải chặn CẢ người mua đầu tiên. Phép đếm-rồi-so
// xử lý tự nhiên: 0 >= 0.
//
// KHÔNG có cột `sold`. Số đã bán suy từ orders, vì hai cột đếm là hai nguồn sự
// thật cho cùng một con số và chúng rò tồn kho khi hoàn tiền: cột `sold` chốt
// ở giao dịch đầu, phép sinh key hỏng ở ngoài giao dịch, tiền hoàn mà suất
// không nhả, và người mua bị khoá oan vĩnh viễn. Suy từ orders thì một lần hoàn
// tiền tự nhả suất.
func CanSell(db *store.DB, pkg Package, userID string, now int64) error {
	if pkg.RetiredAt > 0 || pkg.PurgeAt > 0 {
		return SellBlock{Reason: "gói đã ngừng bán"}
	}
	if !pkg.Visible {
		return SellBlock{Reason: "gói không bày trên quầy"}
	}
	if pkg.SellUntil > 0 && now > pkg.SellUntil {
		return SellBlock{Reason: "gói đã hết thời gian bán"}
	}
	if pkg.StockTotal != nil {
		đãBán, err := đếmĐơnĐãTrả(db, pkg.ID, "")
		if err != nil {
			return err
		}
		if đãBán >= *pkg.StockTotal {
			return SellBlock{Reason: "gói đã bán hết suất"}
		}
	}
	if pkg.MaxPerUser != nil {
		củaNgười, err := đếmĐơnĐãTrả(db, pkg.ID, userID)
		if err != nil {
			return err
		}
		if củaNgười >= *pkg.MaxPerUser {
			return SellBlock{Reason: "bạn đã mua hết số lượt cho phép của gói này"}
		}
	}
	return nil
}

func đếmĐơnĐãTrả(db *store.DB, packageID, userID string) (int64, error) {
	câu := `SELECT COUNT(*) FROM orders WHERE package_id = ? AND status = 'paid'`
	tham := []any{packageID}
	if userID != "" {
		câu += ` AND user_id = ?`
		tham = append(tham, userID)
	}
	var n int64
	if err := db.SQL().QueryRow(câu, tham...).Scan(&n); err != nil {
		return 0, fmt.Errorf("đếm đơn đã trả của gói %s: %w", packageID, err)
	}
	return n, nil
}

// RetireIfSoldOut cho gói ngừng bán khi điều kiện bán đã hết.
//
// Chạy SAU một lượt mua thành công, và đó là nghĩa của "hết điều kiện bán của
// gói thì ẩn gói đi báo rõ để admin xoá": gói tự rời quầy, chứ không nằm lại
// để người tiếp theo bấm mua rồi nhận một câu từ chối.
//
// Lỗi của nó KHÔNG được làm hỏng lượt mua đã xong: người mua đã trả tiền và đã
// có gói. Người gọi ghi log rồi đi tiếp.
func RetireIfSoldOut(db *store.DB, packageID string, now int64) (bool, error) {
	pkg, errGet := GetPackage(db, packageID)
	if errGet != nil {
		return false, errGet
	}
	if pkg.RetiredAt > 0 {
		return false, nil
	}
	hết := pkg.SellUntil > 0 && now > pkg.SellUntil
	if !hết && pkg.StockTotal != nil {
		đãBán, err := đếmĐơnĐãTrả(db, packageID, "")
		if err != nil {
			return false, err
		}
		hết = đãBán >= *pkg.StockTotal
	}
	if !hết {
		return false, nil
	}
	if err := RetirePackage(db, packageID, now); err != nil {
		return false, err
	}
	return true, nil
}
