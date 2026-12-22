package catalog

import (
	"log"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// HostCache giữ lần đọc config.yaml gần nhất, đọc lại khi tệp đổi.
//
// KHOÁ NẰM TRONG BỘ NHỚ. Máy chủ không gọi embeddings hay Gemini Live hộ, nên
// hai đường ấy của plugin phải cầm đúng khoá máy chủ sẽ dùng để gọi đúng nhà
// cung cấp ấy. Khoá không bao giờ đi xuống đĩa, vào nhật ký, hay ra một tuyến
// nào; nó chỉ đi tới chính nhà cung cấp, như với máy chủ.
//
// Giá trị rỗng dùng được ngay.
type HostCache struct {
	mu   sync.Mutex
	path string
	mod  time.Time
	size int64
	host HostCredentials
	ok   bool
	// hỏng: lần đọc gần nhất của Serving không được, và nhật ký đã nói rồi.
	hỏng bool
}

// Read trả mọi credential khai trong tệp, đọc lại khi đường dẫn, mốc sửa hay
// độ dài tệp đổi. Người vận hành sửa config.yaml thì lần gọi sau thấy ngay.
func (c *HostCache) Read(path string) (HostCredentials, error) {
	st, err := os.Stat(path)
	if err != nil {
		return HostCredentials{}, err
	}
	c.mu.Lock()
	if c.ok && c.path == path && c.mod.Equal(st.ModTime()) && c.size == st.Size() {
		host := c.host
		c.mu.Unlock()
		return host, nil
	}
	c.mu.Unlock()
	host, err := ReadHostCredentials(path)
	if err != nil {
		return HostCredentials{}, err
	}
	c.mu.Lock()
	c.path, c.mod, c.size, c.host, c.ok = path, st.ModTime(), st.Size(), host, true
	c.mu.Unlock()
	return host, nil
}

// Serving là Read cho đường phục vụ khách: tệp đang đọc không được (sửa sai một dòng,
// đang ghi dở) thì dùng bản đọc được gần nhất, như chính CPA vẫn chạy trên cấu hình cũ
// của nó. Chưa đọc được lần nào thì trả rỗng: nguồn riêng của plugin mang khoá của
// chính nó, không cần tệp này.
//
// Phép quét danh sách model KHÔNG dùng hàm này: nó xoá những hàng tệp không còn khai,
// nên phải biết là tệp đọc không được.
func (c *HostCache) Serving(path string) HostCredentials {
	if path = strings.TrimSpace(path); path == "" {
		return HostCredentials{}
	}
	host, err := c.Read(path)
	c.mu.Lock()
	defer c.mu.Unlock()
	if err == nil {
		c.hỏng = false
		return host
	}
	if !c.hỏng {
		c.hỏng = true
		log.Printf("[mkp] không đọc được config.yaml của CPA, phục vụ khách bằng bản đọc được gần nhất: %v", err)
	}
	if c.path != path {
		return HostCredentials{}
	}
	return c.host
}

// Excluded nói một model có bị loại bởi excluded-models của khối không. Mẫu
// so không phân biệt hoa thường, "*" khớp mọi chuỗi, và khớp cả tên gửi nhà
// cung cấp lẫn tên khách gọi, đúng như máy chủ.
func Excluded(patterns []string, m ConfigModel) bool {
	for _, p := range patterns {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		re, err := regexp.Compile("(?i)^" + strings.ReplaceAll(regexp.QuoteMeta(p), `\*`, ".*") + "$")
		if err != nil {
			continue
		}
		if re.MatchString(strings.TrimSpace(m.Name)) || re.MatchString(m.Exposed()) {
			return true
		}
	}
	return false
}
