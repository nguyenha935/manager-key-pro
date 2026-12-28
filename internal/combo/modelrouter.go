package combo

import (
	"database/sql"
	"errors"
	"fmt"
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
	Enabled  *bool         `yaml:"enabled"`
	Routes   []routerRoute `yaml:"routes"`
	Legacy   []routerRoute `yaml:"model-routes"`
	Fallback struct {
		On []int `yaml:"fallback_on_status"`
		No []int `yaml:"no_fallback_on_status"`
	} `yaml:"fallback"`
}

type routerRoute struct {
	Alias          string `yaml:"alias"`
	Strategy       string `yaml:"strategy"`
	Cooldown       int64  `yaml:"cooldown_seconds"`
	LegacyCooldown int64  `yaml:"cooldown-seconds"`
	Targets        []struct {
		Model    string `yaml:"model"`
		Group    string `yaml:"group"`
		Provider string `yaml:"provider"`
		Family   string `yaml:"family"`
		Weight   int64  `yaml:"weight"`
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

// ImportRow là một combo của model-router ở dạng MKP sẽ tạo, trước khi tạo.
type ImportRow struct {
	Combo
	// Exists nói MKP đã có combo cùng tên.
	Exists bool `json:"exists"`
	// Notes nói những gì sẽ khác bản gốc.
	Notes []string `json:"notes"`
}

// ImportPreview là câu trả lời của bước xem trước.
type ImportPreview struct {
	// Found nói config.yaml có khối model-router; Active nói plugin ấy đang bật.
	Found  bool        `json:"found"`
	Active bool        `json:"active"`
	Combos []ImportRow `json:"combos"`
	Notes  []string    `json:"notes"`
}

// ErrNoRouter báo không đọc được cấu hình model-router.
var ErrNoRouter = errors.New("không đọc được cấu hình model-router trong config.yaml của CPA")

// Preview đọc combo của model-router mà không ghi gì.
func (s *Store) Preview(path string) (ImportPreview, error) {
	out := ImportPreview{Combos: []ImportRow{}, Notes: []string{}}
	cfg, found, err := readRouter(path)
	if err != nil {
		return out, fmt.Errorf("%w: %v", ErrNoRouter, err)
	}
	out.Found, out.Active = found, found && cfg.on()
	if len(cfg.Fallback.On)+len(cfg.Fallback.No) > 0 {
		out.Notes = append(out.Notes, "model-router có danh sách mã lỗi riêng; MKP dùng danh sách của nó: 401, 402, 403, 404, 408, 429 và mọi mã từ 500")
	}
	b := s.Book()
	for _, r := range cfg.Routes {
		row := ImportRow{Combo: Combo{Alias: strings.TrimSpace(r.Alias), Strategy: r.Strategy,
			CooldownSeconds: max(r.Cooldown, r.LegacyCooldown)}, Notes: []string{}}
		if row.Strategy == "" {
			row.Strategy = Priority
		}
		if row.CooldownSeconds == 0 {
			row.CooldownSeconds = DefaultCooldown
		}
		at := map[string]int{}
		add := func(kind, model string, weight int64) {
			t := Target{Kind: kind, Model: strings.TrimSpace(model), Weight: max(weight, 1)}
			k := kind + ":" + nameKey(model)
			if i, dup := at[k]; dup {
				row.Targets[i].Weight += t.Weight
				row.Notes = append(row.Notes, "gộp các dòng trùng của "+t.Model)
				return
			}
			at[k] = len(row.Targets)
			row.Targets = append(row.Targets, t)
		}
		for _, t := range r.Targets {
			if t.Group != "" {
				add(KindCombo, t.Group, t.Weight)
				continue
			}
			if pin := t.Provider + t.Family; pin != "" {
				row.Notes = append(row.Notes, "bỏ phần khoá nguồn "+pin+" ở "+t.Model)
			}
			add(KindModel, t.Model, t.Weight)
		}
		for _, m := range r.Models {
			add(KindModel, m, 1)
		}
		_, row.Exists = b.Find(row.Alias)
		out.Combos = append(out.Combos, row)
	}
	return out, nil
}

// Import tạo các combo đã chọn, tất cả ở trạng thái TẮT, trong một giao dịch: hỏng một cái thì
// không cái nào được tạo.
func (s *Store) Import(path string, aliases []string) ([]*Combo, error) {
	preview, err := s.Preview(path)
	if err != nil {
		return nil, err
	}
	s.write.Lock()
	defer s.write.Unlock()
	want := map[string]Combo{}
	for _, a := range aliases {
		i := slices.IndexFunc(preview.Combos, func(r ImportRow) bool { return nameKey(r.Alias) == nameKey(a) })
		if i < 0 {
			return nil, invalid("model-router không có combo tên %s", a)
		}
		want[nameKey(a)] = preview.Combos[i].Combo
	}
	if len(want) == 0 {
		return nil, invalid("chưa chọn combo nào để nhập")
	}
	var (
		b    = s.Book()
		made []*Combo
	)
	for len(want) > 0 {
		progress := false
		for _, row := range preview.Combos {
			k := nameKey(row.Alias)
			c, pending := want[k]
			if !pending || slices.ContainsFunc(c.Targets, func(t Target) bool {
				_, waiting := want[nameKey(t.Model)]
				return t.Kind == KindCombo && waiting && nameKey(t.Model) != k
			}) {
				continue
			}
			for _, t := range c.Targets {
				if _, ok := b.Find(t.Model); t.Kind == KindCombo && !ok {
					return nil, invalid("combo %s cần combo %s, hãy chọn nhập cả hai", c.Alias, t.Model)
				}
			}
			ready, err := b.prepare(c)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", c.Alias, err)
			}
			made = append(made, ready)
			b = newBook(append(cloneAll(b.list), ready.clone()))
			delete(want, k)
			progress = true
		}
		if !progress {
			return nil, invalid("các combo của model-router lồng nhau thành vòng")
		}
	}
	if err := s.db.Tx(func(tx *sql.Tx) error {
		for _, c := range made {
			if err := writeCombo(tx, c); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return made, s.reload()
}
