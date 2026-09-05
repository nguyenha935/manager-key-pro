package store

import "testing"

func TestEmptyOpenAIDeltaIsNotContentEvidence(t *testing.T) {
	body := `{"choices":[{"delta":{"content":"","role":"assistant"},"finish_reason":null}],"usage":null}`
	if HasContentEvidence(body) {
		t.Fatal("empty delta was treated as served content")
	}
}

func TestNonEmptyOpenAIDeltaIsContentEvidence(t *testing.T) {
	body := `{"choices":[{"delta":{"content":"hello","role":"assistant"},"finish_reason":null}]}`
	if !HasContentEvidence(body) {
		t.Fatal("non-empty delta was not treated as served content")
	}
}
