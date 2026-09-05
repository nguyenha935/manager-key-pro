package catalog

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// CPA builds the ID of a config-declared credential by hashing the credential
// itself, so the plugin can only name the same ID by hashing the same inputs.
// Everything in this file mirrors CLIProxyAPI's StableIDGenerator
// (internal/watcher/synthesizer/helpers.go) and the per-provider call sites in
// internal/watcher/synthesizer/config.go. Verified against production: the
// kiro.pix4k.com credential hashes to claude:apikey:fd74e9378020, which is what
// request_logs.upstream_account shows for traffic through it.
//
// The api-key value is read for exactly this hash and never leaves the process:
// it is not stored, not logged, and not returned by any endpoint. The IDs are.
//
// The alternative was inventing IDs like "config-claude-0", which is what the
// plugin used to do. Those match nothing the host ever says, so every account
// binding built on them silently routed nowhere.

// authIDGenerator reproduces CPA's StableIDGenerator, including its collision
// counter: the second credential hashing to the same 12 hex characters gets
// "-1", the third "-2". Order matters, so callers must walk the config blocks in
// the same order CPA's Synthesize does.
type authIDGenerator struct {
	counters map[string]int
}

func newAuthIDGenerator() *authIDGenerator {
	return &authIDGenerator{counters: make(map[string]int)}
}

// next returns the full auth ID ("kind:short") for one credential.
//
// The hash is sha256 over the kind followed by each part, every part preceded by
// a single 0x00 byte and trimmed of surrounding space. The 0x00 separators are
// what stop two different splits of the same characters from colliding, so they
// are not cosmetic.
func (g *authIDGenerator) next(kind string, parts ...string) string {
	hasher := sha256.New()
	hasher.Write([]byte(kind))
	for _, part := range parts {
		hasher.Write([]byte{0})
		hasher.Write([]byte(strings.TrimSpace(part)))
	}
	digest := hex.EncodeToString(hasher.Sum(nil))
	if len(digest) < 12 {
		digest = fmt.Sprintf("%012s", digest)
	}
	short := digest[:12]

	counterKey := kind + ":" + short
	index := g.counters[counterKey]
	g.counters[counterKey] = index + 1
	if index > 0 {
		short = fmt.Sprintf("%s-%d", short, index)
	}
	return kind + ":" + short
}

// cpaAuthID computes one credential's ID outside a generator, for the fixed-vector
// test and for callers that only need the no-collision form.
func cpaAuthID(kind string, parts ...string) string {
	return newAuthIDGenerator().next(kind, parts...)
}
