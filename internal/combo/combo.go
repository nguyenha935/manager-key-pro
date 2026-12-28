// Package combo giữ các combo và chạy chúng: một tên gọi trỏ tới nhiều model xếp thứ tự, model
// trước lỗi thì sang model kế.
//
// Mỗi dòng chỉ là một tên model phẳng. Chọn nguồn, và cho nguồn hỏng nghỉ, là việc của CPA.
package combo

import (
	"errors"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

const (
	maxModels = 100
	maxName   = 200
)

// ErrInvalid báo combo khai sai; người gọi sửa được.
var ErrInvalid = errors.New("combo không hợp lệ")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// Combo là một tên gọi và các model của nó, theo thứ tự thử.
type Combo struct {
	ID        string   `json:"id"`
	Alias     string   `json:"alias"`
	Enabled   bool     `json:"enabled"`
	Models    []string `json:"models"`
	CreatedAt int64    `json:"created_at"`
	UpdatedAt int64    `json:"updated_at"`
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
	return b
}

// Find tìm combo theo đúng tên gọi, kể cả combo đang tắt.
func (b *Book) Find(name string) (*Combo, bool) {
	c, ok := b.byKey[nameKey(name)]
	return c, ok
}

// Serving tìm combo ĐANG BẬT theo tên khách gọi, bỏ qua hậu tố mức suy luận.
func (b *Book) Serving(name string) (*Combo, bool) {
	c, ok := b.Find(BaseName(name))
	return c, ok && c.Enabled
}

// All trả mọi combo theo thứ tự tên.
func (b *Book) All() []*Combo { return b.list }

// normalize kiểm một combo sắp lưu.
func (b *Book) normalize(c *Combo) error {
	c.Alias = strings.TrimSpace(c.Alias)
	switch {
	case c.Alias == "":
		return invalid("thiếu tên gọi")
	case len(c.Alias) > maxName:
		return invalid("tên gọi dài quá %d ký tự", maxName)
	case strings.ContainsAny(c.Alias, "()\x00\r\n\t "):
		return invalid("tên gọi không được có khoảng trắng hay dấu ngoặc")
	case len(c.Models) == 0:
		return invalid("combo cần ít nhất một model")
	case len(c.Models) > maxModels:
		return invalid("combo có tối đa %d model", maxModels)
	}
	seen := map[string]bool{}
	for i, m := range c.Models {
		m = strings.TrimSpace(m)
		if m == "" || len(m) > maxName || strings.ContainsAny(m, "\x00\r\n") {
			return invalid("tên model ở dòng %d không dùng được", i+1)
		}
		if _, isCombo := b.Find(BaseName(m)); isCombo || nameKey(BaseName(m)) == nameKey(c.Alias) {
			return invalid("%s là một combo; combo chỉ chứa model", m)
		}
		if seen[nameKey(m)] {
			return invalid("%s có mặt hai lần", m)
		}
		seen[nameKey(m)] = true
		c.Models[i] = m
	}
	return nil
}

// BaseName bỏ hậu tố mức suy luận khỏi một tên model.
func BaseName(name string) string {
	base, _ := splitLevel(name)
	return base
}

// RequestedModel đọc tên model trong thân model.route mà không giải cả thân, vốn mang nguyên
// request của khách.
func RequestedModel(payload []byte) string { return gjson.GetBytes(payload, "RequestedModel").String() }
