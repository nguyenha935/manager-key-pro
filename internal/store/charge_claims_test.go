package store

import (
	"path/filepath"
	"sync"
	"testing"
)

func TestClaimForEstimateOnlyOneConcurrentWinner(t *testing.T) {
	db, errOpen := Open(filepath.Join(t.TempDir(), "claims.db"))
	if errOpen != nil {
		t.Fatalf("Open: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })

	const requestID = "req-claim-race"
	const workers = 16
	results := make(chan bool, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			claimed, errClaim := db.ChargeClaims().ClaimForEstimate(requestID)
			if errClaim != nil {
				t.Errorf("ClaimForEstimate: %v", errClaim)
				return
			}
			results <- claimed
		}()
	}
	wg.Wait()
	close(results)

	winners := 0
	for claimed := range results {
		if claimed {
			winners++
		}
	}
	if winners != 1 {
		t.Fatalf("so nguoi thang = %d, muon dung 1", winners)
	}
	by, errBy := db.ChargeClaims().ClaimedBy(requestID)
	if errBy != nil {
		t.Fatalf("ClaimedBy: %v", errBy)
	}
	if by != ChargeClaimEstimated {
		t.Fatalf("claimed_by = %q, muon %q", by, ChargeClaimEstimated)
	}
}

func TestReleaseChargeClaimAllowsRetry(t *testing.T) {
	db, errOpen := Open(filepath.Join(t.TempDir(), "claims-release.db"))
	if errOpen != nil {
		t.Fatalf("Open: %v", errOpen)
	}
	t.Cleanup(func() { _ = db.Close() })

	const requestID = "req-claim-release"
	claimed, errClaim := db.ChargeClaims().ClaimForEstimate(requestID)
	if errClaim != nil || !claimed {
		t.Fatalf("claim lan dau: claimed=%v err=%v", claimed, errClaim)
	}
	if errRelease := db.ChargeClaims().ReleaseClaim(requestID); errRelease != nil {
		t.Fatalf("ReleaseClaim: %v", errRelease)
	}
	claimed, errClaim = db.ChargeClaims().ClaimForEstimate(requestID)
	if errClaim != nil || !claimed {
		t.Fatalf("claim lai: claimed=%v err=%v", claimed, errClaim)
	}
}
