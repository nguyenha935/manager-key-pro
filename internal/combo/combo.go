// Package combo giữ các combo và chạy chúng: một tên gọi trỏ tới nhiều model xếp thứ tự,
// model đầu lỗi thì chuyển sang model kế.
//
// Đích chỉ là tên model phẳng hoặc một combo khác. Không có chỗ nào chỉ định nhà cung cấp:
// chọn nguồn là việc của CPA.
package combo

import (
	"errors"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// Hai cách chọn đích.
const (
	Priority   = "priority"
	RoundRobin = "round-robin"
)

// Hai loại đích.
const (
	KindModel = "model"
	KindCombo = "combo"
)

const (
	DefaultCooldown = 60
	maxCooldown     = 86_400
	maxWeight       = 1_000_000
	maxTargets      = 100
	maxName         = 200
	maxNote         = 500
)

// ErrInvalid báo combo khai sai; người gọi sửa được.
var ErrInvalid = errors.New("combo không hợp lệ")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Target là một đích. Model là tên hiện ra: tên model, hoặc tên của combo con.
type Target struct {
	Kind   string `json:"kind"`
	Model  string `json:"model"`
	Weight int64  `json:"weight"`

	child string
}

// key phân biệt các đích trong một combo.
func (t Target) key() string {
	if t.Kind == KindCombo {
		return KindCombo + ":" + t.child
	}
	return KindModel + ":" + nameKey(t.Model)
}

// Combo là một tên gọi và các đích của nó, theo thứ tự.
type Combo struct {
	ID              string   `json:"id"`
	Alias           string   `json:"alias"`
	Strategy        string   `json:"strategy"`
	CooldownSeconds int64    `json:"cooldown_seconds"`
	Enabled         bool     `json:"enabled"`
	Description     string   `json:"description"`
	CreatedAt       int64    `json:"created_at"`
	UpdatedAt       int64    `json:"updated_at"`
	Targets         []Target `json:"targets"`
}

func nameKey(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// splitLevel tách hậu tố mức suy luận, "x(high)" thành "x" và "high".
func splitLevel(name string) (base, level string) {
	name = strings.TrimSpace(name)
	b, l, ok := tokens.SplitLevel(name)
	b, l = strings.TrimSpace(b), strings.TrimSpace(l)
	if !ok || b == "" || l == "" {
		return name, ""
	}
	return b, l
}

// Book là ảnh chụp bất biến của mọi combo. Đường định tuyến chỉ đọc nó, không đọc DB.
type Book struct {
	byKey map[string]*Combo
	byID  map[string]*Combo
	list  []*Combo
}

func newBook(list []*Combo) *Book {
	b := &Book{byKey: map[string]*Combo{}, byID: map[string]*Combo{}, list: list}
	for _, c := range list {
		b.byKey[nameKey(c.Alias)] = c
		b.byID[c.ID] = c
	}
	for _, c := range list {
		for i, t := range c.Targets {
			if child := b.byID[t.child]; t.Kind == KindCombo && child != nil {
				c.Targets[i].Model = child.Alias
			}
		}
	}
	return b
}

// Find tìm combo theo đúng tên gọi, kể cả combo đang tắt.
func (b *Book) Find(name string) (*Combo, bool) {
	c, ok := b.byKey[nameKey(name)]
	return c, ok
}

// Serving tìm combo ĐANG BẬT theo tên khách gọi, bỏ qua hậu tố mức suy luận.
func (b *Book) Serving(name string) (*Combo, bool) {
	base, _ := splitLevel(name)
	c, ok := b.Find(base)
	return c, ok && c.Enabled
}

// All trả mọi combo theo thứ tự tên.
func (b *Book) All() []*Combo { return b.list }

// Leaves trả các model mà combo có thể chạy tới, theo thứ tự khai, combo con đã trải ra.
func (b *Book) Leaves(c *Combo) []string {
	var (
		out  []string
		seen = map[string]bool{}
		walk func(*Combo)
	)
	walk = func(c *Combo) {
		if c == nil || seen[c.ID] {
			return
		}
		seen[c.ID] = true
		for _, t := range c.Targets {
			if t.Kind == KindCombo {
				walk(b.byID[t.child])
			} else if k := t.key(); !seen[k] {
				seen[k] = true
				out = append(out, t.Model)
			}
		}
	}
	walk(c)
	return out
}

// Parents trả tên các combo đang chứa combo này.
func (b *Book) Parents(id string) []string {
	var out []string
	for _, c := range b.list {
		for _, t := range c.Targets {
			if t.Kind == KindCombo && t.child == id {
				out = append(out, c.Alias)
			}
		}
	}
	return out
}

// normalize kiểm một combo sắp lưu và nối đích trùng tên combo khác thành combo con.
func (b *Book) normalize(c *Combo) error {
	c.Alias, c.Description = strings.TrimSpace(c.Alias), strings.TrimSpace(c.Description)
	if c.Alias == "" {
		return invalid("thiếu tên gọi")
	}
	if len(c.Alias) > maxName {
		return invalid("tên gọi dài quá %d ký tự", maxName)
	}
	if strings.ContainsAny(c.Alias, "()\x00\r\n\t ") {
		return invalid("tên gọi không được có khoảng trắng hay dấu ngoặc")
	}
	if len(c.Description) > maxNote {
		return invalid("ghi chú dài quá %d ký tự", maxNote)
	}
	if c.Strategy != Priority && c.Strategy != RoundRobin {
		return invalid("cách chọn phải là theo thứ tự hoặc chia lượt")
	}
	if c.CooldownSeconds < 1 || c.CooldownSeconds > maxCooldown {
		return invalid("cooldown phải từ 1 tới %d giây", maxCooldown)
	}
	if len(c.Targets) == 0 {
		return invalid("combo cần ít nhất một model")
	}
	if len(c.Targets) > maxTargets {
		return invalid("combo có tối đa %d model", maxTargets)
	}
	seen := map[string]bool{}
	for i := range c.Targets {
		t := &c.Targets[i]
		t.Model = strings.TrimSpace(t.Model)
		if t.Model == "" || len(t.Model) > maxName || strings.ContainsAny(t.Model, "\x00\r\n") {
			return invalid("tên model ở dòng %d không dùng được", i+1)
		}
		if t.Weight == 0 {
			t.Weight = 1
		}
		if t.Weight < 1 || t.Weight > maxWeight {
			return invalid("tỷ trọng của %s phải từ 1 tới %d", t.Model, maxWeight)
		}
		t.Kind, t.child = KindModel, ""
		base, level := splitLevel(t.Model)
		if nameKey(base) == nameKey(c.Alias) {
			return invalid("combo không thể chứa chính nó")
		}
		if child, ok := b.Find(base); ok {
			if level != "" {
				return invalid("combo con %s không nhận mức suy luận riêng; đặt mức ở từng model của nó", child.Alias)
			}
			t.Kind, t.Model, t.child = KindCombo, child.Alias, child.ID
			if b.reaches(child, c.ID) {
				return invalid("combo %s đã chứa combo này, lồng vào sẽ thành vòng", child.Alias)
			}
		}
		if seen[t.key()] {
			return invalid("%s có mặt hai lần", t.Model)
		}
		seen[t.key()] = true
	}
	return nil
}

// reaches nói từ combo c có đi tới được combo id không.
func (b *Book) reaches(c *Combo, id string) bool {
	seen := map[string]bool{}
	var walk func(*Combo) bool
	walk = func(c *Combo) bool {
		if c == nil || id == "" || seen[c.ID] {
			return false
		}
		if c.ID == id {
			return true
		}
		seen[c.ID] = true
		for _, t := range c.Targets {
			if t.Kind == KindCombo && walk(b.byID[t.child]) {
				return true
			}
		}
		return false
	}
	return walk(c)
}

// BaseName bỏ hậu tố mức suy luận khỏi một tên model.
func BaseName(name string) string {
	base, _ := splitLevel(name)
	return base
}

// RequestedModel đọc tên model trong thân model.route mà không giải cả thân, vốn mang nguyên
// request của khách.
func RequestedModel(payload []byte) string { return gjson.GetBytes(payload, "RequestedModel").String() }
