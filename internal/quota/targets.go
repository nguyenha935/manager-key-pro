package quota

import (
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TargetsProbeable liệt kê MỌI credential dò được, credential đã đặt trần
// phần trăm xếp lên trước.
//
// VÌ SAO KHÔNG CÒN LỌC THEO TRẦN. Bản trước chỉ dò credential đã có ràng buộc
// trần phần trăm, và số đo cho thấy cửa ấy đóng kín: bảng key_account_bindings
// rỗng hoàn toàn, nên mỗi vòng xét 0 credential và đường dò chủ động chưa từng
// chạy một lần nào trong suốt thời gian nó đã được triển khai. Sáu bể có trong
// bảng đều đến từ nguồn bị động đọc tiêu đề phản hồi.
//
// Cửa ấy còn đặt ngược về thứ tự: người vận hành đặt trần phần trăm DỰA VÀO
// con số hạn mức, nên đòi có trần trước khi dò là đòi một thứ chỉ có sau khi
// dò. Người vận hành chốt rõ: cài đặt xong thì hiện hạn mức một lần, rồi mới tự dò lại.
//
// Thay cửa ấy bằng hai thứ khác, và cả hai đều đã có sẵn:
//   - anyDue: sàn ba mươi giây, mốc làm mới của nhà cung cấp và tuổi của con số,
//     nên một credential vừa đọc xong không bị hỏi lại.
//   - Trần mỗi lượt ở phần nối dây: một lượt chỉ dò một nhúm, nên 151
//     credential OAuth của máy này không biến thành 151 lời gọi cùng lúc.
//
// Thứ tự: credential có trần phần trăm trước, vì con số của chúng đang được
// dùng để CHẶN, rồi tới credential LÂU CHƯA THỬ NHẤT.
//
// Mốc thử lần cuối là thứ làm cửa sổ quay vòng. Bản trước xếp theo "chưa dò lần
// nào trước", và nó chỉ đúng ở lượt quét nguội đầu tiên: khi mọi credential đã
// có hàng thì khoá xếp ấy bằng nhau hết, thứ tự rơi về id, và cửa sổ tám
// credential ghim cứng vào đúng tám id đầu mãi mãi. Xếp theo mốc thử thì một
// credential vừa được thử tự rơi xuống cuối, và credential chưa dò lần nào vẫn
// đứng đầu vì mốc của nó là không.
//
// Lọc theo probe nằm ở đây chứ không ở SQL, vì bảng đăng ký sống trong mã Go.
func TargetsProbeable(db *store.DB) ([]Target, error) {
	if db == nil {
		return nil, fmt.Errorf("thiếu cơ sở dữ liệu")
	}
	rows, errQuery := db.SQL().Query(`
		SELECT a.id, COALESCE(a.auth_index, ''), COALESCE(a.provider, ''),
		       COALESCE(a.base_url, ''), COALESCE(a.kind, ''),
		       EXISTS(SELECT 1 FROM key_account_bindings b
		               WHERE b.account_ref = a.id AND b.cap_kind = 'quota_percent'
		                 AND b.enabled = 1) AS coTran,
		       COALESCE((SELECT MAX(q.attempted_at) FROM credential_quota q
		                  WHERE q.auth_id = a.id), 0) AS thuLanCuoi
		  FROM upstream_accounts a
		 WHERE COALESCE(a.status, '') <> 'gone' AND COALESCE(a.disabled, 0) = 0
		 ORDER BY coTran DESC, thuLanCuoi ASC, a.id`)
	if errQuery != nil {
		return nil, fmt.Errorf("liệt kê credential dò được: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]Target, 0, 32)
	for rows.Next() {
		var (
			t          Target
			kind       string
			coTran     int
			thuLanCuối int64
		)
		if err := rows.Scan(&t.AuthID, &t.AuthIndex, &t.Provider, &t.BaseURL,
			&kind, &coTran, &thuLanCuối); err != nil {
			return nil, fmt.Errorf("đọc hàng credential: %w", err)
		}
		if strings.TrimSpace(t.AuthID) == "" {
			continue
		}
		if !Probeable(t.Provider, t.BaseURL, kind) {
			continue
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("duyệt hàng credential: %w", err)
	}
	return out, nil
}

// TargetFor dựng một mục tiêu cho MỘT credential, để dò ngay lúc người vận
// hành vừa thêm nó vào hoặc vừa bấm làm mới.
func TargetFor(db *store.DB, authID string) (Target, error) {
	var t Target
	if db == nil || strings.TrimSpace(authID) == "" {
		return t, fmt.Errorf("thiếu cơ sở dữ liệu hoặc định danh credential")
	}
	err := db.SQL().QueryRow(`
		SELECT id, COALESCE(auth_index, ''), COALESCE(provider, ''), COALESCE(base_url, '')
		  FROM upstream_accounts WHERE id = ?`, authID).
		Scan(&t.AuthID, &t.AuthIndex, &t.Provider, &t.BaseURL)
	if err != nil {
		return Target{}, fmt.Errorf("đọc credential %s: %w", authID, err)
	}
	return t, nil
}
