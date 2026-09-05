// Package requeststate owns the single lifecycle decision for an MKP request.
// Callers supply evidence; this package decides outcome, service evidence and
// accounting action. Storage, hooks and janitors must not reimplement these
// rules.
package requeststate

import "strings"

const (
	OutcomeRejected  = "rejected"
	OutcomeInFlight  = "in_flight"
	OutcomeFailed    = "failed"
	OutcomeCanceled  = "canceled"
	OutcomeSucceeded = "succeeded"

	BillingNotApplicable = "not_applicable"
	BillingHeld          = "held"
	BillingCharged       = "charged"
	BillingReleased      = "released"
	BillingUnverified    = "unverified"

	SettlementKeep    = "keep"
	SettlementCharge  = "charge"
	SettlementRelease = "release"
)

// Evidence contains facts only. In particular, input tokens and request size
// are intentionally absent: neither proves that the client received model
// output, and neither is sufficient to debit an errored/canceled request.
type Evidence struct {
	HostOutcome string

	UpstreamAttempted           bool
	HasLastAttempt              bool
	LastOutcome                 string
	UpstreamFault               bool
	ClientCanceled              bool
	HadFailedAttemptBeforeServe bool

	ProviderOutputTokens    int64
	ProviderReasoningTokens int64
	RecoveredOutputTokens   int64
	ResponseHasContent      bool

	ProviderUsageValid  bool
	ProviderUsageFailed bool
	UsageBilled         bool
}

// Decision is the complete lifecycle/accounting verdict. Every runtime path
// consumes this result instead of deriving one field independently.
type Decision struct {
	Outcome           string
	UpstreamAttempted bool
	UpstreamServed    bool
	Billable          bool
	TokenSource       string
	TokenQuality      string
	BillingStatus     string
	Settlement        string
}

// Resolve applies the lifecycle once. Generated output/reasoning or actual
// response content is service evidence. Input-only usage is never service
// evidence and is never enough to charge.
func Resolve(ev Evidence) Decision {
	host := strings.ToLower(strings.TrimSpace(ev.HostOutcome))
	attempted := ev.UpstreamAttempted || ev.HasLastAttempt
	providerOutput := ev.ProviderOutputTokens > 0 || ev.ProviderReasoningTokens > 0
	recoveredOutput := ev.RecoveredOutputTokens > 0
	served := providerOutput || recoveredOutput || ev.ResponseHasContent

	d := Decision{
		UpstreamAttempted: attempted,
		UpstreamServed:    served,
		Billable:          providerOutput || recoveredOutput,
		TokenSource:       "none",
		TokenQuality:      "missing",
		BillingStatus:     BillingUnverified,
		Settlement:        SettlementKeep,
	}
	switch {
	case providerOutput && recoveredOutput:
		d.TokenSource, d.TokenQuality = "mixed", "verified"
	case providerOutput:
		d.TokenSource, d.TokenQuality = "provider", "verified"
	case recoveredOutput:
		d.TokenSource, d.TokenQuality = "response_body", "recovered"
	case ev.ResponseHasContent:
		d.TokenSource, d.TokenQuality = "response_body", "partial"
	}

	switch {
	case host == OutcomeRejected:
		d.Outcome = OutcomeRejected
		d.UpstreamAttempted = false
		d.UpstreamServed = false
		d.Billable = false
		d.TokenSource, d.TokenQuality = "none", "missing"
		d.BillingStatus, d.Settlement = BillingNotApplicable, SettlementRelease
		return d
	case ev.UpstreamFault || ev.ProviderUsageFailed:
		d.Outcome = OutcomeFailed
	case ev.ClientCanceled || host == OutcomeCanceled:
		d.Outcome = OutcomeCanceled
	case served && !ev.UpstreamFault:
		d.Outcome = OutcomeSucceeded
	case host == OutcomeSucceeded:
		// A host label without output evidence is not a successful service.
		d.Outcome = OutcomeFailed
	case host == OutcomeInFlight || host == "":
		d.Outcome = OutcomeInFlight
	default:
		d.Outcome = OutcomeFailed
	}

	if d.Outcome == OutcomeInFlight {
		d.BillingStatus = BillingHeld
		return d
	}
	if !attempted {
		d.Billable = false
		d.BillingStatus, d.Settlement = BillingReleased, SettlementRelease
		return d
	}
	if !served || !d.Billable {
		// Content without a usable token count remains unverified. The immediate
		// recovery path may resolve it; it must not be charged speculatively.
		d.BillingStatus, d.Settlement = BillingReleased, SettlementRelease
		return d
	}
	if ev.UsageBilled {
		d.BillingStatus, d.Settlement = BillingCharged, SettlementKeep
	} else {
		d.BillingStatus, d.Settlement = BillingUnverified, SettlementCharge
	}
	return d
}
