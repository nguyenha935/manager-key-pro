package request

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Lượt đếm token (count_tokens, countTokens) không gọi model và không bao giờ
// tính tiền, nhưng nó có kết quả: một con số, hoặc một mã lỗi. Kết quả ấy tới
// SAU cửa vào, nên lượt đếm được giữ trong bộ nhớ như lượt chat cho tới khi máy
// chủ trả lời.
//
// Bản trước chốt lượt đếm ngay ở cửa vào, trước khi có câu trả lời, nên mọi
// lượt đếm hiện "ok" và không có số. Đo ngày 2026-10-09: request e540088e là một
// lượt đếm trả 200 kèm 8.538 token, và màn hình chỉ nói "Đếm token".
//
// Máy chủ v8.0.2 (handlers_execution.go, executeCountWithAuthManager) gọi hook
// response.intercept_after với thân của lượt đếm khi thành công, rồi gọi
// request.complete ở MỌI nhánh sau cửa vào, kể cả khi lỗi hay khách huỷ. Vì
// vậy lượt đếm không treo trong bộ nhớ, và hai hook ấy là hai đường duy nhất
// đóng nó.

// countTokensOf đọc số token trong thân câu trả lời của lượt đếm.
//
// Hai hình dạng, đúng hai hàm dựng của máy chủ: định dạng Claude
// `{"input_tokens":N}` và định dạng Gemini `{"totalTokens":N,...}`. Không đọc
// được thì không có số; lượt đếm vẫn thành công.
func countTokensOf(body []byte) (int64, bool) {
	var v struct {
		InputTokens *int64 `json:"input_tokens"`
		TotalTokens *int64 `json:"totalTokens"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return 0, false
	}
	n := v.InputTokens
	if n == nil {
		n = v.TotalTokens
	}
	if n == nil || *n < 0 {
		return 0, false
	}
	return *n, true
}

// countAnswered đóng lượt đếm bằng thân câu trả lời của nó.
func (e *Engine) countAnswered(f *flow, status int, body []byte) {
	if status >= 400 {
		v := outcome.Decide(outcome.Input{Host: outcome.HostFailed, HTTPStatus: status})
		e.closeCount(f, countResult{stamp: stampInput{Outcome: v.Outcome, Code: v.Code, HTTPStatus: status,
			By: ByBody, At: store.Now()}})
		return
	}
	r := countResult{stamp: stampInput{Outcome: outcome.OK, HTTPStatus: status, By: ByBody, At: store.Now()}}
	if n, ok := countTokensOf(body); ok {
		r.tokens = &n
	}
	e.closeCount(f, r)
}

// countCompleted đóng lượt đếm mà câu trả lời không về: lỗi, khách huỷ, hoặc
// cổng chọn credential của chính plugin đã từ chối.
//
// Máy chủ báo thành công mà thân chưa về thì vẫn là thành công, chỉ không có
// số. Không dùng outcome.Decide cho nhánh đó: với lượt chat, "xong mà không có
// chữ nào" là lỗi no_output, còn lượt đếm vốn không có chữ.
func (e *Engine) countCompleted(f *flow, in CompletionPayload) {
	host := hostOutcomeOf(in.Outcome)
	if host == outcome.HostSucceeded {
		e.closeCount(f, countResult{stamp: stampInput{Outcome: outcome.OK, HTTPStatus: in.StatusCode,
			By: ByComplete, At: store.Now()}})
		return
	}
	f.mu.Lock()
	refusal := f.SchedulerRefusal
	f.mu.Unlock()
	v := outcome.Decide(outcome.Input{Host: host, HTTPStatus: in.StatusCode,
		HostError: in.Error, PluginRefusal: refusal})
	e.closeCount(f, countResult{stamp: stampInput{Outcome: v.Outcome, Code: v.Code, Detail: v.Detail,
		HTTPStatus: in.StatusCode, By: ByComplete, At: store.Now()}})
}

// countResult là kết quả của một lượt đếm: dấu kết thúc, và số token khi có.
type countResult struct {
	stamp  stampInput
	tokens *int64
}

// closeCount ghi kết quả của lượt đếm và bỏ nó khỏi bộ nhớ. Đường nào tới
// trước thì đóng; đường tới sau thấy cờ và lui.
//
// Ghi hỏng thì kết quả ở lại trong countRetry cho lần ghi sau, và lần sau ghi đúng
// kết quả ấy dù đường tới sau mang tin khác: chỉ thân câu trả lời có số token.
//
// Số token ghi trong CÙNG giao dịch với dấu kết thúc, vào bảng riêng: thêm bảng
// không phải nâng bậc lược đồ, nên lùi bản vẫn chỉ cần rollback-plugin --prev.
func (e *Engine) closeCount(f *flow, r countResult) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Finalized {
		return
	}
	if first := f.countRetry.Load(); first != nil {
		r = *first
	}
	err := e.DB.Tx(func(tx *sql.Tx) error {
		if err := stampTx(tx, f.RequestID, r.stamp); err != nil {
			return err
		}
		if r.tokens == nil {
			return nil
		}
		if _, err := tx.Exec(`
			INSERT INTO request_count_results (request_id, input_tokens) VALUES (?, ?)`,
			f.RequestID, *r.tokens); err != nil {
			return fmt.Errorf("ghi kết quả lượt đếm %s: %w", f.RequestID, err)
		}
		return nil
	})
	if err != nil {
		f.countRetry.Store(&r)
		logf("đóng lượt đếm %s: %v", f.RequestID, err)
		return
	}
	f.Finalized = true
	e.forget(f.RequestID)
}
