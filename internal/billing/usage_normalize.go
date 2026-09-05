package billing

import (
	"fmt"

	"github.com/nguyenha935/manager-key-pro/internal/requeststate"
)

// TokenSemantics describes whether cache/reasoning fields are independent from
// the host's input/output totals. Empty means the provider did not specify the
// contract and must remain unclassified.
type TokenSemantics string

const (
	SemanticsUnclassified      TokenSemantics = "unclassified"
	SemanticsCacheSubset       TokenSemantics = "cache_subset"
	SemanticsCacheSeparate     TokenSemantics = "cache_independent"
	SemanticsReasoningInOutput TokenSemantics = "reasoning_in_output"
	SemanticsReasoningSeparate TokenSemantics = "reasoning_separate"
)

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
