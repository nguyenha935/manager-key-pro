package request

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// selfProvider là tên CPA ghi cho một "lượt gọi" do chính plugin này đứng ra chạy.
const selfProvider = "manager-key-pro"

// ComboRun nối một lượt combo do chính plugin chạy về request gốc của khách. Request gốc vẫn
// nhận, giữ chỗ và chốt đúng một lần như mọi request; các đích chỉ để lại dấu ở đây.
type ComboRun struct {
	engine    *Engine
	requestID string
	// refusal là mã của lần từ chối gần nhất, để trả lại khi mọi đích đều bị từ chối.
	refusal outcome.Code
}

// ComboRun trả sợi dây về request mang mã ấy. Request không phải của plugin thì mọi hàm của nó
// không làm gì.
func (e *Engine) ComboRun(requestID string) *ComboRun {
	return &ComboRun{engine: e, requestID: requestID}
}

func (r *ComboRun) with(fn func(*flow)) {
	if f, ok := r.engine.lookup(r.requestID); ok {
		f.mu.Lock()
		defer f.mu.Unlock()
		fn(f)
	}
}

// Trying chạy ngay trước khi gọi một đích. Credential của đích trước không được dính sang.
func (r *ComboRun) Trying(model string) {
	r.with(func(f *flow) {
		f.ComboTry, f.ComboPicked, f.SchedulerRefusal = model, false, ""
		f.comboServed.CompareAndSwap(nil, new(string))
		f.SelectedAuthID, f.Provider, f.AuthLabel, f.AuthBaseURL = "", "", "", ""
	})
}

// Refused nói đích vừa hỏng vì cổng chọn credential của chính plugin từ chối key.
//
// Đã có credential được chọn thì không phải: đích hỏng ở nhà cung cấp, CPA hỏi lại cổng chọn cho
// lần thử lại, và lời từ chối là của lần hỏi sau ấy.
func (r *ComboRun) Refused() (refused bool) {
	r.with(func(f *flow) {
		if refused = f.SchedulerRefusal != "" && !f.ComboPicked; refused {
			r.refusal = f.SchedulerRefusal
		}
		f.SchedulerRefusal = ""
	})
	return refused
}

// Served ghi đích đang trả lời khách: tên và giá của dòng chốt lấy theo nó.
func (r *ComboRun) Served(model string) {
	r.with(func(f *flow) {
		f.ComboTry, f.SchedulerRefusal = "", ""
		f.comboServed.Store(&model)
	})
}

// Left chạy khi khách bỏ lúc một đích còn đang chạy: request đứng tên đích ấy, như khi gọi thẳng.
func (r *ComboRun) Left() {
	r.with(func(f *flow) {
		target := f.ComboTry
		f.comboServed.Store(&target)
	})
}

// Failed chạy khi không đích nào phục vụ được.
func (r *ComboRun) Failed(refused bool) {
	r.with(func(f *flow) {
		f.ComboTry = ""
		if refused {
			f.SchedulerRefusal = r.refusal
		}
	})
}

// ComboTrying nói request này đang được chính plugin chạy dưới dạng combo.
func (e *Engine) ComboTrying(requestID string) bool {
	f, ok := e.lookup(requestID)
	if !ok {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ComboTry != ""
}

// NotePicked ghi credential mà cổng chọn của plugin vừa chọn cho một đích combo: CPA không gọi
// hook "đã chọn credential" cho lượt do chính plugin này chạy. Mã rỗng là cổng để CPA tự chọn.
func (e *Engine) NotePicked(requestID, authID string) {
	f, ok := e.lookup(requestID)
	if !ok {
		return
	}
	f.mu.Lock()
	f.ComboPicked = true
	f.mu.Unlock()
	if authID != "" {
		e.noteCredential(f, authID)
	}
}

// sameModel so tên hai đích, bỏ qua hoa thường và hậu tố mức suy luận.
func sameModel(a, b string) bool {
	base := func(s string) string {
		s, _, _ = tokens.SplitLevel(strings.TrimSpace(s))
		return s
	}
	return strings.EqualFold(base(a), base(b))
}

// servedOf đọc lượt gọi đã phục vụ request. Combo của plugin thì chỉ xét lượt của ĐÚNG đích đang
// phục vụ: một đích CPA báo thành công mà không trả dữ liệu đã bị bỏ, và không được đứng tên dòng
// chốt.
func (e *Engine) servedOf(requestID, target string) (servedLink, bool) {
	if target == "" {
		return e.servedAttempt(requestID)
	}
	ids, err := e.attemptIDs(`SELECT id FROM attempts
		 WHERE request_id = ? AND failed = 0 AND match_method = '`+matchTraceID+`'
		 ORDER BY requested_at DESC, id DESC`, requestID)
	if err != nil {
		logf("tìm lượt gọi đã phục vụ %s: %v", requestID, err)
	}
	var (
		out   servedLink
		found int
	)
	for _, id := range ids {
		in, key, err := e.loadAttempt(id)
		if err != nil {
			logf("đọc lượt gọi đã phục vụ %d của %s: %v", id, requestID, err)
			continue
		}
		if !sameModel(attemptModel(in), target) {
			continue
		}
		if found++; found == 1 {
			out = servedLink{In: in, Key: key}
		}
	}
	out.Unique = found == 1
	return out, found > 0
}

// comboAuth đọc credential của lượt gọi mới nhất tới đích ấy, kể cả lượt hỏng: luồng đứt hay bị
// ngắt sau khi đã có chữ chỉ để lại một bản ghi hỏng.
func (e *Engine) comboAuth(requestID, target string) string {
	ids, err := e.attemptIDs(`SELECT id FROM attempts
		 WHERE request_id = ? AND match_method = '`+matchTraceID+`' AND auth_id <> ''
		 ORDER BY requested_at DESC, id DESC`, requestID)
	if err != nil {
		logf("tìm credential của combo %s: %v", requestID, err)
	}
	for _, id := range ids {
		if in, _, err := e.loadAttempt(id); err == nil && sameModel(attemptModel(in), target) {
			return in.AuthID
		}
	}
	return ""
}

// ownsCombo nói tên gọi có phải combo do chính plugin chạy không.
func (e *Engine) ownsCombo(model string) bool { return e.Combos != nil && e.Combos.Owns(model) }

// served trả đích đang trả lời khách, và request này có phải combo do chính plugin chạy không.
func (f *flow) served() (target string, own bool) {
	if p := f.comboServed.Load(); p != nil {
		return *p, true
	}
	return "", false
}

// servedCombo là flow.served cho cả request đã chốt. Nó không hỏi combo nào đang bật: combo có thể
// đã bị tắt hay xoá từ lúc request chạy.
func (e *Engine) servedCombo(requestID string) (target string, own bool) {
	if f, ok := e.lookup(requestID); ok {
		return f.served()
	}
	err := e.DB.SQL().QueryRow(`SELECT served FROM request_combos WHERE request_id = ?`, requestID).Scan(&target)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		logf("đọc đích combo của %s: %v", requestID, err)
	}
	return target, err == nil
}

// writeCombo ghi đích đã phục vụ của một request combo, cùng giao dịch với dòng chốt.
func writeCombo(tx *sql.Tx, requestID, target string) error {
	base, _, _ := tokens.SplitLevel(strings.TrimSpace(target))
	if _, err := tx.Exec(`INSERT INTO request_combos (request_id, served) VALUES (?, ?)
		ON CONFLICT(request_id) DO UPDATE SET served = excluded.served`, requestID, strings.ToLower(base)); err != nil {
		return fmt.Errorf("ghi đích combo: %w", err)
	}
	return nil
}

// notDiscarded bỏ những lượt gọi thành công của một đích combo mà khách không nhận gì từ nó.
const notDiscarded = `NOT EXISTS (SELECT 1 FROM request_combos c,
	(SELECT LOWER(COALESCE(NULLIF(TRIM(attempts.alias), ''), TRIM(attempts.model))) AS name) n
	WHERE c.request_id = attempts.request_id AND n.name <> c.served
	  AND substr(n.name, 1, length(c.served) + 1) <> c.served || '(')`

// discarded nói lượt gọi ấy là của một đích combo mà khách không nhận gì từ nó. Request không phải
// combo của plugin thì không bao giờ.
func (e *Engine) discarded(requestID string, in UsagePayload) bool {
	target, own := e.servedCombo(requestID)
	return own && (target == "" || !sameModel(attemptModel(in), target))
}

// admitPrice giải đơn giá lúc nhận. Combo không có giá của riêng nó: chỗ giữ lấy theo đích đắt
// nhất, tiền thật tính theo đích đã phục vụ lúc chốt.
//
// Combo của chính plugin hỏi TRƯỚC bảng giá, để một hàng giá tình cờ trùng tên không thay được
// giá của đích. Combo của model-router thì hỏi sau, như một tên chưa có giá.
func (e *Engine) admitPrice(f *flow) (pricing.Resolved, error) {
	own := e.ownsCombo(f.ModelResolved)
	names := []string{f.ModelResolved}
	if own {
		names = e.Combos.Targets(f.ModelResolved)
	} else {
		resolved, err := pricing.ResolveForBilling(e.DB, f.ModelResolved)
		if err != nil || resolved.Origin != pricing.OriginUnpricedFree {
			return resolved, err
		}
	}
	if combo, target, ok := e.comboPrice(f.ModelResolved); ok {
		f.ComboTarget = target
		return combo, nil
	}
	free := pricing.Resolved{}
	for _, name := range names {
		var err error
		if free, err = pricing.ResolveForBilling(e.DB, name); err != nil {
			return free, err
		}
		if err := pricing.NoteUnpriced(e.DB, name); err != nil {
			logf("ghi model chưa có giá: %v", err)
		}
		pricing.RequestSync(e.DB, "model "+name+" chưa có giá")
	}
	free.Model = f.ModelResolved
	return free, nil
}
