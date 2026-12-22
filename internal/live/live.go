// Package live phục vụ Gemini Live, tức đường WebSocket BidiGenerateContent,
// thay cho máy chủ.
package live

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

const (
	OwnProvider   = "mkp-live"
	DialectGemini = "gemini"
	ProtocolBidi  = "bidi"

	StatePending     = extraprov.StatePending
	StateOK          = extraprov.StateOK
	StateFailed      = extraprov.StateFailed
	StateUnsupported = extraprov.StateUnsupported

	DetectedByRealtime = "realtime"
	DetectedByName     = extraprov.DetectedByName
	DetectedByOperator = extraprov.DetectedByOperator
	DetectedByOwn      = extraprov.DetectedByOwn

	defaultBase       = extraprov.GeminiBaseURL
	credentialKind    = "gemini:apikey"
	setupWait         = 15 * time.Second
	upstreamSetupWait = 20 * time.Second
	idleLimit         = 10 * time.Minute
	maxMessageBytes   = 16 << 20
	maxAttempts       = 3
	resumeTTL         = 2 * time.Hour
	maxPins           = 4096
	closeWait         = 5 * time.Second
)

var errNoConfig = errors.New("chưa tìm thấy config.yaml của CPA")

// Service là đường Gemini Live. Một bản cho cả tiến trình.
type Service struct {
	DB         *store.DB
	Engine     *request.Engine
	ConfigPath func() string
	Secret     []byte

	cache catalog.HostCache

	mu         sync.Mutex
	transports map[string]*http.Transport
	cool       map[string]int64
	pins       map[string]pin
	sessions   map[*session]struct{}
	closing    bool
	wg         sync.WaitGroup

	last    ScanReport
	syncMu  sync.Mutex
	syncing atomic.Bool
}

type pin struct {
	credentialID string
	// context là ngữ cảnh của phiên lúc ghim, xem session.context.
	context int64
	until   int64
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

// credentials trả mọi khối Gemini khai trong config.yaml, kèm proxy chung.
func (s *Service) credentials() ([]catalog.ConfigCredential, string, error) {
	host, err := s.hostCredentials()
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

// scanUnits gom cụm các khối gemini:apikey của CPA (5B) và nối các nguồn riêng mkp-live.
func (s *Service) scanUnits() ([]extraprov.ScanUnit, catalog.HostCredentials, error) {
	var out []extraprov.ScanUnit
	host, err := s.hostCredentials()
	switch {
	case err == nil:
		for _, u := range extraprov.BuildCPAScanUnits(host) {
			if u.Kind != credentialKind {
				continue
			}
			u.Dialect = DialectGemini
			out = append(out, u)
		}
	case !errors.Is(err, errNoConfig):
		return nil, host, err
	}
	if s.DB != nil {
		ownSrcs, errOwn := extraprov.ListSources(s.DB, extraprov.KindLive)
		if errOwn != nil {
			return nil, host, errOwn
		}
		for _, src := range ownSrcs {
			if src.Disabled {
				continue
			}
			mems, errMsg := extraprov.ResolveSourceMembers(s.DB, s.Secret, host, src)
			if len(mems) == 0 && errMsg != "" {
				continue
			}
			u := extraprov.OwnScanUnit(src, mems)
			u.Dialect = DialectGemini
			out = append(out, u)
		}
	}
	return out, host, nil
}

func (s *Service) FetchModels(ctx context.Context, req extraprov.FetchModelsRequest) (extraprov.FetchModelsResult, error) {
	req.Kind = extraprov.KindLive
	if strings.TrimSpace(req.Dialect) == "" {
		req.Dialect = DialectGemini
	}
	// Để trống địa chỉ: extraprov.FetchModels tự chọn địa chỉ của khoá mượn,
	// hoặc Google khi không mượn khoá.
	host, _ := s.hostCredentials()
	return extraprov.FetchModels(ctx, s.DB, s.Secret, host, func(proxy string) *http.Client {
		return s.client(proxy, host.ProxyURL)
	}, req)
}

// CheckKeys hỏi nhà cung cấp bằng từng khoá riêng đang bật của một nguồn.
func (s *Service) CheckKeys(ctx context.Context, sourceID string) (extraprov.KeyCheckResult, error) {
	host, _ := s.hostCredentials()
	return extraprov.CheckOwnKeys(ctx, s.DB, s.Secret, host, func(proxy string) *http.Client {
		return s.client(proxy, host.ProxyURL)
	}, extraprov.KindLive, sourceID)
}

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

func redactProxy(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	u.User = url.User(u.User.Username())
	return u.String()
}

func (s *Service) cooling(id string, now int64) (bool, int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	until := s.cool[id]
	return until > now, until
}

func (s *Service) rest(id string, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cool[id] = store.Now() + d.Milliseconds()
}

func (s *Service) pin(handle string, p pin) {
	if handle == "" || p.credentialID == "" {
		return
	}
	now := store.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, cũ := s.pins[handle]; !cũ && len(s.pins) >= maxPins {
		for h, p := range s.pins {
			if p.until <= now {
				delete(s.pins, h)
			}
		}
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
	p.until = now + resumeTTL.Milliseconds()
	s.pins[handle] = p
}

// pinned trả chỗ ghim của một handle, rỗng khi không có hoặc đã hết hạn.
func (s *Service) pinned(handle string) pin {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pins[handle]
	if !ok || p.until <= store.Now() {
		return pin{}
	}
	return p
}

func logf(format string, args ...any) { log.Printf("[mkp] live: "+format, args...) }
