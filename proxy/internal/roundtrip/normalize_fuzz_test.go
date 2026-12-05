package roundtrip

import (
	"net/netip"
	"strings"
	"testing"
)

// FuzzNormalizeUpstreamHost pins the metamorphic properties of the host
// normalizer that keys upstream connection reuse: it must be idempotent,
// lowercase for DNS names, and never panic on hostile input.
func FuzzNormalizeUpstreamHost(f *testing.F) {
	for _, seed := range []string{
		"Example.COM", "1.2.3.4", "::ffff:1.2.3.4", "fe80::1%eth0",
		"FE80::1%ETH0", "xn--nxasmq6b.example", "example.com.", "..", "",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, host string) {
		once := normalizeUpstreamHost(host)
		twice := normalizeUpstreamHost(once)
		if once != twice {
			t.Fatalf("normalization not idempotent: %q -> %q -> %q", host, once, twice)
		}
		if _, err := netip.ParseAddr(host); err != nil {
			if want := strings.ToLower(host); once != want {
				t.Fatalf("non-IP %q normalized to %q, want lowercase %q", host, once, want)
			}
		}
	})
}
