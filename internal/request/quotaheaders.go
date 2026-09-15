package request

import (
	"log"

	"github.com/nguyenha935/manager-key-pro/internal/quota"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// noteQuotaHeaders ghi hạn mức đọc được từ tiêu đề phản hồi của nhà cung cấp.
//
// Chạy trên đường nóng, nên ba luật:
//
//  1. Không tiêu đề nào khớp thì thoát ngay, không đụng cơ sở dữ liệu. Phần
//     lớn phản hồi không mang tiêu đề hạn mức nào, nên đây là nhánh thường.
//  2. Không biết credential nào phục vụ thì bỏ, vì một quan sát không gắn được
//     vào credential thì vô dụng và còn có thể gán sai.
//  3. Lỗi ghi KHÔNG làm hỏng request. Hạn mức là số liệu phụ trợ; đánh đổi
//     một lượt gọi của khách để ghi nó là sai chiều.
func (e *Engine) noteQuotaHeaders(requestID string, headers map[string][]string) {
	if e == nil || e.DB == nil || len(headers) == 0 {
		return
	}
	now := store.Now()
	obs := quota.FromHeaders(headers, now)
	if len(obs) == 0 {
		return
	}
	f, ok := e.lookup(requestID)
	if !ok {
		return
	}
	f.mu.Lock()
	authID := f.SelectedAuthID
	f.mu.Unlock()
	if authID == "" {
		return
	}
	for _, o := range obs {
		o.AuthID = authID
		if errSave := quota.Save(e.DB, o, now); errSave != nil {
			log.Printf("[mkp] ghi hạn mức từ tiêu đề %s: %v", authID, errSave)
			return
		}
	}
}
