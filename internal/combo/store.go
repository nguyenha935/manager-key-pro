package combo

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Store là kho combo: bảng trong DB và ảnh chụp trong bộ nhớ.
type Store struct {
	db    *store.DB
	write sync.Mutex
	book  atomic.Pointer[Book]
}

// Open đọc mọi combo vào bộ nhớ.
func Open(db *store.DB) (*Store, error) {
	s := &Store{db: db}
	return s, s.reload()
}

// Book trả ảnh chụp hiện tại, không bao giờ nil.
func (s *Store) Book() *Book {
	if s != nil {
		if b := s.book.Load(); b != nil {
			return b
		}
	}
	return newBook(nil)
}

// Targets trả các model của một combo ĐANG BẬT, rỗng khi tên không phải combo.
func (s *Store) Targets(name string) []string {
	c, ok := s.Book().Serving(name)
	if !ok {
		return nil
	}
	return slices.Clone(c.Models)
}

// Owns nói tên gọi có phải combo đang bật không.
func (s *Store) Owns(name string) bool {
	_, ok := s.Book().Serving(name)
	return ok
}

func (s *Store) reload() error {
	list, err := readAll(s.db.SQL())
	if err != nil {
		return err
	}
	s.book.Store(newBook(list))
	return nil
}

func readAll(db *sql.DB) ([]*Combo, error) {
	rows, err := db.Query(`
		SELECT c.id, c.alias, c.enabled, c.created_at, c.updated_at, m.model
		  FROM combos c JOIN combo_models m ON m.combo_id = c.id
		 ORDER BY c.alias_key, m.position`)
	if err != nil {
		return nil, fmt.Errorf("đọc combo: %w", err)
	}
	defer rows.Close()
	var list []*Combo
	for rows.Next() {
		var (
			c     Combo
			model string
		)
		if err := rows.Scan(&c.ID, &c.Alias, &c.Enabled, &c.CreatedAt, &c.UpdatedAt, &model); err != nil {
			return nil, fmt.Errorf("đọc hàng combo: %w", err)
		}
		if n := len(list); n == 0 || list[n-1].ID != c.ID {
			list = append(list, &c)
		}
		last := list[len(list)-1]
		last.Models = append(last.Models, model)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("duyệt combo: %w", err)
	}
	return list, nil
}

// Save tạo combo (ID rỗng) hoặc thay trọn một combo đã có. Tên gọi không đổi được sau khi tạo.
func (s *Store) Save(in Combo) (*Combo, error) {
	s.write.Lock()
	defer s.write.Unlock()
	c, err := s.Book().prepare(in)
	if err != nil {
		return nil, err
	}
	if err := s.db.Tx(func(tx *sql.Tx) error { return writeCombo(tx, c) }); err != nil {
		return nil, err
	}
	if err := s.reload(); err != nil {
		return nil, err
	}
	return s.Book().byID[c.ID], nil
}

// prepare kiểm một combo sắp ghi và điền mã, mốc thời gian.
func (b *Book) prepare(c Combo) (*Combo, error) {
	c.Models = slices.Clone(c.Models)
	c.UpdatedAt = store.Now()
	if c.ID == "" {
		alias := strings.TrimSpace(c.Alias)
		if _, taken := b.Find(alias); taken {
			return nil, invalid("đã có combo tên %s", alias)
		}
		for _, other := range b.list {
			if slices.ContainsFunc(other.Models, func(m string) bool { return nameKey(BaseName(m)) == nameKey(alias) }) {
				return nil, invalid("combo %s đang dùng %s như một model", other.Alias, alias)
			}
		}
		c.CreatedAt = c.UpdatedAt
	} else {
		old, ok := b.byID[c.ID]
		if !ok {
			return nil, store.ErrNotFound
		}
		c.Alias, c.CreatedAt = old.Alias, old.CreatedAt
	}
	if err := b.normalize(&c); err != nil {
		return nil, err
	}
	if c.ID == "" {
		c.ID = newID()
	}
	return &c, nil
}

func writeCombo(tx *sql.Tx, c *Combo) error {
	if _, err := tx.Exec(`
		INSERT INTO combos (id, alias, alias_key, enabled, created_at, updated_at) VALUES (?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET enabled = excluded.enabled, updated_at = excluded.updated_at`,
		c.ID, c.Alias, nameKey(c.Alias), c.Enabled, c.CreatedAt, c.UpdatedAt); err != nil {
		return fmt.Errorf("ghi combo: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM combo_models WHERE combo_id = ?`, c.ID); err != nil {
		return fmt.Errorf("thay model của combo: %w", err)
	}
	for i, m := range c.Models {
		if _, err := tx.Exec(`INSERT INTO combo_models (combo_id, position, model) VALUES (?,?,?)`, c.ID, i, m); err != nil {
			return fmt.Errorf("ghi model của combo: %w", err)
		}
	}
	return nil
}

// SetEnabled bật hay tắt tên gọi.
func (s *Store) SetEnabled(id string, on bool) (*Combo, error) {
	s.write.Lock()
	defer s.write.Unlock()
	if _, ok := s.Book().byID[id]; !ok {
		return nil, store.ErrNotFound
	}
	if _, err := s.db.SQL().Exec(`UPDATE combos SET enabled = ?, updated_at = ? WHERE id = ?`,
		on, store.Now(), id); err != nil {
		return nil, fmt.Errorf("bật tắt combo: %w", err)
	}
	if err := s.reload(); err != nil {
		return nil, err
	}
	return s.Book().byID[id], nil
}

// Delete xoá một combo.
func (s *Store) Delete(id string) (*Combo, error) {
	s.write.Lock()
	defer s.write.Unlock()
	c, ok := s.Book().byID[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	if _, err := s.db.SQL().Exec(`DELETE FROM combos WHERE id = ?`, id); err != nil {
		return nil, fmt.Errorf("xoá combo: %w", err)
	}
	return c, s.reload()
}

func newID() string {
	var raw [10]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(fmt.Sprintf("sinh mã combo: %v", err))
	}
	return "combo_" + hex.EncodeToString(raw[:])
}
