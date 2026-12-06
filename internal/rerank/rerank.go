// Package rerank phục vụ /v1/rerank và /v2/rerank thay cho máy chủ CPA.
//
// Plugin tự quét các model rerank khai trong config.yaml của CPA (tầng tên
// model, bảng model_modes của LiteLLM, hoặc người vận hành đánh dấu tay) lẫn
// các nguồn riêng thêm thẳng vào MKP (rerank_providers), gọi thử tự động theo
// ba giao thức chuẩn (Cohere/Jina, Voyage, TEI), và chốt tiền qua đúng Engine
// và scheduler như mọi request khác.
package rerank

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Các kiểu giao thức nguồn rerank.
const (
	DialectOpenAI = "openai"
	DialectCohere = "cohere"
	DialectVoyage = "voyage"
	DialectTEI    = "tei"
)

// Ba giao thức dây gửi lên nhà cung cấp.
const (
	ProtocolCohere = "cohere"
	ProtocolVoyage = "voyage"
	ProtocolTEI    = "tei"
)

// Trạng thái của một cặp credential và model trong rerank_targets.
const (
	StatePending     = "pending"
	StateOK          = "ok"
	StateFailed      = "failed"
	StateUnsupported = "unsupported"
)

const (
	DetectedByOperator = "operator"
	DetectedByOwn      = "own"
)

const (
	maxClientBody    = 16 << 20
	maxResponseBytes = 32 << 20
	maxAttempts      = 3
	requestBudget    = 90 * time.Second
	probeTimeout     = 20 * time.Second
	probeRetry       = 15 * time.Minute
	probePerSync     = 40
	syncInterval     = 15 * time.Minute
)

var errNoConfig = errors.New("chưa biết vị trí config.yaml của CPA")

// Service là dịch vụ phục vụ /v1/rerank và /v2/rerank.
type Service struct {
	DB         *store.DB
	Engine     *request.Engine
	ConfigPath func() string
	Secret     []byte

	cache      catalog.HostCache
	mu         sync.Mutex
	transports map[string]*http.Transport
	cool       map[string]int64
	own        []source
	ownOK      bool
	last       ScanReport
	syncMu     sync.Mutex
	syncing    atomic.Bool
}

// New dựng dịch vụ rerank.
func New(db *store.DB, engine *request.Engine, configPath func() string) *Service {
	return &Service{
		DB:         db,
		Engine:     engine,
		ConfigPath: configPath,
		transports: map[string]*http.Transport{},
		cool:       map[string]int64{},
	}
}

func (s *Service) configPath() string {
	if s.ConfigPath == nil {
		return ""
	}
	return strings.TrimSpace(s.ConfigPath())
}

func (s *Service) credentials() (catalog.HostCredentials, error) {
	path := s.configPath()
	if path == "" {
		return catalog.HostCredentials{}, errNoConfig
	}
	return s.cache.Read(path)
}

// source là một credential gọi rerank được: từ config.yaml CPA hoặc nguồn riêng.
type source struct {
	catalog.ConfigCredential
	Dialect string
	Own     bool
}

func dialectOfCPA(kind string) string {
	switch {
	case kind == "codex:apikey", kind == "xai:apikey", kind == "claude:apikey",
		kind == "openai-compatibility", strings.HasPrefix(kind, "openai-compatibility:"):
		return DialectOpenAI
	default:
		return ""
	}
}

func (s *Service) sources() ([]source, string, error) {
	var out []source
	host, err := s.credentials()
	switch {
	case err == nil:
		for _, c := range host.Credentials {
			d := dialectOfCPA(c.Kind)
			// Khối claude:apikey không khai base-url trỏ Anthropic gốc (không có rerank).
			if c.Kind == "claude:apikey" && strings.TrimSpace(c.BaseURL) == "" {
				d = ""
			}
			out = append(out, source{ConfigCredential: c, Dialect: d})
		}
	case !errors.Is(err, errNoConfig):
		return nil, "", err
	}
	own, errOwn := s.ownSources(host.Credentials)
	if errOwn != nil {
		return nil, "", errOwn
	}
	return append(out, own...), host.ProxyURL, nil
}

func (s *Service) credential(id string) (source, string, bool) {
	list, proxy, err := s.sources()
	if err != nil {
		return source{}, "", false
	}
	for _, c := range list {
		if c.ID == id {
			return c, proxy, true
		}
	}
	return source{}, "", false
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
		tr = &http.Transport{
			MaxIdleConnsPerHost: 8,
			IdleConnTimeout:     90 * time.Second,
		}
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

func logf(format string, args ...any) { log.Printf("[mkp] rerank: "+format, args...) }
