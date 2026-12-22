package request

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// CÔNG CỤ CỦA NHÀ CUNG CẤP CHẠY TRONG MỘT LƯỢT GỌI.
//
// Codex có công cụ tạo ảnh dựng sẵn: model chữ gọi nó ngay trong lượt trả lời,
// và máy chủ gửi HAI bản ghi cho lượt ấy, một của model chữ, một của model ảnh
// (PublishAdditionalModel trong mã nguồn máy chủ). Hai bản ghi trùng key,
// credential và mốc gọi, chỉ khác tên model, nên khoá chống phát lại của attempts
// từng vứt bản ghi thứ hai và ảnh không ai trả tiền.
//
// Nó KHÔNG phải một lượt gọi thứ hai: request vẫn có một lượt thành công, một
// model đã phục vụ. Vì vậy nó nằm ở bảng riêng attempt_tools, gắn vào lượt gọi
// đã chạy nó, và có dòng chốt riêng theo giá của model ảnh.

// formatẢnh là định dạng máy chủ đặt cho các đường /v1/images. Thân trả lời của
// chúng khai đúng mức dùng của công cụ ảnh, nên dòng chính đã thu khoản ấy.
const formatẢnh = "openai-image"

// noteTool là ghi chú hằng của dòng chốt công cụ, để đếm được.
const noteTool = "công cụ của nhà cung cấp chạy trong lượt gọi, tính riêng theo giá model "

// saveTool nhận bản ghi có cùng khoá với một lượt gọi đã lưu. Trả thêm=true khi
// nó là bản ghi KHÁC của cùng lượt chứ không phải bản phát lại; khi ấy nó đã
// được lo xong. đổiVai nói bản ghi vừa tới mới là lượt gọi chính.
func (e *Engine) saveTool(attemptID int64, in UsagePayload, kq matchResult) (thêm, đổiVai bool, err error) {
	cũ, _, err := e.loadAttempt(attemptID)
	if err != nil {
		return false, false, fmt.Errorf("đọc lượt gọi %d: %w", attemptID, err)
	}
	if strings.TrimSpace(cũ.Model) == strings.TrimSpace(in.Model) {
		return false, false, nil
	}
	// Mốc gọi chỉ lưu tới mili giây, nên hai request song song của một key cũng có
	// thể trùng khoá. Chỉ mã request gốc nói chắc hai bản ghi là của một lượt.
	var (
		requestID, format string
		đãLưu             bool
	)
	if err := e.DB.SQL().QueryRow(`
		SELECT COALESCE(a.request_id, ''), COALESCE(r.source_format, ''),
		       EXISTS(SELECT 1 FROM attempt_tools t WHERE t.attempt_id = a.id AND t.model = ?)
		  FROM attempts a LEFT JOIN requests r ON r.request_id = a.request_id
		 WHERE a.id = ?`, in.Model, attemptID).Scan(&requestID, &format, &đãLưu); err != nil {
		return true, false, fmt.Errorf("đọc request của lượt gọi %d: %w", attemptID, err)
	}
	if đãLưu || in.Failed || cũ.Failed || kq.Method != matchTraceID || kq.RequestID != requestID ||
		format == formatẢnh {
		return true, false, nil
	}

	// Máy chủ gửi bản ghi của model chữ trước. Tới ngược thì nhận ra bằng tên: bản
	// ghi chính mang chính model khách gọi, bản ghi công cụ mang model của công cụ.
	đổiVai = !tokens.SameModel(cũ.Model, cũ.Alias) && tokens.SameModel(in.Model, in.Alias)
	công := in
	if đổiVai {
		công = cũ
	}
	err = e.DB.Tx(func(tx *sql.Tx) error {
		d := công.Detail
		if _, errIns := tx.Exec(`
			INSERT INTO attempt_tools (attempt_id, model, input, output, reasoning,
				cached, cache_read, cache_creation, total, received_at)
			VALUES (?,?,?,?,?,?,?,?,?,?) ON CONFLICT (attempt_id, model) DO NOTHING`,
			attemptID, công.Model, d.InputTokens, d.OutputTokens, d.ReasoningTokens,
			d.CachedTokens, d.CacheReadTokens, d.CacheCreationTokens, d.TotalTokens,
			store.Now()); errIns != nil {
			return fmt.Errorf("ghi mức dùng của công cụ: %w", errIns)
		}
		if !đổiVai {
			return nil
		}
		d = in.Detail
		if _, errUp := tx.Exec(`
			UPDATE attempts SET model = ?, input = ?, output = ?, reasoning = ?, cached = ?,
				cache_read = ?, cache_creation = ?, total = ?, latency_ms = ?, divergence_micro = NULL
			 WHERE id = ?`,
			in.Model, d.InputTokens, d.OutputTokens, d.ReasoningTokens, d.CachedTokens,
			d.CacheReadTokens, d.CacheCreationTokens, d.TotalTokens, in.Latency/1_000_000,
			attemptID); errUp != nil {
			return fmt.Errorf("trả hàng lượt gọi về bản ghi chính: %w", errUp)
		}
		return nil
	})
	return true, đổiVai && err == nil, err
}

// settleTools chốt mức dùng của công cụ chưa có dòng chốt, cho một request, hoặc
// cho mọi request khi requestID rỗng.
//
// CHỈ SAU KHI REQUEST ĐÃ CHỐT, vì dòng chính quyết hai điều: request bị cắt vì
// tiến trình tắt thì không thu gì, và request không chữ nào tới người dùng thì
// chỉ thu chiều vào, cùng luật với settleConsumed. Lúc chốt gọi hàm này sau giao
// dịch, bản ghi tới muộn gọi nó sau khi đã ghi, nên bên nào tới sau cũng thấy bên
// kia. Lần chốt hỏng, hay tiến trình dừng đúng giữa hai bước, thì vòng SettleStale
// chốt nốt.
func (e *Engine) settleTools(requestID, by string) {
	type việc struct {
		in                          UsagePayload
		requestID, attemptKey, kind string
	}
	args := []any{string(outcome.CodePluginRestarted), money.AttemptKeyServed, money.ToolKeySep}
	// Lọc theo request phải là một vế trần để SQLite đi từ chỉ mục của attempts:
	// câu này chạy ở mỗi lần chốt.
	riêng := ""
	if requestID != "" {
		riêng = ` AND a.request_id = ?`
		args = append(args, requestID)
	}
	rows, err := e.DB.SQL().Query(`
		SELECT a.request_id, a.attempt_key, a.key_id, a.auth_id, a.provider, t.model,
		       t.input, t.output, t.reasoning, t.cached, t.cache_read, t.cache_creation, t.total,
		       v.kind
		  FROM attempt_tools t
		  JOIN attempts a ON a.id = t.attempt_id
		  JOIN requests r ON r.request_id = a.request_id AND r.error_code <> ?
		  JOIN settlements v ON v.request_id = a.request_id AND v.attempt_key = ?
		 WHERE NOT EXISTS (SELECT 1 FROM settlements s
		                    WHERE s.request_id = a.request_id
		                      AND s.attempt_key = a.attempt_key || ? || t.model)`+riêng,
		args...)
	if err != nil {
		logf("tìm mức dùng công cụ chưa chốt: %v", err)
		return
	}
	var ds []việc
	for rows.Next() {
		var v việc
		d := &v.in.Detail
		if errScan := rows.Scan(&v.requestID, &v.attemptKey, &v.in.APIKey, &v.in.AuthID,
			&v.in.Provider, &v.in.Model, &d.InputTokens, &d.OutputTokens, &d.ReasoningTokens,
			&d.CachedTokens, &d.CacheReadTokens, &d.CacheCreationTokens, &d.TotalTokens,
			&v.kind); errScan != nil {
			logf("đọc mức dùng công cụ: %v", errScan)
			continue
		}
		ds = append(ds, v)
	}
	if errRows := rows.Err(); errRows != nil {
		logf("duyệt mức dùng công cụ: %v", errRows)
	}
	_ = rows.Close()
	for _, v := range ds {
		if errSettle := e.settleTool(v.in, v.requestID, v.attemptKey, v.kind, by); errSettle != nil {
			logf("chốt công cụ %s của %s: %v", v.in.Model, v.requestID, errSettle)
		}
	}
}

// settleTool ghi một dòng chốt cho công cụ, theo giá của chính model công cụ.
func (e *Engine) settleTool(in UsagePayload, requestID, attemptKey, servedKind, by string) error {
	key, user, overflow, err := e.ownerOf(requestID)
	if err != nil {
		return err
	}
	resolved, provider, multiplier, err := e.attemptPrice(in, in.Model, key)
	if err != nil {
		return err
	}
	if resolved.Origin == pricing.OriginUnpricedFree {
		// Cùng luật với mọi model chưa có giá: phục vụ miễn phí, và hiện ra ở danh
		// sách chưa có giá để người vận hành đặt giá.
		if errNote := pricing.NoteUnpriced(e.DB, in.Model); errNote != nil {
			logf("ghi model chưa có giá: %v", errNote)
		}
		pricing.RequestSync(e.DB, "model "+in.Model+" chưa có giá")
	}
	// Không đưa số đo thân request vào phép kiểm chéo: công cụ chỉ nhận câu mô tả
	// ảnh, nên chiều vào của nó nhỏ hơn thân request rất xa mà vẫn đúng.
	result, ratio := e.reconcileUpstream(in, "")
	shape, note := result.Shape, noteTool+in.Model
	if servedKind == money.KindReleased {
		shape = inputOnly(shape)
		note += "; " + noteConsumed
	}
	if shape.Total <= 0 {
		return nil
	}
	return e.DB.Tx(func(tx *sql.Tx) error {
		_, errSettle := money.Settle(tx, e.Ledger, money.SettleInput{
			RequestID:  requestID,
			AttemptKey: attemptKey + money.ToolKeySep + in.Model,
			Kind:       money.KindTool,
			KeyID:      key, UserID: user,
			Model: in.Model, AuthID: in.AuthID, Provider: provider,
			Shape: shape, TokenSource: string(result.Source), TokenNote: tokens.JoinNote(note, result.Note),
			Price: resolved, Multiplier: multiplier,
			TokenRatio: pricing.TokenRatio{
				Input: ratio.Input, Output: ratio.Output, Source: ratio.Source,
			},
			OverflowToWallet: overflow,
			SettledBy:        by,
		})
		return errSettle
	})
}
