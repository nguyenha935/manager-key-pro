package plugin

import (
	"log"
	"strings"
	"sync"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// BỘ ĐỆM DANH SÁCH MODEL HOST ĐANG PHỤC VỤ.
//
// intercept_before nằm TRÊN đường request: mọi thứ nó làm đều cộng vào độ trễ của
// từng lượt gọi. fetchHostServedModels mở một HTTP request tới loopback với timeout
// 8 giây — gọi nó mỗi lần là biến một lần host chậm thành mọi request chậm theo.
//
// Nên danh sách được đệm và làm mới theo nền. Cổng chặn chỉ đọc bộ đệm trong bộ nhớ.
//
// ── FAIL-OPEN, VÀ VÌ SAO ĐÓ LÀ HƯỚNG ĐÚNG ───────────────────────────────────
//
// Không đọc được /v1/models thì cổng CHO QUA, không chặn. Anh Hà chốt điều này và lý
// do là đúng: nếu model thật sự không khả dụng thì CHÍNH HOST sẽ từ chối — mkp chặn
// trước chỉ để tiết kiệm một vòng đi ra ngoài, chứ nó không phải nơi duy nhất biết.
// Đổi chiều thì một lỗi đọc loopback (host đang restart, mạng nội bộ nghẽn) thành
// mất TOÀN BỘ lưu lượng, và đó là thiệt hại lớn hơn nhiều lần.
//
// Cùng một nguyên tắc đã áp ở chỗ khác trong plugin: một cổng không đọc được bằng
// chứng thì không được kết luận.
type servedModelCache struct {
	mu      sync.RWMutex
	models  map[string]bool
	fetched int64 // mốc lần đọc THÀNH CÔNG gần nhất, ms
	ok      bool  // đã từng đọc được lần nào chưa
}

var servedModels = &servedModelCache{models: map[string]bool{}}

// servedModelTTL là tuổi tối đa của bộ đệm trước khi vòng làm mới ghi lại.
//
// 5 phút: model được thêm/tắt bằng tay ở config host, không phải mỗi giây. Ngắn hơn
// là gọi loopback vô ích; dài hơn thì một model vừa bật vẫn bị chặn quá lâu.
const servedModelTTL = 5 * time.Minute

// Allows nói model này có nằm trong danh sách host đang phục vụ hay không.
//
// Trả về (cho phép, đã có bằng chứng). Vế thứ hai là vế FAIL-OPEN: false nghĩa là bộ
// đệm chưa từng đọc được gì, nên người gọi phải cho qua thay vì kết luận.
func (c *servedModelCache) Allows(model string) (bool, bool) {
	name := strings.ToLower(strings.TrimSpace(model))
	if name == "" {
		return true, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.ok || len(c.models) == 0 {
		return true, false
	}
	return c.models[name], true
}

// Snapshot trả bản chụp để UI và test đọc, kèm mốc đọc gần nhất.
func (c *servedModelCache) Snapshot() (map[string]bool, int64, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[string]bool, len(c.models))
	for k := range c.models {
		out[k] = true
	}
	return out, c.fetched, c.ok
}

// replace ghi danh sách mới. Danh sách RỖNG không bao giờ ghi đè bản cũ đang dùng:
// /v1/models trả 200 với data rỗng là hình dạng của một host vừa khởi động chưa nạp
// xong registry, và coi nó là "không model nào khả dụng" sẽ chặn sạch lưu lượng.
func (c *servedModelCache) replace(ids []string, now int64) {
	next := make(map[string]bool, len(ids))
	for _, id := range ids {
		if name := strings.ToLower(strings.TrimSpace(id)); name != "" {
			next[name] = true
		}
	}
	if len(next) == 0 {
		return
	}
	c.mu.Lock()
	c.models, c.fetched, c.ok = next, now, true
	c.mu.Unlock()
}

// refreshServedModels đọc /v1/models một lần và ghi vào bộ đệm.
func refreshServedModels(configPath string) {
	if configPath == "" {
		return
	}
	served, errServed := fetchHostServedModels(configPath)
	if errServed != nil {
		// KHÔNG xoá bộ đệm cũ: một lần đọc lỗi không làm mọi model biến thành
		// không khả dụng. Bản cũ vẫn đúng hơn là không có gì.
		log.Printf("[mkp] doc /v1/models de chan model khong kha dung: %v", errServed)
		return
	}
	ids := make([]string, 0, len(served))
	for _, m := range served {
		ids = append(ids, m.ID)
	}
	servedModels.replace(ids, store.Now())
}

// startServedModelRefresh làm mới bộ đệm theo nền cho suốt đời tiến trình.
//
// Không nằm trong janitor vì đây không phải một vòng dọn dữ liệu: nó không sửa một
// con số hay một nhãn nào của request, nó chỉ giữ một bản chụp cấu hình host.
//
// ── VÌ SAO PHẢI THỬ LẠI NHANH Ở ĐẦU ─────────────────────────────────────────
//
// Plugin boot TRƯỚC khi host mở cổng nghe, nên lần đọc đầu tiên LUÔN thất bại. Đo trên
// hệ thật 2026-09-07, ngay lần deploy đầu của cổng này:
//
//	doc /v1/models de chan model khong kha dung: dial tcp 127.0.0.1:8317:
//	connect: connection refused
//
// Nếu chỉ có nhịp 5 phút thì cổng chặn im lặng suốt 5 phút đầu mỗi lần restart. Vì
// cổng fail-open nên không ai thấy gì sai — và đó đúng là loại lỗi dễ để nguyên: nó
// không gây lỗi, nó chỉ không làm việc.
//
// Nên nhịp đầu NGẮN và tự dừng khi đã đọc được: thử mỗi 3 giây tới lần thành công đầu
// tiên rồi chuyển sang nhịp TTL. Có trần số lần thử để một host không bao giờ mở cổng
// cũng không sinh vòng lặp bận vĩnh viễn.
func startServedModelRefresh(configPath string) {
	if configPath == "" {
		log.Printf("[mkp] khong biet duong config host: bo qua chan model khong kha dung")
		return
	}
	go func() {
		// 40 lần × 3 giây = 2 phút, thừa cho một lần khởi động host.
		for attempt := 0; attempt < 40; attempt++ {
			refreshServedModels(configPath)
			if _, _, ok := servedModels.Snapshot(); ok {
				break
			}
			time.Sleep(3 * time.Second)
		}
		ticker := time.NewTicker(servedModelTTL)
		defer ticker.Stop()
		for range ticker.C {
			refreshServedModels(configPath)
		}
	}()
}
