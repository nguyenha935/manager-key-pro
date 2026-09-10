package billing

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// settlementShape đọc hình dạng đã chốt từ request_settlements.
func settlementShape(t *testing.T, db *store.DB, requestID string) Shape {
	t.Helper()
	var s Shape
	var quality, convention string
	if errRow := db.SQL().QueryRow(`
		SELECT uncached_input, cache_read, cache_write, output_tokens, reasoning_tokens,
		       unclassified, total_tokens, quality, convention
		  FROM request_settlements WHERE request_id = ?`, requestID).
		Scan(&s.UncachedInput, &s.CacheRead, &s.CacheWrite, &s.Output, &s.Reasoning,
			&s.Unclassified, &s.Total, &quality, &convention); errRow != nil {
		t.Fatalf("đọc settlement %s: %v", requestID, errRow)
	}
	s.Quality = ShapeQuality(quality)
	s.Convention = Convention(convention)
	return s
}

// BẬC 5 (P1-7) — HOST CHỈ CÓ OUTPUT PHẢI GIỮ INPUT CỦA BODY.
//
// Cơ chế: writeSettlement thay TRỌN mọi cột shape bằng excluded.* khi hạng cao về,
// nên một khung host chỉ có output (input=0) đè lên body đầy đủ sẽ XOÁ luôn chiều
// input dù body đo chiều đó tốt hơn. Đúng P1-7: "output-only frame wipes input."
//
// Sửa: khi hạng cao THAY số, ghép-giữ-chiều — chiều nào nguồn mới báo 0 mà nguồn
// cũ đã đo >0 thì giữ số cũ, rồi tính lại cost từ shape đã ghép. Không migration.
func TestHostOutputOnlyPreservesBodyInput(t *testing.T) {
	db := newTestDB(t)
	key := seedKeyOnly(t, db)
	if err := UpdatePrice(db, Price{Model: "m", InputPerMtok: 3_000_000,
		OutputPerMtok: 15_000_000, HoldMultiplier: 1.5}); err != nil {
		t.Fatalf("giá: %v", err)
	}

	const reqID = "req-output-only-host"
	rec := UsageRecord{Provider: "claude", Model: "m", Alias: "m", APIKey: key.ID, AuthID: "a1"}

	// Body (rank 2) với input VÀ output đầy đủ.
	bodyShape := Classify(RawTokens{InputTokens: 1000, OutputTokens: 200, TotalTokens: 1200}, ConventionIndependent)
	if _, errBody := Settle(db, SettleRequest{
		RequestID: reqID, Source: SourceBody, Shape: bodyShape, Record: rec, AttemptNo: 0,
	}); errBody != nil {
		t.Fatalf("settle body: %v", errBody)
	}

	// Host (rank 3) CHỈ có output, input = 0.
	hostShape := Classify(RawTokens{InputTokens: 0, OutputTokens: 120, TotalTokens: 120}, ConventionIndependent)
	if _, errHost := Settle(db, SettleRequest{
		RequestID: reqID, Source: SourceHost, Shape: hostShape, Record: rec,
		AttemptNo: 0, MoneyMoved: true, MoneyMovedMicro: 0,
	}); errHost != nil {
		t.Fatalf("settle host: %v", errHost)
	}

	settled := settlementShape(t, db, reqID)
	// HÌNH DẠNG SAU MERGE: input của body (1000) + output của host (120).
	if settled.UncachedInput != bodyShape.UncachedInput {
		t.Errorf("uncached_input = %d, muốn %d (giữ input body) — host output-only xoá mất input",
			settled.UncachedInput, bodyShape.UncachedInput)
	}
	if settled.Output != hostShape.Output {
		t.Errorf("output = %d, muốn %d (output host)", settled.Output, hostShape.Output)
	}
	// COST tái tính từ shape ghép: 1000×3M + 120×15M = 3.000 + 1.800 = 4.800 micro.
	expectedCost := int64(4800)
	var cost int64
	if errCost := db.SQL().QueryRow(
		`SELECT cost_micro FROM request_settlements WHERE request_id = ?`, reqID).Scan(&cost); errCost != nil {
		t.Fatalf("đọc cost: %v", errCost)
	}
	if cost != expectedCost {
		t.Errorf("cost_micro = %d, muốn %d — cost không tái tính từ shape ghép", cost, expectedCost)
	}
}

// BẬC 5 — HOST CÓ INPUT ĐẦY ĐỦ VẪN THAY TRỌN (không cộng dồn).
//
// Chỉ khi host BÁO 0 mà body đã đo >0 thì mới giữ. Host báo số khác 0 thì THAY,
// không cộng. Rank vẫn là thứ tự ĐỘC QUYỀN, không phải phép cộng.
func TestHostWithInputReplacesBodyInput(t *testing.T) {
	db := newTestDB(t)
	key := seedKeyOnly(t, db)
	if err := UpdatePrice(db, Price{Model: "m", InputPerMtok: 3_000_000,
		OutputPerMtok: 15_000_000, HoldMultiplier: 1.5}); err != nil {
		t.Fatalf("giá: %v", err)
	}

	const reqID = "req-host-replaces"
	rec := UsageRecord{Provider: "claude", Model: "m", Alias: "m", APIKey: key.ID, AuthID: "a1"}

	bodyShape := Classify(RawTokens{InputTokens: 1000, OutputTokens: 200, TotalTokens: 1200}, ConventionIndependent)
	if _, errBody := Settle(db, SettleRequest{
		RequestID: reqID, Source: SourceBody, Shape: bodyShape, Record: rec, AttemptNo: 0,
	}); errBody != nil {
		t.Fatalf("settle body: %v", errBody)
	}

	// Host BÁO input khác body → THAY, không giữ body.
	hostShape := Classify(RawTokens{InputTokens: 5000, OutputTokens: 120, TotalTokens: 5120}, ConventionIndependent)
	if _, errHost := Settle(db, SettleRequest{
		RequestID: reqID, Source: SourceHost, Shape: hostShape, Record: rec,
		AttemptNo: 0, MoneyMoved: true, MoneyMovedMicro: 0,
	}); errHost != nil {
		t.Fatalf("settle host: %v", errHost)
	}

	settled := settlementShape(t, db, reqID)
	// Toàn bộ shape của host, KHÔNG ghép.
	if settled.UncachedInput != hostShape.UncachedInput {
		t.Errorf("uncached_input = %d, muốn %d (input host) — host đầy đủ phải thay trọn, không cộng body",
			settled.UncachedInput, hostShape.UncachedInput)
	}
	if settled.Output != hostShape.Output {
		t.Errorf("output = %d, muốn %d (output host)", settled.Output, hostShape.Output)
	}
}
