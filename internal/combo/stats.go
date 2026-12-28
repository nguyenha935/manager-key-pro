package combo

import (
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// maxError là số byte tối đa của câu lỗi gần nhất được lưu.
const maxError = 600

type dayKey struct{ combo, model, day string }

// tally là số lượt của một model trong một combo, trong một ngày.
type tally struct {
	OK      int64 `json:"ok"`
	Failed  int64 `json:"failed"`
	Skipped int64 `json:"skipped"`
	// Ba trường dưới nói về lượt HỎNG gần nhất.
	LastErrorAt int64  `json:"last_error_at"`
	LastStatus  int    `json:"last_status"`
	LastError   string `json:"last_error"`
}

// stats gom số lượt trong bộ nhớ; Flush cộng chúng xuống bảng.
type stats struct {
	mu   sync.Mutex
	rows map[dayKey]*tally
	// changed gọi sau mỗi lượt đếm, để vòng đời của plugin hẹn một lượt Flush.
	changed func()
}

func newStats() stats { return stats{rows: map[dayKey]*tally{}} }

// OnCount đặt việc chạy sau mỗi lượt đếm.
func (s *Store) OnCount(f func()) {
	s.stats.mu.Lock()
	defer s.stats.mu.Unlock()
	s.stats.changed = f
}

func dayOf(ms int64) string { return time.UnixMilli(ms).Format(time.DateOnly) }

func (s *stats) add(c *Combo, t Target, f func(*tally)) {
	s.mu.Lock()
	k := dayKey{c.ID, nameKey(t.Model), dayOf(store.Now())}
	row := s.rows[k]
	if row == nil {
		row = &tally{}
		s.rows[k] = row
	}
	f(row)
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
}

func (s *stats) ok(c *Combo, t Target)   { s.add(c, t, func(r *tally) { r.OK++ }) }
func (s *stats) skip(c *Combo, t Target) { s.add(c, t, func(r *tally) { r.Skipped++ }) }

func (s *stats) fail(c *Combo, t Target, status int, text string) {
	if len(text) > maxError {
		text = strings.ToValidUTF8(text[:maxError], "")
	}
	s.add(c, t, func(r *tally) {
		r.Failed++
		r.LastErrorAt, r.LastStatus, r.LastError = store.Now(), status, text
	})
}

// Flush cộng số lượt đang gom xuống bảng. Ghi hỏng thì số lượt ở lại cho lần sau.
func (s *Store) Flush() error {
	if s == nil {
		return nil
	}
	s.stats.mu.Lock()
	rows := s.stats.rows
	s.stats.rows = map[dayKey]*tally{}
	s.stats.mu.Unlock()
	if len(rows) == 0 {
		return nil
	}
	err := s.db.Tx(func(tx *sql.Tx) error {
		for k, r := range rows {
			if _, err := tx.Exec(`
				INSERT INTO combo_target_days (combo_id, model, day, ok, failed, skipped, last_error_at, last_status, last_error)
				SELECT ?, ?, ?, ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM combos WHERE id = ?)
				ON CONFLICT (combo_id, model, day) DO UPDATE SET
					ok = ok + excluded.ok, failed = failed + excluded.failed, skipped = skipped + excluded.skipped,
					last_status = CASE WHEN excluded.last_error_at > 0 THEN excluded.last_status ELSE last_status END,
					last_error = CASE WHEN excluded.last_error_at > 0 THEN excluded.last_error ELSE last_error END,
					last_error_at = MAX(last_error_at, excluded.last_error_at)`,
				k.combo, k.model, k.day, r.OK, r.Failed, r.Skipped, r.LastErrorAt, r.LastStatus, r.LastError, k.combo); err != nil {
				return fmt.Errorf("ghi số lượt của combo: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		s.stats.mu.Lock()
		defer s.stats.mu.Unlock()
		for k, r := range rows {
			now := s.stats.rows[k]
			if now == nil {
				s.stats.rows[k] = r
				continue
			}
			now.OK, now.Failed, now.Skipped = now.OK+r.OK, now.Failed+r.Failed, now.Skipped+r.Skipped
			if now.LastErrorAt == 0 {
				now.LastErrorAt, now.LastStatus, now.LastError = r.LastErrorAt, r.LastStatus, r.LastError
			}
		}
	}
	return err
}

// Purge xoá số lượt của những ngày trước mốc; mốc 0 là giữ hết.
func (s *Store) Purge(cutoff int64) error {
	if s == nil || cutoff <= 0 {
		return nil
	}
	if _, err := s.db.SQL().Exec(`DELETE FROM combo_target_days WHERE day < ?`, dayOf(cutoff)); err != nil {
		return fmt.Errorf("dọn số lượt cũ của combo: %w", err)
	}
	return nil
}

// TargetView là một đích kèm tình trạng đang chạy của nó.
type TargetView struct {
	Target
	// CoolingSeconds là số giây cooldown còn lại, 0 khi đang chạy.
	CoolingSeconds int64 `json:"cooling_seconds"`
	tally
}

// View là một combo kèm tình trạng từng đích, cho trang quản trị.
type View struct {
	Combo
	Targets []TargetView `json:"targets"`
	// Models là các model combo chạy tới được, combo con đã trải ra.
	Models  []string `json:"models"`
	Parents []string `json:"parents"`
}

// Views trả mọi combo kèm số lượt từ mốc since.
func (s *Store) Views(since int64) ([]View, error) {
	if err := s.Flush(); err != nil {
		return nil, err
	}
	rows, err := s.db.SQL().Query(`
		SELECT combo_id, model, ok, failed, skipped, last_error_at, last_status, last_error
		  FROM combo_target_days WHERE day >= ? ORDER BY day`, dayOf(since))
	if err != nil {
		return nil, fmt.Errorf("đọc số lượt của combo: %w", err)
	}
	defer rows.Close()
	sum := map[[2]string]tally{}
	for rows.Next() {
		var (
			k [2]string
			r tally
		)
		if err := rows.Scan(&k[0], &k[1], &r.OK, &r.Failed, &r.Skipped, &r.LastErrorAt, &r.LastStatus, &r.LastError); err != nil {
			return nil, fmt.Errorf("đọc hàng số lượt của combo: %w", err)
		}
		old := sum[k]
		r.OK, r.Failed, r.Skipped = r.OK+old.OK, r.Failed+old.Failed, r.Skipped+old.Skipped
		if r.LastErrorAt == 0 {
			r.LastErrorAt, r.LastStatus, r.LastError = old.LastErrorAt, old.LastStatus, old.LastError
		}
		sum[k] = r
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("duyệt số lượt của combo: %w", err)
	}
	b := s.Book()
	out := make([]View, 0, len(b.list))
	for _, c := range b.list {
		v := View{Combo: *c, Targets: make([]TargetView, 0, len(c.Targets)), Models: b.Leaves(c), Parents: b.Parents(c.ID)}
		for _, t := range c.Targets {
			row := TargetView{Target: t}
			if t.Kind == KindModel {
				row.tally = sum[[2]string{c.ID, nameKey(t.Model)}]
				row.CoolingSeconds = int64((s.state.wait(c, t) + time.Second - 1) / time.Second)
			}
			v.Targets = append(v.Targets, row)
		}
		out = append(out, v)
	}
	return out, nil
}
