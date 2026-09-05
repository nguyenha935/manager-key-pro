package requeststate

import "testing"

func TestResolveLifecycleMatrix(t *testing.T) {
	tests := []struct {
		name             string
		ev               Evidence
		out              string
		served, billable bool
		settlement       string
	}{
		{"rejected", Evidence{HostOutcome: "rejected"}, "rejected", false, false, "release"},
		{"cancel before attempt", Evidence{HostOutcome: "canceled"}, "canceled", false, false, "release"},
		{"cancel input only", Evidence{HostOutcome: "canceled", HasLastAttempt: true, ProviderUsageValid: true}, "canceled", false, false, "release"},
		{"cancel after output", Evidence{HostOutcome: "canceled", HasLastAttempt: true, ProviderOutputTokens: 2}, "canceled", true, true, "charge"},
		{"fault after partial output", Evidence{HostOutcome: "failed", HasLastAttempt: true, UpstreamFault: true, RecoveredOutputTokens: 1}, "failed", true, true, "charge"},
		{"false host success", Evidence{HostOutcome: "succeeded", HasLastAttempt: true}, "failed", false, false, "release"},
		{"real success", Evidence{HostOutcome: "succeeded", HasLastAttempt: true, ProviderOutputTokens: 4}, "succeeded", true, true, "charge"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Resolve(tc.ev)
			if got.Outcome != tc.out || got.UpstreamServed != tc.served || got.Billable != tc.billable || got.Settlement != tc.settlement {
				t.Fatalf("Resolve() = %+v", got)
			}
		})
	}
}
