package billing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// MỘT BỘ TOKEN, MỘT QUY ƯỚC, MỘT SỐ TIỀN — trên cả hai cửa.
//
// Charge (trừ tiền) và Settle (chốt sổ) cùng nhận một usage record của host. Bản
// 18afaa0 ghi đè rec.Semantics theo request_logs.source_format SAU Charge, nên
// Charge tính theo quy ước của executor còn Settle tính theo quy ước của định dạng
// client: cùng bộ token, hai số tiền, và hàng settlement lệch với tiền đã trừ.
//
// Số host đọc từ khung THÔ của upstream (claude_executor_stream.go:428 parse trước
// khi dịch ở :486), nên quy ước của nó là ConventionFor(Provider, ExecutorType) —
// source_format là định dạng CLIENT và chỉ đúng cho đường tự đọc thân. Test này
// gài source_format NGƯỢC với executor để bắt bất kỳ vế nào lén tra lại nó.
func TestChargeAndSettleAgreeOnHostConvention(t *testing.T) {
	cases := []struct {
		name, provider, executor, sourceFormat string
		want                                    Convention
	}{
		{"indep", "claude", "ClaudeExecutor", "openai", ConventionIndependent},
		{"subset", "openai", "OpenAIExecutor", "claude", ConventionSubset},
		{"sep_reason", "gemini", "GeminiExecutor", "openai", ConventionSeparateReasoning},
		{"gateway", "openai-compatible-vsllm", "OpenAICompatExecutor", "claude", ConventionSubset},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			db := newTestDB(t)
			key := seedKeyOnly(t, db)
			total := int64(1_000_000_000)
			if _, errPkg := db.KeyPackages().Create(store.CreateKeyPackageInput{
				KeyID: key.ID, UserID: key.UserID, QuotaMode: store.QuotaModeLifetime,
				Dimension: store.DimensionCredit, TotalAmount: &total,
			}); errPkg != nil {
				t.Fatalf("seed gói: %v", errPkg)
			}
			if errPrice := UpdatePrice(db, Price{Model: "m", InputPerMtok: 3_000_000,
				OutputPerMtok: 15_000_000, ReasoningPerMtok: 15_000_000,
				CacheReadPerMtok: 300_000, CacheWritePerMtok: 3_750_000, HoldMultiplier: 1.5}); errPrice != nil {
				t.Fatalf("seed giá: %v", errPrice)
			}
			const reqID = "req-conv"
			if _, errLog := db.SQL().Exec(`
				INSERT INTO request_logs (request_id, key_id, mode, source_format, created_at)
				VALUES (?, ?, 'standard', ?, ?)`, reqID, key.ID, tc.sourceFormat, store.Now()); errLog != nil {
				t.Fatalf("seed log: %v", errLog)
			}
			if _, errReg := db.RequestAttempts().Register(store.RegisterAttemptInput{
				RequestID: reqID, KeyID: key.ID, UpstreamAccount: "a1",
				Provider: tc.provider, Model: "m",
			}); errReg != nil {
				t.Fatalf("register attempt: %v", errReg)
			}
			if _, errHold := PlaceHold(db, reqID, key.ID, "m"); errHold != nil {
				t.Fatalf("hold: %v", errHold)
			}

			rec := UsageRecord{Provider: tc.provider, Model: "m", Alias: "m",
				APIKey: key.ID, AuthID: "a1", ExecutorType: tc.executor}
			rec.Detail.InputTokens = 1000
			rec.Detail.OutputTokens = 200
			rec.Detail.ReasoningTokens = 50
			rec.Detail.CacheReadTokens = 400
			rec.Detail.CacheCreationTokens = 100
			// Tổng khai đúng theo quy ước của executor: bộ số phải phân loại trọn.
			switch tc.want {
			case ConventionIndependent:
				rec.Detail.TotalTokens = 1000 + 500 + 200
			case ConventionSeparateReasoning:
				rec.Detail.TotalTokens = 1000 + 200 + 50
			default:
				rec.Detail.TotalTokens = 1000 + 200
			}

			shape := rec.Shape()
			if shape.Convention != tc.want || shape.Quality != ShapeComplete {
				t.Fatalf("Shape = %s/%s, muốn %s/complete — quy ước phải theo executor,"+
					" không theo source_format=%q", shape.Convention, shape.Quality, tc.want, tc.sourceFormat)
			}

			charged, errCharge := Charge(db, rec)
			if errCharge != nil {
				t.Fatalf("charge: %v", errCharge)
			}
			if charged.RequestID != reqID || charged.CostMicro <= 0 {
				t.Fatalf("charge: request=%q cost=%d, muốn %q và > 0", charged.RequestID, charged.CostMicro, reqID)
			}
			settled, errSettle := Settle(db, SettleRequest{
				RequestID: reqID, Source: SourceHost, Shape: rec.Shape(), Record: rec,
				AttemptNo: charged.AttemptNo, MoneyMoved: true, MoneyMovedMicro: charged.WalletMicro,
			})
			if errSettle != nil {
				t.Fatalf("settle: %v", errSettle)
			}
			if settled.CostMicro != charged.CostMicro {
				t.Errorf("Settle chốt %d, Charge đã trừ %d — hai cửa tính cùng bộ token"+
					" theo hai quy ước", settled.CostMicro, charged.CostMicro)
			}
			var stored int64
			var convention string
			if errRow := db.SQL().QueryRow(`SELECT cost_micro, convention FROM request_settlements
				WHERE request_id = ?`, reqID).Scan(&stored, &convention); errRow != nil {
				t.Fatalf("đọc settlement: %v", errRow)
			}
			if stored != charged.CostMicro || convention != string(tc.want) {
				t.Errorf("settlement ghi cost=%d convention=%q, muốn %d/%q",
					stored, convention, charged.CostMicro, tc.want)
			}
		})
	}
}
