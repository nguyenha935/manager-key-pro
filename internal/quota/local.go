package quota

import (
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// LocalUsage là mức MKP tự đếm được cho một credential kể từ một mốc.
type LocalUsage struct {
	Requests int64
	Tokens   int64
}

// CountSince đếm mức dùng của một credential kể từ mốc neo, theo milli giây.
//
// Đếm trên bảng chốt tiền chứ không trên bảng request: một request có thể đi
// qua nhiều credential khi máy chủ retry, và chỉ dòng chốt mới nói credential
// nào thật sự phục vụ lượt nào.
//
// Chỉ đếm dòng 'served'. Dòng của lượt bị ngắt có tiền riêng nhưng nhà cung
// cấp thường không tính chúng vào hạn mức, và cộng chúng vào là tự đếm vượt.
func CountSince(db *store.DB, authID string, sinceMillis int64) (LocalUsage, error) {
	var out LocalUsage
	if db == nil || authID == "" {
		return out, fmt.Errorf("thiếu cơ sở dữ liệu hoặc định danh credential")
	}
	err := db.SQL().QueryRow(`
		SELECT COUNT(*), COALESCE(SUM(total_tokens), 0)
		  FROM settlements
		 WHERE auth_id = ? AND attempt_key = 'served' AND settled_at >= ?`,
		authID, sinceMillis).Scan(&out.Requests, &out.Tokens)
	if err != nil {
		return LocalUsage{}, fmt.Errorf("đếm mức dùng tại chỗ: %w", err)
	}
	return out, nil
}

// ApplyLocal cộng phép đếm tại chỗ lên một quan sát, và CHỈ khi nhà cung cấp
// không tự khai mức đã dùng.
//
// Bốn điều kiện, chép đúng applyLocalUsageFallback của OmniRoute:
//
//  1. Phải có mẫu số. Không có Total thì không quy ra phần trăm được, và đoán
//     mẫu số là bịa.
//  2. Nhà cung cấp phải KHÔNG khai mức đã dùng. Họ khai rồi thì con số của họ
//     đúng hơn: nó gồm cả phần tiêu qua đường khác mà MKP không thấy.
//  3. Phép đếm neo vào ResetAt của chính bản chụp, không phải vào "giờ trước".
//     Đây là bài học 9router ghi ở lifetimeStartedAt: thiếu mốc neo thì đếm
//     TẤT CẢ lịch sử, và một credential chạy nhiều tháng sẽ bị coi là cạn ngay
//     giây đầu tiên bật trần.
//  4. Chặn trần trên Total, và đánh dấu nguồn là suy ra, để giao diện nói được
//     "đây là số MKP tự đếm" chứ không trưng nó như lời khai của nhà cung cấp.
//
// Neo vào ResetAt cần một lưu ý: ResetAt là mốc TỚI, nên mốc neo là mốc reset
// của kỳ TRƯỚC. Không suy ra được kỳ trước từ một mốc tới thì lấy ObservedAt
// làm neo, và khi đó con số chỉ tính phần tiêu SAU lần đọc thật, tức là thu
// thiếu chứ không thu vượt. Đó là chiều an toàn có chủ ý.
func ApplyLocal(db *store.DB, o Observation, now int64) (Observation, error) {
	if o.Total <= 0 || o.Unlimited {
		return o, nil
	}
	if o.Dimension != DimRequest && o.Dimension != DimToken {
		return o, nil
	}
	// Nhà cung cấp đã khai mức dùng thì tin họ.
	if o.Used > 0 {
		return o, nil
	}
	anchor := o.ObservedAt
	if anchor <= 0 {
		return o, nil
	}
	used, errCount := CountSince(db, o.AuthID, anchor)
	if errCount != nil {
		return o, errCount
	}
	var local float64
	switch o.Dimension {
	case DimRequest:
		local = float64(used.Requests)
	case DimToken:
		local = float64(used.Tokens)
	}
	if local <= 0 {
		return o, nil
	}
	merged := FromUsedTotal(local, o.Total, o.Dimension)
	merged.AuthID = o.AuthID
	merged.Scope = o.Scope
	merged.ResetAt = o.ResetAt
	merged.ObservedAt = o.ObservedAt
	merged.Source = o.Source + "+local"
	return merged, nil
}
