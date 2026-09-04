package billing

import "testing"

func TestNormalizeAndValidateUsage(t *testing.T) {
	good := UsageRecord{}
	good.Detail.InputTokens = 10
	good.Detail.OutputTokens = 4
	good.Detail.TotalTokens = 14
	n, err := NormalizeAndValidateUsage(good)
	if err != nil || !n.Served || n.Quality != UsageVerified {
		t.Fatalf("valid usage = %+v, err=%v", n, err)
	}
	missing := UsageRecord{}
	missing.Alias = "body exists"
	n, err = NormalizeAndValidateUsage(missing)
	if err != nil || n.Served || n.Quality != UsageMissing {
		t.Fatalf("missing usage = %+v, err=%v", n, err)
	}
	bad := UsageRecord{}
	bad.Detail.OutputTokens = -1
	if _, err = NormalizeAndValidateUsage(bad); err == nil {
		t.Fatal("negative usage must fail")
	}
	bad = UsageRecord{}
	bad.Detail.OutputTokens = 4
	bad.Detail.TotalTokens = 3
	if _, err = NormalizeAndValidateUsage(bad); err == nil {
		t.Fatal("inconsistent total must fail")
	}
}
