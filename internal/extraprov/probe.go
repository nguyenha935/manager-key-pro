package extraprov

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ProbeKeys gọi thử lần lượt các khoá của một đơn vị tới khi biết model chạy hay không.
// Trả kết quả của khoá quyết định và kết luận cho cả đơn vị.
//
// Khoá chết và khoá không gọi được model này không tính vào trần: ba khoá hỏng đứng đầu
// không được tắt model mà các khoá sau vẫn chạy. Trần chỉ áp cho khoá đang bận, vì hỏi
// tiếp một nhà đang quá tải là làm nó tải thêm. Còn khoá chưa hỏi được thì kết luận là
// chưa biết, không phải hỏng.
func ProbeKeys[K, R any](ctx context.Context, keys []K, try func(K) (R, Verdict)) (R, Verdict) {
	last := map[Verdict]R{}
	busy := 0
	for i, k := range keys {
		r, v := try(k)
		if v == VerdictOK || v == VerdictClient {
			return r, v
		}
		if ctx.Err() != nil && i < len(keys)-1 {
			// Chưa kết luận, nhưng nói lại điều đã biết: "hết giờ" giấu mất chuyện các khoá
			// đã hỏi đều bị từ chối.
			if dead, ok := last[VerdictCredential]; ok {
				r = dead
			}
			return r, VerdictTransient
		}
		last[v] = r
		if v == VerdictTransient || v == VerdictUnclear {
			if busy++; busy == MaxProbeMembers {
				break
			}
		}
	}
	for _, v := range []Verdict{VerdictTransient, VerdictUnclear} {
		if r, ok := last[v]; ok {
			return r, v
		}
	}
	// Khoá sống đều nói "không có model" thì model không chạy, nhưng khoá chết có khi là
	// khoá duy nhất mở được nó. Kết quả mang mã lỗi của khoá chết, để model được thử lại
	// theo nhịp của khoá chứ không phải mỗi ngày một lần, xem DueProbes.
	dead, anyDead := last[VerdictCredential]
	if r, ok := last[VerdictModel]; ok {
		if anyDead {
			r = dead
		}
		return r, VerdictModel
	}
	return dead, VerdictCredential
}

// ProbeResult là kết luận một lần gọi thử, để ghi xuống extra_targets.
type ProbeResult struct {
	Verdict       Verdict
	HTTPStatus    int
	Detail        string
	Dims          int
	UsageReported bool
	Protocols     []ProtocolRow
}

// RecordProbe ghi kết luận một lần gọi thử.
//
// Lần thử không kết luận được thì model đang hỏng vẫn hỏng, giữ nguyên mã lỗi cũ (nó
// quyết định bao lâu thì thử lại, xem DueProbes) và chỉ hẹn lại; mọi trạng thái khác về
// "đang chờ", thứ vẫn phục vụ khách.
func RecordProbe(db *store.DB, kind, unitID, model string, r ProbeResult, at int64) error {
	state := StateFailed
	switch r.Verdict {
	case VerdictOK:
		state = StateOK
	case VerdictTransient, VerdictUnclear:
		res, err := db.SQL().Exec(`
			UPDATE extra_targets SET state_at = ?, detail = ?
			 WHERE kind = ? AND unit_id = ? AND model = ? AND state = ?`,
			at, r.Detail, kind, unitID, model, StateFailed)
		if err != nil {
			return fmt.Errorf("hẹn lại lần gọi thử %s: %w", model, err)
		}
		if n, _ := res.RowsAffected(); n > 0 {
			return nil
		}
		state = StatePending
	}
	return UpdateTargetOutcome(db, kind, unitID, model, state, r.HTTPStatus, r.Detail, r.Dims, r.UsageReported, at, r.Protocols)
}

// modelRetry là nhịp thử lại một model mà nhà cung cấp nói là không có. Mỗi ngày một
// lần: nhà cung cấp có mở model hay đổi quyền của khoá thì model tự chạy lại, còn tên gõ
// sai thì chỉ tốn vài lượt gọi hỏng một ngày.
const modelRetry = 24 * time.Hour

// DueProbes là các cặp (đơn vị, model) tới lượt gọi thử, nhiều nhất limit cặp.
//
// Nhịp retry dành cho model đang chờ và model hỏng vì KHOÁ (hết tiền, bị thu hồi): khoá
// sống lại ở phía nhà cung cấp mà không ai báo cho plugin. Model hỏng vì lý do khác theo
// modelRetry. Hàng đang vắng mặt (seen_at = 0) không có đơn vị nào để gọi thử.
func DueProbes(db *store.DB, kind string, now int64, retry time.Duration, limit int) ([][2]string, error) {
	rows, err := db.SQL().Query(`
		SELECT unit_id, model FROM extra_targets t
		 WHERE kind = ? AND dialect <> '' AND enabled = 1 AND seen_at > 0
		   AND ((state_at <= ? AND (state = ? OR (state = ? AND (http_status IN (401, 402, 403) OR NOT EXISTS (
		           SELECT 1 FROM extra_protocols p
		            WHERE p.kind = t.kind AND p.unit_id = t.unit_id AND p.model = t.model)))))
		     OR (state_at <= ? AND state = ?))
		 ORDER BY state_at, unit_id, model LIMIT ?`,
		kind, now-retry.Milliseconds(), StatePending, StateFailed, now-modelRetry.Milliseconds(), StateFailed, limit)
	if err != nil {
		return nil, fmt.Errorf("tìm model cần gọi thử: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out [][2]string
	for rows.Next() {
		var p [2]string
		if err := rows.Scan(&p[0], &p[1]); err != nil {
			return nil, fmt.Errorf("đọc model cần gọi thử: %w", err)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// missFor là thời gian một khoá bị xếp sau vì vừa trả "không có model này".
const missFor = time.Hour

// Misses nhớ khoá nào vừa trả "không có model này" lúc phục vụ khách. Giá trị rỗng dùng
// được ngay.
//
// Một nguồn nhiều khoá có khi mang khoá của tài khoản chưa được mở model. Câu 404 của
// khoá ấy là chuyện của riêng nó: khoá bị xếp sau, còn model chỉ bị ghi là hỏng khi MỌI
// khoá đang bật cùng trả như vậy.
type Misses struct {
	mu    sync.Mutex
	marks map[missKey]missMark
}

// missMark có hạn; status là mã lỗi của khoá chết, 0 với dấu "không có model này".
type missMark struct {
	until  int64
	status int
}

// missKey có model rỗng là dấu của khoá chết, xem Dead.
type missKey struct{ unit, model, key string }

// Note ghi một khoá vừa trả "không có model này", và trả true khi mọi khoá còn sống trong
// active cùng đang như vậy. deadStatus khác 0 là kết luận ấy có dựa vào một khoá chết, và
// là mã lỗi của khoá đó: model phải được thử lại theo nhịp của khoá, xem DueProbes.
func (m *Misses) Note(unit, model, key string, active []string) (all bool, deadStatus int) {
	now := store.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.set(missKey{unit, model, key}, missMark{until: now + missFor.Milliseconds()})
	for _, k := range active {
		if m.marks[missKey{unit, model, k}].until > now {
			continue
		}
		dead := m.marks[missKey{unit, "", k}]
		if dead.until <= now {
			return false, 0
		}
		deadStatus = dead.status
	}
	return true, deadStatus
}

// Dead ghi một khoá đang nghỉ vì chính nó hỏng (401, 402). Khoá ấy không bao giờ trả
// được 404, nên chờ nó thì model đã bị nhà cung cấp gỡ không bao giờ bị ghi là hỏng. 403
// không vào đây: có nhà trả nó cho nội dung của khách.
func (m *Misses) Dead(unit, key string, status int, rest time.Duration) {
	if status != http.StatusUnauthorized && status != http.StatusPaymentRequired {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.set(missKey{unit, "", key}, missMark{until: store.Now() + rest.Milliseconds(), status: status})
}

func (m *Misses) set(k missKey, v missMark) {
	if m.marks == nil {
		m.marks = map[missKey]missMark{}
	}
	m.marks[k] = v
}

// Has báo khoá đang bị xếp sau cho model ấy.
func (m *Misses) Has(unit, model, key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.marks[missKey{unit, model, key}].until > store.Now()
}

// Drop bỏ dấu của một khoá vừa gọi được model.
func (m *Misses) Drop(unit, model, key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.marks, missKey{unit, model, key})
}

// Forget bỏ mọi dấu của một đơn vị, khi người vận hành sửa nguồn hay bấm gọi thử lại.
func (m *Misses) Forget(unit string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k := range m.marks {
		if k.unit == unit {
			delete(m.marks, k)
		}
	}
}
