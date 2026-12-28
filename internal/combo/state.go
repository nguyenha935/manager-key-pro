// Chép có sửa từ cpa-plugin-model-router v0.8.3 (1517c7e), MIT © 2026 Mark.Huang; xem LICENSE-model-router.txt.

package combo

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// state giữ cooldown và con trỏ chia lượt của từng combo, chỉ trong bộ nhớ.
type state struct {
	mu     sync.Mutex
	now    func() time.Time
	routes map[string]*routeState
}

type routeState struct {
	// shape đổi thì con trỏ chia lượt đếm lại từ đầu; cooldown của từng đích thì ở lại.
	shape     string
	cursor    int64
	cooldowns map[string]time.Time
}

func newState(now func() time.Time) *state {
	return &state{now: now, routes: map[string]*routeState{}}
}

func shapeOf(c *Combo) string {
	var b strings.Builder
	b.WriteString(c.Strategy)
	for _, t := range c.Targets {
		fmt.Fprintf(&b, "\n%s\x00%d", t.key(), t.Weight)
	}
	return b.String()
}

// sync bỏ trạng thái của combo đã xoá và của đích đã gỡ.
func (s *state) sync(b *Book) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make(map[string]*routeState, len(b.list))
	for _, c := range b.list {
		old := s.routes[c.ID]
		if old == nil {
			continue
		}
		kept := map[string]time.Time{}
		for _, t := range c.Targets {
			if until, cooling := old.cooldowns[t.key()]; cooling {
				kept[t.key()] = until
			}
		}
		old.cooldowns = kept
		next[c.ID] = old
	}
	s.routes = next
}

func (s *state) reset(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.routes, id)
}

func (s *state) of(c *Combo) *routeState {
	r := s.routes[c.ID]
	if r == nil {
		r = &routeState{cooldowns: map[string]time.Time{}}
		s.routes[c.ID] = r
	}
	if shape := shapeOf(c); r.shape != shape {
		r.shape, r.cursor = shape, 0
	}
	return r
}

type cooling struct {
	target Target
	wait   time.Duration
}

// pick chọn đích kế tiếp chưa thử trong lượt này, và trả những đích bị bỏ qua vì cooldown.
func (s *state) pick(c *Combo, tried map[string]bool) (Target, bool, []cooling) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, now := s.of(c), s.now()
	var (
		skipped             []cooling
		start               int
		offset, slot, total int64
		weighted            = c.Strategy == RoundRobin
	)
	if weighted {
		for _, t := range c.Targets {
			total += t.Weight
		}
		slot = r.cursor % total
		start, offset = targetAt(c.Targets, slot)
	}
	for i := range c.Targets {
		t := c.Targets[(start+i)%len(c.Targets)]
		if k := t.key(); !tried[k] {
			until := r.cooldowns[k]
			if !now.Before(until) {
				delete(r.cooldowns, k)
				if weighted {
					r.cursor = (slot + 1) % total
				}
				return t, true, skipped
			}
			skipped = append(skipped, cooling{t, until.Sub(now)})
		}
		if weighted {
			weight := t.Weight
			if i == 0 {
				weight -= offset
			}
			slot = (slot + weight) % total
		}
	}
	return Target{}, false, skipped
}

func targetAt(targets []Target, slot int64) (int, int64) {
	var before int64
	for i, t := range targets {
		if slot < before+t.Weight {
			return i, slot - before
		}
		before += t.Weight
	}
	return 0, 0
}

// cool cho một đích nghỉ hết cooldown của combo.
func (s *state) cool(c *Combo, t Target) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.of(c).cooldowns[t.key()] = s.now().Add(time.Duration(c.CooldownSeconds) * time.Second)
}

// wait trả thời gian cooldown còn lại của một đích, 0 khi nó đang chạy.
func (s *state) wait(c *Combo, t Target) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.routes[c.ID]
	if r == nil {
		return 0
	}
	return max(r.cooldowns[t.key()].Sub(s.now()), 0)
}
