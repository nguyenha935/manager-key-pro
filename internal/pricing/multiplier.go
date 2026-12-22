package pricing

import (
	"errors"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Ba phạm vi hệ số giá. Chúng NHÂN CHỒNG lên nhau chứ không cái nào thắng cái
// nào, vì chúng trả lời hai câu hỏi độc lập và cả hai câu trả lời phải còn
// nguyên:
//
//   - Hệ số nhà cung cấp và hệ số credential là giá vốn: "đường này đắt, cộng
//     một rưỡi". Nó nói về phía CUNG, đặt một lần cho mọi người.
//   - Hệ số key là hợp đồng với khách: "tài khoản này giảm một nửa". Nó nói về
//     phía CẦU, đặt riêng từng khách.
//
// Chọn một cái thắng sẽ lặng lẽ vứt quyết định kia đi: khách được giảm giá sẽ
// đồng thời thoát luôn phần cộng giá vốn của mọi đường đắt, tức người vận hành
// bán dưới giá vốn mà không ai nói cho biết. Nhân vào thì 1,5 × 0,5 = 0,75
// đúng là "cộng giá vốn rồi giảm cho khách", và phép nhân không phụ thuộc thứ
// tự.
const (
	ScopeProvider = "provider"
	ScopeUpstream = "upstream"
	ScopeKey      = "key"
)

// EffectiveMultiplier là hệ số cuối cùng nhân vào số tiền của một lượt.
//
// Lỗi đọc được nuốt về 1 CÓ CHỦ ĐÍCH: hàm này chạy trên đường tính tiền, và một
// lần đọc hỏng không được phép bịa ra giá. 1 là phần tử trung hoà, nó tính đúng
// đơn giá đã giải, tức đúng như khi tính năng này chưa tồn tại.
func EffectiveMultiplier(db *store.DB, provider, upstreamID, keyID string) float64 {
	mult := 1.0
	for _, pair := range [][2]string{
		{ScopeProvider, provider},
		{ScopeUpstream, upstreamID},
		{ScopeKey, keyID},
	} {
		if pair[1] == "" {
			continue
		}
		v, ok := multiplierOf(db, pair[0], pair[1])
		// Nguồn tự thêm từng mang chung tên họ "mkp-embed", nay mỗi nguồn một tên
		// "mkp-embed-<mã>". Hệ số đặt cho tên họ áp cho mọi nguồn trong họ chưa có
		// hệ số riêng, đúng như trang Hệ số nói.
		if kind, _, own := plans.OwnProviderSourceID(pair[1]); !ok && own && pair[0] == ScopeProvider {
			v, ok = multiplierOf(db, ScopeProvider, "mkp-"+kind)
		}
		if ok {
			mult *= v
		}
	}
	if mult <= 0 {
		return 1
	}
	return mult
}

func multiplierOf(db *store.DB, scope, scopeID string) (float64, bool) {
	var v float64
	err := db.SQL().QueryRow(
		`SELECT multiplier FROM price_multipliers WHERE scope = ? AND scope_id = ?`,
		scope, scopeID).Scan(&v)
	if err != nil || v <= 0 {
		return 0, false
	}
	return v, true
}

// ErrInvalidValue là lỗi do giá trị người vận hành nhập, không phải do hệ. Tầng
// API trả nó thành 400.
var ErrInvalidValue = errors.New("giá trị không hợp lệ")

// SetMultiplier đặt hoặc sửa một hệ số.
func SetMultiplier(db *store.DB, scope, scopeID string, multiplier float64, note string) error {
	switch scope {
	case ScopeProvider, ScopeUpstream, ScopeKey:
	default:
		return fmt.Errorf("%w: phạm vi hệ số %q", ErrInvalidValue, scope)
	}
	if scopeID == "" {
		return fmt.Errorf("%w: thiếu đối tượng của hệ số", ErrInvalidValue)
	}
	if multiplier <= 0 || multiplier > 1000 {
		return fmt.Errorf("%w: hệ số phải lớn hơn 0 và tối đa 1000, nhận %v", ErrInvalidValue, multiplier)
	}
	_, err := db.SQL().Exec(`
		INSERT INTO price_multipliers (scope, scope_id, multiplier, note, updated_at)
		VALUES (?,?,?,?,?)
		ON CONFLICT(scope, scope_id) DO UPDATE
		   SET multiplier = excluded.multiplier,
		       note       = excluded.note,
		       updated_at = excluded.updated_at`,
		scope, scopeID, multiplier, note, store.Now())
	if err != nil {
		return fmt.Errorf("đặt hệ số %s/%s: %w", scope, scopeID, err)
	}
	return nil
}
