package request

import (
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/nguyenha935/manager-key-pro/internal/quota"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// lầnThuĐầu nói ra MỘT dòng ở lần thu hạn mức đầu tiên của tiến trình.
//
// Nguồn bị động không có cách nào khác để biết nó có chạy: nó không gọi ra
// ngoài, không ghi nhật ký, và im lặng khi không tiêu đề nào khớp. Im lặng khi
// đúng và im lặng khi dây bị đứt trông giống nhau hoàn toàn, và đó đúng là cái
// bẫy đã làm một bản vá máy chủ chạy sạch mà không lọc gì cả.
//
// Một lần mỗi tiến trình, nên nó không thành tiếng ồn.
var lầnThuĐầu sync.Once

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
	nguồn := make([]string, 0, len(obs))
	for _, o := range obs {
		o.AuthID = authID
		// SaveObserved, KHÔNG Save: đường này đọc tiêu đề của một phản hồi
		// thường, nó không gọi API hạn mức nào nên nó không được dịch mốc thử.
		if errSave := quota.SaveObserved(e.DB, o, now); errSave != nil {
			log.Printf("[mkp] ghi hạn mức từ tiêu đề %s: %v", authID, errSave)
			return
		}
		phần := o.Source + "/" + o.Scope
		if pct, ok := o.PercentUsed(); ok {
			phần += fmt.Sprintf(" %.0f%%", pct)
		}
		nguồn = append(nguồn, phần)
	}
	lầnThuĐầu.Do(func() {
		log.Printf("[mkp] hạn mức đọc từ tiêu đề phản hồi đã chạy: %s",
			strings.Join(nguồn, ", "))
	})
}
