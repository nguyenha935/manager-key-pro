package catalog

import (
	"fmt"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/hostcfg"
)

// hostConfig là các khối credential trong config.yaml của máy chủ, theo tên
// khoá của khuôn cũ mà hostcfg.Read đưa mọi tệp về.
//
// api-key ĐƯỢC đọc ở đây, và chỉ ở đây, vì máy chủ suy định danh của một
// credential bằng cách băm chính credential đó — không có cách nào khác để gọi
// đúng cái tên máy chủ sẽ dùng. Danh mục chỉ đưa nó vào một phép băm và một
// phép che bốn ký tự, rồi bỏ đi. Đường embeddings là nơi DUY NHẤT giữ nó lâu
// hơn lần gọi, vì nó phải tự gọi nhà cung cấp mà máy chủ không gọi hộ; xem
// ConfigCredential. Không nơi nào ghi nó xuống đĩa, ghi nhật ký hay trả ra.
type hostConfig struct {
	// ProxyURL là proxy chung của máy chủ, dùng khi khối không khai proxy riêng.
	ProxyURL         string         `yaml:"proxy-url"`
	ForceModelPrefix bool           `yaml:"force-model-prefix"`
	GeminiKey        []hostKeyBlock `yaml:"gemini-api-key"`
	InteractionsKey  []hostKeyBlock `yaml:"interactions-api-key"`
	CodexKey         []hostKeyBlock `yaml:"codex-api-key"`
	XAIKey           []hostKeyBlock `yaml:"xai-api-key"`
	ClaudeKey        []hostKeyBlock `yaml:"claude-api-key"`
	VertexKey        []hostKeyBlock `yaml:"vertex-api-key"`
	OpenAICompat     []hostCompat   `yaml:"openai-compatibility"`
}

// hostKeyBlock là một mục *-api-key.
type hostKeyBlock struct {
	APIKey   string            `yaml:"api-key"`
	Priority int               `yaml:"priority"`
	BaseURL  string            `yaml:"base-url"`
	ProxyURL string            `yaml:"proxy-url"`
	Prefix   string            `yaml:"prefix"`
	Headers  map[string]string `yaml:"headers"`
	Models   []ConfigModel     `yaml:"models"`
	Excluded []string          `yaml:"excluded-models"`
}

// ConfigModel là một mục models của một khối credential. Name là tên gửi nhà
// cung cấp; Alias là tên khách gọi, rỗng khi khách gọi thẳng bằng Name. Máy chủ
// chỉ công bố tên khách gọi trong /v1/models.
type ConfigModel struct {
	Name  string `yaml:"name" json:"name"`
	Alias string `yaml:"alias" json:"alias"`
}

// Exposed là tên khách gọi model này, theo đúng luật của máy chủ: có alias thì
// là alias.
func (m ConfigModel) Exposed() string {
	if alias := strings.TrimSpace(m.Alias); alias != "" {
		return alias
	}
	return strings.TrimSpace(m.Name)
}

// ConfigCredential là một credential khai trong config.yaml, đủ để GỌI nó chứ
// không chỉ để gọi tên nó.
//
// APIKey là bản rõ. Chỉ đường embeddings và đường Gemini Live giữ trường này
// quá lần gọi: máy chủ không có hai đường ấy, nên plugin phải tự gọi đúng nhà
// cung cấp mà máy chủ sẽ gọi, bằng đúng khoá ấy. Nó không bao giờ được ghi
// xuống đĩa, ghi nhật ký, hay trả ra một tuyến nào.
type ConfigCredential struct {
	ID       string
	Provider string
	Kind     string
	BaseURL  string
	// ProxyURL là proxy của riêng credential, rỗng khi dùng proxy chung.
	ProxyURL string
	Prefix   string
	Headers  map[string]string
	Priority int
	Disabled bool
	Models   []ConfigModel
	Excluded []string
	APIKey   string
}

// HostCredentials là mọi credential khai trong config.yaml, kèm proxy chung.
type HostCredentials struct {
	ProxyURL         string
	ForceModelPrefix bool
	Credentials      []ConfigCredential
}

// sortedHeaders chép đúng config.FormatSortedHeaders của máy chủ: tên và giá
// trị mỗi đầu mục, theo thứ tự tên, mỗi phần kết bằng một byte 0. Nó là một
// PHẦN của phép băm định danh, nên một khoảng trắng khác đi là một định danh
// khác đi.
func sortedHeaders(headers map[string]string) string {
	if len(headers) == 0 {
		return ""
	}
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte(0)
		b.WriteString(headers[k])
		b.WriteByte(0)
	}
	return b.String()
}

// hostCompat là một khối nhà cung cấp tương thích OpenAI.
type hostCompat struct {
	Name          string            `yaml:"name"`
	Disabled      bool              `yaml:"disabled"`
	Priority      int               `yaml:"priority"`
	Prefix        string            `yaml:"prefix"`
	Headers       map[string]string `yaml:"headers"`
	Models        []ConfigModel     `yaml:"models"`
	BaseURL       string            `yaml:"base-url"`
	APIKey        string            `yaml:"api-key"`
	ProxyURL      string            `yaml:"proxy-url"`
	APIKeyEntries []hostCompatKey   `yaml:"api-key-entries"`
}

// hostCompatKey là một mục api-key-entries.
type hostCompatKey struct {
	APIKey   string `yaml:"api-key"`
	ProxyURL string `yaml:"proxy-url"`
}

// importFromHostConfig dựng một hàng danh mục cho mỗi credential khai trong
// config.yaml, dưới ĐÚNG định danh máy chủ sẽ dùng, và nhãn là api-key đã che
// theo đúng khuôn panel của CPA (maskAPIKey), để mọi màn hình gọi credential
// bằng đúng cái tên người vận hành thấy trên panel.
//
// Bản trước ghi rằng nó giữ đuôi api-key, nhưng hàm add nhận khoá rồi bỏ đi.
// Nhãn rỗng, và màn hình tự lấp bằng bốn ký tự cuối của MÃ BĂM kèm tiền tố
// "sk…": key hiện trên panel là sk******14 thì MKP hiện sk…a25b.
//
// Định danh từng được bịa ("config-claude-0"), thứ không khớp bất cứ gì máy chủ
// nói ra, nên gán một key vào credential khai trong cấu hình là không có tác
// dụng gì: phép khớp ứng viên không bao giờ tìm thấy hàng đó. Tính đúng định
// danh là thứ làm các ràng buộc ấy chạy được, và giá của nó là đọc api-key đủ
// lâu để băm.
//
// THỨ TỰ DUYỆT KHÔNG PHẢI TRANG TRÍ. Bộ đếm va chạm của máy chủ gắn hậu tố -1,
// -2 cho các credential băm ra giống nhau, và nó duyệt các khối theo đúng thứ
// tự dưới đây. Duyệt khác đi sẽ sinh ra cùng tập định danh nhưng sai trình tự,
// nên hậu tố rơi vào nhầm hàng.
func importFromHostConfig(path string) ([]account, error) {
	host, err := ReadHostCredentials(path)
	if err != nil {
		return nil, err
	}
	accounts := make([]account, 0, len(host.Credentials))
	for _, c := range host.Credentials {
		status := "active"
		if c.Disabled {
			status = "disabled"
		}
		accounts = append(accounts, account{
			ID:       c.ID,
			Provider: c.Provider,
			Kind:     c.Kind,
			Label:    maskAPIKey(c.APIKey),
			BaseURL:  c.BaseURL,
			Status:   status,
			Disabled: c.Disabled,
			Source:   SourceConfig,
		})
	}
	return accounts, nil
}

// ReadHostCredentials đọc mọi credential khai trong config.yaml, mỗi cái dưới
// ĐÚNG định danh máy chủ sẽ dùng. Đây là chỗ DUY NHẤT tính định danh ấy: danh
// mục và đường embeddings cùng đọc qua nó, nên hai bên không thể gọi một
// credential bằng hai tên.
func ReadHostCredentials(path string) (HostCredentials, error) {
	var cfg hostConfig
	if errRead := hostcfg.Read(path, &cfg); errRead != nil {
		return HostCredentials{}, fmt.Errorf("đọc tệp cấu hình: %w", errRead)
	}

	idGen := newAuthIDGenerator()
	out := HostCredentials{
		ProxyURL:         strings.TrimSpace(cfg.ProxyURL),
		ForceModelPrefix: cfg.ForceModelPrefix,
		Credentials:      make([]ConfigCredential, 0, 16),
	}
	add := func(c ConfigCredential) {
		c.APIKey = strings.TrimSpace(c.APIKey)
		out.Credentials = append(out.Credentials, c)
	}

	// Thứ tự dưới đây LÀ thứ tự tổng hợp của máy chủ. Không đổi.
	simple := []struct {
		kind     string
		provider string
		blocks   []hostKeyBlock
	}{
		{"gemini:apikey", "gemini", cfg.GeminiKey},
		{"gemini-interactions:apikey", "interactions", cfg.InteractionsKey},
		{"claude:apikey", "claude", cfg.ClaudeKey},
		{"codex:apikey", "codex", cfg.CodexKey},
		{"xai:apikey", "xai", cfg.XAIKey},
	}
	for _, group := range simple {
		for _, block := range group.blocks {
			key := strings.TrimSpace(block.APIKey)
			if key == "" {
				// Máy chủ bỏ qua khối không có khoá; bỏ qua ở đây giữ bộ đếm va
				// chạm chạy cùng nhịp với máy chủ.
				continue
			}
			id := idGen.next(group.kind, key, block.BaseURL, block.ProxyURL, block.Prefix,
				sortedHeaders(block.Headers))
			add(ConfigCredential{
				ID: id, Provider: group.provider, Kind: group.kind,
				BaseURL: block.BaseURL, ProxyURL: block.ProxyURL, Prefix: block.Prefix,
				Headers: block.Headers, Priority: block.Priority,
				Models: block.Models, Excluded: block.Excluded, APIKey: key,
			})
		}
	}

	for _, compat := range cfg.OpenAICompat {
		// Nhà cung cấp BỊ TẮT vẫn được nhập, đánh dấu "disabled".
		//
		// Bản trước bỏ qua ở đây vì "máy chủ không định tuyến qua nhà cung cấp
		// đã tắt" — đúng về định tuyến, sai về sổ sách. Định danh của credential
		// là băm của (kind, api-key, base-url) nên nó KHÔNG đổi khi người vận
		// hành tắt nhà cung cấp: hàng nhật ký cũ vẫn trỏ đúng định danh đó. Bỏ
		// qua khiến định danh vắng mặt trong tập "đã thấy", và phép dọn xoá cả
		// hàng danh mục lẫn đuôi khoá của nó — tức tắt một nhà cung cấp là xoá
		// sạch nhận diện của mọi lượt gọi đã đi qua nó. Đo trên bản sao dữ liệu
		// thật: 6 credential thuộc nhóm bị tắt đang gánh 6.160 hàng sử dụng, và
		// mỗi vòng nhập lại làm chúng mù thêm một lần.
		providerName := strings.ToLower(strings.TrimSpace(compat.Name))
		if providerName == "" {
			providerName = "openai-compatibility"
		}
		kind := "openai-compatibility:" + providerName
		base := ConfigCredential{
			Provider: compatProviderKey(providerName), Kind: kind,
			BaseURL: compat.BaseURL, Prefix: compat.Prefix, Headers: compat.Headers,
			Priority: compat.Priority, Disabled: compat.Disabled, Models: compat.Models,
		}
		if len(compat.APIKeyEntries) > 0 {
			for _, entry := range compat.APIKeyEntries {
				c := base
				c.ID = idGen.next(kind, entry.APIKey, compat.BaseURL, entry.ProxyURL)
				c.ProxyURL, c.APIKey = entry.ProxyURL, entry.APIKey
				add(c)
			}
			continue
		}
		if strings.TrimSpace(compat.APIKey) != "" {
			// Khoá khai ngay trên khối, không qua api-key-entries.
			c := base
			c.ID = idGen.next(kind, compat.APIKey, compat.BaseURL, compat.ProxyURL)
			c.ProxyURL, c.APIKey = compat.ProxyURL, compat.APIKey
			add(c)
			continue
		}
		// Không khai khoá nào: máy chủ vẫn tổng hợp một credential, băm riêng
		// địa chỉ gốc.
		c := base
		c.ID = idGen.next(kind, compat.BaseURL)
		add(c)
	}

	for _, block := range cfg.VertexKey {
		// Vertex KHÔNG bỏ qua khoá rỗng — máy chủ tổng hợp credential trong cả
		// hai trường hợp, nên khoá rỗng vẫn phải được băm.
		add(ConfigCredential{
			ID: idGen.next("vertex:apikey", block.APIKey, block.BaseURL, block.ProxyURL,
				block.Prefix, sortedHeaders(block.Headers)),
			Provider: "vertex", Kind: "vertex:apikey",
			BaseURL: block.BaseURL, ProxyURL: block.ProxyURL, Prefix: block.Prefix,
			Headers: block.Headers, Priority: block.Priority,
			Models: block.Models, Excluded: block.Excluded, APIKey: block.APIKey,
		})
	}

	return out, nil
}

// maskAPIKey che một api-key ĐÚNG như panel quản lý của CPA (hàm che khoá trong
// static/management.html): hai ký tự đầu, sáu dấu sao, hai ký tự cuối, tổng
// mười ký tự; khoá dưới bốn ký tự thì một ký tự mỗi đầu và tám dấu sao. Chép
// đúng khuôn để hai màn hình gọi một credential bằng cùng một tên.
//
// Chỉ bốn ký tự của khoá đi ra khỏi hàm, đúng bằng thứ panel đã hiện; khoá đầy
// đủ không bao giờ được gán vào trường nào sống lâu hơn lần gọi.
func maskAPIKey(key string) string {
	k := []rune(strings.TrimSpace(key))
	if len(k) == 0 {
		return ""
	}
	n := 2
	if len(k) < 4 {
		n = 1
	}
	stars := 10 - 2*n
	return string(k[:n]) + strings.Repeat("*", stars) + string(k[len(k)-n:])
}

// compatProviderKey chép cách máy chủ đặt tên nhà cung cấp tương thích OpenAI:
// "openai-compatible-<tên>", trừ khi tên đã mang tiền tố đó hoặc là tên chung.
func compatProviderKey(name string) string {
	const prefix = "openai-compatible-"
	if name == "" {
		return "openai-compatibility"
	}
	if name == "openai-compatibility" || strings.HasPrefix(name, prefix) {
		return name
	}
	return prefix + name
}
