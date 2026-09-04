package billing

import "testing"

// TestComputeCostCacheConventionByNumbers khoá lỗi TIỀN đo trên DB thật
// 2026-08-30: giá cache bị cộng THÊM cho provider anthropic/claude, trong khi
// cột input_tokens của chúng ĐÃ GỒM cache — thu tiền cache hai lần (264.520.703
// token cache đọc của nhóm đó bị tính thêm ~147,7 triệu micro-credit). Quy ước
// phải đọc từ CHÍNH BỘ SỐ, không theo tên nhà cung cấp.
func TestComputeCostCacheConventionByNumbers(t *testing.T) {
	// Giá 1 micro/token mỗi chiều để số học lộ rõ.
	price := Price{
		Model: "m", InputPerMtok: 1_000_000, OutputPerMtok: 1_000_000,
		ReasoningPerMtok: 1_000_000, CacheReadPerMtok: 1_000_000, CacheWritePerMtok: 1_000_000,
	}

	// Ca A — cache ĐÃ GỒM trong input (in >= cache): chỉ tính in + out, KHÔNG
	// cộng thêm giá cache. Đúng hình dạng claude/genspark gây thu hai lần.
	var gop UsageRecord
	gop.Provider = "claude"
	gop.Semantics = string(SemanticsCacheSubset)
	gop.Detail.InputTokens = 100000 // đã gồm 90.000 cache
	gop.Detail.OutputTokens = 500
	gop.Detail.CacheReadTokens = 90000
	if got := ComputeCost(gop, price); got != 100000+500 {
		t.Errorf("cache đã gồm: cost = %d, muốn %d (in+out, không cộng cache lần nữa)",
			got, 100000+500)
	}

	// Ca B — cache TÁCH RỜI (in < cache): input là phần tươi, ba khoản cộng lại.
	// Đúng hình dạng 19 hàng claude cũ (id 3000–8000).
	var roi UsageRecord
	roi.Provider = "claude"
	roi.Semantics = string(SemanticsCacheSeparate)
	roi.Detail.InputTokens = 2
	roi.Detail.OutputTokens = 685
	roi.Detail.CacheCreationTokens = 561602
	if got := ComputeCost(roi, price); got != 2+685+561602 {
		t.Errorf("cache tách rời: cost = %d, muốn %d (in+out+cache)",
			got, 2+685+561602)
	}

	// Ca C — provider OpenAI, cache gồm sẵn: kết quả y hệt ca A. Quy ước không
	// phụ thuộc tên nhà cung cấp.
	var oai UsageRecord
	oai.Provider = "openai-compatible-genspark"
	oai.Semantics = string(SemanticsCacheSubset)
	oai.Detail.InputTokens = 121477
	oai.Detail.OutputTokens = 978
	oai.Detail.CacheReadTokens = 119838
	if got := ComputeCost(oai, price); got != 121477+978 {
		t.Errorf("openai cache gồm: cost = %d, muốn %d", got, 121477+978)
	}

	// Ca D — không có cache: reasoning vẫn được tính, và không nhánh nào đổi.
	var noCache UsageRecord
	noCache.Provider = "claude"
	noCache.Semantics = string(SemanticsUnclassified)
	noCache.Detail.InputTokens = 1000
	noCache.Detail.OutputTokens = 200
	noCache.Detail.ReasoningTokens = 50
	if got := ComputeCost(noCache, price); got != 1000+200+50 {
		t.Errorf("không cache: cost = %d, muốn %d", got, 1000+200+50)
	}
}
