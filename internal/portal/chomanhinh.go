package portal

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/account"
)

// chỗTheoChủ cho mỗi tài khoản ĐÚNG MỘT lượt đọc màn hình cùng lúc.
//
// Hệ chỉ có store.ScreenSlots chỗ cho mọi trang, kể cả trang quản trị. Thiếu
// phép này thì một người mở vài chục trang thống kê cùng lúc là chiếm hết chỗ và
// lấp đầy hàng đợi: khách khác nhận "hệ đang bận", và người vận hành cũng vậy.
// Các lượt thừa của một người chờ sau lượt của chính họ, ở ngoài hàng đợi chung.
type chỗTheoChủ struct {
	mu  sync.Mutex
	chỗ map[string]*chỗMộtChủ
}

type chỗMộtChủ struct {
	lượt chan struct{}
	// số là số lượt đang chạy hay đang chờ của chủ này. Về 0 thì bỏ khỏi sổ, để
	// sổ không phình theo số tài khoản và địa chỉ từng ghé.
	số int
}

// giữ chờ tới lượt của chủ, tối đa chờ. Trả false khi hết giờ hoặc khi người gọi
// đã bỏ đi: trang bị tải lại thì lượt cũ không được đứng chắn lượt mới.
func (c *chỗTheoChủ) giữ(ctx context.Context, chủ string, chờ time.Duration) (func(), bool) {
	c.mu.Lock()
	if c.chỗ == nil {
		c.chỗ = map[string]*chỗMộtChủ{}
	}
	m := c.chỗ[chủ]
	if m == nil {
		m = &chỗMộtChủ{lượt: make(chan struct{}, 1)}
		c.chỗ[chủ] = m
	}
	m.số++
	c.mu.Unlock()
	rời := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if m.số--; m.số == 0 {
			delete(c.chỗ, chủ)
		}
	}
	hẹn := time.NewTimer(chờ)
	defer hẹn.Stop()
	select {
	case m.lượt <- struct{}{}:
		return func() { <-m.lượt; rời() }, true
	case <-hẹn.C:
	case <-ctx.Done():
	}
	rời()
	return nil, false
}

// chủCủaLượt gọi tên người đứng sau một lượt đọc: chủ của phiên, hoặc chủ của
// key ở ba tuyến tra cứu key. Theo TÀI KHOẢN chứ không theo phiên hay key, vì
// một người mở được nhiều phiên và giữ nhiều key.
//
// Không nhận ra ai thì tính theo địa chỉ: tuyến phía sau sẽ từ chối lượt ấy.
func (s *Server) chủCủaLượt(r *http.Request) string {
	if strings.HasPrefix(r.URL.Path, "/v1/key/") {
		if key, err := s.keyFromRequest(r); err == nil {
			return key.UserID
		}
	} else if cookie, err := r.Cookie(sessionCookie); err == nil {
		if phiên, errPhiên := account.SessionByToken(s.db, cookie.Value); errPhiên == nil {
			return phiên.UserID
		}
	}
	return "ip:" + s.clientIP(r)
}
