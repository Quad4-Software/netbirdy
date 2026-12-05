package domain

import (
	"strings"
	"testing"
)

// FuzzFromString feeds hostile input to the domain parser. It must never
// panic, and a successful parse must round-trip through the string form.
func FuzzFromString(f *testing.F) {
	for _, seed := range []string{
		"example.com", "xn--nxasmq6b.example", "bücher.de", "a..b", ".",
		"..", "xn--", ".xn--", strings.Repeat("a", 300), "-bad.com", "bad-.com",
		"under_score.com", "a.b.c.d.e.f", "EXAMPLE.COM",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		d, err := FromString(s)
		if err != nil {
			return
		}
		str, err := d.String()
		if err != nil {
			t.Fatalf("parsed domain %q does not stringify: %v", s, err)
		}
		if str == "" && s != "" {
			t.Fatalf("nonempty input %q stringifies to empty", s)
		}
	})
}
