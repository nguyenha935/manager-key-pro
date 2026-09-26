package catalog

import (
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// modelRouterPlugin là khoá của plugin model-router dưới plugins.configs trong
// config.yaml của máy chủ.
const modelRouterPlugin = "model-router"

// ComboSource đọc các combo của plugin model-router trong config.yaml của máy
// chủ, và đọc lại khi tệp đổi.
//
// CHỈ ĐỌC. Combo do người vận hành khai trên panel của máy chủ; plugin này chỉ
// cần biết một tên là combo và trỏ tới đâu, để giữ chỗ đúng lúc nhận. Mỗi lần
// hỏi tốn một lần stat chứ không phải một lần phân tích YAML: tệp chỉ được
// phân tích lại khi mốc sửa hoặc kích thước đổi.
type ComboSource struct {
	path string

	mu      sync.Mutex
	modTime time.Time
	size    int64
	routes  map[string][]string
}

// NewComboSource dựng nguồn combo đọc từ tệp cấu hình của máy chủ.
func NewComboSource(path string) *ComboSource {
	return &ComboSource{path: strings.TrimSpace(path)}
}

// hostPlugins chỉ lấy khối plugins.configs, mỗi plugin giữ dạng nút thô: khối
// của plugin khác có thể mang một trường cùng tên mà khác hình dạng, và giải
// thẳng cả bảng vào một kiểu chung sẽ hỏng vì một plugin không liên quan.
type hostPlugins struct {
	Plugins struct {
		Configs map[string]yaml.Node `yaml:"configs"`
	} `yaml:"plugins"`
}

// modelRouterConfig là phần của khối model-router cần đọc.
type modelRouterConfig struct {
	Enabled *bool `yaml:"enabled"`
	Routes  []struct {
		Alias   string `yaml:"alias"`
		Targets []struct {
			Model string `yaml:"model"`
		} `yaml:"targets"`
	} `yaml:"routes"`
}

// Targets trả các model đích của combo theo thứ tự khai, rỗng khi tên không
// phải combo hoặc không đọc được cấu hình. So tên không phân biệt hoa thường.
func (c *ComboSource) Targets(model string) []string {
	if c == nil || c.path == "" {
		return nil
	}
	name := strings.ToLower(strings.TrimSpace(model))
	if name == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reloadIfChanged()
	return append([]string(nil), c.routes[name]...)
}

// reloadIfChanged phân tích lại tệp khi mốc sửa hoặc kích thước đổi. Người gọi
// giữ khoá.
//
// Phân tích hỏng thì GIỮ bảng cũ: tệp đang được ghi dở không được làm mất combo
// của mọi request trong lúc đó. Mốc vẫn được nhớ để không phân tích lại một tệp
// hỏng ở mỗi request; lần sửa kế sẽ đổi mốc và đọc lại.
func (c *ComboSource) reloadIfChanged() {
	info, err := os.Stat(c.path)
	if err != nil {
		c.routes, c.modTime, c.size = nil, time.Time{}, 0
		return
	}
	if c.routes != nil && info.ModTime().Equal(c.modTime) && info.Size() == c.size {
		return
	}
	c.modTime, c.size = info.ModTime(), info.Size()
	routes, errParse := parseCombos(c.path)
	if errParse != nil {
		log.Printf("[mkp] đọc combo model-router: %v", errParse)
		if c.routes == nil {
			c.routes = map[string][]string{}
		}
		return
	}
	c.routes = routes
}

// parseCombos đọc bảng combo từ tệp cấu hình. Plugin bị tắt thì bảng rỗng: máy
// chủ không định tuyến qua nó, nên tên ấy không phải combo.
func parseCombos(path string) (map[string][]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var host hostPlugins
	if err := yaml.Unmarshal(raw, &host); err != nil {
		return nil, err
	}
	out := map[string][]string{}
	node, ok := host.Plugins.Configs[modelRouterPlugin]
	if !ok {
		return out, nil
	}
	var cfg modelRouterConfig
	if err := node.Decode(&cfg); err != nil {
		return nil, err
	}
	if cfg.Enabled != nil && !*cfg.Enabled {
		return out, nil
	}
	for _, route := range cfg.Routes {
		alias := strings.ToLower(strings.TrimSpace(route.Alias))
		if alias == "" {
			continue
		}
		for _, target := range route.Targets {
			if m := strings.TrimSpace(target.Model); m != "" {
				out[alias] = append(out[alias], m)
			}
		}
	}
	return out, nil
}
