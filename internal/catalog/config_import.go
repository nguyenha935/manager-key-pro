package catalog

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// hostConfig là các khối credential trong config.yaml của máy chủ.
//
// api-key ĐƯỢC đọc ở đây, và chỉ ở đây, vì máy chủ suy định danh của một
// credential bằng cách băm chính credential đó — không có cách nào khác để gọi
// đúng cái tên máy chủ sẽ dùng. Giá trị đó sống trong biến cục bộ của lần gọi,
// đi vào một phép băm, và không bao giờ được gán vào trường nào sống lâu hơn
// lần gọi, không ghi nhật ký, không trả ra. Xem cpa_authid.go.
type hostConfig struct {
	GeminiKey       []hostKeyBlock `yaml:"gemini-api-key"`
	InteractionsKey []hostKeyBlock `yaml:"interactions-api-key"`
	CodexKey        []hostKeyBlock `yaml:"codex-api-key"`
	XAIKey          []hostKeyBlock `yaml:"xai-api-key"`
	ClaudeKey       []hostKeyBlock `yaml:"claude-api-key"`
	VertexKey       []hostKeyBlock `yaml:"vertex-api-key"`
	OpenAICompat    []hostCompat   `yaml:"openai-compatibility"`
}

// hostKeyBlock là một mục *-api-key.
type hostKeyBlock struct {
	APIKey   string            `yaml:"api-key"`
	BaseURL  string            `yaml:"base-url"`
	ProxyURL string            `yaml:"proxy-url"`
	Prefix   string            `yaml:"prefix"`
	Headers  map[string]string `yaml:"headers"`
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
	Name          string          `yaml:"name"`
	Disabled      bool            `yaml:"disabled"`
	BaseURL       string          `yaml:"base-url"`
	APIKey        string          `yaml:"api-key"`
	ProxyURL      string          `yaml:"proxy-url"`
	APIKeyEntries []hostCompatKey `yaml:"api-key-entries"`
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
	raw, errRead := os.ReadFile(path)
	if errRead != nil {
		return nil, fmt.Errorf("đọc tệp cấu hình: %w", errRead)
	}
	var cfg hostConfig
	if errParse := yaml.Unmarshal(raw, &cfg); errParse != nil {
		return nil, fmt.Errorf("phân tích tệp cấu hình: %w", errParse)
	}

	idGen := newAuthIDGenerator()
	accounts := make([]account, 0, 16)

	add := func(id, provider, kind, baseURL, status, apiKey string) {
		accounts = append(accounts, account{
			ID:       id,
			Provider: provider,
			Kind:     kind,
			Label:    maskAPIKey(apiKey),
			BaseURL:  baseURL,
			Status:   status,
			Disabled: status == "disabled",
			Source:   SourceConfig,
		})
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
			add(id, group.provider, group.kind, block.BaseURL, "active", key)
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
		status := "active"
		if compat.Disabled {
			status = "disabled"
		}
		providerName := strings.ToLower(strings.TrimSpace(compat.Name))
		if providerName == "" {
			providerName = "openai-compatibility"
		}
		kind := "openai-compatibility:" + providerName
		provider := compatProviderKey(providerName)
		if len(compat.APIKeyEntries) > 0 {
			for _, entry := range compat.APIKeyEntries {
				id := idGen.next(kind, entry.APIKey, compat.BaseURL, entry.ProxyURL)
				add(id, provider, kind, compat.BaseURL, status, strings.TrimSpace(entry.APIKey))
			}
			continue
		}
		if strings.TrimSpace(compat.APIKey) != "" {
			// Khoá khai ngay trên khối, không qua api-key-entries.
			id := idGen.next(kind, compat.APIKey, compat.BaseURL, compat.ProxyURL)
			add(id, provider, kind, compat.BaseURL, status, strings.TrimSpace(compat.APIKey))
			continue
		}
		// Không khai khoá nào: máy chủ vẫn tổng hợp một credential, băm riêng
		// địa chỉ gốc.
		add(idGen.next(kind, compat.BaseURL), provider, kind, compat.BaseURL, status, "")
	}

	for _, block := range cfg.VertexKey {
		// Vertex KHÔNG bỏ qua khoá rỗng — máy chủ tổng hợp credential trong cả
		// hai trường hợp, nên khoá rỗng vẫn phải được băm.
		id := idGen.next("vertex:apikey", block.APIKey, block.BaseURL, block.ProxyURL,
			block.Prefix, sortedHeaders(block.Headers))
		add(id, "vertex", "vertex:apikey", block.BaseURL, "active", strings.TrimSpace(block.APIKey))
	}

	return accounts, nil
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
