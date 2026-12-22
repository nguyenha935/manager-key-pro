// Package systemone phục vụ POST /v1/systemone thay cho máy chủ.
package systemone

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/upstreamhttp"
)

const (
	OwnProvider      = "mkp-systemone"
	DefaultBaseURL   = "https://api.typesafe.ai"
	maxRequestBytes  = 32 << 20
	maxResponseBytes = 4 << 20
	maxAttempts      = 3
	requestBudget    = 90 * time.Second
)

// Service là đường System One. Một bản cho cả tiến trình.
type Service struct {
	DB         *store.DB
	Engine     *request.Engine
	ConfigPath func() string
	Secret     []byte

	mu      sync.Mutex
	cache   catalog.HostCache
	clients upstreamhttp.Clients
	cool    map[string]int64
}

func New(db *store.DB, engine *request.Engine, configPath func() string) *Service {
	return &Service{
		DB: db, Engine: engine, ConfigPath: configPath,
		cool: map[string]int64{},
	}
}

var errNoConfig = errors.New("chưa tìm thấy config.yaml của CPA")

func (s *Service) configPath() string {
	if s.ConfigPath == nil {
		return ""
	}
	return strings.TrimSpace(s.ConfigPath())
}

func (s *Service) hostCredentials() (catalog.HostCredentials, error) {
	path := s.configPath()
	if path == "" {
		return catalog.HostCredentials{}, errNoConfig
	}
	return s.cache.Read(path)
}

func (s *Service) FetchModels(ctx context.Context, req extraprov.FetchModelsRequest) (extraprov.FetchModelsResult, error) {
	req.Kind = extraprov.KindSystemOne
	// Để trống địa chỉ là TypeSafe, trừ khi mượn khoá (địa chỉ của khoá mượn)
	// hay nguồn đã lưu (địa chỉ của nguồn).
	if strings.TrimSpace(req.BaseURL) == "" && len(req.BorrowRefs) == 0 &&
		strings.TrimSpace(req.KeyFrom) == "" && strings.TrimSpace(req.SourceID) == "" {
		req.BaseURL = DefaultBaseURL
	}
	host, _ := s.hostCredentials()
	return extraprov.FetchModels(ctx, s.DB, s.Secret, host, func(proxy string) *http.Client {
		return s.clients.For(proxy, host.ProxyURL)
	}, req)
}

// CheckKeys hỏi nhà cung cấp bằng từng khoá riêng đang bật của một nguồn.
func (s *Service) CheckKeys(ctx context.Context, sourceID string) (extraprov.KeyCheckResult, error) {
	host, _ := s.hostCredentials()
	return extraprov.CheckOwnKeys(ctx, s.DB, s.Secret, host, func(proxy string) *http.Client {
		return s.clients.For(proxy, host.ProxyURL)
	}, extraprov.KindSystemOne, sourceID)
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

func (s *Service) unrest(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.cool, id)
	prefix := id + ":"
	for k := range s.cool {
		if strings.HasPrefix(k, prefix) {
			delete(s.cool, k)
		}
	}
}

func logf(format string, args ...any) { log.Printf("[mkp] systemone: "+format, args...) }
