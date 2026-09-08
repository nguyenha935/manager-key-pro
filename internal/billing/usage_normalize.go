package billing

import (
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/requeststate"
)

// KHÔNG CÓ BỘ HẰNG SỐ TokenSemantics NỮA, VÀ ĐỪNG THÊM LẠI.
//
// Bản trước có 5 hằng số riêng (`cache_subset`, `cache_independent`,
// `reasoning_in_output`, `reasoning_separate`, `unclassified`) song song với
// Convention của cổng phân loại. Hai bộ tên cho cùng một khái niệm là một cái
// bẫy tiền, và nó đã sập ngay trong lượt refactor này:
//
// UsageRecord.Shape() nhận chuỗi Semantics rồi so với Convention. Chuỗi
// "cache_subset" KHÔNG khớp hằng nào của Convention (`subset`), nên nó rơi xuống
// nhánh mặc định — suy quy ước từ Provider. Với provider "claude" điều đó cho
// INDEPENDENT, tức cộng thêm giá cache vào một bộ số mà input ĐÃ GỒM cache:
// đúng lại lỗi thu hai lần 147,7 triệu micro mà pricing.go đã ghi.
//
// TestComputeCostCacheConventionByNumbers bắt đúng ca này (100.000 input đã gồm
// 90.000 cache tính ra 190.500 thay vì 100.500). Nên chỉ còn MỘT bộ tên:
// billing.Convention ở usageshape.go.

// UsageQuality is a conservative assessment of provider usage. It never
// replaces host numbers with a guess; it only records whether they are safe to
// use and whether a recovery source is needed.
type UsageQuality string

const (
	UsageVerified     UsageQuality = "verified"
	UsageRecovered    UsageQuality = "recovered"
	UsagePartial      UsageQuality = "partial"
	UsageInconsistent UsageQuality = "inconsistent"
	UsageMissing      UsageQuality = "missing"
)

type UsageNormalization struct {
	Record        UsageRecord
	Quality       UsageQuality
	TokenSource   string
	Served        bool
	Billable      bool
	BillingStatus string
}

// NormalizeAndValidateUsage rejects negative/overflowing counts and keeps the
// provider's numbers intact when internally consistent. Missing totals are not
// treated as proof that no tokens were served.
func NormalizeAndValidateUsage(rec UsageRecord) (UsageNormalization, error) {
	values := []int64{rec.Detail.InputTokens, rec.Detail.OutputTokens, rec.Detail.ReasoningTokens, rec.Detail.CachedTokens, rec.Detail.CacheReadTokens, rec.Detail.CacheCreationTokens, rec.Detail.TotalTokens}
	for _, v := range values {
		if v < 0 {
			return UsageNormalization{}, fmt.Errorf("usage token count is negative")
		}
	}
	if rec.Detail.TotalTokens > 0 && rec.Detail.TotalTokens < rec.Detail.OutputTokens {
		return UsageNormalization{}, fmt.Errorf("usage total is smaller than output")
	}
	hostOutcome := requeststate.OutcomeSucceeded
	if rec.Failed {
		hostOutcome = requeststate.OutcomeFailed
	}
	decision := requeststate.Resolve(requeststate.Evidence{
		HostOutcome:             hostOutcome,
		UpstreamAttempted:       true,
		HasLastAttempt:          true,
		ProviderUsageValid:      true,
		ProviderUsageFailed:     rec.Failed,
		ProviderOutputTokens:    rec.Detail.OutputTokens,
		ProviderReasoningTokens: rec.Detail.ReasoningTokens,
	})
	quality := UsageVerified
	if rec.Detail.TotalTokens == 0 && !rec.Failed {
		quality = UsageMissing
	}
	return UsageNormalization{
		Record: rec, Quality: quality, TokenSource: decision.TokenSource,
		Served: decision.UpstreamServed, Billable: decision.Billable,
		BillingStatus: decision.BillingStatus,
	}, nil
}
