package portal

import (
	"strings"
	"testing"
)

// TestArgon2RoundTrip is the baseline: what hashPassword writes, verifyPassword
// must accept.
func TestArgon2RoundTrip(t *testing.T) {
	stored := hashPassword("correct horse battery staple")
	if !verifyPassword(stored, "correct horse battery staple") {
		t.Error("a freshly hashed password did not verify")
	}
	if verifyPassword(stored, "wrong password") {
		t.Error("a wrong password verified")
	}
}

// TestVerifyRejectsBareSHA256 pins the bug that made admin-created accounts
// unusable: mgmtCreateUser stored a bare sha256 hex digest, which has no '$'
// separators at all, so verifyPassword could never parse it.
//
// The fix is in mgmtCreateUser (it now uses argon2Hash). This test documents why
// the sha256 form must stay rejected rather than being special-cased here: a
// salt-free digest is not something to accept for login.
func TestVerifyRejectsBareSHA256(t *testing.T) {
	// sha256("hunter2") as the old code would have stored it.
	bare := "f52fbd32b2b3b86ff88ef6c490628285f482af15ddcb29541f94bcf526a3f6c7"
	if verifyPassword(bare, "hunter2") {
		t.Error("a bare sha256 digest verified; unsalted hashes must not be accepted")
	}
	if strings.Contains(bare, "$") {
		t.Fatal("fixture is not a bare digest")
	}
}

// TestArgon2FormatIsSixParts locks the encoding both sides agree on. If either
// hash function changes shape, this fails before users are locked out.
func TestArgon2FormatIsSixParts(t *testing.T) {
	stored := hashPassword("some password")
	parts := strings.Split(stored, "$")
	if len(parts) != 6 {
		t.Fatalf("hash has %d parts, want 6: %s", len(parts), stored)
	}
	if parts[1] != "argon2id" {
		t.Errorf("algorithm = %q, want argon2id", parts[1])
	}
	if parts[2] != "v=19" {
		t.Errorf("version = %q, want v=19", parts[2])
	}
	if parts[3] != "m=65536,t=3,p=4" {
		t.Errorf("params = %q, want m=65536,t=3,p=4", parts[3])
	}
	// Salt and digest are hex of 16 and 32 bytes.
	if len(parts[4]) != 32 {
		t.Errorf("salt hex length = %d, want 32", len(parts[4]))
	}
	if len(parts[5]) != 64 {
		t.Errorf("digest hex length = %d, want 64", len(parts[5]))
	}
}

// TestVerifyRejectsMalformedInput covers the shapes a corrupted or truncated row
// can take, none of which must authenticate.
func TestVerifyRejectsMalformedInput(t *testing.T) {
	cases := []string{
		"",
		"$argon2id$v=19$m=65536,t=3,p=4$deadbeef",  // five parts
		"$argon2id$v=19$m=65536,t=3,p=4$zzzz$zzzz", // non-hex
		"$scrypt$v=19$m=65536,t=3,p=4$aabb$ccdd",   // wrong algorithm shape
		"plaintext-password",
	}
	for _, stored := range cases {
		if verifyPassword(stored, "anything") {
			t.Errorf("malformed stored hash verified: %q", stored)
		}
	}
}

// TestSaltIsRandomPerHash guards against a fixed salt slipping in.
func TestSaltIsRandomPerHash(t *testing.T) {
	first := hashPassword("same password")
	second := hashPassword("same password")
	if first == second {
		t.Error("two hashes of the same password are identical; the salt is not random")
	}
	// Both must still verify.
	if !verifyPassword(first, "same password") || !verifyPassword(second, "same password") {
		t.Error("a randomly salted hash failed to verify")
	}
}
