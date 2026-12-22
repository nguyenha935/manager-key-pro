// Package upstreamhttp dựng bộ gọi HTTP tới nhà cung cấp cho mọi đường plugin tự
// phục vụ (Embeddings, Rerank, Decision, Gemini Live).
//
// Một chỗ dựng cho cả bốn, vì cả bốn cần đúng ba tính chất: đường nối chết phải bị
// phát hiện trước khi khách bỏ đi, câu trả lời chậm mà còn sống không bị cắt, và
// khoá của người vận hành không theo lệnh chuyển hướng sang máy khác.
package upstreamhttp

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Mọi lượt gọi tới một nhà cung cấp HTTP/2 đi chung MỘT đường nối. Đường ấy chết mà
// không ai đóng (NAT quên phiên, đứt tuyến) thì mọi lượt sau, bằng mọi khoá, treo cho
// tới khi khách bỏ đi: đo ngày 2026-12-22, mười lượt liền trong hai phút rưỡi, khách
// bỏ sau 9,7 giây.
//
// Đường im lặng quá pingAfter thì hỏi thăm nó một lần, quá pingWait không thưa thì
// đóng. Hỏi thăm là việc của tầng HTTP/2, nên câu trả lời lâu bao nhiêu cũng không bị
// cắt khi máy chủ còn sống. Tổng hai số phải dưới 9,7 giây, để lượt đang chờ còn kịp
// sang khoá khác.
const (
	pingAfter = 5 * time.Second
	pingWait  = 3 * time.Second
	dialWait  = 5 * time.Second
)

// Clients giữ một bộ kết nối cho mỗi proxy. Giá trị rỗng dùng được ngay.
type Clients struct {
	mu      sync.Mutex
	byProxy map[string]*http.Transport
}

// For trả bộ gọi đi qua proxy đầu tiên khác rỗng, không có proxy nào thì gọi thẳng.
func (c *Clients) For(proxies ...string) *http.Client {
	proxy := ""
	for _, p := range proxies {
		if proxy = strings.TrimSpace(p); proxy != "" {
			break
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	tr, ok := c.byProxy[proxy]
	if !ok {
		var via func(*http.Request) (*url.URL, error)
		if proxy != "" {
			if u, err := url.Parse(proxy); err == nil && u.Host != "" {
				via = http.ProxyURL(u)
			} else {
				// Không ghi chuỗi proxy: nó thường mang mật khẩu.
				log.Printf("[mkp] proxy của một nguồn không đọc được, gọi thẳng")
			}
		}
		if c.byProxy == nil {
			c.byProxy = map[string]*http.Transport{}
		}
		tr = newTransport(via)
		c.byProxy[proxy] = tr
	}
	return &http.Client{Transport: tr, CheckRedirect: SameOrigin}
}

// New dựng một bộ gọi riêng, đi qua proxy của môi trường như mặc định của Go, có hạn
// cho cả lượt gọi.
func New(timeout time.Duration) *http.Client {
	return &http.Client{Transport: newTransport(http.ProxyFromEnvironment), CheckRedirect: SameOrigin, Timeout: timeout}
}

func newTransport(proxy func(*http.Request) (*url.URL, error)) *http.Transport {
	return &http.Transport{
		Proxy:               proxy,
		DialContext:         (&net.Dialer{Timeout: dialWait}).DialContext,
		TLSHandshakeTimeout: dialWait,
		// Tự đặt DialContext thì Go tắt HTTP/2, phải bật lại.
		ForceAttemptHTTP2:   true,
		HTTP2:               &http.HTTP2Config{SendPingTimeout: pingAfter, PingTimeout: pingWait},
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     90 * time.Second,
	}
}

// SameOrigin chỉ đi theo lệnh chuyển hướng trong cùng máy chủ và cùng giao thức.
//
// Sang máy khác thì Go bỏ Authorization nhưng vẫn gửi mọi tiêu đề còn lại, mà khoá
// Gemini, khoá của Decision và khoá đặt tay đều nằm ở tiêu đề khác; 307 và 308 còn gửi
// lại cả nội dung của khách. Trả lỗi thay vì trả nguyên câu 3xx: lỗi nói được vì sao
// cho người vận hành, và là lỗi của nguồn chứ không của khách.
func SameOrigin(req *http.Request, via []*http.Request) error {
	from := via[0].URL
	if req.URL.Scheme != from.Scheme || !strings.EqualFold(req.URL.Host, from.Host) {
		return fmt.Errorf("nhà cung cấp chuyển hướng sang máy khác (%s), không gửi khoá theo; sửa Base URL nếu đó là địa chỉ mới", req.URL.Hostname())
	}
	if len(via) >= 10 {
		return errors.New("nhà cung cấp chuyển hướng quá nhiều lần")
	}
	return nil
}
