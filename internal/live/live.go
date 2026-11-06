// Package live phục vụ Gemini Live, tức đường WebSocket BidiGenerateContent,
// thay cho máy chủ.
//
// VÌ SAO PLUGIN PHẢI TỰ LÀM. CPA không có đường WebSocket nào cho Gemini: đọc
// tới bản 8.0.58 (main ngày 2026-11-06), không chỗ nào nhắc BidiGenerateContent,
// và khách gọi tới nhận 404 (journal CPA ngày 2026-11-06: 8 lần). Cùng lý do với
// embeddings, plugin không mở được tuyến mới trên cổng của máy chủ, nên cổng
// người dùng của plugin nhận kết nối, plugin tự nối tới Google bằng đúng khoá
// Gemini khai trong config.yaml của máy chủ, và chốt tiền qua đúng cổng nhận và
// hàm chốt của mọi request khác.
//
// MỘT PHIÊN, NHIỀU REQUEST. Một kết nối Live sống nhiều phút và có nhiều lượt
// hỏi đáp. Mỗi lượt là MỘT request:
//
//	lượt đầu  mở bằng AdmitDirect ngay khi khách gửi setup, TRƯỚC khi nối tới
//	          nhà cung cấp: key sai, hết hạn mức hay model không được phép thì
//	          khách bị từ chối mà không tốn lượt gọi nào
//	lượt sau  mở khi khách gửi nội dung đầu tiên sau lượt trước (clientContent,
//	          realtimeInput hay toolResponse); cổng nhận từ chối thì phiên đóng
//	          TRƯỚC khi nội dung ấy tới nhà cung cấp
//	chốt      khi nhà cung cấp báo turnComplete, bằng usageMetadata của lượt ấy
//
// Nhờ vậy hạn mức và số dư được kiểm ở MỖI lượt như mọi request, và một phiên
// dài tiêu vượt số dư nhiều nhất một lượt.
//
// CHUYỂN NGUYÊN KHUNG. Plugin chỉ sửa đúng hai thứ: tên model trong setup (tên
// khách gọi thành tên gửi nhà cung cấp) và khoá (khoá của khách không bao giờ đi
// tiếp; khoá khai trong config.yaml đi bằng tiêu đề x-goog-api-key, không nằm
// trong địa chỉ). Mọi khung khác đi qua nguyên văn; chiều về chỉ được ĐỌC để
// lấy số liệu.
//
// Credential chọn MỘT LẦN cho cả phiên, ở lượt đầu, bằng đúng bộ chọn của đường
// embeddings (scheduler.PickOwn) theo phạm vi gói của lượt ấy: phiên Live gắn
// với một khoá Google, kể cả handle nối lại phiên.
package live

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
	// defaultBase là địa chỉ gốc khi khối không khai base-url, cùng địa chỉ
	// gemini_executor của máy chủ dùng.
	defaultBase = "https://generativelanguage.googleapis.com"
	// credentialKind là loại khối gọi được Live: khoá API của Google AI Studio.
	// Credential OAuth (gemini-cli, antigravity) và Vertex không có đường này.
	credentialKind = "gemini:apikey"
	// setupWait là thời gian khách có để gửi setup sau khi nối.
	setupWait = 15 * time.Second
	// upstreamSetupWait là thời gian nhà cung cấp có để trả setupComplete. Đo
	// ngày 2026-11-06: 0,6 tới 1,0 giây.
	upstreamSetupWait = 20 * time.Second
	// idleLimit: không khung nào đi qua cả hai chiều trong ngần này thì đóng.
	idleLimit = 10 * time.Minute
	// maxMessageBytes là trần một khung, cả hai chiều. Một khung hình ảnh hay
	// một đoạn âm thanh dài cũng chỉ vài trăm KB.
	maxMessageBytes = 16 << 20
	// maxAttempts là số credential tối đa thử để nối một phiên.
	maxAttempts = 3
	// resumeTTL là thời gian một handle nối lại phiên còn dùng được. Tài liệu
	// Live API của Google: handle có hiệu lực hai giờ sau khi phiên kết thúc.
	resumeTTL = 2 * time.Hour
	// maxPins là trần số handle nối lại giữ trong bộ nhớ.
	maxPins = 4096
	// closeWait là thời gian lúc tắt plugin chờ các phiên đóng và chốt xong.
	closeWait = 5 * time.Second
)

var errNoConfig = errors.New("chưa tìm thấy config.yaml của CPA")

// Service là đường Gemini Live. Một bản cho cả tiến trình.
type Service struct {
	DB     *store.DB
	Engine *request.Engine
	// ConfigPath trả đường dẫn config.yaml của máy chủ ở thời điểm gọi.
	ConfigPath func() string

	cache catalog.HostCache

	mu         sync.Mutex
	transports map[string]*http.Transport
	// cool là mốc (ms) credential được dùng lại sau một lỗi khi nối. Chỉ
	// sống trong bộ nhớ: nó là trạng thái của vài phút, không phải sổ sách.
	cool map[string]int64
	// pins ghim handle nối lại phiên vào credential đã cấp nó.
	pins     map[string]pin
	sessions map[*session]struct{}
	closing  bool
	wg       sync.WaitGroup
}

type pin struct {
	credentialID string
	until        int64
}

// New dựng đường Live.
func New(db *store.DB, engine *request.Engine, configPath func() string) *Service {
	return &Service{
		DB: db, Engine: engine, ConfigPath: configPath,
		transports: map[string]*http.Transport{},
		cool:       map[string]int64{},
		pins:       map[string]pin{},
		sessions:   map[*session]struct{}{},
	}
}

// Close đóng mọi phiên đang mở rồi chờ chúng chốt xong, tối đa closeWait.
//
// Gọi SAU Engine.Flush: cờ đang tắt của Engine phải bật trước, để lượt đang dở
// của các phiên bị cắt chốt thành lỗi hệ thống và không thu gì, đúng luật của
// mọi request bị cắt vì tiến trình tắt.
func (s *Service) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.closing = true
	list := make([]*session, 0, len(s.sessions))
	for sess := range s.sessions {
		list = append(list, sess)
	}
	s.mu.Unlock()
	for _, sess := range list {
		sess.shutdown()
	}
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(closeWait):
		logf("tắt plugin khi còn phiên chưa đóng xong sau %s", closeWait)
	}
}

// enter giữ một chỗ cho phiên sắp mở, false khi plugin đang tắt.
func (s *Service) enter() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return false
	}
	s.wg.Add(1)
	return true
}

func (s *Service) register(sess *session) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return false
	}
	s.sessions[sess] = struct{}{}
	return true
}

func (s *Service) unregister(sess *session) {
	s.mu.Lock()
	delete(s.sessions, sess)
	s.mu.Unlock()
}

// credentials trả mọi khối Gemini khai trong config.yaml, kèm proxy chung.
func (s *Service) credentials() ([]catalog.ConfigCredential, string, error) {
	path := ""
	if s.ConfigPath != nil {
		path = strings.TrimSpace(s.ConfigPath())
	}
	if path == "" {
		return nil, "", errNoConfig
	}
	host, err := s.cache.Read(path)
	if err != nil {
		return nil, "", err
	}
	out := make([]catalog.ConfigCredential, 0, len(host.Credentials))
	for _, c := range host.Credentials {
		if c.Kind == credentialKind {
			out = append(out, c)
		}
	}
	return out, host.ProxyURL, nil
}

// client trả http.Client đi qua proxy của credential, rồi proxy chung. Mỗi
// proxy một Transport. Transport tự dựng không bật HTTP/2, và đó là điều bắt
// tay WebSocket cần.
func (s *Service) client(own, global string) *http.Client {
	proxy := strings.TrimSpace(own)
	if proxy == "" {
		proxy = strings.TrimSpace(global)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tr, ok := s.transports[proxy]
	if !ok {
		tr = &http.Transport{IdleConnTimeout: 90 * time.Second}
		if proxy != "" {
			if u, err := url.Parse(proxy); err == nil && u.Host != "" {
				tr.Proxy = http.ProxyURL(u)
			} else {
				logf("proxy %q không đọc được, gọi thẳng", redactProxy(proxy))
			}
		}
		s.transports[proxy] = tr
	}
	return &http.Client{Transport: tr}
}

// redactProxy bỏ phần mật khẩu của một địa chỉ proxy trước khi ghi nhật ký.
func redactProxy(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	u.User = url.User(u.User.Username())
	return u.String()
}

// cooling nói credential còn đang nghỉ không, tại mốc now (ms).
func (s *Service) cooling(id string, now int64) (bool, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	until := s.cool[id]
	return until > now, until
}

// rest cho credential nghỉ tới mốc now + d.
func (s *Service) rest(id string, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cool[id] = store.Now() + d.Milliseconds()
}

// pin ghim handle nối lại vào credential đã cấp nó.
func (s *Service) pin(handle, credentialID string) {
	if handle == "" || credentialID == "" {
		return
	}
	now := store.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pins) >= maxPins {
		for h, p := range s.pins {
			if p.until <= now {
				delete(s.pins, h)
			}
		}
		// Vẫn đầy thì bỏ cái sắp hết hạn nhất: nó là cái ít được dùng lại nhất.
		for len(s.pins) >= maxPins {
			oldest, at := "", int64(0)
			for h, p := range s.pins {
				if oldest == "" || p.until < at {
					oldest, at = h, p.until
				}
			}
			delete(s.pins, oldest)
		}
	}
	s.pins[handle] = pin{credentialID: credentialID, until: now + resumeTTL.Milliseconds()}
}

// pinned trả credential đã cấp handle, rỗng khi không biết hoặc đã hết hạn.
func (s *Service) pinned(handle string) string {
	if handle == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pins[handle]
	if !ok || p.until <= store.Now() {
		return ""
	}
	return p.credentialID
}

func logf(format string, args ...any) { log.Printf("[mkp] live: "+format, args...) }
