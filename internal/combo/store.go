package combo

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Store là kho combo: bảng trong DB, ảnh chụp trong bộ nhớ, trạng thái cooldown và số lượt.
type Store struct {
	db    *store.DB
	write sync.Mutex
	book  atomic.Pointer[Book]
	state *state
	stats stats
}

// Open đọc mọi combo vào bộ nhớ.
func Open(db *store.DB) (*Store, error) {
	s := &Store{db: db, state: newState(time.Now), stats: newStats()}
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

// Targets trả các model lá của một combo ĐANG BẬT, rỗng khi tên không phải combo.
func (s *Store) Targets(name string) []string {
	b := s.Book()
	c, ok := b.Serving(name)
	if !ok {
		return nil
	}
	return b.Leaves(c)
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
	b := newBook(list)
	s.book.Store(b)
	s.state.sync(b)
	return nil
}

func readAll(db *sql.DB) ([]*Combo, error) {
	rows, err := db.Query(`
		SELECT id, alias, strategy, cooldown_seconds, enabled, description, created_at, updated_at
		  FROM combos ORDER BY alias_key`)
	if err != nil {
		return nil, fmt.Errorf("đọc combo: %w", err)
	}
	defer rows.Close()
	var (
		list []*Combo
		byID = map[string]*Combo{}
	)
	for rows.Next() {
		c := &Combo{Targets: []Target{}}
		if err := rows.Scan(&c.ID, &c.Alias, &c.Strategy, &c.CooldownSeconds, &c.Enabled,
			&c.Description, &c.CreatedAt, &c.UpdatedAt); err != nil {
			return nil, fmt.Errorf("đọc hàng combo: %w", err)
		}
		list, byID[c.ID] = append(list, c), c
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("duyệt combo: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("đóng danh sách combo: %w", err)
	}
	targets, err := db.Query(`SELECT combo_id, kind, ref, weight FROM combo_targets ORDER BY combo_id, position`)
	if err != nil {
		return nil, fmt.Errorf("đọc model của combo: %w", err)
	}
	defer targets.Close()
	for targets.Next() {
		var (
			id, ref string
			t       Target
		)
		if err := targets.Scan(&id, &t.Kind, &ref, &t.Weight); err != nil {
			return nil, fmt.Errorf("đọc hàng model của combo: %w", err)
		}
		if t.Kind == KindCombo {
			t.child = ref
		} else {
			t.Model = ref
		}
		if c := byID[id]; c != nil {
			c.Targets = append(c.Targets, t)
		}
	}
	if err := targets.Err(); err != nil {
		return nil, fmt.Errorf("duyệt model của combo: %w", err)
	}
	return list, nil
}

// Save tạo combo (ID rỗng) hoặc thay trọn một combo đã có. Tên gọi không đổi được sau khi tạo.
func (s *Store) Save(c Combo) (*Combo, error) {
	s.write.Lock()
	defer s.write.Unlock()
	ready, err := s.Book().prepare(c)
	if err != nil {
		return nil, err
	}
	if err := s.db.Tx(func(tx *sql.Tx) error { return writeCombo(tx, ready) }); err != nil {
		return nil, err
	}
	if err := s.reload(); err != nil {
		return nil, err
	}
	return s.Book().byID[ready.ID], nil
}

// prepare kiểm một combo sắp ghi và điền mã, mốc thời gian.
func (b *Book) prepare(in Combo) (*Combo, error) {
	c := in.clone()
	now := store.Now()
	c.CreatedAt, c.UpdatedAt = now, now
	if c.ID == "" {
		if _, taken := b.Find(c.Alias); taken {
			return nil, invalid("đã có combo tên %s", strings.TrimSpace(c.Alias))
		}
		if user := b.usingAsModel(c.Alias); user != "" {
			return nil, invalid("combo %s đang dùng %s như một model", user, strings.TrimSpace(c.Alias))
		}
	} else {
		old, ok := b.byID[c.ID]
		if !ok {
			return nil, store.ErrNotFound
		}
		c.Alias, c.CreatedAt = old.Alias, old.CreatedAt
	}
	if err := b.normalize(c); err != nil {
		return nil, err
	}
	if c.ID == "" {
		c.ID = newID()
	}
	return c, nil
}

func (c *Combo) clone() *Combo {
	out := *c
	out.Targets = append([]Target(nil), c.Targets...)
	return &out
}

func cloneAll(list []*Combo) []*Combo {
	out := make([]*Combo, 0, len(list)+1)
	for _, c := range list {
		out = append(out, c.clone())
	}
	return out
}

func writeCombo(tx *sql.Tx, c *Combo) error {
	if _, err := tx.Exec(`
		INSERT INTO combos (id, alias, alias_key, strategy, cooldown_seconds, enabled, description, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET strategy = excluded.strategy,
			cooldown_seconds = excluded.cooldown_seconds, enabled = excluded.enabled,
			description = excluded.description, updated_at = excluded.updated_at`,
		c.ID, c.Alias, nameKey(c.Alias), c.Strategy, c.CooldownSeconds, c.Enabled,
		c.Description, c.CreatedAt, c.UpdatedAt); err != nil {
		return fmt.Errorf("ghi combo: %w", err)
	}
	if _, err := tx.Exec(`DELETE FROM combo_targets WHERE combo_id = ?`, c.ID); err != nil {
		return fmt.Errorf("thay model của combo: %w", err)
	}
	for i, t := range c.Targets {
		ref := t.Model
		if t.Kind == KindCombo {
			ref = t.child
		}
		if _, err := tx.Exec(`
			INSERT INTO combo_targets (combo_id, position, kind, ref, weight) VALUES (?,?,?,?,?)`,
			c.ID, i, t.Kind, ref, t.Weight); err != nil {
			return fmt.Errorf("ghi model của combo: %w", err)
		}
	}
	return nil
}

// usingAsModel trả tên combo đang có một đích phẳng mang tên này.
func (b *Book) usingAsModel(name string) string {
	for _, c := range b.list {
		for _, t := range c.Targets {
			if base, _ := splitLevel(t.Model); t.Kind == KindModel && nameKey(base) == nameKey(name) {
				return c.Alias
			}
		}
	}
	return ""
}

// SetEnabled bật hay tắt tên gọi. Combo con đang tắt vẫn chạy được trong combo cha. Bật lại
// thì mọi cooldown đang tính của nó bị bỏ.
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
	if on {
		s.state.reset(id)
	}
	if err := s.reload(); err != nil {
		return nil, err
	}
	return s.Book().byID[id], nil
}

// Delete xoá một combo. Combo khác còn chứa nó thì từ chối.
func (s *Store) Delete(id string) (*Combo, error) {
	s.write.Lock()
	defer s.write.Unlock()
	b := s.Book()
	c, ok := b.byID[id]
	if !ok {
		return nil, store.ErrNotFound
	}
	if parents := b.Parents(id); len(parents) > 0 {
		return nil, invalid("combo %s đang nằm trong %s; gỡ nó khỏi đó trước", c.Alias, strings.Join(parents, ", "))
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
