// Package portal chạy cổng HTTP riêng cho người dùng cuối.
//
// Vì sao phải là listener riêng chứ không dùng tuyến quản trị của máy chủ: máy
// chủ chỉ định tuyến GET tới tài nguyên của plugin, còn trang người dùng cần
// POST cho đăng nhập, mua gói và nạp ví. Đó là lý do kỹ thuật duy nhất, và nó
// không đổi.
//
// Ở bậc này cổng chỉ trả lời hai việc: một mốc sống để quy trình triển khai
// biết tiến trình đã dựng xong, và một câu nói rõ trang người dùng đang được
// viết lại. Trả 503 kèm câu chữ tử tế chứ không để cổng im lặng: cổng im lặng
// bị đọc thành tiến trình chết, và quy trình triển khai sẽ lùi bản dù plugin
// vẫn đang phục vụ bình thường.
package portal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Server là cổng người dùng.
type Server struct {
	http *http.Server
	addr string
	db   *store.DB
	// startedAt là mốc tiến trình dựng cổng, để trang tình trạng nói được
	// plugin đã chạy bao lâu.
	startedAt int64
}

// Start dựng và chạy cổng trên một luồng riêng.
//
// Địa chỉ rỗng nghĩa là tắt cổng, và đó là lựa chọn hợp lệ chứ không phải lỗi
// cấu hình. Lỗi mở cổng KHÔNG làm hỏng cả plugin: mất trang người dùng thì
// khách vẫn gọi được API, còn dừng plugin vì một cổng phụ là biến một phiền
// toái thành một lần ngừng phục vụ.
func Start(db *store.DB, addr string) (*Server, error) {
	if addr == "" {
		return nil, nil
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("mở cổng người dùng tại %s: %w", addr, err)
	}

	// Địa chỉ lấy từ chính listener chứ không từ tham số: cấu hình có thể ghi
	// cổng 0 để hệ tự chọn, và khi đó tham số không nói được cổng thật.
	s := &Server{addr: listener.Addr().String(), db: db, startedAt: store.Now()}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", s.health)
	mux.HandleFunc("/", s.upgrading)
	s.http = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		if err := s.http.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[mkp] cổng người dùng dừng: %v", err)
		}
	}()
	log.Printf("[mkp] cổng người dùng đang nghe tại %s", addr)
	return s, nil
}

// health là mốc sống mà quy trình triển khai chờ.
//
// Nó trả 200 ngay cả khi trang người dùng chưa có, vì nó trả lời một câu khác:
// tiến trình đã dựng xong và đang nhận kết nối.
func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	body := map[string]any{
		"status":         "ok",
		"schema_version": store.SchemaVersion,
		"started_at":     s.startedAt,
		"uptime_ms":      store.Now() - s.startedAt,
		"portal":         "upgrading",
	}
	if s.db != nil {
		if err := s.db.SQL().PingContext(r.Context()); err != nil {
			body["status"] = "degraded"
			body["database"] = "không đọc được"
		}
	}
	writeJSON(w, http.StatusOK, body)
}

// upgrading trả lời mọi đường khác.
func (s *Server) upgrading(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Retry-After", "3600")
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{
		"status":  "upgrading",
		"message": "Trang người dùng đang được viết lại. API vẫn phục vụ bình thường.",
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Printf("[mkp] ghi câu trả lời cổng người dùng: %v", err)
	}
}

// Close đóng cổng, chờ các kết nối đang dở tối đa năm giây.
func (s *Server) Close() error {
	if s == nil || s.http == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.http.Shutdown(ctx); err != nil {
		return fmt.Errorf("đóng cổng người dùng: %w", err)
	}
	return nil
}

// Addr trả địa chỉ đang nghe, rỗng khi cổng tắt.
func (s *Server) Addr() string {
	if s == nil {
		return ""
	}
	return s.addr
}
