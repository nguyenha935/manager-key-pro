package plans

import (
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ĐƯỜNG ĐỌC CỦA DANH SÁCH KEY: KHÔNG GHI MỘT HÀNG NÀO.
//
// Trước bản này đường danh sách gọi BuildView cho TỪNG key, và BuildView mở hai
// giao dịch ghi (RenewDue, MarkStates) cộng một lần quét trọn bảng packages —
// tất cả cho một trang chỉ để xem. Đo trên dữ liệu đang chạy: 8 key nên tối đa
// 16 giao dịch ghi và 8 lần quét bảng gói. Con số ấy tỉ lệ thuận với số key,
// nên đây là một lỗi kiến trúc đang chờ số key lớn, không phải một lỗi đã đau.
//
// LƯỢT DỌN KHÔNG MẤT, và đó là điều phải nói rõ trước khi ai đó lo: nó vẫn chạy
// ở trang chi tiết key, trong refreshLoop, và trong chính giao dịch của đường
// tính tiền (money.PlaceHold gọi MarkStates). Bỏ nó khỏi đường danh sách chỉ bỏ
// một chỗ nó không cần chạy.
//
// Nhãn vẫn đúng vì PlansAt dùng BlockingLineDerived, tức tự suy từ số liệu thay
// vì đọc cột trạng thái dẫn xuất. Nếu ai đó đưa cột ấy trở lại thì đường này sẽ
// bắt đầu nói dối đúng vào lúc chưa có lượt dọn nào chạy.

// lôĐọc là số key mỗi câu đọc. SQLite có trần số tham số của một câu lệnh, nên
// một danh sách dài phải chia lô chứ không thể nối thêm dấu hỏi vô hạn.
const lôĐọc = 200

// ReadViews dựng view cho NHIỀU key mà không ghi gì.
//
// Trả về map theo mã key. Key không có dòng hạn mức nào vẫn CÓ mặt trong map,
// với danh sách gói rỗng: màn hình cần phân biệt "chưa có gói" với "không đọc
// được", và một mã thiếu trong map là ca thứ hai.
func ReadViews(db *store.DB, keyList []KeyFacts, now int64) (map[string]View, error) {
	out := make(map[string]View, len(keyList))
	if len(keyList) == 0 {
		return out, nil
	}

	bảng, errLabels := đọcNhãnGói(db)
	if errLabels != nil {
		return nil, errLabels
	}

	theoKey := make(map[string][]KeyPackage, len(keyList))
	mã := make([]string, 0, len(keyList))
	for _, k := range keyList {
		mã = append(mã, k.ID)
	}
	for từ := 0; từ < len(mã); từ += lôĐọc {
		đến := từ + lôĐọc
		if đến > len(mã) {
			đến = len(mã)
		}
		lô := mã[từ:đến]
		chỗTrống := strings.TrimSuffix(strings.Repeat("?,", len(lô)), ",")
		tham := make([]any, 0, len(lô))
		for _, id := range lô {
			tham = append(tham, id)
		}
		rows, errRows := queryKeyPackages(db.SQL(), `
			SELECT `+keyPackageColumns+` FROM key_packages
			WHERE key_id IN (`+chỗTrống+`) AND `+keyOwnedClause+`
			ORDER BY key_id ASC, group_priority ASC, created_at ASC, dimension ASC`,
			tham...)
		if errRows != nil {
			return nil, fmt.Errorf("đọc dòng hạn mức của %d key: %w", len(lô), errRows)
		}
		for _, row := range rows {
			theoKey[row.KeyID] = append(theoKey[row.KeyID], row)
		}
	}

	for _, k := range keyList {
		groups := GroupsForView(k.ID, theoKey[k.ID])
		plans := PlansAt(groups, now)
		gánNhãn(plans, bảng)
		view := View{KeyID: k.ID, Status: k.Status, ExpiresAt: k.ExpiresAt, Plans: plans}
		for _, plan := range plans {
			if plan.State == PlanServing {
				view.ServingPlan = plan.GroupID
				break
			}
		}
		view.State = KeyState(k, plans, now)
		view.StateTone = Tone(view.State)
		out[k.ID] = view
	}
	return out, nil
}
