// Package rerank phục vụ /v1/rerank và /v2/rerank thay cho máy chủ CPA.
package rerank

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
	DialectOpenAI = "openai"
	DialectCohere = "cohere"
	DialectVoyage = "voyage"
	DialectTEI    = "tei"
	// DialectCloudflare là Workers AI: POST {gốc}/run/{model}, xem callCloudflare.
	DialectCloudflare = "cloudflare"
)

const (
	ProtocolCohere = "cohere"
	ProtocolVoyage = "voyage"
	ProtocolTEI    = "tei"
	// ProtocolCloudflare chỉ dùng cho khuôn cloudflare: địa chỉ Workers AI không
	// trả lời khuôn nào khác, nên không dò chéo.
	ProtocolCloudflare = "cloudflare"
)

const (
	StatePending     = extraprov.StatePending
	StateOK          = extraprov.StateOK
	StateFailed      = extraprov.StateFailed
	StateUnsupported = extraprov.StateUnsupported
)

const (
	DetectedByOperator = extraprov.DetectedByOperator
	DetectedByOwn      = extraprov.DetectedByOwn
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

type Service struct {
	DB         *store.DB
	Engine     *request.Engine
	ConfigPath func() string
	Secret     []byte

	cache      catalog.HostCache
	mu         sync.Mutex
	transports map[string]*http.Transport
	cool       map[string]int64
	last       ScanReport
	syncMu     sync.Mutex
	syncing    atomic.Bool
}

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

func dialectOfCPA(kind, baseURL string) string {
	switch {
	case kind == "claude:apikey":
		if strings.TrimSpace(baseURL) == "" {
			return ""
		}
		return DialectOpenAI
	case kind == "codex:apikey", kind == "xai:apikey",
		kind == "openai-compatibility", strings.HasPrefix(kind, "openai-compatibility:"):
		return DialectOpenAI
	default:
		return ""
	}
}

func (s *Service) scanUnits() ([]extraprov.ScanUnit, catalog.HostCredentials, error) {
	var out []extraprov.ScanUnit
	host, err := s.credentials()
	switch {
	case err == nil:
		for _, u := range extraprov.BuildCPAScanUnits(host) {
			u.Dialect = dialectOfCPA(u.Kind, u.BaseURL)
			out = append(out, u)
		}
	case !errors.Is(err, errNoConfig):
		return nil, host, err
	}
	ownSrcs, errOwn := extraprov.ListSources(s.DB, extraprov.KindRerank)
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
		out = append(out, extraprov.OwnScanUnit(src, mems))
	}
	return out, host, nil
}

func (s *Service) FetchModels(ctx context.Context, req extraprov.FetchModelsRequest) (extraprov.FetchModelsResult, error) {
	req.Kind = extraprov.KindRerank
	host, _ := s.credentials()
	return extraprov.FetchModels(ctx, s.DB, s.Secret, host, func(proxy string) *http.Client {
		return s.client(proxy, host.ProxyURL)
	}, req)
}

// CheckKeys hỏi nhà cung cấp bằng từng khoá riêng đang bật của một nguồn.
func (s *Service) CheckKeys(ctx context.Context, sourceID string) (extraprov.KeyCheckResult, error) {
	host, _ := s.credentials()
	return extraprov.CheckOwnKeys(ctx, s.DB, s.Secret, host, func(proxy string) *http.Client {
		return s.client(proxy, host.ProxyURL)
	}, extraprov.KindRerank, sourceID)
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
