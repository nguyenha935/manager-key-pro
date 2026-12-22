// Package embed phục vụ /v1/embeddings thay cho máy chủ.
package embed

import (
	"context"
	"log"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/upstreamhttp"
)

const (
	DialectOpenAI = "openai"
	DialectGemini = "gemini"
)

const (
	StatePending     = extraprov.StatePending
	StateOK          = extraprov.StateOK
	StateFailed      = extraprov.StateFailed
	StateUnsupported = extraprov.StateUnsupported
)

const DetectedByOperator = extraprov.DetectedByOperator

const (
	geminiBatch      = 100
	maxInputs        = 2048
	maxRequestBytes  = 8 << 20
	maxResponseBytes = 96 << 20
	maxAttempts      = 3
	requestBudget    = 90 * time.Second
	probeRetry       = 30 * time.Minute
	probePerSync     = 50
)

// Service là đường embeddings. Một bản cho cả tiến trình.
type Service struct {
	DB         *store.DB
	Engine     *request.Engine
	ConfigPath func() string
	Secret     []byte

	cache catalog.HostCache

	mu      sync.Mutex
	clients upstreamhttp.Clients
	cool    map[string]int64
	misses  extraprov.Misses
	last    ScanReport

	syncMu  sync.Mutex
	syncing atomic.Bool
}

// New dựng đường embeddings.
func New(db *store.DB, engine *request.Engine, configPath func() string) *Service {
	return &Service{
		DB: db, Engine: engine, ConfigPath: configPath,
		cool: map[string]int64{},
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

// scanUnits gom mọi đơn vị quét của đường embeddings: cụm/đơn lẻ CPA (5B)
// cộng với mọi nguồn riêng đang bật từ extra_sources (đa khoá + borrow_refs).
func (s *Service) scanUnits() ([]extraprov.ScanUnit, catalog.HostCredentials, error) {
	host := s.cache.Serving(s.configPath())
	units, err := s.unitsFrom(host)
	return units, host, err
}

func (s *Service) unitsFrom(host catalog.HostCredentials) ([]extraprov.ScanUnit, error) {
	var out []extraprov.ScanUnit
	for _, u := range extraprov.BuildCPAScanUnits(host) {
		u.Dialect = dialectOf(u.Kind)
		out = append(out, u)
	}
	ownSrcs, errOwn := extraprov.ListSources(s.DB, extraprov.KindEmbed)
	if errOwn != nil {
		return nil, errOwn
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
	return out, nil
}

// FetchModels lấy danh sách model từ /models hoặc dự phòng bảng giá nội bộ.
func (s *Service) FetchModels(ctx context.Context, req extraprov.FetchModelsRequest) (extraprov.FetchModelsResult, error) {
	req.Kind = extraprov.KindEmbed
	host, _ := s.credentials()
	return extraprov.FetchModels(ctx, s.DB, s.Secret, host, func(proxy string) *http.Client {
		return s.clients.For(proxy, host.ProxyURL)
	}, req)
}

// CheckKeys hỏi nhà cung cấp bằng từng khoá riêng đang bật của một nguồn.
func (s *Service) CheckKeys(ctx context.Context, sourceID string) (extraprov.KeyCheckResult, error) {
	host, _ := s.credentials()
	return extraprov.CheckOwnKeys(ctx, s.DB, s.Secret, host, func(proxy string) *http.Client {
		return s.clients.For(proxy, host.ProxyURL)
	}, extraprov.KindEmbed, sourceID)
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

func logf(format string, args ...any) { log.Printf("[mkp] embeddings: "+format, args...) }
