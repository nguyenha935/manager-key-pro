// Package systemone phục vụ POST /v1/systemone thay cho máy chủ.
//
// System One là lối gọi của các model QUYẾT ĐỊNH (Jev của TypeSafe AI, GPT 6
// Luna Decision, Gemini Decision 1): khách gửi một trạng thái (state) và các
// câu hỏi có kiểu (questions: noul, choice, score), model trả giá trị và xác
// suất cho từng câu chứ không sinh chữ. Lối này KHÔNG phải chat completions:
// OpenCode phục vụ nó ở /inference/systemone/v1/systemone, TypeSafe ở
// /v1/systemone. CPA không có đường nào cho nó (đã tìm trong mã nguồn 8.1.2:
// không có chữ systemone, typesafe hay jev), và plugin không mở được tuyến mới
// trên cổng của máy chủ. Nên cổng người dùng của plugin nhận request, plugin tự
// gọi nhà cung cấp, và chốt tiền qua đúng cổng nhận và hàm chốt của mọi request
// khác, như đường embeddings.
//
// NGUỒN do người vận hành khai trên trang API bổ sung: địa chỉ gốc (như
// TYPESAFE_BASE_URL của SDK; đường gọi và đường liệt kê do plugin tự dò, xem
// routes.go), danh sách model, và khoá. Khoá lấy theo một trong hai cách: dùng khoá của một khối
// credential đã khai trong config.yaml của CPA (plugin đọc khoá từ tệp ấy ở
// lúc gọi, không chép đi đâu), hoặc một khoá riêng mã hoá bằng encryption_key
// của plugin như nguồn embedding riêng.
package systemone

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

const (
	// OwnProvider là tên nhà cung cấp của mọi nguồn System One trong danh mục
	// credential, như "mkp-embed" với nguồn embedding riêng. Key được thu hẹp
	// về nó bằng danh sách nhà cung cấp cho phép, và hệ số giá theo nhà cung
	// cấp áp lên nó.
	OwnProvider = "mkp-systemone"
	// DefaultBaseURL là địa chỉ gốc CHÍNH CHỦ của TypeSafe, như
	// TYPESAFE_BASE_URL mặc định của SDK. Đường gọi và đường liệt kê tự dò, xem
	// routes.go.
	DefaultBaseURL = "https://api.typesafe.ai"

	// maxRequestBytes là trần thân request của người gọi, áp cho cả thân nén
	// lẫn thân đã giải (wire.go). Bằng trần của API chính chủ TypeSafe: một ảnh
	// được tới 16 MiB, cả thân 32 MiB.
	maxRequestBytes = 32 << 20
	// maxResponseBytes là trần thân phản hồi đọc từ nhà cung cấp. Câu trả lời
	// chỉ là một giá trị và một xác suất mỗi câu hỏi.
	maxResponseBytes = 4 << 20
	// maxAttempts là số nguồn tối đa thử cho MỘT request.
	maxAttempts = 3
	// requestBudget là thời gian tối đa của một request. Cổng người dùng cắt
	// mọi phản hồi ở 30 giây (WriteTimeout), nên phải xong trước đó.
	requestBudget = 90 * time.Second
)

// Service là đường System One. Một bản cho cả tiến trình.
type Service struct {
	DB     *store.DB
	Engine *request.Engine
	// ConfigPath trả đường dẫn config.yaml của máy chủ ở thời điểm gọi.
	ConfigPath func() string
	// Secret là encryption_key của plugin, khoá của khoá riêng. Không dùng
	// được thì nguồn khoá riêng không lưu được khoá mới.
	Secret []byte

	mu         sync.Mutex
	cache      catalog.HostCache
	transports map[string]*http.Transport
	// cool là mốc (ms) một nguồn được dùng lại sau một lỗi. Chỉ sống trong bộ
	// nhớ: nó là trạng thái của vài phút, không phải sổ sách.
	cool map[string]int64
}

// New dựng đường System One.
func New(db *store.DB, engine *request.Engine, configPath func() string) *Service {
	return &Service{
		DB: db, Engine: engine, ConfigPath: configPath,
		transports: map[string]*http.Transport{},
		cool:       map[string]int64{},
	}
}

var errNoConfig = errors.New("chưa tìm thấy config.yaml của CPA")

// hostCredentials trả mọi credential khai trong config.yaml, đọc lại khi tệp
// đổi. Khoá nằm trong bộ nhớ, xem catalog.HostCache.
func (s *Service) hostCredentials() (catalog.HostCredentials, error) {
	path := ""
	if s.ConfigPath != nil {
		path = strings.TrimSpace(s.ConfigPath())
	}
	if path == "" {
		return catalog.HostCredentials{}, errNoConfig
	}
	return s.cache.Read(path)
}

// client trả http.Client đi qua proxy của nguồn. Mỗi proxy một Transport để
// kết nối được dùng lại.
func (s *Service) client(proxy string) *http.Client {
	proxy = strings.TrimSpace(proxy)
	s.mu.Lock()
	defer s.mu.Unlock()
	tr, ok := s.transports[proxy]
	if !ok {
		tr = &http.Transport{
			MaxIdleConnsPerHost: 8,
			IdleConnTimeout:     90 * time.Second,
		}
		if proxy != "" {
			if u, err := url.Parse(proxy); err == nil && u.Host != "" {
				tr.Proxy = http.ProxyURL(u)
			} else {
				logf("proxy của một nguồn không đọc được, gọi thẳng")
			}
		}
		s.transports[proxy] = tr
	}
	return &http.Client{Transport: tr}
}

// cooling nói nguồn còn đang nghỉ không, tại mốc now (ms).
func (s *Service) cooling(id string, now int64) (bool, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	until := s.cool[id]
	return until > now, until
}

// rest cho nguồn nghỉ tới mốc now + d.
func (s *Service) rest(id string, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cool[id] = store.Now() + d.Milliseconds()
}

func (s *Service) unrest(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.cool, id)
}

func logf(format string, args ...any) { log.Printf("[mkp] systemone: "+format, args...) }
