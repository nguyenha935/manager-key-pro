// Package embed phục vụ /v1/embeddings thay cho máy chủ.
//
// VÌ SAO PLUGIN PHẢI TỰ LÀM. CPA không có đường embeddings nào ở mọi bản đã
// đọc (8.0.2 tới 8.0.29): không tuyến /v1/embeddings, và đường Gemini của nó
// chỉ nhận generateContent, streamGenerateContent và countTokens. Chủ dự án đã
// đóng yêu cầu ấy với lý do không định làm. Plugin cũng không mở được tuyến
// mới trên cổng của máy chủ. Nên cổng người dùng của plugin nhận request,
// plugin tự gọi nhà cung cấp bằng đúng credential khai trong config.yaml của
// máy chủ, và chốt tiền qua đúng cổng nhận và hàm chốt của mọi request khác.
//
// MỘT MODEL ĐI QUA BA BƯỚC trước khi phục vụ được:
//
//	quét    đọc mọi khối credential trong config.yaml, giữ model nào là
//	        embedding (tên, loại model litellm khai, hoặc người vận hành đánh
//	        dấu), ghi vào embed_targets
//	gọi thử một câu ngắn ngay khi thấy model mới; trả vector thì "ok"
//	phục vụ chọn credential bằng đúng bộ chọn của đường chat (scheduler),
//	        gọi, chốt
//
// Gọi theo GIAO THỨC chứ không theo hãng. Loại credential cho biết cách xác
// thực (Bearer và base URL, hay khoá Google), và mỗi loại có một danh sách
// giao thức: credential kiểu OpenAI thử /embeddings, /multimodalembeddings và
// /contextualizedembeddings; credential Gemini thử batchEmbedContents. Lần gọi
// thử ghi giao thức nào trả lời cho từng cặp credential và model, và lượt phục
// vụ chọn trong số đó theo dạng input (xem pickProtocol). Không có phép đoán
// theo tên hãng hay tên model nào.
package embed

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Hai giao thức gọi embeddings mà plugin biết.
const (
	// DialectOpenAI: base URL và khoá Bearer. OpenAI, xAI, Mistral, Jina,
	// Voyage, Together, SiliconFlow, OpenRouter, Ollama, vLLM... Ba giao thức
	// đi trên nó, xem protocolsOf.
	DialectOpenAI = "openai"
	// DialectGemini: POST <base>/v1beta/models/<model>:batchEmbedContents,
	// khoá x-goog-api-key. Đường này khai số token; đường tương thích OpenAI
	// của Google thì không (đo ngày 2026-10-11).
	DialectGemini = "gemini"
)

// Trạng thái của một cặp credential và model, cột embed_targets.state.
const (
	StatePending     = "pending"
	StateOK          = "ok"
	StateFailed      = "failed"
	StateUnsupported = "unsupported"
)

// DetectedByOperator: người vận hành tự đánh dấu model là embedding. Hai lý
// do kia (theo tên, theo litellm) khai ở pricing.
const DetectedByOperator = "operator"

const (
	// geminiBatch là số câu tối đa một lần gọi batchEmbedContents. Đo ngày
	// 2026-10-16: 100 câu trả 200, 101 câu trả 400 "at most 100 requests can
	// be in one batch".
	geminiBatch = 100
	// maxInputs là số câu tối đa một request, bằng trần của OpenAI.
	maxInputs = 2048
	// maxRequestBytes là trần thân request của người gọi.
	maxRequestBytes = 8 << 20
	// maxResponseBytes là trần thân phản hồi đọc từ nhà cung cấp. 2048 vector
	// 3072 chiều dạng JSON vào khoảng 60 MB.
	maxResponseBytes = 96 << 20
	// maxAttempts là số credential tối đa thử cho MỘT request.
	maxAttempts = 3
	// requestBudget là thời gian tối đa của một request. Cổng người dùng cắt
	// mọi phản hồi ở 30 giây (WriteTimeout), nên phải xong trước đó.
	requestBudget = 25 * time.Second
	// probeRetry là khoảng chờ trước khi gọi thử lại một model mà lần thử
	// trước gặp lỗi tạm thời (429, 5xx, lỗi mạng).
	probeRetry = 30 * time.Minute
	// probePerSync là trần số lần gọi thử của một lượt đồng bộ.
	probePerSync = 50
)

// Service là đường embeddings. Một bản cho cả tiến trình.
type Service struct {
	DB     *store.DB
	Engine *request.Engine
	// ConfigPath trả đường dẫn config.yaml của máy chủ ở thời điểm gọi:
	// người vận hành đổi được nó mà không cần khởi động lại.
	ConfigPath func() string
	// Secret là encryption_key của plugin, khoá của khoá nhà cung cấp ở nguồn
	// riêng. Không dùng được thì nguồn riêng không lưu được khoá mới.
	Secret []byte

	mu    sync.Mutex
	cache credCache
	// own là nguồn riêng đã giải khoá, giữ tới lần lưu hay xoá kế tiếp.
	own        []source
	ownOK      bool
	transports map[string]*http.Transport
	// cool là mốc (ms) credential được dùng lại sau một lỗi tạm thời. Chỉ
	// sống trong bộ nhớ: nó là trạng thái của vài phút, không phải sổ sách.
	cool map[string]int64
	last ScanReport
	// syncMu cho đúng một lượt đồng bộ chạy một lúc; syncing để trang quản
	// trị nói "đang gọi thử".
	syncMu  sync.Mutex
	syncing atomic.Bool
}

// New dựng đường embeddings.
func New(db *store.DB, engine *request.Engine, configPath func() string) *Service {
	return &Service{
		DB: db, Engine: engine, ConfigPath: configPath,
		transports: map[string]*http.Transport{},
		cool:       map[string]int64{},
	}
}

// credCache giữ lần đọc config.yaml gần nhất, đọc lại khi tệp đổi.
//
// KHOÁ NẰM TRONG BỘ NHỚ, và đây là chỗ duy nhất của plugin làm vậy. Máy chủ
// không gọi embeddings hộ, nên plugin phải cầm đúng khoá máy chủ sẽ dùng để
// gọi đúng nhà cung cấp ấy. Khoá không bao giờ đi xuống đĩa, vào nhật ký, hay
// ra một tuyến nào; nó chỉ đi tới chính nhà cung cấp, như với máy chủ.
type credCache struct {
	path string
	mod  time.Time
	size int64
	host catalog.HostCredentials
	ok   bool
}

func (s *Service) configPath() string {
	if s.ConfigPath == nil {
		return ""
	}
	return strings.TrimSpace(s.ConfigPath())
}

// credentials trả mọi credential khai trong config.yaml, đọc lại khi tệp đổi.
func (s *Service) credentials() (catalog.HostCredentials, error) {
	path := s.configPath()
	if path == "" {
		return catalog.HostCredentials{}, errNoConfig
	}
	st, err := os.Stat(path)
	if err != nil {
		return catalog.HostCredentials{}, err
	}
	s.mu.Lock()
	if c := s.cache; c.ok && c.path == path && c.mod.Equal(st.ModTime()) && c.size == st.Size() {
		s.mu.Unlock()
		return c.host, nil
	}
	s.mu.Unlock()
	host, err := catalog.ReadHostCredentials(path)
	if err != nil {
		return catalog.HostCredentials{}, err
	}
	s.mu.Lock()
	s.cache = credCache{path: path, mod: st.ModTime(), size: st.Size(), host: host, ok: true}
	s.mu.Unlock()
	return host, nil
}

// source là một credential đường embeddings gọi được: một khối trong
// config.yaml của CPA, hoặc một nguồn riêng người vận hành thêm vào MKP.
type source struct {
	catalog.ConfigCredential
	// Dialect là giao thức gọi. Khối của CPA suy theo loại khối; nguồn riêng
	// thì người vận hành chọn.
	Dialect string
	Own     bool
}

// sources trả mọi credential gọi được, kèm proxy chung của CPA.
//
// Chưa tìm thấy config.yaml không phải lỗi ở đây: nguồn riêng vẫn chạy được
// khi không có CPA nào để đọc. Đọc hỏng một tệp CÓ THẬT thì là lỗi, và người
// gọi không được coi danh sách thiếu ấy là đủ.
func (s *Service) sources() ([]source, string, error) {
	var out []source
	host, err := s.credentials()
	switch {
	case err == nil:
		for _, c := range host.Credentials {
			out = append(out, source{ConfigCredential: c, Dialect: dialectOf(c.Kind)})
		}
	case !errors.Is(err, errNoConfig):
		return nil, "", err
	}
	own, errOwn := s.ownSources()
	if errOwn != nil {
		return nil, "", errOwn
	}
	return append(out, own...), host.ProxyURL, nil
}

// credential tìm một credential theo định danh, kèm proxy chung.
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

// client trả http.Client đi qua proxy của credential, rồi proxy chung. Mỗi
// proxy một Transport để kết nối được dùng lại.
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

func logf(format string, args ...any) { log.Printf("[mkp] embeddings: "+format, args...) }
