package combo

import (
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

// modelRouterPlugin là khoá của plugin model-router dưới plugins.configs trong config.yaml của CPA.
const modelRouterPlugin = "model-router"

// Router đọc combo của plugin model-router, cho máy chạy MKP cùng plugin ấy. CHỈ ĐỌC, và chỉ
// phân tích lại tệp khi mốc sửa hoặc kích thước đổi.
type Router struct {
	path func() string

	mu         sync.Mutex
	loadedPath string
	modTime    time.Time
	size       int64
	routes     map[string][]string
}

// NewRouter dựng nguồn đọc. path được hỏi lại ở mỗi lần đọc.
func NewRouter(path func() string) *Router { return &Router{path: path} }

// hostPlugins giữ khối của mỗi plugin ở dạng nút thô: plugin khác có thể mang trường cùng tên
// mà khác hình dạng.
type hostPlugins struct {
	Plugins struct {
		Configs map[string]yaml.Node `yaml:"configs"`
	} `yaml:"plugins"`
}

type routerConfig struct {
	Enabled *bool         `yaml:"enabled"`
	Routes  []routerRoute `yaml:"routes"`
	Legacy  []routerRoute `yaml:"model-routes"`
}

type routerRoute struct {
	Alias   string `yaml:"alias"`
	Targets []struct {
		Model string `yaml:"model"`
		Group string `yaml:"group"`
	} `yaml:"targets"`
	Models []string `yaml:"models"`
}

// readRouter đọc khối model-router. found là false khi tệp không có khối ấy.
func readRouter(path string) (cfg routerConfig, found bool, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg, false, err
	}
	var host hostPlugins
	if err := yaml.Unmarshal(raw, &host); err != nil {
		return cfg, false, err
	}
	node, ok := host.Plugins.Configs[modelRouterPlugin]
	if !ok {
		return cfg, false, nil
	}
	err = node.Decode(&cfg)
	cfg.Routes = append(cfg.Routes, cfg.Legacy...)
	return cfg, true, err
}

func (c routerConfig) on() bool { return c.Enabled == nil || *c.Enabled }

// Targets trả các model của combo, combo con đã trải ra; rỗng khi tên không phải combo.
func (c *Router) Targets(model string) []string {
	if c == nil || c.path == nil {
		return nil
	}
	path, name := strings.TrimSpace(c.path()), nameKey(model)
	if path == "" || name == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reloadIfChanged(path)
	return slices.Clone(c.routes[name])
}

// reloadIfChanged giữ bảng cũ khi phân tích hỏng: tệp đang ghi dở không được làm mất combo.
func (c *Router) reloadIfChanged(path string) {
	info, err := os.Stat(path)
	if err != nil {
		c.routes, c.modTime, c.size, c.loadedPath = nil, time.Time{}, 0, ""
		return
	}
	if c.routes != nil && path == c.loadedPath && info.ModTime().Equal(c.modTime) && info.Size() == c.size {
		return
	}
	c.modTime, c.size, c.loadedPath = info.ModTime(), info.Size(), path
	cfg, _, err := readRouter(path)
	if err != nil {
		log.Printf("[mkp] đọc combo model-router: %v", err)
		if c.routes == nil {
			c.routes = map[string][]string{}
		}
		return
	}
	c.routes = map[string][]string{}
	if cfg.on() {
		c.routes = flattenRoutes(cfg.Routes)
	}
}

func flattenRoutes(routes []routerRoute) map[string][]string {
	byName := map[string]routerRoute{}
	for _, r := range routes {
		if k := nameKey(r.Alias); k != "" {
			byName[k] = r
		}
	}
	out := map[string][]string{}
	for root := range byName {
		var (
			leaves []string
			seen   = map[string]bool{}
			walk   func(string)
		)
		walk = func(name string) {
			if seen["combo:"+name] {
				return
			}
			seen["combo:"+name] = true
			add := func(m string) {
				if m = strings.TrimSpace(m); m != "" && !seen[m] {
					seen[m] = true
					leaves = append(leaves, m)
				}
			}
			for _, t := range byName[name].Targets {
				if g := nameKey(t.Group); g != "" {
					walk(g)
				} else {
					add(t.Model)
				}
			}
			for _, m := range byName[name].Models {
				add(m)
			}
		}
		walk(root)
		out[root] = leaves
	}
	return out
}
